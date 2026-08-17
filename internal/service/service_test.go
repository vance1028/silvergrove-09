package service

import (
	"testing"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
	"github.com/haijie/shipping-dispatch/internal/store"
)

type fakeClock struct{ t time.Time }

func (f *fakeClock) Now() time.Time          { return f.t }
func (f *fakeClock) Advance(d time.Duration) { f.t = f.t.Add(d) }

func testClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)}
}

func scheduleTimes() (time.Time, time.Time) {
	sailing := time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC)
	cutoff := time.Date(2026, 8, 19, 18, 0, 0, 0, time.UTC)
	return sailing, cutoff
}

func newService(clock *fakeClock) (*Service, *store.Store) {
	st := store.NewMemory(clock)
	return New(st, clock), st
}

func mustVoyage(t *testing.T, svc *Service, id string, capacity, standby int, sailing, cutoff time.Time) *domain.Voyage {
	t.Helper()
	v, err := svc.CreateVoyage(CreateVoyageRequest{
		VesselName: "Burj Dubai", VesselCode: "HJD", VoyageNumber: id,
		SailingAt: sailing, CutoffAt: cutoff, Capacity: capacity, StandbyCapacity: standby,
	})
	if err != nil {
		t.Fatalf("create voyage: %v", err)
	}
	return v
}

// fullBooking creates a booking, attaches all docs, distributes, confirms and
// locks space. Returns the locked booking.
func fullBooking(t *testing.T, svc *Service, clock *fakeClock, voyageID, bayID, name string) *domain.Booking {
	t.Helper()
	b, err := svc.CreateBooking(CreateBookingRequest{
		ManufacturerID: name, ManufacturerName: name, City: "Yiwu",
		VoyageID: voyageID, BayID: bayID, CargoType: domain.CargoEnergyStorage,
		DGClass: "9", ContainerCount: 1,
	})
	if err != nil {
		t.Fatalf("create booking: %v", err)
	}
	for _, dt := range domain.RequiredDocuments {
		if _, err := svc.AttachDocument(b.ID, dt, name, "content"); err != nil {
			t.Fatalf("attach %s: %v", dt, err)
		}
	}
	if _, err := svc.DistributeDocuments(b.ID); err != nil {
		t.Fatalf("distribute: %v", err)
	}
	if _, err := svc.ConfirmBooking(b.ID); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	b, err = svc.LockSpace(b.ID)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	return b
}

