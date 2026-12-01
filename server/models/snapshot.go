package models

// Snapshot is the compact authoritative game state produced by the room host.
//
// P (pigeons), each entry:
//
//	0 exist(0|1) 1 x 2 y 3 stat 4 cnt 5 cntMax 6 run 7 dir
//	8 frame 9 spd 10 eatStat 11 fn 12 pat
//
// F (food), each entry:
//
//	0 stat 1 x 2 y 3 cnt 4 pea 5 ax 6 ay 7 g
//
// Hash is computed by the host over the deterministic state string and is
// echoed by every peer. The server compares the two to detect state forgery.
type Snapshot struct {
	Tick   uint64      `json:"tick"`
	P      [][]float64 `json:"p"`
	F      [][]float64 `json:"f"`
	Lookie int         `json:"lookie"`
	Hash   string      `json:"hash"`
}

// StateReport wraps a snapshot sent by the host to the server for validation.
type StateReport struct {
	Type     string    `json:"type"`
	Snapshot *Snapshot `json:"snapshot"`
}

// StateAttest is a peer's acknowledgement of the snapshot it received over P2P.
type StateAttest struct {
	Type string `json:"type"`
	Tick uint64 `json:"tick"`
	Hash string `json:"hash"`
}
