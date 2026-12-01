package ratelimit

import (
	"testing"
	"time"
)

func TestBurstAndReject(t *testing.T) {
	l := New(1, 2, time.Minute)
	if !l.Allow("a") || !l.Allow("a") {
		t.Fatal("burst should allow two calls")
	}
	if l.Allow("a") {
		t.Fatal("third call should be rejected")
	}
	if !l.Allow("b") {
		t.Fatal("different key has its own bucket")
	}
}

func TestRefill(t *testing.T) {
	l := New(50, 1, time.Minute)
	if !l.Allow("a") {
		t.Fatal("first call should pass")
	}
	if l.Allow("a") {
		t.Fatal("bucket should be empty")
	}
	time.Sleep(40 * time.Millisecond)
	if !l.Allow("a") {
		t.Fatal("bucket should have refilled")
	}
}
