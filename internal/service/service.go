package service

import (
	"fmt"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
	"github.com/haijie/shipping-dispatch/internal/store"
)

// Business lead-times and thresholds derived from the operating rules.
const (
	ConfirmationWindow = 40 * time.Minute // ops must confirm after space release
	LockLeadTime       = 36 * time.Hour   // forwarder locks before cutoff
	PortLeadTime       = 24 * time.Hour   // terminal entry before sailing
	CustomsLeadTime    = 6 * time.Hour    // arrival report before cutoff
	StandbyThreshold   = 0.90             // 90% load rate releases standby
	TempMinCelsius     = 18.0             // thermal cabinet lower bound
	TempMaxCelsius     = 25.0             // thermal cabinet upper bound
)

// CreateVoyageRequest is the input for scheduling a new voyage.
type CreateVoyageRequest struct {
	VesselName      string
	VesselCode      string
	VoyageNumber    string
	SailingAt       time.Time
	CutoffAt        time.Time
	Capacity        int
	StandbyCapacity int
}

// CreateBookingRequest is the input for a manufacturer booking.
type CreateBookingRequest struct {
	ManufacturerID   string
	ManufacturerName string
	City             string
	VoyageID         string
	BayID            string // optional; empty means any available bay
	CargoType        domain.CargoType
	DGClass          string
	TempMin          float64
	TempMax          float64
	WeightKg         float64
	ContainerCount   int
}

// Service is the application layer. It orchestrates domain state, enforces
// business rules, records audit events and delegates persistence to the store.
// It is safe for concurrent use because every mutating path ends in a store
// call guarded by the store mutex.
type Service struct {
	store *store.Store
	clock domain.Clock
}

// New constructs a service.
func New(s *store.Store, clock domain.Clock) *Service {
	return &Service{store: s, clock: clock}
}

// now returns the current logical time.
func (svc *Service) now() time.Time { return svc.clock.Now() }

// CreateVoyage schedules a new voyage.
func (svc *Service) CreateVoyage(req CreateVoyageRequest) (*domain.Voyage, error) {
	if req.Capacity <= 0 {
		return nil, fmt.Errorf("capacity must be positive")
	}
	if !req.SailingAt.After(req.CutoffAt) {
		return nil, fmt.Errorf("sailing must be after cutoff")
	}
	id := svc.store.NextVoyageID()
	v := domain.NewVoyage(id, req.VesselName, req.VesselCode, req.VoyageNumber, req.SailingAt, req.CutoffAt, req.Capacity)
	v.StandbyCapacity = req.StandbyCapacity
	if err := svc.store.SaveVoyage(v); err != nil {
		return nil, err
	}
	return v, nil
}

// ReleaseSpace records the shipping company's space-release notice and starts
// the 40-minute confirmation window for every pending booking on the voyage.
func (svc *Service) ReleaseSpace(voyageID string) (*domain.Voyage, error) {
	v, ok := svc.store.GetVoyage(voyageID)
	if !ok {
		return nil, fmt.Errorf("voyage %s not found", voyageID)
	}
	now := svc.now()
	if err := v.ReleaseSpace(now); err != nil {
		return nil, err
	}
	if err := svc.store.SaveVoyage(v); err != nil {
		return nil, err
	}
	// Start the confirmation clock for pending bookings.
	for _, b := range svc.store.ListActiveBookingsByVoyage(voyageID) {
		if b.Status == domain.BookingRequested && b.ConfirmationDeadline.IsZero() {
			b.ConfirmationDeadline = now.Add(ConfirmationWindow)
			_ = svc.store.SaveBooking(b)
		}
	}
	svc.event(domain.EventSpaceReleased, "", voyageID, "space release notice issued")
	return v, nil
}

