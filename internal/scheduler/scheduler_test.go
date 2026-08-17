package scheduler

import (
	"testing"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
	"github.com/haijie/shipping-dispatch/internal/service"
	"github.com/haijie/shipping-dispatch/internal/store"
)

type fakeClock struct{ t time.Time }

func (f *fakeClock) Now() time.Time          { return f.t }
func (f *fakeClock) Advance(d time.Duration) { f.t = f.t.Add(d) }

func newSvc(clock *fakeClock) *service.Service {
	return service.New(store.NewMemory(clock), clock)
}

func TestSchedulerTickTriggersRecovery(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)}
	svc := newSvc(clock)
	sailing := time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC)
	cutoff := time.Date(2026, 8, 19, 18, 0, 0, 0, time.UTC)
	v1, _ := svc.CreateVoyage(service.CreateVoyageRequest{
		VesselName: "Burj Dubai", VesselCode: "HJD", VoyageNumber: "001W",
		SailingAt: sailing, CutoffAt: cutoff, Capacity: 2,
	})
	_, _ = svc.CreateVoyage(service.CreateVoyageRequest{
		VesselName: "Burj Dubai", VesselCode: "HJD", VoyageNumber: "002W",
		SailingAt: sailing.Add(48 * time.Hour), CutoffAt: cutoff.Add(48 * time.Hour), Capacity: 2,
	})
	_, _ = svc.ReleaseSpace(v1.ID)
	b, err := svc.CreateBooking(service.CreateBookingRequest{
		ManufacturerID: "M1", ManufacturerName: "Yiwu", City: "Yiwu",
		VoyageID: v1.ID, CargoType: domain.CargoEnergyStorage, ContainerCount: 1,
	})
	if err != nil {
		t.Fatalf("create booking: %v", err)
	}

	sched := New(svc, clock, 10*time.Millisecond)
	sched.Start()
	// Advance past the 40-minute confirmation window.
	clock.Advance(41 * time.Minute)
	// Drive a manual tick for determinism.
	recovered := sched.Tick()
	if len(recovered) != 1 {
		t.Fatalf("expected 1 recovered, got %d", len(recovered))
	}
	sched.Stop()

	orig, _ := svc.GetBooking(b.ID)
	if orig.Status != domain.BookingReassigned {
		t.Fatalf("status = %s, want reassigned", orig.Status)
	}
}

func TestSchedulerStartStopNoDeadlock(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)}
	svc := newSvc(clock)
	sched := New(svc, clock, 5*time.Millisecond)
	sched.Start()
	// Let a couple of ticks happen.
	time.Sleep(20 * time.Millisecond)
	sched.Stop()
	// Stopping twice should be safe.
	sched.Stop()
	if r := sched.Recovered(); r == nil {
		t.Fatal("recovered should not be nil")
	}
}
