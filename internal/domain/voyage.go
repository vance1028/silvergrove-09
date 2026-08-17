package domain

import (
	"fmt"
	"time"
)

// Vessel identifies a physical ship. The reference scenario uses the
// "Burj Dubai" (迪拜塔) operated by Haijie Shipping.
type Vessel struct {
	Name string
	Code string
}

// BayStatus represents the lifecycle of a single bay slot on a voyage.
type BayStatus string

const (
	BayAvailable BayStatus = "available"
	BayLocked    BayStatus = "locked"
	BayConfirmed BayStatus = "confirmed"
	BayReleased  BayStatus = "released" // returned to the pool after reassignment
)

// BaySlot is the smallest reservable unit of capacity on a voyage. Two
// manufacturers contesting the same slot is the core concurrency hazard.
type BaySlot struct {
	ID        string
	VoyageID  string
	Status    BayStatus
	BookingID string
	LockedBy  string
	LockedAt  time.Time
}

// VoyageStatus models the voyage lifecycle from planning through sailing.
type VoyageStatus string

const (
	VoyagePlanned  VoyageStatus = "planned"
	VoyageReleased VoyageStatus = "released" // space-release notice received
	VoyageSailed   VoyageStatus = "sailed"
	VoyageClosed   VoyageStatus = "closed"
)

// Voyage is an aggregate root grouping capacity, schedule and bay inventory
// for a single sailing of a vessel.
type Voyage struct {
	ID              string
	Vessel          Vessel
	VoyageNumber    string
	SailingAt       time.Time
	CutoffAt        time.Time
	Capacity        int
	Bays            map[string]*BaySlot
	StandbyCapacity int
	StandbyReleased bool
	Status          VoyageStatus
	ReleasedAt      *time.Time
}

// NewVoyage constructs a voyage with a deterministic set of numbered bays.
func NewVoyage(id, vesselName, vesselCode, voyageNumber string, sailingAt, cutoffAt time.Time, capacity int) *Voyage {
	v := &Voyage{
		ID:           id,
		Vessel:       Vessel{Name: vesselName, Code: vesselCode},
		VoyageNumber: voyageNumber,
		SailingAt:    sailingAt,
		CutoffAt:     cutoffAt,
		Capacity:     capacity,
		Bays:         make(map[string]*BaySlot),
		Status:       VoyagePlanned,
	}
	for i := 1; i <= capacity; i++ {
		bayID := fmt.Sprintf("%s-B%02d", id, i)
		v.Bays[bayID] = &BaySlot{ID: bayID, VoyageID: id, Status: BayAvailable}
	}
	return v
}

// ReleaseSpace records the shipping company's space-release notice, which
// starts the 40-minute confirmation window for thermal-sensitive bookings.
func (v *Voyage) ReleaseSpace(now time.Time) error {
	if v.Status != VoyagePlanned {
		return fmt.Errorf("voyage %s not in planned state: %s", v.ID, v.Status)
	}
	v.Status = VoyageReleased
	t := now
	v.ReleasedAt = &t
	return nil
}

// MarkSailed transitions the voyage to sailed.
func (v *Voyage) MarkSailed() error {
	if v.Status != VoyageReleased {
		return fmt.Errorf("voyage %s not released: %s", v.ID, v.Status)
	}
	v.Status = VoyageSailed
	return nil
}

// LockedCount returns the number of bays that are locked or confirmed.
func (v *Voyage) LockedCount() int {
	n := 0
	for _, b := range v.Bays {
		if b.Status == BayLocked || b.Status == BayConfirmed {
			n++
		}
	}
	return n
}

// LoadRate is the fraction of base capacity already committed.
func (v *Voyage) LoadRate() float64 {
	if v.Capacity == 0 {
		return 0
	}
	return float64(v.LockedCount()) / float64(v.Capacity)
}

// ReleaseStandby opens the standby (候补) capacity once the actual load rate
// meets or exceeds the threshold. It is idempotent.
func (v *Voyage) ReleaseStandby(threshold float64) (int, error) {
	if v.StandbyReleased {
		return 0, nil
	}
	if v.LoadRate() < threshold {
		return 0, fmt.Errorf("load rate %.2f below threshold %.2f", v.LoadRate(), threshold)
	}
	v.StandbyReleased = true
	for i := 1; i <= v.StandbyCapacity; i++ {
		bayID := fmt.Sprintf("%s-S%02d", v.ID, i)
		v.Bays[bayID] = &BaySlot{ID: bayID, VoyageID: v.ID, Status: BayAvailable}
	}
	v.Capacity += v.StandbyCapacity
	return v.StandbyCapacity, nil
}

// AvailableBay returns the first available bay, or nil if none.
func (v *Voyage) AvailableBay() *BaySlot {
	for _, b := range v.Bays {
		if b.Status == BayAvailable {
			return b
		}
	}
	return nil
}

// ConfirmBay promotes a locked bay to confirmed for the given booking.
func (v *Voyage) ConfirmBay(bayID, bookingID string) error {
	b, ok := v.Bays[bayID]
	if !ok {
		return fmt.Errorf("bay %s not found", bayID)
	}
	if b.BookingID != bookingID {
		return fmt.Errorf("bay %s not held by booking %s", bayID, bookingID)
	}
	b.Status = BayConfirmed
	return nil
}

// ReleaseBay returns a bay to the available pool (used during reassignment).
func (v *Voyage) ReleaseBay(bayID string) error {
	b, ok := v.Bays[bayID]
	if !ok {
		return fmt.Errorf("bay %s not found", bayID)
	}
	b.Status = BayAvailable
	b.BookingID = ""
	b.LockedBy = ""
	b.LockedAt = time.Time{}
	return nil
}

// HasAvailableCapacity reports whether any bay can still be booked.
func (v *Voyage) HasAvailableCapacity() bool {
	return v.AvailableBay() != nil
}
