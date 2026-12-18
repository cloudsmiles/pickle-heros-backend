package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// All integration tests use a real loopback listener on an ephemeral port.
func startRelay(t *testing.T, cfg config) (string, context.CancelFunc) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, cfg) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("relay: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("relay stopped responding")
		}
	})
	return ln.Addr().String(), cancel
}

type client struct {
	net.Conn
	reader *bufio.Reader
}

func dial(t *testing.T, address string) *client {
	t.Helper()
	c, err := net.DialTimeout("tcp", address, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return &client{c, bufio.NewReader(c)}
}
func (c *client) write(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(c, line+"\n"); err != nil {
		t.Fatal(err)
	}
}

type event struct {
	Op, Room, Token, Code string
	Seat, Size, Court     int
	Online                []bool
	Heroes                []string
	Ready                 bool
	Seq                   int64
	Data                  json.RawMessage
}

func (c *client) read(t *testing.T, op string) event {
	t.Helper()
	var m event
	b, err := c.reader.ReadBytes('\n')
	if err != nil {
		t.Fatalf("waiting for %s: %v", op, err)
	}
	if len(b) > maxLine+1 || json.Unmarshal(b, &m) != nil || m.Op != op {
		t.Fatalf("want %s but received %q", op, b)
	}
	if m.Op != "welcome" && m.Token != "" {
		t.Fatal("leaked session credential")
	}
	return m
}
func (c *client) status(t *testing.T, ready bool) event {
	t.Helper()
	m := c.read(t, "room")
	if m.Ready != ready || len(m.Online) != m.Size || len(m.Heroes) != m.Size {
		t.Fatalf("wrong roster: %+v", m)
	}
	return m
}
func (c *client) end(t *testing.T, op, reason string) {
	t.Helper()
	if code := c.read(t, op).Code; code != reason {
		t.Errorf("%s wanted %s, got %s", op, reason, code)
	}
	if _, err := c.reader.ReadByte(); err != io.EOF {
		t.Errorf("connection expected to close, got %v", err)
	}
}
func create(t *testing.T, address string, size int) (*client, event) {
	t.Helper()
	a := dial(t, address)
	a.write(t, fmt.Sprintf(`{"op":"create","hero":"Xia","court":1,"v":1,"size":%d}`, size))
	w := a.read(t, "welcome")
	if len(w.Room) != 6 || len(w.Token) != 32 || w.Seat != 0 || w.Size != size || w.Court != 1 {
		t.Fatal("bad welcome")
	}
	a.status(t, false)
	return a, w
}
func join(t *testing.T, address, room string) *client {
	t.Helper()
	b := dial(t, address)
	b.write(t, `{"op":"join","v":1,"room":"`+room+`","hero":"Kai"}`)
	return b
}
func resume(t *testing.T, address string, w event) *client {
	t.Helper()
	c := dial(t, address)
	c.write(t, `{"op":"resume","v":1,"room":"`+w.Room+`","token":"`+w.Token+`"}`)
	return c
}
func pair(t *testing.T, address string) (*client, *client, event, event) {
	t.Helper()
	a, w := create(t, address, 2)
	b := join(t, address, w.Room)
	v := b.read(t, "welcome")
	if w.Room != v.Room || v.Seat != 1 || v.Token == w.Token || v.Court != 1 {
		t.Fatal("bad guest welcome")
	}
	a.status(t, true)
	b.status(t, true)
	return a, b, w, v
}

const (
	ping  = `{"op":"ping"}`
	leave = `{"op":"leave"}`
	input = `{"op":"input","seq":1,"seat":0,"data":{"dx":0.8,"tap":true}}`
	state = `{"op":"state","seq":1,"data":{"score":[3,2],"phase":"接发球"}}`
)

func TestSingleReconnect(t *testing.T) {
	address, _ := startRelay(t, defaults())
	a, b, w, v := pair(t, address)
	join(t, address, w.Room).end(t, "error", "full")
	invalid := v
	invalid.Token = "wrong"
	resume(t, address, invalid).end(t, "error", "bad_token")
	b.write(t, input)
	if m := a.read(t, "input"); m.Seat != 1 || m.Seq != 1 || string(m.Data) != `{"dx":0.8,"tap":true}` {
		t.Fatalf("input: %+v", m)
	}
	a.write(t, state)
	if m := b.read(t, "state"); m.Seat != 0 || string(m.Data) != `{"score":[3,2],"phase":"接发球"}` {
		t.Fatalf("state: %+v", m)
	}
	b.Close()
	if m := a.status(t, false); m.Online[1] || m.Heroes[1] != "Kai" {
		t.Fatalf("reservation: %+v", m)
	}
	a.write(t, `{"op":"state","seq":2,"data":{"stale":true}}`)
	a.write(t, ping)
	a.read(t, "pong")
	join(t, address, w.Room).end(t, "error", "full")
	b = resume(t, address, v)
	if x := b.read(t, "welcome"); x.Token != v.Token || x.Seat != 1 {
		t.Fatal("wrong reconnect")
	}
	a.status(t, true)
	b.status(t, true)
	b.write(t, input)
	a.read(t, "input")
	a.write(t, `{"op":"state","seq":3,"data":{"fresh":true}}`)
	if m := b.read(t, "state"); m.Seq != 3 {
		t.Fatal("stale update")
	}
	a2 := resume(t, address, w)
	a.end(t, "closed", "replaced")
	a2.read(t, "welcome")
	a2.status(t, true)
	b.status(t, true)
	a2.write(t, state)
	b.read(t, "state")
	b.write(t, leave)
	a2.end(t, "closed", "left")
	b.end(t, "closed", "left")
	resume(t, address, w).end(t, "error", "not_found")
}

func TestDoublesAndLobbies(t *testing.T) {
	address, _ := startRelay(t, defaults())
	a, w := create(t, address, 4)
	b := join(t, address, w.Room)
	b.read(t, "welcome")
	a.status(t, false)
	b.status(t, false)
	b.write(t, leave)
	b.end(t, "closed", "left")
	if m := a.status(t, false); m.Online[1] || m.Heroes[1] != "" {
		t.Fatal("lobby vacancy")
	}
	group := []*client{a}
	for i := 1; i < 4; i++ {
		p := join(t, address, w.Room)
		group = append(group, p)
		if c := p.read(t, "welcome"); c.Seat != i || c.Size != 4 {
			t.Fatalf("wrong seat %d", c.Seat)
		}
		for _, other := range group {
			m := other.status(t, i == 3)
			if !m.Online[i] || m.Heroes[i] != "Kai" {
				t.Fatal("invalid seat")
			}
		}
	}
	for i := 1; i < 4; i++ {
		group[i].write(t, input)
		if c := a.read(t, "input"); c.Seat != i {
			t.Fatalf("expected seat %d, got %d", i, c.Seat)
		}
	}
	a.write(t, state)
	for _, p := range group[1:] {
		// Guests should never receive each other's inputs.
		if m := p.read(t, "state"); m.Seq != 1 {
			t.Fatal("missing broadcast")
		}
	}
	a.write(t, leave)
	for _, p := range group {
		p.end(t, "closed", "left")
	}
}

func TestConcurrentMatch(t *testing.T) {
	address, _ := startRelay(t, defaults())
	const n = 24
	clients := make([]*client, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range clients {
		c := dial(t, address)
		clients[i] = c
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := io.WriteString(c, `{"op":"match","size":4,"hero":"Xia","v":1}`+"\n")
			if err != nil {
				t.Error(err)
			}
		}()
	}
	close(start)
	wg.Wait()
	occupied := map[string]int{}
	for _, c := range clients {
		m := c.read(t, "welcome")
		occupied[m.Room] |= 1 << m.Seat
		for !c.read(t, "room").Ready {
		}
	}
	if len(occupied) != n/4 {
		t.Fatalf("unexpected room count %d", len(occupied))
	}
	for _, mask := range occupied {
		if mask != 15 {
			t.Errorf("missing or duplicate seat: %b", mask)
		}
	}
}

func TestInvalidTraffic(t *testing.T) {
	address, _ := startRelay(t, defaults())
	for _, tc := range []struct{ bad, code string }{
		{"{", "bad_frame"},
		{strings.Repeat("x", maxLine+1), "bad_frame"},
		{ping, "forbidden"},
		{state, "forbidden"},
		{`{"op":"create","v":2,"size":2,"hero":"Kai"}`, "version"},
		{`{"op":"join","v":1,"room":"000000","hero":"Kai"}`, "not_found"},
	} {
		p := dial(t, address)
		p.write(t, tc.bad)
		p.end(t, "error", tc.code)
	}
	a, b, _, _ := pair(t, address)
	b.write(t, state)
	b.end(t, "error", "forbidden")
	a.status(t, false)
	a.write(t, input)
	a.end(t, "error", "forbidden")
	c, d, _, _ := pair(t, address)
	d.write(t, input)
	c.read(t, "input")
	d.write(t, input)
	d.end(t, "error", "bad_seq")
	c.status(t, false)
}

func TestTimeoutAndShutdown(t *testing.T) {
	cfg := defaults()
	cfg.hello = 100 * time.Millisecond
	cfg.grace = 100 * time.Millisecond
	cfg.sweep = 10 * time.Millisecond
	address, cancel := startRelay(t, cfg)
	idle := dial(t, address)
	idle.end(t, "error", "timeout")
	a, b, _, v := pair(t, address)
	b.Close()
	a.status(t, false)
	a.end(t, "closed", "timeout")
	resume(t, address, v).end(t, "error", "not_found")
	p, _ := create(t, address, 2)
	cancel()
	p.end(t, "closed", "shutdown")
}

func TestLimits(t *testing.T) {
	cfg := defaults()
	cfg.maxRooms = 1
	cfg.rate = 0
	cfg.burst = 2
	address, _ := startRelay(t, cfg)
	a, w := create(t, address, 2)
	p := dial(t, address)
	p.write(t, `{"op":"create","v":1,"size":4,"hero":"Xia"}`)
	p.end(t, "error", "busy")
	b := join(t, address, w.Room)
	b.read(t, "welcome")
	b.status(t, true)
	a.status(t, true)
	b.write(t, ping)
	b.read(t, "pong")
	b.write(t, ping)
	b.end(t, "error", "rate_limit")
	a.status(t, false)
}