func TestCreateAndConfirmBooking(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v := mustVoyage(t, svc, "001W", 4, 0, sailing, cutoff)
	if _, err := svc.ReleaseSpace(v.ID); err != nil {
		t.Fatalf("release: %v", err)
	}
	b, err := svc.CreateBooking(CreateBookingRequest{
		ManufacturerID: "M1", ManufacturerName: "Yiwu Co", City: "Yiwu",
		VoyageID: v.ID, CargoType: domain.CargoPowerBattery, DGClass: "9", ContainerCount: 2,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, dt := range domain.RequiredDocuments {
		_, _ = svc.AttachDocument(b.ID, dt, "issuer", "content")
	}
	if _, err := svc.ConfirmBooking(b.ID); err == nil {
		t.Fatal("confirm should fail without distribution")
	}
	if _, err := svc.DistributeDocuments(b.ID); err != nil {
		t.Fatalf("distribute: %v", err)
	}
	b, err = svc.ConfirmBooking(b.ID)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if b.Status != domain.BookingConfirmed {
		t.Fatalf("status = %s", b.Status)
	}
}

func TestConfirmTimeoutTriggersReassign(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v1 := mustVoyage(t, svc, "001W", 2, 0, sailing, cutoff)
	nextSailing := sailing.Add(48 * time.Hour)
	v2 := mustVoyage(t, svc, "002W", 2, 0, nextSailing, nextSailing.Add(-10*time.Hour))
	_, _ = svc.ReleaseSpace(v1.ID)
	b, err := svc.CreateBooking(CreateBookingRequest{
		ManufacturerID: "M1", ManufacturerName: "Yiwu Co", City: "Yiwu",
		VoyageID: v1.ID, CargoType: domain.CargoEnergyStorage, DGClass: "9", ContainerCount: 1,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Do not confirm. Advance past the 40-minute window.
	clock.Advance(41 * time.Minute)
	recovered := svc.ScanTimeouts(clock.Now())
	if len(recovered) != 1 {
		t.Fatalf("expected 1 recovered booking, got %d", len(recovered))
	}
	orig, _ := svc.GetBooking(b.ID)
	if orig.Status != domain.BookingReassigned {
		t.Fatalf("original status = %s, want reassigned", orig.Status)
	}
	if orig.NextBookingID == "" {
		t.Fatal("expected successor booking")
	}
	succ, ok := svc.GetBooking(orig.NextBookingID)
	if !ok {
		t.Fatal("successor not found")
	}
	if succ.VoyageID != v2.ID {
		t.Fatalf("successor voyage = %s, want %s", succ.VoyageID, v2.ID)
	}
	if succ.ReassignedFromID != orig.ID {
		t.Fatalf("successor reassigned_from = %s, want %s", succ.ReassignedFromID, orig.ID)
	}
	// Frozen quota preserved until successor confirms.
	if orig.FrozenQuota != 1 {
		t.Fatalf("frozen quota = %d, want 1", orig.FrozenQuota)
	}
}

func TestBayContestFreezesLoser(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v1 := mustVoyage(t, svc, "001W", 2, 0, sailing, cutoff)
	v2 := mustVoyage(t, svc, "002W", 2, 0, sailing.Add(48*time.Hour), sailing.Add(48*time.Hour).Add(-10*time.Hour))
	_, _ = svc.ReleaseSpace(v1.ID)
	// Two manufacturers request the same bay.
	bayID := v1.ID + "-B01"
	req := func(name string) *domain.Booking {
		b, err := svc.CreateBooking(CreateBookingRequest{
			ManufacturerID: name, ManufacturerName: name, City: "Yiwu",
			VoyageID: v1.ID, BayID: bayID, CargoType: domain.CargoEnergyStorage, DGClass: "9", ContainerCount: 1,
		})
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		for _, dt := range domain.RequiredDocuments {
			_, _ = svc.AttachDocument(b.ID, dt, name, "c")
		}
		_, _ = svc.DistributeDocuments(b.ID)
		_, _ = svc.ConfirmBooking(b.ID)
		return b
	}
	b1 := req("Yiwu")
	b2 := req("Ningbo")

	locked1, err := svc.LockSpace(b1.ID)
	if err != nil {
		t.Fatalf("lock b1: %v", err)
	}
	if locked1.Status != domain.BookingLocked {
		t.Fatalf("b1 status = %s", locked1.Status)
	}
	// b2 loses the contest and is reassigned to the next voyage.
	locked2, err := svc.LockSpace(b2.ID)
	if err != nil {
		t.Fatalf("lock b2: %v", err)
	}
	orig2, _ := svc.GetBooking(b2.ID)
	if orig2.Status != domain.BookingReassigned {
		t.Fatalf("loser status = %s, want reassigned", orig2.Status)
	}
	if locked2.VoyageID != v2.ID {
		t.Fatalf("successor voyage = %s, want %s", locked2.VoyageID, v2.ID)
	}
	if locked2.ReassignedFromID != b2.ID {
		t.Fatalf("successor reassigned_from = %s", locked2.ReassignedFromID)
	}
}

func TestReassignReleasesFrozenQuotaOnConfirm(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v1 := mustVoyage(t, svc, "001W", 2, 0, sailing, cutoff)
	v2 := mustVoyage(t, svc, "002W", 2, 0, sailing.Add(48*time.Hour), sailing.Add(48*time.Hour).Add(-10*time.Hour))
	_, _ = svc.ReleaseSpace(v1.ID)
	_, _ = svc.ReleaseSpace(v2.ID)
	b1 := fullBooking(t, svc, clock, v1.ID, v1.ID+"-B01", "Yiwu")
	// Manually reassign b1.
	nb, err := svc.Reassign(b1.ID, "manual")
	if err != nil {
		t.Fatalf("reassign: %v", err)
	}
	orig, _ := svc.GetBooking(b1.ID)
	if orig.FrozenQuota != 1 {
		t.Fatalf("frozen quota should be preserved: %d", orig.FrozenQuota)
	}
	// Attach docs and confirm the successor on the released next voyage.
	for _, dt := range domain.RequiredDocuments {
		_, _ = svc.AttachDocument(nb.ID, dt, "Yiwu", "c")
	}
	_, _ = svc.DistributeDocuments(nb.ID)
	if _, err := svc.ConfirmBooking(nb.ID); err != nil {
		t.Fatalf("confirm successor: %v", err)
	}
	orig, _ = svc.GetBooking(b1.ID)
	if orig.FrozenQuota != 0 {
		t.Fatalf("frozen quota should be released after successor confirm: %d", orig.FrozenQuota)
	}
}

func TestStageAdvancement(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v := mustVoyage(t, svc, "001W", 4, 0, sailing, cutoff)
	_, _ = svc.ReleaseSpace(v.ID)
	b := fullBooking(t, svc, clock, v.ID, "", "Yiwu")
	for _, step := range []struct {
		fn   func(string) (*domain.Booking, error)
		name string
	}{
		{svc.DispatchEmptyContainers, "pickup"},
		{svc.EnterPort, "port"},
		{svc.SubmitArrivalReport, "customs"},
		{svc.LoadCargo, "loading"},
	} {
		if _, err := step.fn(b.ID); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
	}
	wf, ok := svc.GetWorkflow(b.ID)
	if !ok {
		t.Fatal("workflow not found")
	}
	if !wf.IsComplete() {
		t.Fatal("expected workflow complete")
	}
	if _, err := svc.SailVoyage(v.ID); err != nil {
		t.Fatalf("sail: %v", err)
	}
}

func TestStageTimeoutRecovery(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v1 := mustVoyage(t, svc, "001W", 2, 0, sailing, cutoff)
	v2 := mustVoyage(t, svc, "002W", 2, 0, sailing.Add(48*time.Hour), sailing.Add(48*time.Hour).Add(-10*time.Hour))
	_, _ = svc.ReleaseSpace(v1.ID)
	b := fullBooking(t, svc, clock, v1.ID, "", "Yiwu")
	// Advance past the pickup deadline (sailing - 24h) so the pending pickup
	// stage times out.
	clock.Advance(sailing.Add(-23 * time.Hour).Sub(clock.Now()))
	recovered := svc.ScanTimeouts(clock.Now())
	if len(recovered) != 1 {
		t.Fatalf("expected 1 recovered, got %d", len(recovered))
	}
	orig, _ := svc.GetBooking(b.ID)
	if orig.Status != domain.BookingReassigned {
		t.Fatalf("status = %s, want reassigned", orig.Status)
	}
	succ, _ := svc.GetBooking(orig.NextBookingID)
	if succ.VoyageID != v2.ID {
		t.Fatalf("successor voyage = %s", succ.VoyageID)
	}
}

func TestStandbyReleaseThreshold(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v := mustVoyage(t, svc, "001W", 10, 2, sailing, cutoff)
	_, _ = svc.ReleaseSpace(v.ID)
	// Lock 8 of 10 -> 80% load.
	for i := 0; i < 8; i++ {
		fullBooking(t, svc, clock, v.ID, "", "M"+string(rune('A'+i)))
	}
	if _, err := svc.ReleaseStandby(v.ID); err == nil {
		t.Fatal("standby release should fail below 90%")
	}
	// Lock a 9th -> 90% load, threshold met.
	fullBooking(t, svc, clock, v.ID, "", "M9")
	n, err := svc.ReleaseStandby(v.ID)
	if err != nil {
		t.Fatalf("standby release: %v", err)
	}
	if n != 2 {
		t.Fatalf("standby bays = %d, want 2", n)
	}
	// Idempotent: second release should return 0 additional.
	n2, err := svc.ReleaseStandby(v.ID)
	if err != nil {
		t.Fatalf("second standby release: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("second release bays = %d, want 0", n2)
	}
}

func TestTemperatureViolationBlocksLoading(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v := mustVoyage(t, svc, "001W", 4, 0, sailing, cutoff)
	_, _ = svc.ReleaseSpace(v.ID)
	b := fullBooking(t, svc, clock, v.ID, "", "Yiwu")
	// Complete pickup, port and customs first.
	_, _ = svc.DispatchEmptyContainers(b.ID)
	_, _ = svc.EnterPort(b.ID)
	_, _ = svc.SubmitArrivalReport(b.ID)
	// Record an out-of-range temperature for thermal cargo.
	if _, err := svc.RecordStorageTemp(b.ID, 30.0); err != nil {
		t.Fatalf("record temp: %v", err)
	}
	if _, err := svc.LoadCargo(b.ID); err == nil {
		t.Fatal("loading should fail on temp violation")
	}
	// A normal-temperature booking loads fine.
	b2 := fullBooking(t, svc, clock, v.ID, "", "Ningbo")
	_, _ = svc.DispatchEmptyContainers(b2.ID)
	_, _ = svc.EnterPort(b2.ID)
	_, _ = svc.SubmitArrivalReport(b2.ID)
	if _, err := svc.RecordStorageTemp(b2.ID, 21.0); err != nil {
		t.Fatalf("record temp: %v", err)
	}
	if _, err := svc.LoadCargo(b2.ID); err != nil {
		t.Fatalf("load should succeed: %v", err)
	}
}

func TestIdempotentConfirmAndLock(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v := mustVoyage(t, svc, "001W", 4, 0, sailing, cutoff)
	_, _ = svc.ReleaseSpace(v.ID)
	b, err := svc.CreateBooking(CreateBookingRequest{
		ManufacturerID: "M1", ManufacturerName: "Yiwu", City: "Yiwu",
		VoyageID: v.ID, CargoType: domain.CargoPVComponent, ContainerCount: 1,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, dt := range domain.RequiredDocuments {
		_, _ = svc.AttachDocument(b.ID, dt, "i", "c")
	}
	_, _ = svc.DistributeDocuments(b.ID)
	if _, err := svc.ConfirmBooking(b.ID); err != nil {
		t.Fatalf("confirm 1: %v", err)
	}
	if _, err := svc.ConfirmBooking(b.ID); err != nil {
		t.Fatalf("confirm 2 (idempotent): %v", err)
	}
	if _, err := svc.LockSpace(b.ID); err != nil {
		t.Fatalf("lock 1: %v", err)
	}
	if _, err := svc.LockSpace(b.ID); err != nil {
		t.Fatalf("lock 2 (idempotent): %v", err)
	}
}

func TestReassignNoNextVoyageRejects(t *testing.T) {
	clock := testClock()
	svc, _ := newService(clock)
	sailing, cutoff := scheduleTimes()
	v := mustVoyage(t, svc, "001W", 2, 0, sailing, cutoff)
	_, _ = svc.ReleaseSpace(v.ID)
	b := fullBooking(t, svc, clock, v.ID, "", "Yiwu")
	if _, err := svc.Reassign(b.ID, "no recovery voyage"); err == nil {
		t.Fatal("expected error when no next voyage exists")
	}
	orig, _ := svc.GetBooking(b.ID)
	if orig.Status != domain.BookingRejected {
		t.Fatalf("status = %s, want rejected", orig.Status)
	}
}
