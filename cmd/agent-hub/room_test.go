package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWrap(t *testing.T) {
	got := wrap("  one two three four five six seven eight nine ten eleven twelve", 24)
	for _, l := range got {
		if len(l) > 24 || !strings.HasPrefix(l, "  ") {
			t.Fatalf("line %q in %q", l, got)
		}
	}
	if strings.Join(strings.Fields(strings.Join(got, " ")), " ") != "one two three four five six seven eight nine ten eleven twelve" {
		t.Fatalf("lost words: %q", got)
	}
	long := strings.Repeat("x", 50)
	if got := wrap(long, 24); len(got) != 1 || got[0] != long {
		t.Fatalf("a word longer than the line is kept whole: %q", got)
	}
	if got := wrap("short", 24); len(got) != 1 {
		t.Fatalf("%q", got)
	}
}

func TestAnswerNeedsAMembersMessage(t *testing.T) {
	c := &roomClient{base: "http://127.0.0.1:1/api/rooms/room-x"}
	for _, arg := range []string{"", "85", "x text", "85 hi"} {
		if err := c.answer(arg); err == nil {
			t.Fatalf("answered %q", arg)
		}
	}
}

// A bare /a, with or without a trailing space, is a usage error: it must
// not reach the room as a message.
func TestBareAnswerIsNotPosted(t *testing.T) {
	posted := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posted = true
		}
		w.Write([]byte("[]"))
	}))
	defer srv.Close()
	c := &roomClient{base: srv.URL + "/api/rooms/room-x"}
	for _, line := range []string{"/a", "/a "} {
		c.handle(strings.TrimSpace(line))
	}
	if posted {
		t.Fatal("a bare /a was posted to the room")
	}
}
