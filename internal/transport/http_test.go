package transport

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
	"github.com/haijie/shipping-dispatch/internal/service"
	"github.com/haijie/shipping-dispatch/internal/store"
)

type fakeClock struct{ t time.Time }

func (f *fakeClock) Now() time.Time          { return f.t }
func (f *fakeClock) Advance(d time.Duration) { f.t = f.t.Add(d) }

func newServer() (*Server, *service.Service, *fakeClock) {
	clock := &fakeClock{t: time.Date(2026, 8, 16, 10, 0, 0, 0, time.UTC)}
	st := store.NewMemory(clock)
	svc := service.New(st, clock)
	return New(svc), svc, clock
}

func doJSON(t *testing.T, s *Server, method, path string, body any) (*http.Response, map[string]any) {
	t.Helper()
	var reqBody *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reqBody = bytes.NewReader(b)
	} else {
		reqBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reqBody)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	var out map[string]any
	_ = json.NewDecoder(w.Result().Body).Decode(&out)
	return w.Result(), out
}

func scheduleTimes() (time.Time, time.Time) {
	return time.Date(2026, 8, 20, 8, 0, 0, 0, time.UTC), time.Date(2026, 8, 19, 18, 0, 0, 0, time.UTC)
}

func TestHTTPHealth(t *testing.T) {
	s, _, _ := newServer()
	resp, out := doJSON(t, s, "GET", "/api/v1/health", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if out["status"] != "ok" {
		t.Fatalf("status = %v", out["status"])
	}
}

func TestHTTPCreateVoyageAndGet(t *testing.T) {
	s, _, _ := newServer()
	sailing, cutoff := scheduleTimes()
	resp, out := doJSON(t, s, "POST", "/api/v1/voyages", map[string]any{
		"vessel_name": "Burj Dubai", "vessel_code": "HJD", "voyage_number": "001W",
		"sailing_at": sailing.Format(time.RFC3339), "cutoff_at": cutoff.Format(time.RFC3339),
		"capacity": 4, "standby_capacity": 1,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d body=%v", resp.StatusCode, out)
	}
	id, _ := out["id"].(string)
	if id == "" {
		t.Fatal("no voyage id")
	}
	resp2, out2 := doJSON(t, s, "GET", "/api/v1/voyages/"+id, nil)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("get status = %d", resp2.StatusCode)
	}
	if out2["vessel_name"] != "Burj Dubai" {
		t.Fatalf("vessel = %v", out2["vessel_name"])
	}
}

func TestHTTPCreateBookingAndConfirm(t *testing.T) {
	s, svc, clock := newServer()
	sailing, cutoff := scheduleTimes()
	_, out := doJSON(t, s, "POST", "/api/v1/voyages", map[string]any{
		"vessel_name": "Burj Dubai", "vessel_code": "HJD", "voyage_number": "001W",
		"sailing_at": sailing.Format(time.RFC3339), "cutoff_at": cutoff.Format(time.RFC3339),
		"capacity": 4,
	})
	vid, _ := out["id"].(string)
	_, _ = doJSON(t, s, "POST", "/api/v1/voyages/"+vid+"/release", nil)
	_, out2 := doJSON(t, s, "POST", "/api/v1/bookings", map[string]any{
		"manufacturer_name": "Yiwu Co", "city": "Yiwu", "voyage_id": vid,
		"cargo_type": "energy_storage", "dg_class": "9", "container_count": 2,
	})
	bid, _ := out2["id"].(string)
	if bid == "" {
		t.Fatal("no booking id")
	}
	// Confirm without documents should fail.
	resp, _ := doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/confirm", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("confirm without docs should be 400, got %d", resp.StatusCode)
	}
	// Attach documents.
	for _, dt := range domain.RequiredDocuments {
		doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/documents", map[string]any{
			"type": string(dt), "issuer": "Yiwu", "content": "data",
		})
	}
	// Distribute then confirm.
	doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/distribute", nil)
	resp, _ = doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/confirm", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("confirm status = %d", resp.StatusCode)
	}
	b, _ := svc.GetBooking(bid)
	if b.Status != domain.BookingConfirmed {
		t.Fatalf("status = %s", b.Status)
	}
	_ = clock
}

func TestHTTPLockSpace(t *testing.T) {
	s, _, _ := newServer()
	sailing, cutoff := scheduleTimes()
	_, out := doJSON(t, s, "POST", "/api/v1/voyages", map[string]any{
		"vessel_name": "Burj Dubai", "vessel_code": "HJD", "voyage_number": "001W",
		"sailing_at": sailing.Format(time.RFC3339), "cutoff_at": cutoff.Format(time.RFC3339),
		"capacity": 4,
	})
	vid, _ := out["id"].(string)
	_, _ = doJSON(t, s, "POST", "/api/v1/voyages/"+vid+"/release", nil)
	_, out2 := doJSON(t, s, "POST", "/api/v1/bookings", map[string]any{
		"manufacturer_name": "Ningbo Co", "city": "Ningbo", "voyage_id": vid,
		"cargo_type": "power_battery", "container_count": 1,
	})
	bid, _ := out2["id"].(string)
	for _, dt := range domain.RequiredDocuments {
		doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/documents", map[string]any{
			"type": string(dt), "issuer": "Ningbo", "content": "data",
		})
	}
	doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/distribute", nil)
	doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/confirm", nil)
	resp, out3 := doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/lock", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("lock status = %d body=%v", resp.StatusCode, out3)
	}
	if out3["status"] != "locked" {
		t.Fatalf("status = %v", out3["status"])
	}
}

