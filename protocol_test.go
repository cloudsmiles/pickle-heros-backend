package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	limits := []struct{ line, code string }{
		{`{"op":"create","v":1,"hero":"Kai","size":2,"court":0}`, ""},
		{`{"op":"match","v":1,"hero":"Xia","size":4,"court":1}`, ""},
		{`{"op":"join","v":1,"hero":"Xia","room":"123456"}`, ""},
		{`{"op":"resume","v":1,"room":"123456","token":"ID"}`, ""},
		{`{"op":"input","seq":1,"data":{"dx":1,"q":"接发"}}`, ""},
		{`{"op":"state","seq":9223372036854775807,"data":{}}`, ""},
		{`{"op":"ping"}`, ""},
		{`{"op":"leave"}`, ""},
		{`{"op":"create","v":2}`, "version"},
		{`{"op":"join","hero":"Kai","room":"123456"}`, "version"},
		{`{"op":"create","v":1,"hero":"Hero","size":2}`, "bad_hero"},
		{`{"op":"match","v":1,"hero":"Kai","size":3}`, "bad_size"},
		{`{"op":"create","v":1,"hero":"Kai","size":4,"court":2}`, "bad_court"},
		{`{"op":"join","v":1,"hero":"Kai","room":"abcde1"}`, "bad_room"},
		{`{"op":"resume","v":1,"room":"122"}`, "bad_room"},
		{`{"op":"state","seq":0,"data":{}}`, "bad_seq"},
		{`{"op":"input","seq":-1,"data":{}}`, "bad_seq"},
		{`{"op":"input","seq":1,"data":"{}"}`, "bad_frame"},
		{`{"op":"state","seq":1,"data":null}`, "bad_frame"},
		{`{"op":"state","seq":1,"data":[1]}`, "bad_frame"},
		{`{"op":"input","seq":1,"data":{"value":NaN}}`, "bad_frame"},
		{`{"op":"state","seq":9223372036854775808,"data":{}}`, "bad_frame"},
		{`{"op":"ping"}{}`, "bad_frame"},
		{`{"op":"x"}`, "bad_frame"},
		{"", "bad_frame"},
		{"null", "bad_frame"},
		{"{\"op\":\"ping\",\"x\":\"\xff\"}", "bad_frame"},
	}
	for _, tc := range limits {
		if _, got := parse([]byte(tc.line)); got != tc.code {
			t.Errorf("parse(%q) code = %q, want %q", tc.line, got, tc.code)
		}
	}
	for op, size := range map[string]int{"input": maxInput, "state": maxState} {
		for _, delta := range []int{-1, 0, 1} {
			line := `{"op":"` + op + `","seq":1,"data":{"v":"` + strings.Repeat("a", size-8+delta) + `"}}`
			if _, code := parse([]byte(line)); (code == "") != (delta <= 0) {
				t.Errorf("wrong byte limit for %s %d: %s", op, delta, code)
			}
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"op":"input","seq":1,"data":{"x":0.7}}`))
	f.Add([]byte(`{"op":"create","v":1,"size":2,"hero":"Xia"}`))
	f.Add([]byte(`{"op":"ping"}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		c, code := parse(raw)
		if code != "" || c.Data == nil || (c.Op != "input" && c.Op != "state") {
			return
		}
		msg := encode(update{Op: c.Op, Seq: c.Seq, Seat: 1, Data: c.Data})
		if bytes.Count(msg, []byte{'\n'}) != 1 {
			t.Fatal("forwarded line must have one terminator")
		}
	})
}
