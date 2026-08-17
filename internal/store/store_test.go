package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
)

type fakeClock struct{ t time.Time }

func (f *fakeClock) Now() time.Time { return f.t }

func newTestStore(t *testing.T) *Store {
	t.Helper()
	return NewMemory(&fakeClock{t: time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)})
}

func TestStoreSaveGetVoyage(t *testing.T) {
	s := newTestStore(t)
	v := domain.NewVoyage("VY1", "Burj Dubai", "HJD", "001W", time.Now().Add(72*time.Hour), time.Now().Add(48*time.Hour), 4)
	if err := s.SaveVoyage(v); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, ok := s.GetVoyage("VY1")
	if !ok {
		t.Fatal("voyage not found")
	}
	if got.Capacity != 4 {
		t.Fatalf("capacity = %d", got.Capacity)
	}
	if len(got.Bays) != 4 {
		t.Fatalf("bays = %d", len(got.Bays))
	}
}

func TestStoreLockBayFirstWins(t *testing.T) {
	s := newTestStore(t)
	v := domain.NewVoyage("VY1", "Burj Dubai", "HJD", "001W", time.Now().Add(72*time.Hour), time.Now().Add(48*time.Hour), 2)
	_ = s.SaveVoyage(v)
	now := time.Now()
	won1, err := s.LockBay("VY1", "VY1-B01", "BK1", "forwarder", now)
	if err != nil || !won1 {
		t.Fatalf("first lock should win: won=%v err=%v", won1, err)
	}
	won2, err := s.LockBay("VY1", "VY1-B01", "BK2", "forwarder", now)
	if err != nil {
		t.Fatalf("second lock error: %v", err)
	}
	if won2 {
		t.Fatal("second lock should lose the contest")
	}
}

func TestStoreLockBayIdempotent(t *testing.T) {
	s := newTestStore(t)
	v := domain.NewVoyage("VY1", "Burj Dubai", "HJD", "001W", time.Now().Add(72*time.Hour), time.Now().Add(48*time.Hour), 2)
	_ = s.SaveVoyage(v)
	now := time.Now()
	if won, _ := s.LockBay("VY1", "VY1-B01", "BK1", "forwarder", now); !won {
		t.Fatal("first lock should win")
	}
	if won, _ := s.LockBay("VY1", "VY1-B01", "BK1", "forwarder", now); !won {
		t.Fatal("re-lock by same booking should be idempotent")
	}
}

func TestStoreLockAvailableBay(t *testing.T) {
	s := newTestStore(t)
	v := domain.NewVoyage("VY1", "Burj Dubai", "HJD", "001W", time.Now().Add(72*time.Hour), time.Now().Add(48*time.Hour), 1)
	_ = s.SaveVoyage(v)
	now := time.Now()
	bayID, ok, err := s.LockAvailableBay("VY1", "BK1", "forwarder", now)
	if err != nil || !ok {
		t.Fatalf("expected available bay: %v %v", ok, err)
	}
	if bayID == "" {
		t.Fatal("expected non-empty bay id")
	}
	// Second call should find no available bay.
	_, ok2, err := s.LockAvailableBay("VY1", "BK2", "forwarder", now)
	if err != nil || ok2 {
		t.Fatalf("expected no available bay: %v %v", ok2, err)
	}
}

func TestStorePersistReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	clock := &fakeClock{t: time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)}
	s1, err := New(path, clock)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	v := domain.NewVoyage("VY1", "Burj Dubai", "HJD", "001W", time.Now().Add(72*time.Hour), time.Now().Add(48*time.Hour), 3)
	_ = s1.SaveVoyage(v)
	_, _ = s1.LockBay("VY1", "VY1-B01", "BK1", "forwarder", clock.Now())

	s2, err := New(path, clock)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	got, ok := s2.GetVoyage("VY1")
	if !ok {
		t.Fatal("voyage not found after reload")
	}
	if got.Bays["VY1-B01"].Status != domain.BayLocked {
		t.Fatalf("bay should remain locked after reload: %s", got.Bays["VY1-B01"].Status)
	}
	if got.Bays["VY1-B01"].BookingID != "BK1" {
		t.Fatalf("booking id should persist: %s", got.Bays["VY1-B01"].BookingID)
	}
}

func TestStoreAppendEvent(t *testing.T) {
	s := newTestStore(t)
	e := domain.NewEvent(domain.EventBookingCreated, "BK1", "VY1", time.Now(), "created")
	if err := s.AppendEvent(e); err != nil {
		t.Fatalf("append: %v", err)
	}
	if e.ID == "" {
		t.Fatal("event id should be assigned")
	}
	events := s.ListEvents()
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
}

func TestStoreNextVoyageFor(t *testing.T) {
	s := newTestStore(t)
	earlier := time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC)
	later := time.Date(2026, 8, 22, 8, 0, 0, 0, time.UTC)
	v1 := domain.NewVoyage("VY1", "Burj Dubai", "HJD", "001W", earlier, earlier.Add(-10*time.Hour), 2)
	v2 := domain.NewVoyage("VY2", "Burj Dubai", "HJD", "002W", later, later.Add(-10*time.Hour), 2)
	_ = s.SaveVoyage(v1)
	_ = s.SaveVoyage(v2)
	next, ok := s.NextVoyageFor("VY1", time.Now())
	if !ok {
		t.Fatal("expected next voyage")
	}
	if next.ID != "VY2" {
		t.Fatalf("next voyage = %s, want VY2", next.ID)
	}
	// Exhaust VY2 capacity; no next voyage should be found.
	_, _, _ = s.LockAvailableBay("VY2", "BKX", "fwd", time.Now())
	_, _, _ = s.LockAvailableBay("VY2", "BKY", "fwd", time.Now())
	if _, ok := s.NextVoyageFor("VY1", time.Now()); ok {
		t.Fatal("should not find next voyage when capacity is full")
	}
}
