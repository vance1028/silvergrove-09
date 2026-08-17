package service

import (
	"fmt"

	"github.com/haijie/shipping-dispatch/internal/domain"
)

// handleStageFailure records a stage failure and triggers reassignment of the
// booking to the next voyage, preserving its frozen container quota.
func (svc *Service) handleStageFailure(b *domain.Booking, stage domain.Stage, reason string) (*domain.Booking, error) {
	if wf, ok := svc.store.GetWorkflow(b.ID); ok {
		_ = wf.FailStage(stage, reason)
		_ = svc.store.SaveWorkflow(wf)
		svc.event(domain.EventStageFailed, b.ID, b.VoyageID, fmt.Sprintf("%s: %s", stage, reason))
	}
	return svc.reassignBooking(b, reason)
}

// reassignBooking implements the failure-recovery path: freeze the original
// booking (preserving its container quota), find the next suitable voyage,
// create a successor booking that carries over the documents, and link the two.
// The frozen quota is retained on the original until the successor is
// confirmed on the new voyage. If no recovery voyage exists the booking is
// rejected.
func (svc *Service) reassignBooking(b *domain.Booking, reason string) (*domain.Booking, error) {
	now := svc.now()

	// Release the held bay so capacity returns to the original voyage pool.
	if b.Status == domain.BookingLocked && b.BayID != "" {
		if err := svc.store.ReleaseBay(b.VoyageID, b.BayID); err != nil {
			return nil, err
		}
	}

	// Freeze from any active state, preserving the container quota. The domain
	// Freeze() guards Confirmed/Locked; Requested is handled directly here so a
	// confirmation timeout can also preserve quota.
	switch b.Status {
	case domain.BookingConfirmed, domain.BookingLocked:
		if err := b.Freeze(); err != nil {
			return nil, err
		}
	case domain.BookingRequested:
		b.FrozenQuota = b.Cargo.ContainerCount
		b.Status = domain.BookingFrozen
	default:
		return nil, fmt.Errorf("booking %s not in a reassignable state: %s", b.ID, b.Status)
	}
	if err := svc.store.SaveBooking(b); err != nil {
		return nil, err
	}
	svc.event(domain.EventBookingFrozen, b.ID, b.VoyageID, fmt.Sprintf("frozen: %s", reason))
	svc.event(domain.EventRecoveryTriggered, b.ID, b.VoyageID, reason)

	// Find the next voyage sailing after the current one with free capacity.
	next, ok := svc.store.NextVoyageFor(b.VoyageID, now)
	if !ok {
		b.Reject()
		_ = svc.store.SaveBooking(b)
		return nil, fmt.Errorf("no next voyage available for reassignment of %s", b.ID)
	}

	// Create the successor booking, carrying over documents (present but not yet
	// distributed to the new voyage's parties).
	newID := svc.store.NextBookingID()
	nb := domain.NewBooking(newID, b.Manufacturer, next.ID, "", b.Cargo, now, ConfirmationWindow)
	nb.ReassignedFromID = b.ID
	nb.Documents = make(map[domain.DocumentType]domain.Document, len(b.Documents))
	for k, d := range b.Documents {
		nb.Documents[k] = d
	}
	if next.Status == domain.VoyageReleased && next.ReleasedAt != nil {
		nb.ConfirmationDeadline = next.ReleasedAt.Add(ConfirmationWindow)
	}
	if err := svc.store.SaveBooking(nb); err != nil {
		return nil, err
	}

	// Build the workflow for the successor on the new voyage.
	wf := domain.NewWorkflow(nb.ID, next.ID, next.SailingAt, next.CutoffAt)
	if err := svc.store.SaveWorkflow(wf); err != nil {
		return nil, err
	}

	// Link the original to its successor. The frozen quota is retained on the
	// original until the successor confirms on the new voyage.
	if err := b.MarkReassigned(nb.ID); err != nil {
		return nil, err
	}
	b.FrozenQuota = 0
	if err := svc.store.SaveBooking(b); err != nil {
		return nil, err
	}
	svc.event(domain.EventBookingReassigned, b.ID, b.VoyageID, fmt.Sprintf("reassigned to %s on voyage %s", nb.ID, next.ID))
	return nb, nil
}

// ReleaseFrozenQuota clears the preserved quota on a booking once its
// successor voyage is confirmed. Called from ConfirmBooking for reassigned
// chains.
func (svc *Service) releaseFrozenQuota(originalID string) {
	orig, ok := svc.store.GetBooking(originalID)
	if !ok {
		return
	}
	if orig.Status == domain.BookingReassigned && orig.FrozenQuota > 0 {
		orig.ReleaseFrozenQuota()
		_ = svc.store.SaveBooking(orig)
	}
}

// Reassign is the public entry point for manual or externally-triggered
// reassignment of a booking to the next voyage.
func (svc *Service) Reassign(bookingID, reason string) (*domain.Booking, error) {
	b, ok := svc.store.GetBooking(bookingID)
	if !ok {
		return nil, fmt.Errorf("booking %s not found", bookingID)
	}
	return svc.reassignBooking(b, reason)
}
