package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"math/big"
	"strconv"
	"sync"
	"time"
)

// Mutate rosters and queue messages under the same lock so a player never
// receives a rally update before the corresponding room event. Socket I/O
// happens outside the lock in a separate writer per client.
type hub struct {
	mu       sync.Mutex
	cfg      config
	clients  map[*peer]struct{}
	bySource map[string]int
	rooms    map[string]*room
	order    uint64
	stopped  bool
}

type room struct {
	number  string
	court   int
	public  bool
	order   uint64
	seats   []seat
	started bool
	ready   bool
}

type seat struct {
	player  *peer
	hero    string
	token   string
	expires time.Time
}

func newHub(cfg config) *hub {
	return &hub{cfg: cfg, clients: make(map[*peer]struct{}), bySource: make(map[string]int), rooms: make(map[string]*room)}
}

// Room codes are easy to share. The separate random token is only returned
// to the connection occupying a particular seat.
func (h *hub) availableCode() string {
	for range 16 {
		n, err := rand.Int(rand.Reader, big.NewInt(900000))
		if err != nil {
			return ""
		}
		code := strconv.Itoa(100000 + int(n.Int64()))
		if h.rooms[code] == nil {
			return code
		}
	}
	return ""
}
func (r *room) vacancy() int {
	if !r.started {
		for i, s := range r.seats {
			if s.token == "" {
				return i
			}
		}
	}
	return -1
}
func (h *hub) waiting(size int) *room {
	var first *room
	for _, r := range h.rooms {
		if !r.public || len(r.seats) != size || r.vacancy() < 0 {
			continue
		}
		// Do not match newcomers into a room awaiting reconnection.
		available := true
		for _, s := range r.seats {
			if s.token != "" && s.player == nil {
				available = false
				break
			}
		}
		if available && (first == nil || r.order < first.order) {
			first = r
		}
	}
	return first
}

func (r *room) announce() {
	status := roster{Op: "room", Room: r.number, Court: r.court, Size: len(r.seats), Ready: true}
	for _, s := range r.seats {
		status.Heroes = append(status.Heroes, s.hero)
		status.Online = append(status.Online, s.player != nil)
		status.Ready = status.Ready && s.player != nil
	}
	r.ready = status.Ready
	r.started = r.started || r.ready
	b := encode(status)
	for _, s := range r.seats {
		if s.player != nil {
			s.player.offer(b)
		}
	}
}

func (h *hub) attach(p *peer, c command, now time.Time) string {
	var r *room
	var i int
	switch c.Op {
	case "match", "create":
		if c.Op == "match" {
			r = h.waiting(c.Size)
		}
		if r == nil {
			if len(h.rooms) >= h.cfg.maxRooms {
				return "busy"
			}
			code := h.availableCode()
			if code == "" {
				return "busy"
			}
			h.order++
			r = &room{number: code, court: c.Court, public: c.Op == "match", order: h.order, seats: make([]seat, c.Size)}
		}
		i = r.vacancy()
	case "join", "resume":
		r = h.rooms[c.Room]
		if r == nil {
			return "not_found"
		}
		if c.Op == "join" {
			i = r.vacancy()
			if i < 0 {
				return "full"
			}
		} else {
			i = -1
			for n, s := range r.seats {
				if s.token == "" || (!s.expires.IsZero() && !now.Before(s.expires)) {
					continue
				}
				if subtle.ConstantTimeCompare([]byte(c.Token), []byte(s.token)) == 1 {
					i = n
					break
				}
			}
			if i < 0 {
				return "bad_token"
			}
		}
	default:
		return "forbidden"
	}
	slot := &r.seats[i]
	if c.Op == "resume" {
		if old := slot.player; old != nil {
			// A phone changing Wi-Fi may reconnect before the old TCP socket
			// times out. Its deferred cleanup must not evict the replacement.
			old.room = nil
			old.finish("closed", "replaced")
		}
	} else {
		var secret [24]byte
		if _, err := rand.Read(secret[:]); err != nil {
			return "busy"
		}
		slot.token = base64.RawURLEncoding.EncodeToString(secret[:])
		slot.hero = c.Hero
	}
	h.rooms[r.number] = r
	p.room = r
	p.index = i
	slot.player = p
	slot.expires = time.Time{}
	p.offer(encode(welcome{"welcome", r.number, i, len(r.seats), r.court, slot.token}))
	r.announce()
	return ""
}

func (h *hub) closeRoom(r *room, reason string) {
	delete(h.rooms, r.number)
	for _, s := range r.seats {
		if s.player != nil {
			s.player.room = nil
			s.player.finish("closed", reason)
		}
	}
}

// Lobby guests can be replaced. Once play starts a free seat must never
// admit an unrelated client in the middle of a rally.
func (h *hub) release(r *room, i int, reason string) {
	if i == 0 || r.started {
		h.closeRoom(r, reason)
		return
	}
	r.seats[i] = seat{}
	r.announce()
}

func (h *hub) dispatch(p *peer, c command, now time.Time) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if p.ended {
		return "closed"
	}
	r := p.room
	if r == nil {
		return h.attach(p, c, now)
	}
	switch c.Op {
	case "input", "state":
		if (c.Op == "state") != (p.index == 0) {
			return "forbidden"
		}
		if c.Seq <= p.seq {
			return "bad_seq"
		}
		p.seq = c.Seq
		// A packet already in transit during a disconnect is harmless.
		// The host will send a fresh snapshot once all seats are online.
		if !r.ready {
			return ""
		}
		b := encode(update{c.Op, p.index, c.Seq, c.Data})
		if p.index == 0 {
			for _, s := range r.seats[1:] {
				s.player.offer(b)
			}
		} else {
			r.seats[0].player.offer(b)
		}
	case "ping":
		p.offer(encode(signalMessage{Op: "pong"}))
	case "leave":
		p.room = nil
		r.seats[p.index].player = nil
		h.release(r, p.index, "left")
		p.finish("closed", "left")
	default:
		return "forbidden"
	}
	return ""
}

func (h *hub) detach(p *peer, code string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if code != "" {
		p.finish("error", code)
	} else {
		p.finish("", "")
	}
	if r := p.room; r != nil {
		slot := &r.seats[p.index]
		slot.player = nil
		slot.expires = now.Add(h.cfg.grace)
		p.room = nil
		r.announce()
	}
}

func (h *hub) expire(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.rooms {
		for i, s := range r.seats {
			if !s.expires.IsZero() && !now.Before(s.expires) {
				h.release(r, i, "timeout")
				if h.rooms[r.number] == nil {
					break
				}
			}
		}
	}
}
