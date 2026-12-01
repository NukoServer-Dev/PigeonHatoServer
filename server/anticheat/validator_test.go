package anticheat

import (
	"strings"
	"testing"

	"pigeonhato/models"
)

func makeSnapshot(tick uint64, x float64) *models.Snapshot {
	p := make([][]float64, models.MaxPigeons)
	for i := range p {
		p[i] = []float64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	}
	p[0] = []float64{1, x, 100, 2, 10, 40, 0, 0, 60, 1, 0, 0, 0}
	f := make([][]float64, models.MaxFoods)
	for i := range f {
		f[i] = []float64{0, 0, 0, 0, 0, 0, 0, 0}
	}
	return &models.Snapshot{Tick: tick, P: p, F: f, Lookie: 0, Hash: strings.Repeat("a", 64)}
}

func newValidator(t *testing.T) *Validator {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	return New(DefaultConfig(), done)
}

func TestValidateInput(t *testing.T) {
	v := newValidator(t)
	in := &models.ClientInput{Nonce: "abcdef123456", Kind: "click", X: 100, Y: 200}
	if err := v.ValidateInput(in, 1); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	bad := &models.ClientInput{Nonce: "abcdef123456", Kind: "click", X: 9999, Y: 200}
	if err := v.ValidateInput(bad, 1); err == nil || !strings.Contains(err.Error(), "canvas") {
		t.Fatalf("expected canvas error, got %v", err)
	}
	if err := v.ValidateInput(&models.ClientInput{Nonce: "x", Kind: "click"}, 1); err == nil {
		t.Fatal("invalid nonce accepted")
	}
}

func TestInputFloodRejected(t *testing.T) {
	v := newValidator(t)
	for i := 0; i < 20; i++ {
		in := &models.ClientInput{Nonce: "abcdef123456", Kind: "click", X: float64(100 + i), Y: 200}
		if err := v.ValidateInput(in, 2); err != nil && strings.Contains(err.Error(), "rate limit") {
			return
		}
	}
	t.Fatal("flooding was not rate limited")
}

func TestValidateSnapshotBoundsAndTeleport(t *testing.T) {
	v := newValidator(t)
	prev := makeSnapshot(10, 100)
	good := makeSnapshot(22, 110)
	if err := v.ValidateSnapshot(good, prev, 12); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}
	teleport := makeSnapshot(34, 600)
	if err := v.ValidateSnapshot(teleport, good, 12); err == nil || !strings.Contains(err.Error(), "teleport") {
		t.Fatalf("expected teleport error, got %v", err)
	}
	bad := makeSnapshot(46, 110)
	bad.P[0][3] = 99
	if err := v.ValidateSnapshot(bad, good, 12); err == nil || !strings.Contains(err.Error(), "stat/dir") {
		t.Fatalf("expected stat error, got %v", err)
	}
}

func TestValidateSnapshotMonotonic(t *testing.T) {
	v := newValidator(t)
	s := makeSnapshot(10, 100)
	if err := v.ValidateSnapshot(s, s, 0); err == nil || !strings.Contains(err.Error(), "monotonic") {
		t.Fatalf("expected monotonic error, got %v", err)
	}
	if err := v.ValidateSnapshot(makeSnapshot(11, 0), nil, 0); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