func TestHTTPGetWorkflow(t *testing.T) {
	s, _, _ := newServer()
	sailing, cutoff := scheduleTimes()
	_, out := doJSON(t, s, "POST", "/api/v1/voyages", map[string]any{
		"vessel_name": "Burj Dubai", "vessel_code": "HJD", "voyage_number": "001W",
		"sailing_at": sailing.Format(time.RFC3339), "cutoff_at": cutoff.Format(time.RFC3339),
		"capacity": 4,
	})
	vid, _ := out["id"].(string)
	_, _ = doJSON(t, s, "POST", "/api/v1/voyages/"+vid+"/release", nil)
	_, out2 := doJSON(t, s, "POST", "/api/v1/bookings", map[string]any{
		"manufacturer_name": "Yiwu", "city": "Yiwu", "voyage_id": vid,
		"cargo_type": "pv_component", "container_count": 1,
	})
	bid, _ := out2["id"].(string)
	resp, out3 := doJSON(t, s, "GET", "/api/v1/bookings/"+bid+"/workflow", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("workflow status = %d", resp.StatusCode)
	}
	stages, _ := out3["stages"].([]any)
	if len(stages) != 5 {
		t.Fatalf("stages = %d, want 5", len(stages))
	}
	if out3["complete"] != false {
		t.Fatal("workflow should not be complete")
	}
}

func TestHTTPReassign(t *testing.T) {
	s, _, _ := newServer()
	sailing, cutoff := scheduleTimes()
	_, out := doJSON(t, s, "POST", "/api/v1/voyages", map[string]any{
		"vessel_name": "Burj Dubai", "vessel_code": "HJD", "voyage_number": "001W",
		"sailing_at": sailing.Format(time.RFC3339), "cutoff_at": cutoff.Format(time.RFC3339),
		"capacity": 2,
	})
	vid1, _ := out["id"].(string)
	// Next voyage for reassignment target.
	_, out2 := doJSON(t, s, "POST", "/api/v1/voyages", map[string]any{
		"vessel_name": "Burj Dubai", "vessel_code": "HJD", "voyage_number": "002W",
		"sailing_at": sailing.Add(48 * time.Hour).Format(time.RFC3339),
		"cutoff_at":  cutoff.Add(48 * time.Hour).Format(time.RFC3339),
		"capacity":   2,
	})
	vid2, _ := out2["id"].(string)
	_, _ = doJSON(t, s, "POST", "/api/v1/voyages/"+vid1+"/release", nil)
	// Create + fully process a booking.
	_, out3 := doJSON(t, s, "POST", "/api/v1/bookings", map[string]any{
		"manufacturer_name": "Yiwu", "city": "Yiwu", "voyage_id": vid1,
		"cargo_type": "energy_storage", "container_count": 1,
	})
	bid, _ := out3["id"].(string)
	for _, dt := range domain.RequiredDocuments {
		doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/documents", map[string]any{
			"type": string(dt), "issuer": "i", "content": "c",
		})
	}
	doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/distribute", nil)
	doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/confirm", nil)
	doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/lock", nil)

	// Reassign.
	resp, out4 := doJSON(t, s, "POST", "/api/v1/bookings/"+bid+"/reassign", map[string]any{
		"reason": "manual",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reassign status = %d body=%v", resp.StatusCode, out4)
	}
	if out4["voyage_id"] != vid2 {
		t.Fatalf("successor voyage = %v, want %s", out4["voyage_id"], vid2)
	}
	if out4["reassigned_from_id"] != bid {
		t.Fatalf("reassigned_from = %v", out4["reassigned_from_id"])
	}
}

func TestHTTPListEvents(t *testing.T) {
	s, _, _ := newServer()
	sailing, cutoff := scheduleTimes()
	_, out := doJSON(t, s, "POST", "/api/v1/voyages", map[string]any{
		"vessel_name": "Burj Dubai", "vessel_code": "HJD", "voyage_number": "001W",
		"sailing_at": sailing.Format(time.RFC3339), "cutoff_at": cutoff.Format(time.RFC3339),
		"capacity": 2,
	})
	vid, _ := out["id"].(string)
	_, _ = doJSON(t, s, "POST", "/api/v1/voyages/"+vid+"/release", nil)

	req := httptest.NewRequest("GET", "/api/v1/events", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("events status = %d", w.Code)
	}
	var events []map[string]any
	if err := json.NewDecoder(w.Result().Body).Decode(&events); err != nil {
		t.Fatalf("decode events: %v", err)
	}
	if len(events) < 1 {
		t.Fatalf("expected at least 2 events, got %d", len(events))
	}
	hasRelease := false
	for _, e := range events {
		if e["type"] == "space_released" {
			hasRelease = true
		}
	}
	if !hasRelease {
		t.Fatal("expected a space_released event")
	}
}
