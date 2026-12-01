// Package ws implements the matchmaking, signaling and anti-cheat WebSocket.
package ws

import (
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"pigeonhato/anticheat"
	"pigeonhato/config"
	"pigeonhato/models"
	"pigeonhato/netutil"
	"pigeonhato/ratelimit"
	"pigeonhato/rooms"
	"pigeonhato/security"
)

const wsVersion = 1

// Hub owns all live WebSocket clients.
type Hub struct {
	cfg         *config.Config
	rooms       *rooms.Manager
	ac          *anticheat.Validator
	connLimit   *ratelimit.Limiter
	msgLimit    *ratelimit.Limiter
	connections atomic.Int64
	banned      sync.Map // ip hash -> unix expiry
	done        chan struct{}
	closeOnce   sync.Once
	upgrader    websocket.Upgrader
}

// New creates a hub and its background maintenance loop.
func New(cfg *config.Config, mgr *rooms.Manager, done <-chan struct{}) *Hub {
	h := &Hub{
		cfg:       cfg,
		rooms:     mgr,
		ac:        anticheat.New(anticheat.DefaultConfig(), done),
		connLimit: ratelimit.New(0.2, 6, 10*time.Minute),
		msgLimit:  ratelimit.New(80, 160, 10*time.Minute),
		done:      make(chan struct{}),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin: func(r *http.Request) bool {
				return originAllowed(cfg.AllowedOrigins, r.Header.Get("Origin"))
			},
		},
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				h.connLimit.Cleanup()
				h.msgLimit.Cleanup()
			case <-done:
				return
			}
		}
	}()
	return h
}

// ServeHTTP upgrades a connection and runs its pumps until it closes.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ip := netutil.ClientIP(r)
	if h.isBanned(ip) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if h.connections.Load() >= int64(h.cfg.MaxConnections) {
		http.Error(w, "server is full", http.StatusServiceUnavailable)
		return
	}
	if !h.connLimit.Allow(ip) {
		http.Error(w, "too many connection attempts", http.StatusTooManyRequests)
		return
	}
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Debug("websocket upgrade failed", "error", err)
		return
	}
	c := newClient(h, conn, ip)
	h.connections.Add(1)
	defer h.connections.Add(-1)

	go c.writePump()
	c.readPump()
	h.leave(c, true)
}

// Connections returns the current live connection count.
func (h *Hub) Connections() int { return int(h.connections.Load()) }

// Close stops all pumps on graceful shutdown.
func (h *Hub) Close() {
	h.closeOnce.Do(func() { close(h.done) })
}

func (h *Hub) isBanned(ip string) bool {
	hash := security.HashIP(ip)
	raw, ok := h.banned.Load(hash)
	if !ok {
		return false
	}
	expiry := raw.(int64)
	if time.Now().Unix() >= expiry {
		h.banned.Delete(hash)
		return false
	}
	return true
}

func (h *Hub) ban(ip string) {
	h.banned.Store(security.HashIP(ip), time.Now().Add(h.cfg.BanDuration).Unix())
}

func originAllowed(allowed []string, origin string) bool {
	if len(allowed) == 0 {
		return true
	}
	origin = strings.TrimSuffix(origin, "/")
	for _, a := range allowed {
		a = strings.TrimSuffix(a, "/")
		if a == origin || a == "*" {
			return true
		}
		if strings.HasSuffix(a, "://*") && strings.HasPrefix(origin, strings.TrimSuffix(a, "*")) {
			return true
		}
	}
	return false
}

// joinRoom attaches a client to r and notifies everybody.
func (h *Hub) joinRoom(c *Client, r *rooms.Room) {
	c.setRoom(r.ID)
	self := models.Player{ID: c.id, Name: c.Name(), IsHost: h.rooms.HostOf(r) == c.id}
	peers := h.publicPeers(r)
	c.Enqueue(encode(roomStateMsg{Type: "room_state", Room: h.rooms.Public(r), Peers: peers, YouID: c.id}))
	h.broadcast(r, peerEventMsg{
		Type:   "peer_joined",
		Peer:   self,
		Peers:  peers,
		HostID: h.rooms.HostOf(r),
	}, c.id)
}

// leave detaches a client from its room and handles host migration.
func (h *Hub) leave(c *Client, notify bool) {
	roomID := c.getRoom()
	if roomID == "" {
		return
	}
	c.setRoom("")
	r, newHost, empty := h.rooms.Remove(roomID, c.id)
	if r == nil || empty {
		return
	}
	h.broadcast(r, peerEventMsg{
		Type:   "peer_left",
		Peer:   models.Player{ID: c.id, Name: c.Name()},
		Peers:  h.publicPeers(r),
		HostID: newHost,
	}, 0)
	if newHost != 0 && newHost != c.id {
		snap, _, _ := h.rooms.Report(r)
		h.broadcast(r, hostChangeMsg{Type: "host_change", HostID: newHost, Snapshot: snap}, 0)
		slog.Info("host migrated", "room", r.Code, "host", newHost)
	}
	_ = notify
}

func (h *Hub) publicPeers(r *rooms.Room) []models.Player {
	if r == nil {
		return nil
	}
	public := h.rooms.Public(r)
	if public == nil {
		return nil
	}
	return public.Players
}

func (h *Hub) broadcast(r *rooms.Room, v any, except uint64) {
	if r == nil {
		return
	}
	msg := encode(v)
	for _, member := range h.rooms.Members(r) {
		if member.ID() != except {
			member.Enqueue(msg)
		}
	}
}

func (h *Hub) sendError(c *Client, code, message string) {
	c.Enqueue(encode(errorMsg{Type: "error", Code: code, Message: message}))
}

func (h *Hub) strike(c *Client, reason string) {
	c.mu.Lock()
	c.strikes++
	n := c.strikes
	c.mu.Unlock()
	slog.Warn("anti-cheat strike", "player", c.id, "ip", security.HashIP(c.ip)[:12], "strikes", n, "reason", reason)
	c.Enqueue(encode(warningMsg{Type: "warning", Reason: reason, Strikes: n}))
	if n >= h.cfg.MaxStrikes {
		h.kick(c, "anti-cheat: "+reason)
	}
}

func (h *Hub) kick(c *Client, reason string) {
	h.ban(c.ip)
	c.Enqueue(encode(kickMsg{Type: "kick", Reason: reason}))
	time.AfterFunc(250*time.Millisecond, c.Close)
}

func (h *Hub) rateOK(c *Client, key string) bool {
	return h.msgLimit.Allow(key)
}
