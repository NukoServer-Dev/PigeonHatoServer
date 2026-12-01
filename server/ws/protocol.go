package ws

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"pigeonhato/models"
)

// Incoming envelopes are decoded strictly: unknown fields are rejected so that
// a modified client cannot smuggle extra data past validation.
type envelope struct {
	Type string `json:"type"`
}

type helloMsg struct {
	Type    string `json:"type"`
	Token   string `json:"token"`
	Version int    `json:"version"`
	Name    string `json:"name"`
}

type createMsg struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type joinMsg struct {
	Type string `json:"type"`
	Code string `json:"code"`
	Name string `json:"name"`
}

type quickMsg struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type signalMsg struct {
	Type string            `json:"type"`
	To   uint64            `json:"to"`
	Data models.SignalData `json:"data"`
}

type inputMsg struct {
	Type string `json:"type"`
	models.ClientInput
}

type reportMsg struct {
	Type     string           `json:"type"`
	Snapshot *models.Snapshot `json:"snapshot"`
}

type attestMsg struct {
	Type string `json:"type"`
	Tick uint64 `json:"tick"`
	Hash string `json:"hash"`
}

// Outgoing messages.
type welcomeMsg struct {
	Type     string `json:"type"`
	PlayerID uint64 `json:"player_id"`
	Version  int    `json:"version"`
}

type roomStateMsg struct {
	Type  string          `json:"type"`
	Room  *models.Room    `json:"room"`
	Peers []models.Player `json:"peers"`
	YouID uint64          `json:"you_id"`
}

type peerEventMsg struct {
	Type   string          `json:"type"`
	Peer   models.Player   `json:"peer"`
	Peers  []models.Player `json:"peers"`
	HostID uint64          `json:"host_id"`
}

type signalOutMsg struct {
	Type string            `json:"type"`
	From uint64            `json:"from"`
	Data models.SignalData `json:"data"`
}

type inputOutMsg struct {
	Type string `json:"type"`
	models.ServerInput
}

type hostChangeMsg struct {
	Type     string           `json:"type"`
	HostID   uint64           `json:"host_id"`
	Snapshot *models.Snapshot `json:"snapshot"`
}

type stateAckMsg struct {
	Type string `json:"type"`
	Tick uint64 `json:"tick"`
	Hash string `json:"hash"`
}

type warningMsg struct {
	Type    string `json:"type"`
	Reason  string `json:"reason"`
	Strikes int    `json:"strikes"`
}

type kickMsg struct {
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

type errorMsg struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type pingMsg struct {
	Type string `json:"type"`
	TMS  int64  `json:"tms"`
}

type pongMsg struct {
	Type string `json:"type"`
	TMS  int64  `json:"tms"`
}

type leftMsg struct {
	Type string `json:"type"`
}

func decode(data []byte, target any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing data after JSON message")
	}
	return nil
}

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"type":"error","code":"encode","message":"internal error"}`)
	}
	return b
}
