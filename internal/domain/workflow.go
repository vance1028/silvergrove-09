package domain

import (
	"fmt"
	"time"
)

// Stage enumerates the five parallel tracks: booking, pickup, port
// collection, customs and loading.
type Stage string

const (
	StageBooking        Stage = "booking"         // 订舱
	StagePickup         Stage = "pickup"          // 提箱
	StagePortCollection Stage = "port_collection" // 集港
	StageCustoms        Stage = "customs"         // 报关
	StageLoading        Stage = "loading"         // 装船
)

// StageOrder defines the canonical order for sequencing checks.
var StageOrder = []Stage{StageBooking, StagePickup, StagePortCollection, StageCustoms, StageLoading}

// StageStatus is the lifecycle state of a single workflow stage.
type StageStatus string

const (
	StagePending    StageStatus = "pending"
	StageInProgress StageStatus = "in_progress"
	StageCompleted  StageStatus = "completed"
	StageFailed     StageStatus = "failed"
)

// StageState captures the progress and deadline of one track.
type StageState struct {
	Stage       Stage
	Status      StageStatus
	Deadline    time.Time
	StartedAt   *time.Time
	CompletedAt *time.Time
	Actor       string
	Note        string
}

// Workflow is the orchestration record for the five tracks of one booking.
// Stages are advanced by different roles and may run in parallel, but each
// must clear its business deadline before the cargo can sail.
type Workflow struct {
	BookingID string
	VoyageID  string
	Stages    map[Stage]*StageState
}

// WorkflowDeadlines translates the business lead-times into absolute cut-offs
// derived from the voyage schedule.
type WorkflowDeadlines struct {
	Booking time.Time // cutoff - 36h (freight forwarder locks space)
	Pickup  time.Time // before port collection
	Port    time.Time // sailing - 24h (terminal entry)
	Customs time.Time // cutoff - 6h (arrival report)
	Loading time.Time // cutoff
}

// ComputeDeadlines derives the per-stage deadlines from the voyage schedule.
func ComputeDeadlines(sailingAt, cutoffAt time.Time) WorkflowDeadlines {
	return WorkflowDeadlines{
		Booking: cutoffAt.Add(-36 * time.Hour),
		Pickup:  sailingAt.Add(-24 * time.Hour),
		Port:    sailingAt.Add(-24 * time.Hour),
		Customs: cutoffAt.Add(-6 * time.Hour),
		Loading: cutoffAt,
	}
}

// NewWorkflow builds the five-stage workflow with computed deadlines.
func NewWorkflow(bookingID, voyageID string, sailingAt, cutoffAt time.Time) *Workflow {
	dl := ComputeDeadlines(sailingAt, cutoffAt)
	w := &Workflow{
		BookingID: bookingID,
		VoyageID:  voyageID,
		Stages:    make(map[Stage]*StageState),
	}
	for _, s := range StageOrder {
		st := &StageState{Stage: s, Status: StagePending}
		switch s {
		case StageBooking:
			st.Deadline = dl.Booking
		case StagePickup:
			st.Deadline = dl.Pickup
		case StagePortCollection:
			st.Deadline = dl.Port
		case StageCustoms:
			st.Deadline = dl.Customs
		case StageLoading:
			st.Deadline = dl.Loading
		}
		w.Stages[s] = st
	}
	return w
}

// StartStage moves a stage to in-progress. It is idempotent for completed
// stages.
func (w *Workflow) StartStage(s Stage, actor string, now time.Time) error {
	st, ok := w.Stages[s]
	if !ok {
		return fmt.Errorf("unknown stage %s", s)
	}
	if st.Status == StageCompleted {
		return nil
	}
	if st.Status == StageFailed {
		return fmt.Errorf("stage %s already failed", s)
	}
	st.Status = StageInProgress
	st.Actor = actor
	t := now
	st.StartedAt = &t
	return nil
}

// CompleteStage moves a stage to completed. Idempotent on re-completion.
func (w *Workflow) CompleteStage(s Stage, note string, now time.Time) error {
	st, ok := w.Stages[s]
	if !ok {
		return fmt.Errorf("unknown stage %s", s)
	}
	if st.Status == StageCompleted {
		return nil
	}
	if st.Status != StageInProgress {
		return fmt.Errorf("stage %s not in progress: %s", s, st.Status)
	}
	st.Status = StageCompleted
	t := now
	st.CompletedAt = &t
	st.Note = note
	return nil
}

// FailStage marks a stage as failed with a reason.
func (w *Workflow) FailStage(s Stage, reason string) error {
	st, ok := w.Stages[s]
	if !ok {
		return fmt.Errorf("unknown stage %s", s)
	}
	st.Status = StageFailed
	st.Note = reason
	return nil
}

// IsComplete reports whether every stage has completed.
func (w *Workflow) IsComplete() bool {
	for _, s := range StageOrder {
		st := w.Stages[s]
		if st == nil || st.Status != StageCompleted {
			return false
		}
	}
	return true
}

// TimedOutStage returns the first incomplete stage whose deadline has passed.
func (w *Workflow) TimedOutStage(now time.Time) (Stage, bool) {
	for _, s := range StageOrder {
		st := w.Stages[s]
		if st == nil {
			continue
		}
		if st.Status == StageCompleted || st.Status == StageFailed {
			continue
		}
		if !st.Deadline.IsZero() && now.After(st.Deadline) {
			return s, true
		}
	}
	return "", false
}

// PendingStages returns stages that are not yet completed.
func (w *Workflow) PendingStages() []Stage {
	var pending []Stage
	for _, s := range StageOrder {
		if st := w.Stages[s]; st != nil && st.Status != StageCompleted {
			pending = append(pending, s)
		}
	}
	return pending
}

// StageSnapshot is a read-only view of a single stage for API responses.
type StageSnapshot struct {
	Stage       Stage       `json:"stage"`
	Status      StageStatus `json:"status"`
	Deadline    time.Time   `json:"deadline"`
	StartedAt   *time.Time  `json:"started_at,omitempty"`
	CompletedAt *time.Time  `json:"completed_at,omitempty"`
	Actor       string      `json:"actor,omitempty"`
	Note        string      `json:"note,omitempty"`
}
