// Package api exposes small unauthenticated REST endpoints.
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"pigeonhato/config"
	"pigeonhato/models"
	"pigeonhato/netutil"
	"pigeonhato/ratelimit"
	"pigeonhato/rooms"
	"pigeonhato/security"
)

// Server holds REST dependencies.
type Server struct {
	cfg      *config.Config
	rooms    *rooms.Manager
	sessions *ratelimit.Limiter
	started  time.Time
	conns    func() int
}

// Register wires REST routes onto mux.
func Register(mux *http.ServeMux, cfg *config.Config, mgr *rooms.Manager, conns func() int) {
	s := &Server{
		cfg:      cfg,
		rooms:    mgr,
		sessions: ratelimit.New(0.5, 4, time.Hour),
		started:  time.Now(),
		conns:    conns,
	}
	mux.HandleFunc("/api/health", s.health)
	mux.HandleFunc("/api/session", s.session)
	mux.HandleFunc("/api/config", s.clientConfig)
}

func preflight(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodOptions {
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.WriteHeader(http.StatusNoContent)
	return true
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if preflight(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeJSON(w, http.StatusOK, models.HealthAPIResp{
		Status:      "ok",
		Uptime:      time.Since(s.started).Truncate(time.Second).String(),
		Connections: s.conns(),
		Rooms:       s.rooms.Count(),
	})
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	if preflight(w, r) {
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	ip := netutil.ClientIP(r)
	if !s.sessions.Allow(ip) {
		writeJSON(w, http.StatusTooManyRequests, models.ErrorAPIResp{Error: "too many sessions"})
		return
	}
	token, expires, err := security.Issue(s.cfg.SessionSecret, ip, s.cfg.SessionTTL)
	if err != nil {
		slog.Error("issue session", "error", err)
		writeJSON(w, http.StatusInternalServerError, models.ErrorAPIResp{Error: "internal error"})
		return
	}
	writeJSON(w, http.StatusOK, models.SessionAPIResp{Token: token, ExpiresAt: expires})
}

func (s *Server) clientConfig(w http.ResponseWriter, r *http.Request) {
	if preflight(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	writeJSON(w, http.StatusOK, models.ConfigAPIResp{
		MaxPlayersPerRoom: s.cfg.MaxPlayersPerRoom,
		CanvasWidth:       models.CanvasWidth,
		CanvasHeight:      models.CanvasHeight,
		StateRateHz:       models.StateRateHz,
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Warn("encode response", "error", err)
	}
}

func methodNotAllowed(w http.ResponseWriter) {
	writeJSON(w, http.StatusMethodNotAllowed, models.ErrorAPIResp{Error: "method not allowed"})
}
