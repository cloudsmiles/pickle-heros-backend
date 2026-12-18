package main

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

const (
	version  = 1
	maxLine  = 16 << 10
	maxInput = 2 << 10
	maxState = 12 << 10
)

// Unity JsonUtility may serialize unused fields with default values. Decode
// named fields only and rebuild every outgoing envelope from trusted values.
type command struct {
	Op    string          `json:"op"`
	V     int             `json:"v"`
	Size  int             `json:"size"`
	Court int             `json:"court"`
	Hero  string          `json:"hero"`
	Room  string          `json:"room"`
	Token string          `json:"token"`
	Seq   int64           `json:"seq"`
	Data  json.RawMessage `json:"data"`
}

type welcome struct {
	Op    string `json:"op"`
	Room  string `json:"room"`
	Seat  int    `json:"seat"`
	Size  int    `json:"size"`
	Court int    `json:"court"`
	Token string `json:"token"`
}

type roster struct {
	Op     string   `json:"op"`
	Room   string   `json:"room"`
	Size   int      `json:"size"`
	Court  int      `json:"court"`
	Ready  bool     `json:"ready"`
	Online []bool   `json:"online"`
	Heroes []string `json:"heroes"`
}

type signalMessage struct {
	Op   string `json:"op"`
	Code string `json:"code,omitempty"`
}

type update struct {
	Op   string          `json:"op"`
	Seat int             `json:"seat"`
	Seq  int64           `json:"seq"`
	Data json.RawMessage `json:"data"`
}

func encode(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	// All messages consist of primitives and validated RawMessages.
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func parse(line []byte) (command, string) {
	var c command
	if len(line) > maxLine || !utf8.Valid(line) || json.Unmarshal(line, &c) != nil {
		return c, "bad_frame"
	}
	switch c.Op {
	case "create", "match", "join", "resume":
		if c.V != version {
			return c, "version"
		}
		if c.Op != "resume" && c.Hero != "Xia" && c.Hero != "Kai" {
			return c, "bad_hero"
		}
		if c.Op == "join" || c.Op == "resume" {
			if len(c.Room) != 6 {
				return c, "bad_room"
			}
			for _, digit := range c.Room {
				if digit < '0' || digit > '9' {
					return c, "bad_room"
				}
			}
		} else {
			if c.Size != 2 && c.Size != 4 {
				return c, "bad_size"
			}
			if c.Court < 0 || c.Court > 1 {
				return c, "bad_court"
			}
		}
	case "input", "state":
		limit := maxInput
		if c.Op == "state" {
			limit = maxState
		}
		if len(c.Data) == 0 || len(c.Data) > limit || c.Data[0] != '{' {
			return c, "bad_frame"
		}
		if c.Seq < 1 {
			return c, "bad_seq"
		}
	case "ping", "leave":
	default:
		return c, "bad_frame"
	}
	return c, ""
}
