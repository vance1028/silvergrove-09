package domain

import (
	"fmt"
	"time"
)

// CargoType enumerates the thermal-sensitive goods in scope.
type CargoType string

const (
	CargoEnergyStorage CargoType = "energy_storage" // 储能柜
	CargoPowerBattery  CargoType = "power_battery"  // 动力电池
	CargoPVComponent   CargoType = "pv_component"   // 光伏组件
)

// IsThermalSensitive reports whether the cargo requires 18–25 °C storage.
func (c CargoType) IsThermalSensitive() bool {
	return c == CargoEnergyStorage || c == CargoPowerBattery || c == CargoPVComponent
}

// Cargo bundles the physical attributes of a shipment.
type Cargo struct {
	Type           CargoType
	DGClass        string // dangerous goods class, e.g. "9" for lithium batteries
	TempMinCelsius float64
	TempMaxCelsius float64
	WeightKg       float64
	ContainerCount int
}

// IsThermalSensitive reports whether this cargo needs temperature control.
func (c Cargo) IsThermalSensitive() bool {
	return c.Type.IsThermalSensitive()
}

// Manufacturer is the shipper of record (Yiwu or Ningbo in the scenario).
type Manufacturer struct {
	ID   string
	Name string
	City string
}

// DocumentType enumerates the three documents that must be circulated.
type DocumentType string

const (
	DocBookingConsignment DocumentType = "booking_consignment" // 订舱委托
	DocDGDeclaration      DocumentType = "dg_declaration"      // 危险品申报单
	DocTempCommitment     DocumentType = "temp_commitment"     // 温控承诺书
)

// RequiredDocuments is the full set that must be present before confirmation.
var RequiredDocuments = []DocumentType{DocBookingConsignment, DocDGDeclaration, DocTempCommitment}

// DistributionParty identifies a downstream recipient of the document pack.
type DistributionParty string

const (
	PartyForwarder     DistributionParty = "forwarder"      // 货代
	PartyTerminal      DistributionParty = "terminal"       // 穿山港区码头
	PartyCustomsBroker DistributionParty = "customs_broker" // 报关行
)

// AllDistributionParties is the canonical fan-out set.
var AllDistributionParties = []DistributionParty{PartyForwarder, PartyTerminal, PartyCustomsBroker}

// Document is a single circulated artefact attached to a booking.
type Document struct {
	Type    DocumentType
	Issuer  string
	Content string
	Present bool
}

// TempReading is a recorded storage-temperature sample for a thermal cabinet.
type TempReading struct {
	At      time.Time
	Celsius float64
	InRange bool
}

// BookingStatus is the lifecycle state of a booking.
type BookingStatus string

const (
	BookingRequested  BookingStatus = "requested"
	BookingConfirmed  BookingStatus = "confirmed"
	BookingLocked     BookingStatus = "locked"
	BookingFrozen     BookingStatus = "frozen"     // lost a bay contest or timed out
	BookingReassigned BookingStatus = "reassigned" // moved to a new voyage
	BookingCancelled  BookingStatus = "cancelled"
	BookingRejected   BookingStatus = "rejected"
)

// Booking is an aggregate root modelling a single shipper's request for
// capacity on a voyage. It owns documents, temperature evidence and the
// frozen-quota bookkeeping used during failure recovery.
type Booking struct {
	ID                   string
	Manufacturer         Manufacturer
	VoyageID             string
	BayID                string
	Cargo                Cargo
	Documents            map[DocumentType]Document
	Status               BookingStatus
	CreatedAt            time.Time
	ConfirmedAt          *time.Time
	LockedAt             *time.Time
	ConfirmationDeadline time.Time
	DistributedAt        *time.Time
	DistributedTo        []DistributionParty
	FrozenQuota          int
	Version              int
	ReassignedFromID     string
	NextBookingID        string
	IsStandby            bool
	StorageReadings      []TempReading
}

// NewBooking constructs a requested booking and seeds the document map.
func NewBooking(id string, mfg Manufacturer, voyageID, bayID string, cargo Cargo, now time.Time, confirmationWindow time.Duration) *Booking {
	return &Booking{
		ID:                   id,
		Manufacturer:         mfg,
		VoyageID:             voyageID,
		BayID:                bayID,
		Cargo:                cargo,
		Documents:            make(map[DocumentType]Document),
		Status:               BookingRequested,
		CreatedAt:            now,
		ConfirmationDeadline: now.Add(confirmationWindow),
	}
}

