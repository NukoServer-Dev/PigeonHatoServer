package ws

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"pigeonhato/models"
	"pigeonhato/security"
)

func (h *Hub) dispatch(c *Client, data []byte) {
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil || env.Type == "" {
		h.strike(c, "malformed envelope")
		return
	}
	if c.id == 0 && env.Type != "hello" {
		h.sendError(c, "auth_required", "send hello first")
		c.Close()
		return
	}

	if !h.rateOK(c, fmt.Sprintf("%d:%s", c.id, env.Type)) {
		h.strike(c, "message rate limit")
		return
	}

	switch env.Type {
	case "hello":
		h.handleHello(c, data)
	case "create_room":
		h.handleCreate(c, data)
	case "join_room":
		h.handleJoin(c, data)
	case "quick_match":
		h.handleQuick(c, data)
	case "leave_room":
		h.leave(c, true)
		c.Enqueue(encode(leftMsg{Type: "left"}))
	case "signal":
		h.handleSignal(c, data)
	case "input":
		h.handleInput(c, data)
	case "state_report":
		h.handleReport(c, data)
	case "state_attest":
		h.handleAttest(c, data)
	case "pong":
		c.touchPong()
	default:
		h.sendError(c, "unknown_type", "unknown message type")
	}
}

func (h *Hub) handleHello(c *Client, data []byte) {
	var msg helloMsg
	if err := decode(data, &msg); err != nil {
		h.strike(c, "malformed hello")
		return
	}
	if c.id != 0 {
		h.sendError(c, "already_hello", "already authenticated")
		return
	}
	if msg.Version != wsVersion {
		h.sendError(c, "version", fmt.Sprintf("expected protocol version %d", wsVersion))
		c.Close()
		return
	}
	claims, err := security.Verify(h.cfg.SessionSecret, msg.Token, c.ip)
	if err != nil {
		h.sendError(c, "auth_failed", err.Error())
		c.Close()
		return
	}
	_ = claims
	c.id = h.rooms.NewID()
	c.setName(sanitizeName(msg.Name, c.id))
	c.Enqueue(encode(welcomeMsg{Type: "welcome", PlayerID: c.id, Version: wsVersion}))
	slog.Info("client hello", "player", c.id, "name", c.Name())
}

func (h *Hub) handleCreate(c *Client, data []byte) {
	var msg createMsg
	if err := decode(data, &msg); err != nil {
		h.strike(c, "malformed create_room")
		return
	}
	if msg.Name != "" {
		c.setName(sanitizeName(msg.Name, c.id))
	}
	h.leave(c, true)
	r, err := h.rooms.Create(c)
	if err != nil {
		h.sendError(c, "create_failed", err.Error())
		return
	}
	h.joinRoom(c, r)
}

func (h *Hub) handleJoin(c *Client, data []byte) {
	var msg joinMsg
	if err := decode(data, &msg); err != nil {
		h.strike(c, "malformed join_room")
		return
	}
	code := strings.ToUpper(strings.TrimSpace(msg.Code))
	if len(code) != 6 {
		h.sendError(c, "bad_code", "room code must be 6 characters")
		return
	}
	if msg.Name != "" {
		c.setName(sanitizeName(msg.Name, c.id))
	}
	h.leave(c, true)
	r, err := h.rooms.Join(code, c)
	if err != nil {
		h.sendError(c, "join_failed", err.Error())
		return
	}
	h.joinRoom(c, r)
}

func (h *Hub) handleQuick(c *Client, data []byte) {
	var msg quickMsg
	if err := decode(data, &msg); err != nil {
		h.strike(c, "malformed quick_match")
		return
	}
	if msg.Name != "" {
		c.setName(sanitizeName(msg.Name, c.id))
	}
	h.leave(c, true)
	r, created, err := h.rooms.QuickJoin(c)
	if err != nil {
		h.sendError(c, "quick_failed", err.Error())
		return
	}
	h.joinRoom(c, r)
	if created {
		c.Enqueue(encode(warningMsg{Type: "notice", Reason: "created room", Strikes: 0}))
	}
}

func (h *Hub) handleSignal(c *Client, data []byte) {
	var msg signalMsg
	if err := decode(data, &msg); err != nil {
		h.strike(c, "malformed signal")
		return
	}
	r := h.rooms.Get(c.getRoom())
	if r == nil || !h.rooms.Contains(r, c.id) {
		h.sendError(c, "no_room", "not in a room")
		return
	}
	if msg.To == c.id || !h.rooms.Contains(r, msg.To) {
		h.sendError(c, "bad_target", "signal target is not in the room")
		return
	}
	if err := validateSignal(msg.Data); err != nil {
		h.strike(c, "invalid signal: "+err.Error())
		return
	}
	target := h.rooms.Member(r, msg.To)
	if target == nil {
		return
	}
	target.Enqueue(encode(signalOutMsg{Type: "signal", From: c.id, Data: msg.Data}))
}

