package models

// HealthAPIResp is returned by GET /api/health.
type HealthAPIResp struct {
	Status      string `json:"status"`
	Uptime      string `json:"uptime"`
	Connections int    `json:"connections"`
	Rooms       int    `json:"rooms"`
}

// SessionAPIResp is returned by POST /api/session.
type SessionAPIResp struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
}

// ConfigAPIResp exposes only client-safe settings.
type ConfigAPIResp struct {
	MaxPlayersPerRoom int `json:"max_players_per_room"`
	CanvasWidth       int `json:"canvas_width"`
	CanvasHeight      int `json:"canvas_height"`
	StateRateHz       int `json:"state_rate_hz"`
}

// ErrorAPIResp is the standard REST error body.
type ErrorAPIResp struct {
	Error string `json:"error"`
}