// CreateBooking registers a manufacturer's request for capacity. If the voyage
// is already released the 40-minute confirmation window starts immediately.
func (svc *Service) CreateBooking(req CreateBookingRequest) (*domain.Booking, error) {
	v, ok := svc.store.GetVoyage(req.VoyageID)
	if !ok {
		return nil, fmt.Errorf("voyage %s not found", req.VoyageID)
	}
	if req.BayID != "" {
		if _, exists := v.Bays[req.BayID]; !exists {
			return nil, fmt.Errorf("bay %s not found on voyage %s", req.BayID, req.VoyageID)
		}
	}
	if req.ContainerCount <= 0 {
		return nil, fmt.Errorf("container count must be positive")
	}
	tempMin, tempMax := req.TempMin, req.TempMax
	if tempMin == 0 && tempMax == 0 {
		tempMin, tempMax = TempMinCelsius, TempMaxCelsius
	}
	cargo := domain.Cargo{
		Type:           req.CargoType,
		DGClass:        req.DGClass,
		TempMinCelsius: tempMin,
		TempMaxCelsius: tempMax,
		WeightKg:       req.WeightKg,
		ContainerCount: req.ContainerCount,
	}
	mfg := domain.Manufacturer{ID: req.ManufacturerID, Name: req.ManufacturerName, City: req.City}
	now := svc.now()
	id := svc.store.NextBookingID()
	b := domain.NewBooking(id, mfg, req.VoyageID, req.BayID, cargo, now, ConfirmationWindow)
	if v.Status == domain.VoyageReleased && v.ReleasedAt != nil {
		b.ConfirmationDeadline = v.ReleasedAt.Add(ConfirmationWindow)
	}
	if err := svc.store.SaveBooking(b); err != nil {
		return nil, err
	}
	wf := domain.NewWorkflow(b.ID, v.ID, v.SailingAt, v.CutoffAt)
	if err := svc.store.SaveWorkflow(wf); err != nil {
		return nil, err
	}
	svc.event(domain.EventBookingCreated, b.ID, v.ID, fmt.Sprintf("booking by %s for %d %s containers", mfg.Name, cargo.ContainerCount, cargo.Type))
	return b, nil
}

// AttachDocument attaches a single document artefact to a booking.
func (svc *Service) AttachDocument(bookingID string, docType domain.DocumentType, issuer, content string) (*domain.Booking, error) {
	b, ok := svc.store.GetBooking(bookingID)
	if !ok {
		return nil, fmt.Errorf("booking %s not found", bookingID)
	}
	b.Documents[docType] = domain.Document{Type: docType, Issuer: issuer, Content: content, Present: true}
	if err := svc.store.SaveBooking(b); err != nil {
		return nil, err
	}
	svc.event(domain.EventDocumentsAttached, b.ID, b.VoyageID, fmt.Sprintf("attached %s from %s", docType, issuer))
	return b, nil
}

// DistributeDocuments circulates the full document pack to the freight
// forwarder, terminal and customs broker. All three documents must be present.
func (svc *Service) DistributeDocuments(bookingID string) (*domain.Booking, error) {
	b, ok := svc.store.GetBooking(bookingID)
	if !ok {
		return nil, fmt.Errorf("booking %s not found", bookingID)
	}
	if !b.HasAllDocuments() {
		return nil, fmt.Errorf("cannot distribute: missing documents %v", b.MissingDocuments())
	}
	if b.IsDistributed() {
		return b, nil // idempotent
	}
	now := svc.now()
	b.DistributedAt = &now
	b.DistributedTo = append([]domain.DistributionParty(nil), domain.AllDistributionParties...)
	if err := svc.store.SaveBooking(b); err != nil {
		return nil, err
	}
	svc.event(domain.EventDocumentsDistributed, b.ID, b.VoyageID, "circulated to forwarder, terminal, customs broker")
	return b, nil
}

// ConfirmBooking is the operations specialist's confirmation within the
// 40-minute window. Requires complete, distributed documents.
func (svc *Service) ConfirmBooking(bookingID string) (*domain.Booking, error) {
	b, ok := svc.store.GetBooking(bookingID)
	if !ok {
		return nil, fmt.Errorf("booking %s not found", bookingID)
	}
	if b.Status == domain.BookingConfirmed || b.Status == domain.BookingLocked {
		return b, nil // idempotent
	}
	now := svc.now()
	if err := b.Confirm(now); err != nil {
		return nil, err
	}
	if err := svc.store.SaveBooking(b); err != nil {
		return nil, err
	}
	if b.ReassignedFromID != "" {
		svc.releaseFrozenQuota(b.ReassignedFromID)
	}
	svc.event(domain.EventBookingConfirmed, b.ID, b.VoyageID, "ops confirmed within window")
	return b, nil
}

