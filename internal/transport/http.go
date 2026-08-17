package transport

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/haijie/shipping-dispatch/internal/domain"
	"github.com/haijie/shipping-dispatch/internal/service"
)

// Server wires HTTP routes to the application service.
type Server struct {
	svc *service.Service
	mux *http.ServeMux
}

// New constructs a Server with all routes registered.
func New(svc *service.Service) *Server {
	s := &Server{svc: svc, mux: http.NewServeMux()}
	s.routes()
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// Handler returns the underlying handler for use with http.Server.
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /api/v1/voyages", s.listVoyages)
	m.HandleFunc("POST /api/v1/voyages", s.createVoyage)
	m.HandleFunc("GET /api/v1/voyages/{id}", s.getVoyage)
	m.HandleFunc("POST /api/v1/voyages/{id}/release", s.releaseSpace)
	m.HandleFunc("POST /api/v1/voyages/{id}/standby", s.releaseStandby)
	m.HandleFunc("POST /api/v1/voyages/{id}/sail", s.sailVoyage)

	m.HandleFunc("GET /api/v1/bookings", s.listBookings)
	m.HandleFunc("POST /api/v1/bookings", s.createBooking)
	m.HandleFunc("GET /api/v1/bookings/{id}", s.getBooking)
	m.HandleFunc("POST /api/v1/bookings/{id}/documents", s.attachDocument)
	m.HandleFunc("POST /api/v1/bookings/{id}/distribute", s.distributeDocuments)
	m.HandleFunc("POST /api/v1/bookings/{id}/confirm", s.confirmBooking)
	m.HandleFunc("POST /api/v1/bookings/{id}/lock", s.lockSpace)
	m.HandleFunc("POST /api/v1/bookings/{id}/pickup", s.dispatchContainers)
	m.HandleFunc("POST /api/v1/bookings/{id}/port", s.enterPort)
	m.HandleFunc("POST /api/v1/bookings/{id}/customs", s.submitArrivalReport)
	m.HandleFunc("POST /api/v1/bookings/{id}/load", s.loadCargo)
	m.HandleFunc("POST /api/v1/bookings/{id}/temperature", s.recordTemperature)
	m.HandleFunc("POST /api/v1/bookings/{id}/reassign", s.reassignBooking)
	m.HandleFunc("GET /api/v1/bookings/{id}/workflow", s.getWorkflow)

	m.HandleFunc("GET /api/v1/events", s.listEvents)
	m.HandleFunc("GET /api/v1/health", s.health)
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	return time.Parse(time.RFC3339, s)
}

// --- DTOs ---

type voyageDTO struct {
	ID              string     `json:"id"`
	VesselName      string     `json:"vessel_name"`
	VesselCode      string     `json:"vessel_code"`
	VoyageNumber    string     `json:"voyage_number"`
	SailingAt       time.Time  `json:"sailing_at"`
	CutoffAt        time.Time  `json:"cutoff_at"`
	Capacity        int        `json:"capacity"`
	LockedCount     int        `json:"locked_count"`
	LoadRate        float64    `json:"load_rate"`
	StandbyCapacity int        `json:"standby_capacity"`
	StandbyReleased bool       `json:"standby_released"`
	Status          string     `json:"status"`
	ReleasedAt      *time.Time `json:"released_at,omitempty"`
	AvailableBays   int        `json:"available_bays"`
}

func toVoyageDTO(v *domain.Voyage) voyageDTO {
	avail := 0
	for _, b := range v.Bays {
		if b.Status == domain.BayAvailable {
			avail++
		}
	}
	return voyageDTO{
		ID:              v.ID,
		VesselName:      v.Vessel.Name,
		VesselCode:      v.Vessel.Code,
		VoyageNumber:    v.VoyageNumber,
		SailingAt:       v.SailingAt,
		CutoffAt:        v.CutoffAt,
		Capacity:        v.Capacity,
		LockedCount:     v.LockedCount(),
		LoadRate:        v.LoadRate(),
		StandbyCapacity: v.StandbyCapacity,
		StandbyReleased: v.StandbyReleased,
		Status:          string(v.Status),
		ReleasedAt:      v.ReleasedAt,
		AvailableBays:   avail,
	}
}

