package models

// Room is the public representation of a matchmaking room.
type Room struct {
	ID         string   `json:"id"`
	Code       string   `json:"code"`
	HostID     uint64   `json:"host_id"`
	Players    []Player `json:"players"`
	MaxPlayers int      `json:"max_players"`
	CreatedAt  int64    `json:"created_at"`
}
