package domain

import "time"

// EventType enumerates the domain events recorded in the audit log.
type EventType string

const (
	EventSpaceReleased        EventType = "space_released"
	EventBookingCreated       EventType = "booking_created"
	EventDocumentsAttached    EventType = "documents_attached"
	EventDocumentsDistributed EventType = "documents_distributed"
	EventBookingConfirmed     EventType = "booking_confirmed"
	EventSpaceLocked          EventType = "space_locked"
	EventBayContested         EventType = "bay_contested"
	EventBookingFrozen        EventType = "booking_frozen"
	EventBookingReassigned    EventType = "booking_reassigned"
	EventStageStarted         EventType = "stage_started"
	EventStageCompleted       EventType = "stage_completed"
	EventStageFailed          EventType = "stage_failed"
	EventStandbyReleased      EventType = "standby_released"
	EventRecoveryTriggered    EventType = "recovery_triggered"
	EventTempViolation        EventType = "temp_violation"
	EventVoyageSailed         EventType = "voyage_sailed"
)

// Event is an immutable audit-log entry appended on every meaningful change.
type Event struct {
	ID         string    `json:"id"`
	Type       EventType `json:"type"`
	BookingID  string    `json:"booking_id,omitempty"`
	VoyageID   string    `json:"voyage_id,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
	Detail     string    `json:"detail,omitempty"`
}

// NewEvent constructs an event with the given fields.
func NewEvent(t EventType, bookingID, voyageID string, at time.Time, detail string) *Event {
	return &Event{
		Type:       t,
		BookingID:  bookingID,
		VoyageID:   voyageID,
		OccurredAt: at,
		Detail:     detail,
	}
}
