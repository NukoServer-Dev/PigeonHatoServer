package models

// Player is the public representation of a connected participant.
type Player struct {
	ID       uint64 `json:"id"`
	Name     string `json:"name"`
	IsHost   bool   `json:"is_host"`
	PingMS   int    `json:"ping_ms"`
	JoinedAt int64  `json:"joined_at"`
}

// ClientInput is an action produced by a player (feed / scare).
// Nonce is used by the authoritative host to de-duplicate its own optimistic input.
type ClientInput struct {
	Nonce     string  `json:"nonce"`
	Kind      string  `json:"kind"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	ClientTMS int64   `json:"ct"`
}

// ServerInput is the validated, sequenced input broadcast to the room.
type ServerInput struct {
	Type      string  `json:"type"`
	PlayerID  uint64  `json:"player_id"`
	Seq       uint64  `json:"seq"`
	Nonce     string  `json:"nonce"`
	Kind      string  `json:"kind"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	ServerTMS int64   `json:"st"`
}
