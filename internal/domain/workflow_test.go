package domain

import (
	"testing"
	"time"
)

func scheduleTimes() (time.Time, time.Time) {
	sailing := time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC)
	cutoff := time.Date(2026, 8, 19, 18, 0, 0, 0, time.UTC)
	return sailing, cutoff
}

func TestWorkflowDeadlines(t *testing.T) {
	sailing, cutoff := scheduleTimes()
	dl := ComputeDeadlines(sailing, cutoff)
	if want := cutoff.Add(-36 * time.Hour); dl.Booking != want {
		t.Fatalf("booking deadline = %v, want %v", dl.Booking, want)
	}
	if want := sailing.Add(-24 * time.Hour); dl.Port != want {
		t.Fatalf("port deadline = %v, want %v", dl.Port, want)
	}
	if want := cutoff.Add(-6 * time.Hour); dl.Customs != want {
		t.Fatalf("customs deadline = %v, want %v", dl.Customs, want)
	}
}

func TestWorkflowCompleteStage(t *testing.T) {
	sailing, cutoff := scheduleTimes()
	w := NewWorkflow("BK1", "VY1", sailing, cutoff)
	now := cutoff.Add(-48 * time.Hour)
	if err := w.StartStage(StageBooking, "forwarder", now); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := w.CompleteStage(StageBooking, "locked", now.Add(time.Minute)); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if w.Stages[StageBooking].Status != StageCompleted {
		t.Fatal("expected booking stage completed")
	}
}

func TestWorkflowIdempotentComplete(t *testing.T) {
	sailing, cutoff := scheduleTimes()
	w := NewWorkflow("BK1", "VY1", sailing, cutoff)
	now := cutoff.Add(-48 * time.Hour)
	_ = w.StartStage(StagePickup, "terminal", now)
	_ = w.CompleteStage(StagePickup, "dispatched", now)
	if err := w.CompleteStage(StagePickup, "again", now); err != nil {
		t.Fatalf("idempotent complete should not error: %v", err)
	}
}

func TestWorkflowTimeoutDetection(t *testing.T) {
	sailing, cutoff := scheduleTimes()
	w := NewWorkflow("BK1", "VY1", sailing, cutoff)
	// Booking deadline is cutoff-36h. A time after that with the stage still
	// pending must be detected as timed out.
	past := cutoff.Add(-35 * time.Hour)
	stage, ok := w.TimedOutStage(past)
	if !ok {
		t.Fatal("expected timeout on booking stage")
	}
	if stage != StageBooking {
		t.Fatalf("expected booking stage, got %s", stage)
	}
	// After completing the stage, it should no longer time out.
	_ = w.StartStage(StageBooking, "forwarder", past.Add(-time.Hour))
	_ = w.CompleteStage(StageBooking, "done", past.Add(-30*time.Minute))
	if _, ok := w.TimedOutStage(past); ok {
		t.Fatal("completed stage should not time out")
	}
}

func TestWorkflowIsComplete(t *testing.T) {
	sailing, cutoff := scheduleTimes()
	w := NewWorkflow("BK1", "VY1", sailing, cutoff)
	now := cutoff.Add(-48 * time.Hour)
	for _, s := range StageOrder {
		_ = w.StartStage(s, "actor", now)
		_ = w.CompleteStage(s, "done", now)
	}
	if !w.IsComplete() {
		t.Fatal("expected workflow complete")
	}
}

func TestWorkflowFailStage(t *testing.T) {
	sailing, cutoff := scheduleTimes()
	w := NewWorkflow("BK1", "VY1", sailing, cutoff)
	now := cutoff.Add(-48 * time.Hour)
	// Complete every stage except customs so only customs can be examined.
	for _, s := range []Stage{StageBooking, StagePickup, StagePortCollection, StageLoading} {
		_ = w.StartStage(s, "actor", now)
		_ = w.CompleteStage(s, "done", now)
	}
	if err := w.FailStage(StageCustoms, "docs rejected"); err != nil {
		t.Fatalf("fail: %v", err)
	}
	if w.Stages[StageCustoms].Status != StageFailed {
		t.Fatal("expected customs stage failed")
	}
	// A failed stage should not be reported as timed out, even past its deadline.
	if _, ok := w.TimedOutStage(cutoff.Add(-5 * time.Hour)); ok {
		t.Fatal("failed stage should not time out")
	}
}
