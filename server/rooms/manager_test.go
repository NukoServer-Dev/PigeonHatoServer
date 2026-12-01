package rooms

import (
	"testing"
	"time"

	"pigeonhato/config"
)

type mockMember struct {
	id   uint64
	name string
	ip   string
}

func (m *mockMember) ID() uint64          { return m.id }
func (m *mockMember) Name() string        { return m.name }
func (m *mockMember) IP() string          { return m.ip }
func (m *mockMember) Enqueue([]byte) bool { return true }
func (m *mockMember) Close()              {}

func testManager() *Manager {
	return New(&config.Config{
		MaxPlayersPerRoom: 4,
		MaxRooms:          16,
		MaxRoomsPerIP:     16,
		RoomTTL:           time.Hour,
	})
}

func TestCreateJoinAndFull(t *testing.T) {
	m := testManager()
	host := &mockMember{id: 1, name: "a", ip: "127.0.0.1"}
	r, err := m.Create(host)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if m.HostOf(r) != 1 || len(r.Members) != 1 {
		t.Fatal("bad initial room")
	}
	for i := uint64(2); i <= 4; i++ {
		if _, err := m.Join(r.Code, &mockMember{id: i, ip: "127.0.0.1"}); err != nil {
			t.Fatalf("Join %d: %v", i, err)
		}
	}
	if _, err := m.Join(r.Code, &mockMember{id: 9, ip: "127.0.0.1"}); err == nil {
		t.Fatal("full room accepted another player")
	}
	if got := len(m.Public(r).Players); got != 4 {
		t.Fatalf("public players = %d", got)
	}
}

func TestHostMigrationAndCleanup(t *testing.T) {
	m := testManager()
	host := &mockMember{id: 5, name: "host", ip: "10.0.0.1"}
	r, err := m.Create(host)
	if err != nil {
		t.Fatal(err)
	}
	m.Join(r.Code, &mockMember{id: 7, name: "second", ip: "10.0.0.2"})
	m.Join(r.Code, &mockMember{id: 9, name: "third", ip: "10.0.0.3"})

	_, newHost, empty := m.Remove(r.ID, 5)
	if empty || newHost != 7 || m.HostOf(r) != 7 {
		t.Fatalf("bad migration: host=%d empty=%v", newHost, empty)
	}
	m.Remove(r.ID, 7)
	m.Remove(r.ID, 9)
	_, _, empty = m.Remove(r.ID, 9)
	if !empty || m.Count() != 0 {
		t.Fatal("room was not cleaned up")
	}
}

func TestQuickJoinCreatesOrReuses(t *testing.T) {
	m := testManager()
	r, created, err := m.QuickJoin(&mockMember{id: 1, ip: "10.1.1.1"})
	if err != nil || !created {
		t.Fatalf("QuickJoin: created=%v err=%v", created, err)
	}
	r2, created2, err := m.QuickJoin(&mockMember{id: 2, ip: "10.1.1.2"})
	if err != nil || created2 || r2.ID != r.ID {
		t.Fatalf("second QuickJoin should reuse room: created=%v err=%v", created2, err)
	}
}