type bookingDTO struct {
	ID                   string     `json:"id"`
	ManufacturerName     string     `json:"manufacturer_name"`
	City                 string     `json:"city"`
	VoyageID             string     `json:"voyage_id"`
	BayID                string     `json:"bay_id"`
	CargoType            string     `json:"cargo_type"`
	DGClass              string     `json:"dg_class"`
	ContainerCount       int        `json:"container_count"`
	Status               string     `json:"status"`
	CreatedAt            time.Time  `json:"created_at"`
	ConfirmedAt          *time.Time `json:"confirmed_at,omitempty"`
	LockedAt             *time.Time `json:"locked_at,omitempty"`
	ConfirmationDeadline time.Time  `json:"confirmation_deadline"`
	Distributed          bool       `json:"distributed"`
	DocumentsPresent     int        `json:"documents_present"`
	FrozenQuota          int        `json:"frozen_quota"`
	ReassignedFromID     string     `json:"reassigned_from_id,omitempty"`
	NextBookingID        string     `json:"next_booking_id,omitempty"`
	TempViolations       int        `json:"temp_violations"`
}

func toBookingDTO(b *domain.Booking) bookingDTO {
	viol := 0
	for _, r := range b.StorageReadings {
		if !r.InRange {
			viol++
		}
	}
	return bookingDTO{
		ID:                   b.ID,
		ManufacturerName:     b.Manufacturer.Name,
		City:                 b.Manufacturer.City,
		VoyageID:             b.VoyageID,
		BayID:                b.BayID,
		CargoType:            string(b.Cargo.Type),
		DGClass:              b.Cargo.DGClass,
		ContainerCount:       b.Cargo.ContainerCount,
		Status:               string(b.Status),
		CreatedAt:            b.CreatedAt,
		ConfirmedAt:          b.ConfirmedAt,
		LockedAt:             b.LockedAt,
		ConfirmationDeadline: b.ConfirmationDeadline,
		Distributed:          b.IsDistributed(),
		DocumentsPresent:     len(b.Documents),
		FrozenQuota:          b.FrozenQuota,
		ReassignedFromID:     b.ReassignedFromID,
		NextBookingID:        b.NextBookingID,
		TempViolations:       viol,
	}
}

type workflowDTO struct {
	BookingID string                 `json:"booking_id"`
	VoyageID  string                 `json:"voyage_id"`
	Complete  bool                   `json:"complete"`
	Stages    []domain.StageSnapshot `json:"stages"`
}

func toWorkflowDTO(w *domain.Workflow) workflowDTO {
	stages := make([]domain.StageSnapshot, 0, len(domain.StageOrder))
	for _, s := range domain.StageOrder {
		st := w.Stages[s]
		if st == nil {
			continue
		}
		stages = append(stages, domain.StageSnapshot{
			Stage:       st.Stage,
			Status:      st.Status,
			Deadline:    st.Deadline,
			StartedAt:   st.StartedAt,
			CompletedAt: st.CompletedAt,
			Actor:       st.Actor,
			Note:        st.Note,
		})
	}
	return workflowDTO{
		BookingID: w.BookingID,
		VoyageID:  w.VoyageID,
		Complete:  w.IsComplete(),
		Stages:    stages,
	}
}

type eventDTO struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	BookingID  string    `json:"booking_id,omitempty"`
	VoyageID   string    `json:"voyage_id,omitempty"`
	OccurredAt time.Time `json:"occurred_at"`
	Detail     string    `json:"detail,omitempty"`
}

func toEventDTO(e *domain.Event) eventDTO {
	return eventDTO{
		ID:         e.ID,
		Type:       string(e.Type),
		BookingID:  e.BookingID,
		VoyageID:   e.VoyageID,
		OccurredAt: e.OccurredAt,
		Detail:     e.Detail,
	}
}

// --- handlers ---

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) listVoyages(w http.ResponseWriter, r *http.Request) {
	out := s.svc.ListVoyages()
	dtos := make([]voyageDTO, 0, len(out))
	for _, v := range out {
		dtos = append(dtos, toVoyageDTO(v))
	}
	writeJSON(w, http.StatusOK, dtos)
}

