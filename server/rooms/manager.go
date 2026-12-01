// Package rooms owns matchmaking state and host election.
// It never touches the network directly: members are represented by a small
// interface so that the WebSocket layer stays replaceable.
package rooms

import (
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"pigeonhato/config"
	"pigeonhato/models"
)

// Member is everything the room manager needs to know about a connection.
type Member interface {
	ID() uint64
	Name() string
	IP() string
	Enqueue([]byte) bool
	Close()
}

// Attestation is the hash a peer claims to have received from the host.
type Attestation struct {
	Tick uint64
	Hash string
	At   time.Time
}

// Room is an in-memory match.
type Room struct {
	ID         string
	Code       string
	HostID     uint64
	CreatorIP  string
	Members    map[uint64]Member
	CreatedAt  time.Time
	Seq        uint64
	LastReport *models.Snapshot
	ReportHash string
	ReportAt   time.Time
	Attests    map[uint64]Attestation
}

// Manager is concurrency safe.
type Manager struct {
	mu     sync.RWMutex
	cfg    *config.Config
	rooms  map[string]*Room
	byCode map[string]string
	byIP   map[string]int
	nextID atomic.Uint64
}

// New creates an empty manager.
func New(cfg *config.Config) *Manager {
	return &Manager{
		cfg:    cfg,
		rooms:  make(map[string]*Room),
		byCode: make(map[string]string),
		byIP:   make(map[string]int),
	}
}

// NewID allocates a process-wide monotonically increasing player ID.
func (m *Manager) NewID() uint64 {
	return m.nextID.Add(1)
}

// Create opens a room hosted by member.
func (m *Manager) Create(member Member) (*Room, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.rooms) >= m.cfg.MaxRooms {
		return nil, errors.New("server is full")
	}
	if m.byIP[member.IP()] >= m.cfg.MaxRoomsPerIP {
		return nil, errors.New("room limit per IP reached")
	}
	code, err := m.newCodeLocked()
	if err != nil {
		return nil, err
	}
	r := &Room{
		ID:        code,
		Code:      code,
		HostID:    member.ID(),
		CreatorIP: member.IP(),
		Members:   make(map[uint64]Member),
		CreatedAt: time.Now(),
		Attests:   make(map[uint64]Attestation),
	}
	r.Members[member.ID()] = member
	m.rooms[r.ID] = r
	m.byCode[code] = r.ID
	m.byIP[member.IP()]++
	return r, nil
}

// Join adds a member to the room identified by code.
func (m *Manager) Join(code string, member Member) (*Room, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.byCode[code]
	if !ok {
		return nil, errors.New("room not found")
	}
	r := m.rooms[id]
	if r == nil || time.Since(r.CreatedAt) > m.cfg.RoomTTL {
		return nil, errors.New("room expired")
	}
	if len(r.Members) >= m.cfg.MaxPlayersPerRoom {
		return nil, errors.New("room is full")
	}
	if _, exists := r.Members[member.ID()]; exists {
		return nil, errors.New("already in this room")
	}
	r.Members[member.ID()] = member
	return r, nil
}

// QuickJoin finds the oldest non-full room, or creates one.
func (m *Manager) QuickJoin(member Member) (*Room, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var target *Room
	for _, r := range m.rooms {
		if time.Since(r.CreatedAt) > m.cfg.RoomTTL {
			continue
		}
		if len(r.Members) < m.cfg.MaxPlayersPerRoom && (target == nil || r.CreatedAt.Before(target.CreatedAt)) {
			target = r
		}
	}
	if target != nil {
		target.Members[member.ID()] = member
		return target, false, nil
	}
	if len(m.rooms) >= m.cfg.MaxRooms || m.byIP[member.IP()] >= m.cfg.MaxRoomsPerIP {
		return nil, false, errors.New("server is full")
	}
	code, err := m.newCodeLocked()
	if err != nil {
		return nil, false, err
	}
	r := &Room{
		ID:        code,
		Code:      code,
		HostID:    member.ID(),
		CreatorIP: member.IP(),
		Members:   make(map[uint64]Member),
		CreatedAt: time.Now(),
		Attests:   make(map[uint64]Attestation),
	}
	r.Members[member.ID()] = member
	m.rooms[r.ID] = r
	m.byCode[code] = r.ID
	m.byIP[member.IP()]++
	return r, true, nil
}

