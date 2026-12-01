package ws

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"pigeonhato/config"
	"pigeonhato/models"
	"pigeonhato/rooms"
	"pigeonhato/security"
)

type testClient struct {
	conn *websocket.Conn
	t    *testing.T
	id   uint64
}

func (c *testClient) send(v any) {
	c.t.Helper()
	if err := c.conn.WriteJSON(v); err != nil {
		c.t.Fatalf("write: %v", err)
	}
}

func (c *testClient) next() map[string]any {
	c.t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, data, err := c.conn.ReadMessage()
	if err != nil {
		c.t.Fatalf("read: %v", err)
	}
	var msg map[string]any
	if err := json.Unmarshal(data, &msg); err != nil {
		c.t.Fatalf("unmarshal: %v", err)
	}
	return msg
}

func (c *testClient) nextType(t string) map[string]any {
	c.t.Helper()
	for i := 0; i < 12; i++ {
		msg := c.next()
		if msg["type"] == t {
			return msg
		}
	}
	c.t.Fatalf("message %q not received", t)
	return nil
}

func setup(t *testing.T) (*httptest.Server, *config.Config, func()) {
	t.Helper()
	cfg := &config.Config{
		Addr:              "127.0.0.1:0",
		SessionSecret:     []byte("0123456789abcdef0123456789abcdef"),
		SessionTTL:        time.Minute,
		MaxPlayersPerRoom: 4,
		MaxRooms:          16,
		MaxConnections:    16,
		MaxRoomsPerIP:     16,
		ReadLimit:         64 * 1024,
		WriteDeadline:     time.Second,
		PingInterval:      time.Minute,
		PongWait:          2 * time.Minute,
		RoomTTL:           time.Hour,
		MaxStrikes:        3,
		BanDuration:       time.Second,
	}
	done := make(chan struct{})
	mgr := rooms.New(cfg)
	hub := New(cfg, mgr, done)
	mux := http.NewServeMux()
	mux.Handle("/ws", hub)
	srv := httptest.NewServer(mux)
	return srv, cfg, func() { srv.Close(); close(done); hub.Close() }
}

func dial(t *testing.T, srv *httptest.Server, cfg *config.Config, name string) *testClient {
	t.Helper()
	token, _, err := security.Issue(cfg.SessionSecret, "127.0.0.1", cfg.SessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	c := &testClient{conn: conn, t: t}
	c.send(map[string]any{"type": "hello", "token": token, "version": 1, "name": name})
	welcome := c.nextType("welcome")
	c.id = uint64(welcome["player_id"].(float64))
	t.Cleanup(func() { conn.Close() })
	return c
}

func validSnapshot(tick uint64) *models.Snapshot {
	p := make([][]float64, models.MaxPigeons)
	for i := range p {
		p[i] = []float64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	}
	f := make([][]float64, models.MaxFoods)
	for i := range f {
		f[i] = []float64{0, 0, 0, 0, 0, 0, 0, 0}
	}
	return &models.Snapshot{Tick: tick, P: p, F: f, Hash: strings.Repeat("b", 64)}
}

func TestMatchmakingInputAndAttestation(t *testing.T) {
	srv, cfg, cleanup := setup(t)
	defer cleanup()

	a := dial(t, srv, cfg, "A")
	b := dial(t, srv, cfg, "B")

	a.send(map[string]any{"type": "create_room", "name": "A"})
	room := a.nextType("room_state")
	code := room["room"].(map[string]any)["code"].(string)
	if len(code) != 6 {
		t.Fatalf("bad room code %q", code)
	}

	b.send(map[string]any{"type": "join_room", "code": code, "name": "B"})
	b.nextType("room_state")
	a.nextType("peer_joined")

	a.send(map[string]any{"type": "input", "nonce": "abcdef123456", "kind": "click", "x": 100.5, "y": 200.5, "ct": 0})
	for _, c := range []*testClient{a, b} {
		msg := c.nextType("input")
		if msg["nonce"] != "abcdef123456" || msg["player_id"] != float64(a.id) {
			t.Fatalf("bad input broadcast: %v", msg)
		}
	}

	a.send(map[string]any{"type": "state_report", "snapshot": validSnapshot(2)})
	ack := a.nextType("state_ack")
	if ack["tick"] != float64(2) {
		t.Fatalf("bad ack: %v", ack)
	}

	b.send(map[string]any{"type": "state_attest", "tick": 2, "hash": strings.Repeat("f", 64)})
	// The host is the only producer of state, so a mismatch penalises the host.
	warn := a.nextType("warning")
	if warn["strikes"] != float64(1) || !strings.Contains(warn["reason"].(string), "hash mismatch") {
		t.Fatalf("expected hash mismatch strike on host, got %v", warn)
	}
}

func TestNonHostCannotReportState(t *testing.T) {
	srv, cfg, cleanup := setup(t)
	defer cleanup()
	a := dial(t, srv, cfg, "A")
	b := dial(t, srv, cfg, "B")
	a.send(map[string]any{"type": "create_room", "name": "A"})
	code := a.nextType("room_state")["room"].(map[string]any)["code"].(string)
	b.send(map[string]any{"type": "join_room", "code": code, "name": "B"})
	b.nextType("room_state")
	a.nextType("peer_joined")

	b.send(map[string]any{"type": "state_report", "snapshot": validSnapshot(2)})
	warn := b.nextType("warning")
	if !strings.Contains(warn["reason"].(string), "non-host") {
		t.Fatalf("expected non-host strike, got %v", warn)
	}
}