// HasAllDocuments reports whether every required document is present.
func (b *Booking) HasAllDocuments() bool {
	for _, dt := range RequiredDocuments {
		d, ok := b.Documents[dt]
		if !ok || !d.Present {
			return false
		}
	}
	return true
}

// MissingDocuments returns the required documents that are absent.
func (b *Booking) MissingDocuments() []DocumentType {
	var missing []DocumentType
	for _, dt := range RequiredDocuments {
		d, ok := b.Documents[dt]
		if !ok || !d.Present {
			missing = append(missing, dt)
		}
	}
	return missing
}

// IsDistributed reports whether documents have been circulated to all parties.
func (b *Booking) IsDistributed() bool {
	return b.DistributedAt != nil && len(b.DistributedTo) == len(AllDistributionParties)
}

// Confirm transitions a requested booking to confirmed. It enforces the
// 40-minute window, document completeness and prior distribution.
func (b *Booking) Confirm(now time.Time) error {
	if b.Status != BookingRequested {
		return fmt.Errorf("booking %s not in requested state: %s", b.ID, b.Status)
	}
	if !b.HasAllDocuments() {
		return fmt.Errorf("booking %s missing documents: %v", b.ID, b.MissingDocuments())
	}
	if !b.IsDistributed() {
		return fmt.Errorf("booking %s documents not distributed", b.ID)
	}
	if now.After(b.ConfirmationDeadline) {
		return fmt.Errorf("booking %s confirmation window expired at %s", b.ID, b.ConfirmationDeadline.Format(time.RFC3339))
	}
	b.Status = BookingConfirmed
	t := now
	b.ConfirmedAt = &t
	return nil
}

// Lock transitions a confirmed booking to locked (space secured).
func (b *Booking) Lock(now time.Time) error {
	if b.Status != BookingConfirmed {
		return fmt.Errorf("booking %s not confirmed: %s", b.ID, b.Status)
	}
	b.Status = BookingLocked
	t := now
	b.LockedAt = &t
	return nil
}

// Freeze preserves the container quota and parks the booking for reassignment.
func (b *Booking) Freeze() error {
	if b.Status != BookingConfirmed && b.Status != BookingLocked {
		return fmt.Errorf("booking %s cannot freeze from %s", b.ID, b.Status)
	}
	b.FrozenQuota = b.Cargo.ContainerCount
	b.Status = BookingFrozen
	return nil
}

// MarkReassigned links the booking to its successor and clears it from the
// active set. The frozen quota is released because the new voyage is confirmed.
func (b *Booking) MarkReassigned(nextBookingID string) error {
	if b.Status != BookingFrozen {
		return fmt.Errorf("booking %s not frozen: %s", b.ID, b.Status)
	}
	b.NextBookingID = nextBookingID
	b.Status = BookingReassigned
	return nil
}

// ReleaseFrozenQuota clears the preserved container quota once the successor
// voyage has been confirmed.
func (b *Booking) ReleaseFrozenQuota() {
	b.FrozenQuota = 0
}

// Cancel transitions any booking to cancelled.
func (b *Booking) Cancel() {
	b.Status = BookingCancelled
}

// Reject marks the booking as rejected (no recoverable voyage).
func (b *Booking) Reject() {
	b.Status = BookingRejected
}

// AddTempReading appends a storage-temperature sample. Thermal cargo outside
// the 18–25 °C band is flagged as a violation.
func (b *Booking) AddTempReading(now time.Time, celsius float64, min, max float64) TempReading {
	inRange := celsius >= min && celsius <= max
	r := TempReading{At: now, Celsius: celsius, InRange: inRange}
	b.StorageReadings = append(b.StorageReadings, r)
	return r
}

// HasTempViolation reports whether any reading for thermal cargo was out of range.
func (b *Booking) HasTempViolation() bool {
	if !b.Cargo.IsThermalSensitive() {
		return false
	}
	for _, r := range b.StorageReadings {
		if !r.InRange {
			return true
		}
	}
	return false
}