// Remove detaches a member. When the host leaves, the oldest remaining member
// becomes the new host. Empty rooms are deleted immediately.
func (m *Manager) Remove(roomID string, memberID uint64) (r *Room, newHost uint64, empty bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r = m.rooms[roomID]
	if r == nil {
		return nil, 0, true
	}
	delete(r.Members, memberID)
	delete(r.Attests, memberID)
	if len(r.Members) == 0 {
		delete(m.rooms, roomID)
		delete(m.byCode, r.Code)
		if m.byIP[r.CreatorIP] > 0 {
			m.byIP[r.CreatorIP]--
		}
		return r, 0, true
	}
	if r.HostID == memberID {
		var oldest uint64
		for id := range r.Members {
			if oldest == 0 || id < oldest {
				oldest = id
			}
		}
		r.HostID = oldest
		return r, oldest, false
	}
	return r, r.HostID, false
}

// Get returns a room by internal ID.
func (m *Manager) Get(roomID string) *Room {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rooms[roomID]
}

// Members returns a snapshot slice of the room members.
func (m *Manager) Members(r *Room) []Member {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Member, 0, len(r.Members))
	for _, member := range r.Members {
		out = append(out, member)
	}
	return out
}

// Contains reports whether memberID is in r.
func (m *Manager) Contains(r *Room, memberID uint64) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := r.Members[memberID]
	return ok
}

// Public renders the room for a client message.
func (m *Manager) Public(r *Room) *models.Room {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r == nil {
		return nil
	}
	players := make([]models.Player, 0, len(r.Members))
	for id, member := range r.Members {
		players = append(players, models.Player{
			ID:     id,
			Name:   member.Name(),
			IsHost: id == r.HostID,
		})
	}
	return &models.Room{
		ID:         r.ID,
		Code:       r.Code,
		HostID:     r.HostID,
		Players:    players,
		MaxPlayers: m.cfg.MaxPlayersPerRoom,
		CreatedAt:  r.CreatedAt.UnixMilli(),
	}
}

// NextSeq returns a room-scoped monotonic input sequence number.
func (m *Manager) NextSeq(r *Room) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.Seq++
	return r.Seq
}

// SetReport stores the latest validated host snapshot.
func (m *Manager) SetReport(r *Room, snap *models.Snapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.LastReport = cloneSnapshot(snap)
	r.ReportHash = snap.Hash
	r.ReportAt = time.Now()
}

// Report returns the last validated host snapshot and its hash/timestamp.
func (m *Manager) Report(r *Room) (*models.Snapshot, string, time.Time) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r == nil {
		return nil, "", time.Time{}
	}
	return cloneSnapshot(r.LastReport), r.ReportHash, r.ReportAt
}

// AddAttestation stores (or replaces) a peer's hash claim for a tick.
func (m *Manager) AddAttestation(r *Room, memberID uint64, tick uint64, hash string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r.Attests[memberID] = Attestation{Tick: tick, Hash: hash, At: time.Now()}
}

// Attestations returns claims for one exact tick.
func (m *Manager) Attestations(r *Room, tick uint64) map[uint64]Attestation {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make(map[uint64]Attestation)
	for id, a := range r.Attests {
		if a.Tick == tick {
			out[id] = a
		}
	}
	return out
}

// Member looks up one member of a room.
func (m *Manager) Member(r *Room, id uint64) Member {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r == nil {
		return nil
	}
	return r.Members[id]
}

// HostOf returns the current host ID.
func (m *Manager) HostOf(r *Room) uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if r == nil {
		return 0
	}
	return r.HostID
}

// Count returns the live room count.
func (m *Manager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.rooms)
}

// Reap removes rooms that have outlived their TTL.
func (m *Manager) Reap() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.rooms {
		if time.Since(r.CreatedAt) <= m.cfg.RoomTTL {
			continue
		}
		for _, member := range r.Members {
			member.Close()
		}
		delete(m.rooms, id)
		delete(m.byCode, r.Code)
		if m.byIP[r.CreatorIP] > 0 {
			m.byIP[r.CreatorIP]--
		}
	}
}

func (m *Manager) newCodeLocked() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	for attempt := 0; attempt < 16; attempt++ {
		buf := make([]byte, 6)
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("room code: %w", err)
		}
		for i := range buf {
			buf[i] = alphabet[int(buf[i])%len(alphabet)]
		}
		code := string(buf)
		if _, exists := m.byCode[code]; !exists {
			return code, nil
		}
	}
	return "", errors.New("could not allocate room code")
}

func cloneSnapshot(s *models.Snapshot) *models.Snapshot {
	if s == nil {
		return nil
	}
	out := &models.Snapshot{Tick: s.Tick, Lookie: s.Lookie, Hash: s.Hash}
	out.P = make([][]float64, len(s.P))
	for i, row := range s.P {
		out.P[i] = append([]float64(nil), row...)
	}
	out.F = make([][]float64, len(s.F))
	for i, row := range s.F {
		out.F[i] = append([]float64(nil), row...)
	}
	return out
}
