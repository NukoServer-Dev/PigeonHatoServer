package models

type Room struct {
	ID           int      `json:"id"`
	PlayersCount int      `json:"players_count"`
	Players      []Player `json:"players"`
	FoodsCount   int      `json:"foods_count"`
}