// LockSpace is the freight forwarder securing a bay. This is the concurrency
// boundary: the first caller wins a contested bay; losers are frozen and
// reassigned. On success the booking stage of the workflow completes.
func (svc *Service) LockSpace(bookingID string) (*domain.Booking, error) {
	b, ok := svc.store.GetBooking(bookingID)
	if !ok {
		return nil, fmt.Errorf("booking %s not found", bookingID)
	}
	if b.Status == domain.BookingLocked {
		return b, nil // idempotent
	}
	if b.Status != domain.BookingConfirmed {
		return nil, fmt.Errorf("booking %s must be confirmed before locking: %s", bookingID, b.Status)
	}
	now := svc.now()
	v, ok := svc.store.GetVoyage(b.VoyageID)
	if !ok {
		return nil, fmt.Errorf("voyage %s not found", b.VoyageID)
	}

	// Enforce the 36-hour lock lead-time relative to cutoff.
	bookingDeadline := v.CutoffAt.Add(-LockLeadTime)
	if now.After(bookingDeadline) && !v.CutoffAt.IsZero() {
		return svc.handleStageFailure(b, domain.StageBooking, fmt.Sprintf("lock attempted after %s deadline", bookingDeadline.Format(time.RFC3339)))
	}

	lockedBy := "forwarder"
	var won bool
	var lockedBayID string
	if b.BayID != "" {
		won, _ = svc.store.LockBay(b.VoyageID, b.BayID, b.ID, lockedBy, now)
		lockedBayID = b.BayID
	} else {
		var err error
		lockedBayID, won, err = svc.store.LockAvailableBay(b.VoyageID, b.ID, lockedBy, now)
		if err != nil {
			return nil, err
		}
	}

	if !won {
		// Lost the bay contest: freeze and reassign.
		svc.event(domain.EventBayContested, b.ID, b.VoyageID, fmt.Sprintf("bay %s already held; freezing", lockedBayID))
		return svc.reassignBooking(b, "bay contest lost")
	}

	b.BayID = lockedBayID
	if err := b.Lock(now); err != nil {
		return nil, err
	}
	if err := svc.store.SaveBooking(b); err != nil {
		return nil, err
	}
	svc.event(domain.EventSpaceLocked, b.ID, b.VoyageID, fmt.Sprintf("locked bay %s", lockedBayID))

	// Complete the booking stage of the workflow.
	if wf, ok := svc.store.GetWorkflow(b.ID); ok {
		_ = wf.StartStage(domain.StageBooking, lockedBy, now)
		_ = wf.CompleteStage(domain.StageBooking, "space locked", now)
		_ = svc.store.SaveWorkflow(wf)
		svc.event(domain.EventStageCompleted, b.ID, b.VoyageID, "booking stage complete")
	}
	return b, nil
}

// DispatchEmptyContainers is the terminal dispatching empty containers (提箱).
func (svc *Service) DispatchEmptyContainers(bookingID string) (*domain.Booking, error) {
	return svc.completeStage(bookingID, domain.StagePickup, "terminal", "empty containers dispatched")
}

// EnterPort is the terminal completing loaded-container entry (集港).
func (svc *Service) EnterPort(bookingID string) (*domain.Booking, error) {
	return svc.completeStage(bookingID, domain.StagePortCollection, "terminal", "loaded containers entered port")
}

// SubmitArrivalReport is the customs broker filing the electronic arrival
// report (报关) at least 6 hours before cutoff.
func (svc *Service) SubmitArrivalReport(bookingID string) (*domain.Booking, error) {
	return svc.completeStage(bookingID, domain.StageCustoms, "customs_broker", "electronic arrival report filed")
}

// LoadCargo is the ship company loading the cargo (装船). Thermal cargo must
// have a clean temperature record.
func (svc *Service) LoadCargo(bookingID string) (*domain.Booking, error) {
	b, ok := svc.store.GetBooking(bookingID)
	if !ok {
		return nil, fmt.Errorf("booking %s not found", bookingID)
	}
	if b.Cargo.IsThermalSensitive() && b.HasTempViolation() {
		return svc.handleStageFailure(b, domain.StageLoading, "temperature violation blocks loading")
	}
	return svc.completeStage(bookingID, domain.StageLoading, "ship_company", "cargo loaded")
}

func (svc *Service) completeStage(bookingID string, stage domain.Stage, actor, note string) (*domain.Booking, error) {
	b, ok := svc.store.GetBooking(bookingID)
	if !ok {
		return nil, fmt.Errorf("booking %s not found", bookingID)
	}
	if b.Status != domain.BookingLocked {
		return nil, fmt.Errorf("booking %s not locked: %s", bookingID, b.Status)
	}
	wf, ok := svc.store.GetWorkflow(bookingID)
	if !ok {
		return nil, fmt.Errorf("workflow for booking %s not found", bookingID)
	}
	now := svc.now()
	if timedOut, ok := wf.TimedOutStage(now); ok {
		return svc.handleStageFailure(b, timedOut, fmt.Sprintf("stage %s deadline passed", timedOut))
	}
	if err := wf.StartStage(stage, actor, now); err != nil {
		return nil, err
	}
	if err := wf.CompleteStage(stage, note, now); err != nil {
		return nil, err
	}
	if err := svc.store.SaveWorkflow(wf); err != nil {
		return nil, err
	}
	svc.event(domain.EventStageCompleted, b.ID, b.VoyageID, fmt.Sprintf("%s: %s", stage, note))
	return b, nil
}

