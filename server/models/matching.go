package models

// Game constants mirrored from the original JavaScript (main.js).
const (
	CanvasWidth       = 640
	CanvasHeight      = 560
	MaxPigeons        = 30
	MaxFoods          = 20
	MaxPigeonSpeed    = 3.0 // original: spd is 1..3, base step 2.1
	MaxFoodSplit      = 5
	StateRateHz       = 30
	StateReportRateHz = 6
	AttestationRateHz = 3
)

// SignalData is the payload of a WebRTC signaling message.
type SignalData struct {
	Type      string `json:"type"` // offer | answer | candidate
	SDP       string `json:"sdp,omitempty"`
	Candidate string `json:"candidate,omitempty"`
	Mid       string `json:"mid,omitempty"`
}
