package domain

import (
	"testing"
	"time"
)

func sampleCargo() Cargo {
	return Cargo{
		Type:           CargoEnergyStorage,
		DGClass:        "9",
		TempMinCelsius: 18,
		TempMaxCelsius: 25,
		WeightKg:       12000,
		ContainerCount: 2,
	}
}

func TestBookingConfirmRequiresDocuments(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	b := NewBooking("BK1", Manufacturer{ID: "M1", Name: "Yiwu Co", City: "Yiwu"}, "VY1", "VY1-B01", sampleCargo(), now, 40*time.Minute)
	if err := b.Confirm(now); err == nil {
		t.Fatal("expected error confirming without documents")
	}
}

func TestBookingConfirmRequiresDistribution(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	b := NewBooking("BK1", Manufacturer{ID: "M1"}, "VY1", "VY1-B01", sampleCargo(), now, 40*time.Minute)
	for _, dt := range RequiredDocuments {
		b.Documents[dt] = Document{Type: dt, Present: true}
	}
	if err := b.Confirm(now); err == nil {
		t.Fatal("expected error confirming without distribution")
	}
}

func TestBookingConfirmEnforcesDeadline(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	b := NewBooking("BK1", Manufacturer{ID: "M1"}, "VY1", "VY1-B01", sampleCargo(), now, 40*time.Minute)
	attachAllDocs(b)
	distribute(b, now)
	late := now.Add(41 * time.Minute)
	if err := b.Confirm(late); err == nil {
		t.Fatal("expected error confirming after deadline")
	}
	within := now.Add(39 * time.Minute)
	if err := b.Confirm(within); err != nil {
		t.Fatalf("expected confirm within window, got %v", err)
	}
	if b.Status != BookingConfirmed {
		t.Fatalf("expected confirmed, got %s", b.Status)
	}
}

func TestBookingLockRequiresConfirmed(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	b := NewBooking("BK1", Manufacturer{ID: "M1"}, "VY1", "VY1-B01", sampleCargo(), now, 40*time.Minute)
	if err := b.Lock(now); err == nil {
		t.Fatal("expected error locking non-confirmed booking")
	}
}

func TestBookingFreezeAndReassign(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	b := NewBooking("BK1", Manufacturer{ID: "M1"}, "VY1", "VY1-B01", sampleCargo(), now, 40*time.Minute)
	attachAllDocs(b)
	distribute(b, now)
	_ = b.Confirm(now)
	_ = b.Lock(now)
	if err := b.Freeze(); err != nil {
		t.Fatalf("freeze: %v", err)
	}
	if b.FrozenQuota != 2 {
		t.Fatalf("expected frozen quota 2, got %d", b.FrozenQuota)
	}
	if err := b.MarkReassigned("BK2"); err != nil {
		t.Fatalf("reassign: %v", err)
	}
	if b.Status != BookingReassigned {
		t.Fatalf("expected reassigned, got %s", b.Status)
	}
	if b.FrozenQuota != 2 {
		t.Fatalf("frozen quota must be preserved until successor confirms, got %d", b.FrozenQuota)
	}
	b.ReleaseFrozenQuota()
	if b.FrozenQuota != 0 {
		t.Fatalf("expected quota released, got %d", b.FrozenQuota)
	}
}

func TestBookingTempViolationDetection(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	b := NewBooking("BK1", Manufacturer{ID: "M1"}, "VY1", "VY1-B01", sampleCargo(), now, 40*time.Minute)
	r := b.AddTempReading(now, 22.0, 18, 25)
	if !r.InRange {
		t.Fatal("22C should be in range")
	}
	if b.HasTempViolation() {
		t.Fatal("no violation expected")
	}
	r2 := b.AddTempReading(now, 30.0, 18, 25)
	if r2.InRange {
		t.Fatal("30C should be out of range")
	}
	if !b.HasTempViolation() {
		t.Fatal("expected temp violation")
	}
}

func TestBookingMissingDocuments(t *testing.T) {
	now := time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)
	b := NewBooking("BK1", Manufacturer{ID: "M1"}, "VY1", "VY1-B01", sampleCargo(), now, 40*time.Minute)
	b.Documents[DocBookingConsignment] = Document{Type: DocBookingConsignment, Present: true}
	missing := b.MissingDocuments()
	if len(missing) != 2 {
		t.Fatalf("expected 2 missing docs, got %d", len(missing))
	}
	if b.HasAllDocuments() {
		t.Fatal("should not have all docs")
	}
}

// helpers
func attachAllDocs(b *Booking) {
	for _, dt := range RequiredDocuments {
		b.Documents[dt] = Document{Type: dt, Issuer: "issuer", Content: "data", Present: true}
	}
}

func distribute(b *Booking, now time.Time) {
	t := now
	b.DistributedAt = &t
	b.DistributedTo = append([]DistributionParty(nil), AllDistributionParties...)
}
