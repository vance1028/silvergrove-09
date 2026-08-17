package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
)

// Store is the persistence layer. It is an in-memory aggregate guarded by a
// single mutex that also snapshots to a JSON file for durability. All
// capacity-mutating operations (bay locking, confirmation, release) are
// atomic under the lock, which is the concurrency boundary for bay contention.
type Store struct {
	mu       sync.Mutex
	filePath string
	clock    domain.Clock
	data     snapshot
}

type snapshot struct {
	Voyages   map[string]*domain.Voyage   `json:"voyages"`
	Bookings  map[string]*domain.Booking  `json:"bookings"`
	Workflows map[string]*domain.Workflow `json:"workflows"`
	Events    []*domain.Event             `json:"events"`
	Seq       int                         `json:"seq"`
}

// New constructs a store backed by the given file path (empty disables disk
// persistence). Existing data is loaded on construction.
func New(filePath string, clock domain.Clock) (*Store, error) {
	s := &Store{
		filePath: filePath,
		clock:    clock,
		data: snapshot{
			Voyages:   make(map[string]*domain.Voyage),
			Bookings:  make(map[string]*domain.Booking),
			Workflows: make(map[string]*domain.Workflow),
			Events:    []*domain.Event{},
		},
	}
	if err := s.load(); err != nil {
		return nil, fmt.Errorf("store load: %w", err)
	}
	return s, nil
}

// NewMemory returns a non-persistent store suitable for tests.
func NewMemory(clock domain.Clock) *Store {
	s, _ := New("", clock)
	return s
}

func (s *Store) load() error {
	if s.filePath == "" {
		return nil
	}
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(data) == 0 {
		return nil
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}
	if snap.Voyages == nil {
		snap.Voyages = make(map[string]*domain.Voyage)
	}
	if snap.Bookings == nil {
		snap.Bookings = make(map[string]*domain.Booking)
	}
	if snap.Workflows == nil {
		snap.Workflows = make(map[string]*domain.Workflow)
	}
	if snap.Events == nil {
		snap.Events = []*domain.Event{}
	}
	s.data = snap
	return nil
}

func (s *Store) persist() error {
	if s.filePath == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.filePath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := s.filePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.filePath)
}

func (s *Store) nextID(prefix string) string {
	s.data.Seq++
	return fmt.Sprintf("%s-%d", prefix, s.data.Seq)
}

// NextBookingID generates a unique booking identifier.
func (s *Store) NextBookingID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextID("BK")
}

// NextVoyageID generates a unique voyage identifier.
func (s *Store) NextVoyageID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextID("VY")
}

// SaveVoyage upserts a voyage and persists.
func (s *Store) SaveVoyage(v *domain.Voyage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Voyages[v.ID] = v
	return s.persist()
}

// GetVoyage returns a voyage by ID.
func (s *Store) GetVoyage(id string) (*domain.Voyage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data.Voyages[id]
	return v, ok
}

// ListVoyages returns all voyages ordered by sailing time.
func (s *Store) ListVoyages() []*domain.Voyage {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.Voyage, 0, len(s.data.Voyages))
	for _, v := range s.data.Voyages {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].SailingAt.Before(out[j].SailingAt)
	})
	return out
}

// SaveBooking upserts a booking and persists.
func (s *Store) SaveBooking(b *domain.Booking) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Bookings[b.ID] = b
	return s.persist()
}

// GetBooking returns a booking by ID.
func (s *Store) GetBooking(id string) (*domain.Booking, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.data.Bookings[id]
	return b, ok
}

// ListBookings returns all bookings ordered by creation time.
func (s *Store) ListBookings() []*domain.Booking {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.Booking, 0, len(s.data.Bookings))
	for _, b := range s.data.Bookings {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// ListBookingsByVoyage returns bookings for a voyage that are still active
// (not reassigned, cancelled or rejected).
func (s *Store) ListActiveBookingsByVoyage(voyageID string) []*domain.Booking {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*domain.Booking
	for _, b := range s.data.Bookings {
		if b.VoyageID == voyageID && b.Status != domain.BookingReassigned &&
			b.Status != domain.BookingCancelled && b.Status != domain.BookingRejected {
			out = append(out, b)
		}
	}
	return out
}

// SaveWorkflow upserts a workflow and persists.
func (s *Store) SaveWorkflow(w *domain.Workflow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Workflows[w.BookingID] = w
	return s.persist()
}

// GetWorkflow returns the workflow for a booking.
func (s *Store) GetWorkflow(bookingID string) (*domain.Workflow, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.data.Workflows[bookingID]
	return w, ok
}

// AppendEvent appends an audit event, assigning an ID if absent.
func (s *Store) AppendEvent(e *domain.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.ID == "" {
		e.ID = s.nextID("evt")
	}
	s.data.Events = append(s.data.Events, e)
	return s.persist()
}

// ListEvents returns a copy of the audit log ordered by occurrence time.
func (s *Store) ListEvents() []*domain.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*domain.Event, len(s.data.Events))
	copy(out, s.data.Events)
	sort.Slice(out, func(i, j int) bool {
		return out[i].OccurredAt.Before(out[j].OccurredAt)
	})
	return out
}

