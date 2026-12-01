// Package config loads and validates all runtime settings from environment variables.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the immutable runtime configuration.
type Config struct {
	Addr                string
	SessionSecret       []byte
	SessionTTL          time.Duration
	MaxPlayersPerRoom   int
	MaxRooms            int
	MaxConnections      int
	MaxRoomsPerIP       int
	ReadLimit           int64
	WriteDeadline       time.Duration
	PingInterval        time.Duration
	PongWait            time.Duration
	RoomTTL             time.Duration
	MaxStrikes          int
	BanDuration         time.Duration
	AllowedOrigins      []string
	GeneratedSecret     bool
	ShutdownGracePeriod time.Duration
}

// Load reads configuration from the environment and validates it.
func Load() (*Config, error) {
	c := &Config{
		Addr:                envString("ADDR", "0.0.0.0:5000"),
		SessionTTL:          envDuration("SESSION_TTL", 10*time.Minute),
		MaxPlayersPerRoom:   envInt("MAX_PLAYERS_PER_ROOM", 4),
		MaxRooms:            envInt("MAX_ROOMS", 4096),
		MaxConnections:      envInt("MAX_CONNECTIONS", 8192),
		MaxRoomsPerIP:       envInt("MAX_ROOMS_PER_IP", 8),
		ReadLimit:           int64(envInt("READ_LIMIT_BYTES", 64*1024)),
		WriteDeadline:       envDuration("WRITE_DEADLINE", 10*time.Second),
		PingInterval:        envDuration("PING_INTERVAL", 25*time.Second),
		PongWait:            envDuration("PONG_WAIT", 60*time.Second),
		RoomTTL:             envDuration("ROOM_TTL", 30*time.Minute),
		MaxStrikes:          envInt("MAX_STRIKES", 3),
		BanDuration:         envDuration("BAN_DURATION", 10*time.Minute),
		AllowedOrigins:      splitList(os.Getenv("ALLOWED_ORIGINS")),
		ShutdownGracePeriod: envDuration("SHUTDOWN_GRACE_PERIOD", 8*time.Second),
	}

	secret := os.Getenv("SESSION_SECRET")
	if secret == "" {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate session secret: %w", err)
		}
		secret = hex.EncodeToString(buf)
		c.GeneratedSecret = true
	}
	c.SessionSecret = []byte(secret)

	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) validate() error {
	if c.Addr == "" {
		return fmt.Errorf("ADDR must not be empty")
	}
	if len(c.SessionSecret) < 16 {
		return fmt.Errorf("SESSION_SECRET must be at least 16 bytes")
	}
	if c.MaxPlayersPerRoom < 2 || c.MaxPlayersPerRoom > 4 {
		return fmt.Errorf("MAX_PLAYERS_PER_ROOM must be between 2 and 4 (got %d)", c.MaxPlayersPerRoom)
	}
	if c.MaxRooms < 1 || c.MaxConnections < 1 || c.MaxRoomsPerIP < 1 {
		return fmt.Errorf("MAX_ROOMS, MAX_CONNECTIONS and MAX_ROOMS_PER_IP must be positive")
	}
	if c.ReadLimit < 1024 {
		return fmt.Errorf("READ_LIMIT_BYTES must be at least 1024")
	}
	if c.SessionTTL < time.Minute || c.SessionTTL > 24*time.Hour {
		return fmt.Errorf("SESSION_TTL must be between 1m and 24h")
	}
	if c.PongWait <= c.PingInterval {
		return fmt.Errorf("PONG_WAIT must be greater than PING_INTERVAL")
	}
	if c.MaxStrikes < 1 {
		return fmt.Errorf("MAX_STRIKES must be positive")
	}
	return nil
}

func envString(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return n
}

func envDuration(key string, fallback time.Duration) time.Duration {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return d
}

func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