func validateSignal(d models.SignalData) error {
	switch d.Type {
	case "offer", "answer":
		if len(d.SDP) < 20 || len(d.SDP) > 24000 {
			return fmt.Errorf("invalid SDP length")
		}
	case "candidate":
		if len(d.Candidate) < 4 || len(d.Candidate) > 1500 || len(d.Mid) > 64 {
			return fmt.Errorf("invalid ICE candidate")
		}
	default:
		return fmt.Errorf("unknown signal type")
	}
	return nil
}

func (h *Hub) handleInput(c *Client, data []byte) {
	var msg inputMsg
	if err := decode(data, &msg); err != nil {
		h.strike(c, "malformed input")
		return
	}
	r := h.rooms.Get(c.getRoom())
	if r == nil || !h.rooms.Contains(r, c.id) {
		h.sendError(c, "no_room", "not in a room")
		return
	}
	if err := h.ac.ValidateInput(&msg.ClientInput, c.id); err != nil {
		h.strike(c, err.Error())
		return
	}
	seq := h.rooms.NextSeq(r)
	h.broadcast(r, inputOutMsg{Type: "input", ServerInput: models.ServerInput{
		PlayerID:  c.id,
		Seq:       seq,
		Nonce:     msg.Nonce,
		Kind:      msg.Kind,
		X:         msg.X,
		Y:         msg.Y,
		ServerTMS: time.Now().UnixMilli(),
	}}, 0)
}

func (h *Hub) handleReport(c *Client, data []byte) {
	var msg reportMsg
	if err := decode(data, &msg); err != nil {
		h.strike(c, "malformed state_report")
		return
	}
	r := h.rooms.Get(c.getRoom())
	if r == nil || !h.rooms.Contains(r, c.id) {
		h.sendError(c, "no_room", "not in a room")
		return
	}
	if h.rooms.HostOf(r) != c.id {
		h.strike(c, "non-host state report")
		return
	}
	prev, _, _ := h.rooms.Report(r)
	var delta uint64
	if prev != nil && msg.Snapshot != nil && msg.Snapshot.Tick > prev.Tick {
		delta = msg.Snapshot.Tick - prev.Tick
	}
	if err := h.ac.ValidateSnapshot(msg.Snapshot, prev, delta); err != nil {
		h.strike(c, err.Error())
		return
	}
	h.rooms.SetReport(r, msg.Snapshot)
	c.Enqueue(encode(stateAckMsg{Type: "state_ack", Tick: msg.Snapshot.Tick, Hash: msg.Snapshot.Hash}))

	if serverHash := security.HashSnapshot(msg.Snapshot.Tick, msg.Snapshot.P, msg.Snapshot.F, msg.Snapshot.Lookie); serverHash != msg.Snapshot.Hash {
		slog.Warn("host state hash differs from server calculation", "player", c.id, "tick", msg.Snapshot.Tick)
	}
	for id, a := range h.rooms.Attestations(r, msg.Snapshot.Tick) {
		if a.Hash != msg.Snapshot.Hash {
			// Peers only echo what the host sent. A mismatch therefore means the
			// host equivocated (or a peer is colluding); always penalise the host.
			h.strike(c, fmt.Sprintf("state hash mismatch reported by peer %d", id))
		}
	}
}

func (h *Hub) handleAttest(c *Client, data []byte) {
	var msg attestMsg
	if err := decode(data, &msg); err != nil {
		h.strike(c, "malformed state_attest")
		return
	}
	r := h.rooms.Get(c.getRoom())
	if r == nil || !h.rooms.Contains(r, c.id) {
		h.sendError(c, "no_room", "not in a room")
		return
	}
	if h.rooms.HostOf(r) == c.id {
		return // the host's own report is authoritative
	}
	if msg.Tick == 0 || !hashPatternMatch(msg.Hash) {
		h.strike(c, "invalid attestation")
		return
	}
	h.rooms.AddAttestation(r, c.id, msg.Tick, msg.Hash)
	snap, hash, at := h.rooms.Report(r)
	if snap != nil && at.After(time.Now().Add(-2*time.Minute)) && msg.Tick == snap.Tick && msg.Hash != hash {
		if host := h.rooms.Member(r, h.rooms.HostOf(r)); host != nil {
			if hc, ok := host.(*Client); ok {
				h.strike(hc, fmt.Sprintf("state hash mismatch reported by peer %d", c.id))
			}
		}
	}
}

func hashPatternMatch(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func sanitizeName(name string, id uint64) string {
	name = strings.TrimSpace(name)
	var b strings.Builder
	for _, r := range name {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= 48 {
			break
		}
	}
	name = strings.TrimSpace(b.String())
	if name == "" {
		return fmt.Sprintf("Player%d", id)
	}
	return name
}
