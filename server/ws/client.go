package ws

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Client implements rooms.Member and owns one WebSocket connection.
type Client struct {
	hub  *Hub
	conn *websocket.Conn
	send chan []byte

	id     uint64
	name   string
	ip     string
	roomID string

	mu       sync.RWMutex
	strikes  int
	lastPong time.Time
	closed   atomic.Bool
}

func newClient(hub *Hub, conn *websocket.Conn, ip string) *Client {
	return &Client{
		hub:      hub,
		conn:     conn,
		send:     make(chan []byte, 128),
		ip:       ip,
		lastPong: time.Now(),
	}
}

// ID implements rooms.Member.
func (c *Client) ID() uint64 { return c.id }

// Name implements rooms.Member.
func (c *Client) Name() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.name
}

// IP implements rooms.Member.
func (c *Client) IP() string { return c.ip }

// Enqueue implements rooms.Member. It never blocks the room manager.
func (c *Client) Enqueue(msg []byte) bool {
	if c.closed.Load() {
		return false
	}
	select {
	case c.send <- msg:
		return true
	default:
		// A slow client must not stall the room; drop it.
		c.Close()
		return false
	}
}

func (c *Client) setName(name string) {
	c.mu.Lock()
	c.name = name
	c.mu.Unlock()
}

func (c *Client) setRoom(id string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	c.roomID = id
}

func (c *Client) getRoom() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.roomID
}

func (c *Client) touchPong() {
	c.mu.Lock()
	c.lastPong = time.Now()
	c.mu.Unlock()
}

// Close is idempotent.
func (c *Client) Close() {
	if !c.closed.CompareAndSwap(false, true) {
		return
	}
	_ = c.conn.Close()
}

func (c *Client) readPump() {
	defer c.Close()
	c.conn.SetReadLimit(c.hub.cfg.ReadLimit)
	_ = c.conn.SetReadDeadline(time.Now().Add(c.hub.cfg.PongWait))
	c.conn.SetPongHandler(func(string) error {
		c.touchPong()
		return c.conn.SetReadDeadline(time.Now().Add(c.hub.cfg.PongWait))
	})

	for {
		_, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		if err := c.conn.SetReadDeadline(time.Now().Add(c.hub.cfg.PongWait)); err != nil {
			return
		}
		c.touchPong()
		c.hub.dispatch(c, data)
		if c.closed.Load() {
			return
		}
	}
}

func (c *Client) writePump() {
	ping := time.NewTicker(c.hub.cfg.PingInterval)
	defer func() {
		ping.Stop()
		c.Close()
	}()
	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(c.hub.cfg.WriteDeadline))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ping.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(c.hub.cfg.WriteDeadline))
			if err := c.conn.WriteMessage(websocket.PingMessage, []byte("ping")); err != nil {
				return
			}
			c.Enqueue(encode(pingMsg{Type: "ping", TMS: time.Now().UnixMilli()}))
		case <-c.hub.done:
			return
		}
	}
}