func (s *Server) createVoyage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		VesselName      string `json:"vessel_name"`
		VesselCode      string `json:"vessel_code"`
		VoyageNumber    string `json:"voyage_number"`
		SailingAt       string `json:"sailing_at"`
		CutoffAt        string `json:"cutoff_at"`
		Capacity        int    `json:"capacity"`
		StandbyCapacity int    `json:"standby_capacity"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	sailingAt, err := parseTime(body.SailingAt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid sailing_at: "+err.Error())
		return
	}
	cutoffAt, err := parseTime(body.CutoffAt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid cutoff_at: "+err.Error())
		return
	}
	v, err := s.svc.CreateVoyage(service.CreateVoyageRequest{
		VesselName:      body.VesselName,
		VesselCode:      body.VesselCode,
		VoyageNumber:    body.VoyageNumber,
		SailingAt:       sailingAt,
		CutoffAt:        cutoffAt,
		Capacity:        body.Capacity,
		StandbyCapacity: body.StandbyCapacity,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, toVoyageDTO(v))
}

func (s *Server) getVoyage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, ok := s.svc.GetVoyage(id)
	if !ok {
		writeError(w, http.StatusNotFound, "voyage not found")
		return
	}
	writeJSON(w, http.StatusOK, toVoyageDTO(v))
}

func (s *Server) releaseSpace(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, err := s.svc.ReleaseSpace(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toVoyageDTO(v))
}

func (s *Server) releaseStandby(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	n, err := s.svc.ReleaseStandby(id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"standby_bays_released": n})
}

func (s *Server) sailVoyage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, err := s.svc.SailVoyage(id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toVoyageDTO(v))
}

func (s *Server) listBookings(w http.ResponseWriter, r *http.Request) {
	out := s.svc.ListBookings()
	dtos := make([]bookingDTO, 0, len(out))
	for _, b := range out {
		dtos = append(dtos, toBookingDTO(b))
	}
	writeJSON(w, http.StatusOK, dtos)
}

func (s *Server) createBooking(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ManufacturerID   string `json:"manufacturer_id"`
		ManufacturerName string `json:"manufacturer_name"`
		City             string `json:"city"`
		VoyageID         string `json:"voyage_id"`
		BayID            string `json:"bay_id"`
		CargoType        string `json:"cargo_type"`
		DGClass          string `json:"dg_class"`
		TempMin          string `json:"temp_min"`
		TempMax          string `json:"temp_max"`
		WeightKg         string `json:"weight_kg"`
		ContainerCount   int    `json:"container_count"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tempMin, _ := strconv.ParseFloat(body.TempMin, 64)
	tempMax, _ := strconv.ParseFloat(body.TempMax, 64)
	weight, _ := strconv.ParseFloat(body.WeightKg, 64)
	b, err := s.svc.CreateBooking(service.CreateBookingRequest{
		ManufacturerID:   body.ManufacturerID,
		ManufacturerName: body.ManufacturerName,
		City:             body.City,
		VoyageID:         body.VoyageID,
		BayID:            body.BayID,
		CargoType:        domain.CargoType(body.CargoType),
		DGClass:          body.DGClass,
		TempMin:          tempMin,
		TempMax:          tempMax,
		WeightKg:         weight,
		ContainerCount:   body.ContainerCount,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, toBookingDTO(b))
}

func (s *Server) getBooking(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, ok := s.svc.GetBooking(id)
	if !ok {
		writeError(w, http.StatusNotFound, "booking not found")
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) attachDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Type    string `json:"type"`
		Issuer  string `json:"issuer"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	b, err := s.svc.AttachDocument(id, domain.DocumentType(body.Type), body.Issuer, body.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) distributeDocuments(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.svc.DistributeDocuments(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) confirmBooking(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.svc.ConfirmBooking(id)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) lockSpace(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.svc.LockSpace(id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) dispatchContainers(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.svc.DispatchEmptyContainers(id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) enterPort(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.svc.EnterPort(id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) submitArrivalReport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.svc.SubmitArrivalReport(id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) loadCargo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, err := s.svc.LoadCargo(id)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) recordTemperature(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Celsius string `json:"celsius"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	celsius, err := strconv.ParseFloat(body.Celsius, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid celsius: "+err.Error())
		return
	}
	b, err := s.svc.RecordStorageTemp(id, celsius)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toBookingDTO(b))
}

func (s *Server) reassignBooking(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.Reason == "" {
		body.Reason = "manual reassignment"
	}
	b, ok := s.svc.GetBooking(id)
	if !ok {
		writeError(w, http.StatusNotFound, "booking not found")
		return
	}
	nb, err := s.svc.Reassign(id, body.Reason)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	_ = b
	writeJSON(w, http.StatusOK, toBookingDTO(nb))
}

func (s *Server) getWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	wf, ok := s.svc.GetWorkflow(id)
	if !ok {
		writeError(w, http.StatusNotFound, "workflow not found")
		return
	}
	writeJSON(w, http.StatusOK, toWorkflowDTO(wf))
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	out := s.svc.ListEvents()
	dtos := make([]eventDTO, 0, len(out))
	for _, e := range out {
		dtos = append(dtos, toEventDTO(e))
	}
	writeJSON(w, http.StatusOK, dtos)
}