// LockBay atomically attempts to lock a specific bay for a booking. This is
// the concurrency boundary for bay contention: the first caller wins and the
// second receives (false, nil) so the service can freeze the loser.
func (s *Store) LockBay(voyageID, bayID, bookingID, lockedBy string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data.Voyages[voyageID]
	if !ok {
		return false, fmt.Errorf("voyage %s not found", voyageID)
	}
	bay, ok := v.Bays[bayID]
	if !ok {
		return false, fmt.Errorf("bay %s not found in voyage %s", bayID, voyageID)
	}
	if bay.Status == domain.BayLocked || bay.Status == domain.BayConfirmed {
		if bay.BookingID == bookingID {
			return true, nil // idempotent re-lock
		}
		return false, nil // contested, lost
	}
	bay.Status = domain.BayLocked
	bay.BookingID = bookingID
	bay.LockedBy = lockedBy
	bay.LockedAt = now
	if err := s.persist(); err != nil {
		return false, err
	}
	return true, nil
}

// ConfirmBay atomically promotes a locked bay to confirmed.
func (s *Store) ConfirmBay(voyageID, bayID, bookingID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data.Voyages[voyageID]
	if !ok {
		return fmt.Errorf("voyage %s not found", voyageID)
	}
	bay, ok := v.Bays[bayID]
	if !ok {
		return fmt.Errorf("bay %s not found", bayID)
	}
	if bay.BookingID != bookingID {
		return fmt.Errorf("bay %s not held by booking %s", bayID, bookingID)
	}
	bay.Status = domain.BayConfirmed
	return s.persist()
}

// LockAvailableBay atomically finds and locks the first available bay. Returns
// the bay ID and true on success, or ("", false, nil) when no bay is free.
func (s *Store) LockAvailableBay(voyageID, bookingID, lockedBy string, now time.Time) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data.Voyages[voyageID]
	if !ok {
		return "", false, fmt.Errorf("voyage %s not found", voyageID)
	}
	for _, bay := range v.Bays {
		if bay.Status == domain.BayAvailable {
			bay.Status = domain.BayLocked
			bay.BookingID = bookingID
			bay.LockedBy = lockedBy
			bay.LockedAt = now
			if err := s.persist(); err != nil {
				return "", false, err
			}
			return bay.ID, true, nil
		}
	}
	return "", false, nil
}

// ReleaseBay returns a bay to the available pool (used during reassignment).
func (s *Store) ReleaseBay(voyageID, bayID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data.Voyages[voyageID]
	if !ok {
		return fmt.Errorf("voyage %s not found", voyageID)
	}
	bay, ok := v.Bays[bayID]
	if !ok {
		return fmt.Errorf("bay %s not found", bayID)
	}
	bay.Status = domain.BayAvailable
	bay.BookingID = ""
	bay.LockedBy = ""
	bay.LockedAt = time.Time{}
	return s.persist()
}

// NextVoyageFor finds the earliest voyage sailing after the given voyage's
// sailing time that still has available capacity and is released. It is used
// by the reassignment flow to find a recovery target.
func (s *Store) NextVoyageFor(currentVoyageID string, now time.Time) (*domain.Voyage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.data.Voyages[currentVoyageID]
	if !ok {
		return nil, false
	}
	var candidates []*domain.Voyage
	for _, v := range s.data.Voyages {
		if v.ID == currentVoyageID {
			continue
		}
		if !v.SailingAt.After(cur.SailingAt) {
			continue
		}
		if v.Status != domain.VoyageReleased && v.Status != domain.VoyagePlanned {
			continue
		}
		if !v.HasAvailableCapacity() {
			continue
		}
		candidates = append(candidates, v)
	}
	if len(candidates) == 0 {
		return nil, false
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].SailingAt.Before(candidates[j].SailingAt)
	})
	return candidates[0], true
}
