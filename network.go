package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

type config struct {
	hello, idle, grace, write, sweep time.Duration
	maxClients, maxRooms, perIP      int
	rate, burst                      float64
}

func defaults() config {
	return config{
		hello: 5 * time.Second, idle: 12 * time.Second, grace: 20 * time.Second,
		write: 2 * time.Second, sweep: 250 * time.Millisecond,
		maxClients: 512, maxRooms: 128, rate: 150, burst: 120,
	}
}

type peer struct {
	source string
	out    chan []byte
	final  chan []byte
	// Guarded by hub.mu
	room  *room
	index int
	seq   int64
	ended bool
}

func (p *peer) offer(b []byte) {
	if p.ended {
		return
	}
	select {
	case p.out <- b:
	default:
		// Never let a stalled connection stop the other players.
		p.finish("error", "busy")
	}
}

func (p *peer) finish(op, code string) {
	if p.ended {
		return
	}
	p.ended = true
	var message []byte
	if op != "" {
		message = encode(signalMessage{op, code})
	}
	p.final <- message
}

func send(conn net.Conn, b []byte, timeout time.Duration) bool {
	if len(b) == 0 {
		return true
	}
	if conn.SetWriteDeadline(time.Now().Add(timeout)) != nil {
		return false
	}
	n, err := conn.Write(b)
	return err == nil && n == len(b)
}

func (p *peer) writeLoop(conn net.Conn, timeout time.Duration) {
	defer conn.Close()
	for {
		select {
		case last := <-p.final:
			send(conn, last, timeout)
			return
		case b := <-p.out:
			if !send(conn, b, timeout) {
				return
			}
		}
	}
}

func (h *hub) readLoop(p *peer, conn net.Conn) string {
	cfg := h.cfg
	reader := bufio.NewReaderSize(conn, maxLine+2)
	tokens := cfg.burst
	prev := time.Now()
	wait := cfg.hello
	for {
		if conn.SetReadDeadline(time.Now().Add(wait)) != nil {
			return ""
		}
		b, err := reader.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, bufio.ErrBufferFull) {
				return "bad_frame"
			}
			if errors.Is(err, io.EOF) {
				return ""
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				return "timeout"
			}
			return ""
		}
		now := time.Now()
		tokens = min(cfg.burst, tokens+now.Sub(prev).Seconds()*cfg.rate) - 1
		prev = now
		if tokens < 0 {
			return "rate_limit"
		}
		b = b[:len(b)-1]
		if len(b) > 0 && b[len(b)-1] == '\r' {
			b = b[:len(b)-1]
		}
		c, code := parse(b)
		if code != "" {
			return code
		}
		if code = h.dispatch(p, c, now); code != "" || c.Op == "leave" {
			return code
		}
		wait = cfg.idle
	}
}

func (h *hub) register(source string) *peer {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped || len(h.clients) >= h.cfg.maxClients ||
		(h.cfg.perIP > 0 && h.bySource[source] >= h.cfg.perIP) {
		return nil
	}
	h.bySource[source]++
	p := &peer{source: source, out: make(chan []byte, 32), final: make(chan []byte, 1)}
	h.clients[p] = struct{}{}
	return p
}
func (h *hub) handle(p *peer, conn net.Conn) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.writeLoop(conn, h.cfg.write)
	}()
	code := h.readLoop(p, conn)
	h.detach(p, code, time.Now())
	<-done
	h.mu.Lock()
	delete(h.clients, p)
	h.bySource[p.source]--
	if h.bySource[p.source] == 0 {
		delete(h.bySource, p.source)
	}
	h.mu.Unlock()
}

func (h *hub) shutdown() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stopped = true
	for _, r := range h.rooms {
		h.closeRoom(r, "shutdown")
	}
	for p := range h.clients {
		p.finish("closed", "shutdown")
	}
}

// serve owns ln. Cancellation finishes active sessions and waits for both
// halves of each connection before returning.
func serve(ctx context.Context, ln net.Listener, cfg config) error {
	h := newHub(cfg)
	var workers sync.WaitGroup
	running, stop := context.WithCancel(ctx)
	workers.Add(1)
	go func() {
		defer workers.Done()
		ticker := time.NewTicker(cfg.sweep)
		defer ticker.Stop()
		for {
			select {
			case t := <-ticker.C:
				h.expire(t)
			case <-running.Done():
				ln.Close()
				h.shutdown()
				return
			}
		}
	}()
	defer func() { stop(); workers.Wait() }()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if running.Err() != nil {
				return nil
			}
			return err
		}
		if tcp, ok := conn.(*net.TCPConn); ok {
			tcp.SetNoDelay(true)
		}
		host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		p := h.register(host)
		if p == nil {
			// Never run a TLS handshake synchronously on the accept loop.
			if _, secure := conn.(*tls.Conn); !secure {
				send(conn, encode(signalMessage{"error", "busy"}), 100*time.Millisecond)
			}
			conn.Close()
			continue
		}
		workers.Add(1)
		go func() { defer workers.Done(); h.handle(p, conn) }()
	}
}
