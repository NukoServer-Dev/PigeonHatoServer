// Package anticheat validates every untrusted message that can influence a room.
// The authoritative simulation runs on the room host, so the server focuses on
// hard invariants: physical limits, message rates, monotonic state and hashes.
package anticheat

import (
	"fmt"
	"math"
	"regexp"
	"sync"
	"time"

	"pigeonhato/models"
	"pigeonhato/ratelimit"
)

var noncePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Config tunes the anti-cheat thresholds.
type Config struct {
	CanvasW      float64
	CanvasH      float64
	MaxPigeons   int
	MaxFoods     int
	ClickPerSec  float64
	MovePerSec   float64
	TotalPerSec  float64
	MaxClockSkew time.Duration
	MaxStateInc  int
	MaxSpeedX    float64
	MaxSpeedY    float64
}

// DefaultConfig mirrors the original game's canvas and constants.
func DefaultConfig() Config {
	return Config{
		CanvasW:      models.CanvasWidth,
		CanvasH:      models.CanvasHeight,
		MaxPigeons:   models.MaxPigeons,
		MaxFoods:     models.MaxFoods,
		ClickPerSec:  8,
		MovePerSec:   12,
		TotalPerSec:  24,
		MaxClockSkew: 30 * time.Second,
		MaxStateInc:  5,
		MaxSpeedX:    6.5,
		MaxSpeedY:    4.7,
	}
}

// Validator keeps per-player rate buckets and the last accepted move position.
type Validator struct {
	cfg       Config
	clicks    *ratelimit.Limiter
	moves     *ratelimit.Limiter
	total     *ratelimit.Limiter
	lastMoves map[uint64]point
	mu        sync.Mutex
}

type point struct {
	x float64
	y float64
}

// New creates a validator and starts its idle-bucket cleanup loop.
func New(cfg Config, done <-chan struct{}) *Validator {
	v := &Validator{
		cfg:       cfg,
		clicks:    ratelimit.New(cfg.ClickPerSec, cfg.ClickPerSec*2, 10*time.Minute),
		moves:     ratelimit.New(cfg.MovePerSec, cfg.MovePerSec*2, 10*time.Minute),
		total:     ratelimit.New(cfg.TotalPerSec, cfg.TotalPerSec*2, 10*time.Minute),
		lastMoves: make(map[uint64]point),
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				v.clicks.Cleanup()
				v.moves.Cleanup()
				v.total.Cleanup()
				v.mu.Lock()
				if len(v.lastMoves) > 10000 {
					v.lastMoves = make(map[uint64]point)
				}
				v.mu.Unlock()
			case <-done:
				return
			}
		}
	}()
	return v
}

// ValidateInput rejects malformed, out-of-bounds or flooding inputs.
func (v *Validator) ValidateInput(in *models.ClientInput, playerID uint64) error {
	if in == nil {
		return fmt.Errorf("empty input")
	}
	if !noncePattern.MatchString(in.Nonce) {
		return fmt.Errorf("invalid nonce")
	}
	if in.Kind != "click" && in.Kind != "move" {
		return fmt.Errorf("invalid input kind %q", in.Kind)
	}
	if !finite(in.X) || !finite(in.Y) {
		return fmt.Errorf("non-finite coordinates")
	}
	if in.X < -4 || in.X > v.cfg.CanvasW+4 || in.Y < -4 || in.Y > v.cfg.CanvasH+4 {
		return fmt.Errorf("coordinates outside canvas")
	}
	if in.ClientTMS != 0 {
		delta := time.Since(time.UnixMilli(in.ClientTMS))
		if delta < -v.cfg.MaxClockSkew || delta > v.cfg.MaxClockSkew {
			return fmt.Errorf("client clock outside tolerance")
		}
	}
	key := fmt.Sprintf("%d", playerID)
	if !v.total.Allow(key) {
		return fmt.Errorf("input rate limit exceeded")
	}
	if in.Kind == "click" {
		if !v.clicks.Allow(key) {
			return fmt.Errorf("click rate limit exceeded")
		}
	} else {
		if !v.moves.Allow(key) {
			return fmt.Errorf("move rate limit exceeded")
		}
		v.mu.Lock()
		last := v.lastMoves[playerID]
		v.lastMoves[playerID] = point{x: in.X, y: in.Y}
		v.mu.Unlock()
		if math.Hypot(in.X-last.x, in.Y-last.y) < 10 && last.x != 0 {
			return fmt.Errorf("move delta too small")
		}
	}
	return nil
}