// ReleaseStandby opens the候补 (standby) capacity when the actual load rate
// reaches the 90% threshold. Returns the number of standby bays opened.
func (svc *Service) ReleaseStandby(voyageID string) (int, error) {
	v, ok := svc.store.GetVoyage(voyageID)
	if !ok {
		return 0, fmt.Errorf("voyage %s not found", voyageID)
	}
	n, err := v.ReleaseStandby(StandbyThreshold)
	if err != nil {
		return 0, err
	}
	if err := svc.store.SaveVoyage(v); err != nil {
		return 0, err
	}
	if n > 0 {
		svc.event(domain.EventStandbyReleased, "", voyageID, fmt.Sprintf("released %d standby bays at load rate %.0f%%", n, v.LoadRate()*100))
	}
	return n, nil
}

// RecordStorageTemp records a thermal-cabinet temperature sample. Out-of-range
// readings for thermal cargo are logged as violations.
func (svc *Service) RecordStorageTemp(bookingID string, celsius float64) (*domain.Booking, error) {
	b, ok := svc.store.GetBooking(bookingID)
	if !ok {
		return nil, fmt.Errorf("booking %s not found", bookingID)
	}
	now := svc.now()
	r := b.AddTempReading(now, celsius, TempMinCelsius, TempMaxCelsius)
	if err := svc.store.SaveBooking(b); err != nil {
		return nil, err
	}
	if !r.InRange && b.Cargo.IsThermalSensitive() {
		svc.event(domain.EventTempViolation, b.ID, b.VoyageID, fmt.Sprintf("storage temp %.1f°C outside [%.0f, %.0f]", celsius, TempMinCelsius, TempMaxCelsius))
	}
	return b, nil
}

// SailVoyage marks the voyage as sailed once all active bookings are loaded.
func (svc *Service) SailVoyage(voyageID string) (*domain.Voyage, error) {
	v, ok := svc.store.GetVoyage(voyageID)
	if !ok {
		return nil, fmt.Errorf("voyage %s not found", voyageID)
	}
	for _, b := range svc.store.ListActiveBookingsByVoyage(voyageID) {
		if b.Status == domain.BookingLocked {
			wf, ok := svc.store.GetWorkflow(b.ID)
			if !ok || !wf.IsComplete() {
				return nil, fmt.Errorf("booking %s workflow incomplete", b.ID)
			}
		}
	}
	if err := v.MarkSailed(); err != nil {
		return nil, err
	}
	if err := svc.store.SaveVoyage(v); err != nil {
		return nil, err
	}
	svc.event(domain.EventVoyageSailed, "", voyageID, "voyage departed")
	return v, nil
}

// ScanTimeouts is invoked by the scheduler. It detects bookings whose
// confirmation window or any workflow stage deadline has passed and triggers
// recovery for each.
func (svc *Service) ScanTimeouts(now time.Time) []string {
	var recovered []string
	for _, b := range svc.store.ListBookings() {
		switch b.Status {
		case domain.BookingRequested:
			if !b.ConfirmationDeadline.IsZero() && now.After(b.ConfirmationDeadline) {
				if _, err := svc.reassignBooking(b, "confirmation timeout"); err == nil {
					recovered = append(recovered, b.ID)
				}
			}
		case domain.BookingLocked:
			if wf, ok := svc.store.GetWorkflow(b.ID); ok {
				if stage, timedOut := wf.TimedOutStage(now); timedOut {
					if _, err := svc.reassignBooking(b, fmt.Sprintf("stage %s timeout", stage)); err == nil {
						recovered = append(recovered, b.ID)
					}
				}
			}
		}
	}
	return recovered
}

// GetVoyage returns a voyage by ID.
func (svc *Service) GetVoyage(id string) (*domain.Voyage, bool) { return svc.store.GetVoyage(id) }

// ListVoyages returns all voyages.
func (svc *Service) ListVoyages() []*domain.Voyage { return svc.store.ListVoyages() }

// GetBooking returns a booking by ID.
func (svc *Service) GetBooking(id string) (*domain.Booking, bool) { return svc.store.GetBooking(id) }

// ListBookings returns all bookings.
func (svc *Service) ListBookings() []*domain.Booking { return svc.store.ListBookings() }

// GetWorkflow returns the workflow for a booking.
func (svc *Service) GetWorkflow(bookingID string) (*domain.Workflow, bool) {
	return svc.store.GetWorkflow(bookingID)
}

// ListEvents returns the audit log.
func (svc *Service) ListEvents() []*domain.Event { return svc.store.ListEvents() }

func (svc *Service) event(t domain.EventType, bookingID, voyageID, detail string) {
	e := domain.NewEvent(t, bookingID, voyageID, svc.now(), detail)
	_ = svc.store.AppendEvent(e)
}