// ValidateSnapshot checks a host state report against the game's hard limits.
func (v *Validator) ValidateSnapshot(cur, prev *models.Snapshot, tickDelta uint64) error {
	if cur == nil {
		return fmt.Errorf("empty snapshot")
	}
	if prev != nil && cur.Tick <= prev.Tick {
		return fmt.Errorf("non-monotonic tick %d <= %d", cur.Tick, prev.Tick)
	}
	if len(cur.P) > v.cfg.MaxPigeons {
		return fmt.Errorf("too many pigeons: %d", len(cur.P))
	}
	if len(cur.F) > v.cfg.MaxFoods {
		return fmt.Errorf("too many foods: %d", len(cur.F))
	}
	if cur.Lookie < 0 || cur.Lookie >= v.cfg.MaxPigeons {
		return fmt.Errorf("invalid lookie index")
	}
	if !hashPattern.MatchString(cur.Hash) {
		return fmt.Errorf("invalid state hash")
	}

	for i, row := range cur.P {
		if len(row) != 13 {
			return fmt.Errorf("pigeon %d has %d fields", i, len(row))
		}
		if !allFinite(row) {
			return fmt.Errorf("pigeon %d has non-finite values", i)
		}
		if row[0] != 0 && row[0] != 1 {
			return fmt.Errorf("pigeon %d invalid exist flag", i)
		}
		if row[1] < -400 || row[1] > v.cfg.CanvasW+400 || row[2] < -400 || row[2] > v.cfg.CanvasH+400 {
			return fmt.Errorf("pigeon %d outside allowed area", i)
		}
		if row[3] < 0 || row[3] > 3 || row[7] < 0 || row[7] > 7 {
			return fmt.Errorf("pigeon %d invalid stat/dir", i)
		}
		if row[6] < 0 || row[6] > 1 || row[9] < 0 || row[9] > models.MaxPigeonSpeed {
			return fmt.Errorf("pigeon %d invalid run/speed", i)
		}
		if row[4] < 0 || row[5] < 0 || row[8] < 0 || row[10] < 0 || row[11] < 0 || row[12] < 0 {
			return fmt.Errorf("pigeon %d negative counter", i)
		}
		if row[8] > 220 || row[11] >= float64(v.cfg.MaxFoods) || row[12] > 23 {
			return fmt.Errorf("pigeon %d invalid frame/food/pattern", i)
		}
	}
	for i, row := range cur.F {
		if len(row) != 8 {
			return fmt.Errorf("food %d has %d fields", i, len(row))
		}
		if !allFinite(row) {
			return fmt.Errorf("food %d has non-finite values", i)
		}
		if row[0] < 0 || row[0] > 2 {
			return fmt.Errorf("food %d invalid stat", i)
		}
		if row[1] < -120 || row[1] > v.cfg.CanvasW+120 || row[2] < -120 || row[2] > v.cfg.CanvasH+120 {
			return fmt.Errorf("food %d outside allowed area", i)
		}
		if row[4] < 0 || row[4] > models.MaxFoodSplit {
			return fmt.Errorf("food %d invalid pea count", i)
		}
		if row[3] < 0 || row[3] > 1000 || math.Abs(row[5]) > 70 || math.Abs(row[6]) > 70 || math.Abs(row[7]) > 60 {
			return fmt.Errorf("food %d invalid physics values", i)
		}
	}

	if prev == nil || tickDelta == 0 || tickDelta > 600 {
		return nil
	}
	prevCount := 0
	for _, row := range prev.P {
		if len(row) == 13 && row[0] == 1 {
			prevCount++
		}
	}
	curCount := 0
	for _, row := range cur.P {
		if row[0] == 1 {
			curCount++
		}
	}
	if curCount < prevCount {
		return fmt.Errorf("pigeons disappeared: %d -> %d", prevCount, curCount)
	}
	if curCount-prevCount > v.cfg.MaxStateInc {
		return fmt.Errorf("impossible pigeon spawn count: +%d", curCount-prevCount)
	}
	limitX := v.cfg.MaxSpeedX*float64(tickDelta) + 20
	limitY := v.cfg.MaxSpeedY*float64(tickDelta) + 20
	for i := 0; i < len(cur.P) && i < len(prev.P); i++ {
		if cur.P[i][0] != 1 || len(prev.P[i]) != 13 || prev.P[i][0] != 1 {
			continue
		}
		if math.Abs(cur.P[i][1]-prev.P[i][1]) > limitX || math.Abs(cur.P[i][2]-prev.P[i][2]) > limitY {
			return fmt.Errorf("pigeon %d teleported", i)
		}
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func allFinite(row []float64) bool {
	for _, v := range row {
		if !finite(v) {
			return false
		}
	}
	return true
}
