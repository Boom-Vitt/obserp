package erpmodules

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Operations refusals.
var (
	ErrUnknownTicket    = refusal(ErrNotFound, "unknown_ticket", "no ticket has that number")
	ErrTicketResolved   = refusal(ErrConflict, "ticket_resolved", "this ticket has already been resolved")
	ErrUnknownEquipment = refusal(ErrNotFound, "unknown_equipment", "no equipment has that code")
	ErrUnknownTask      = refusal(ErrNotFound, "unknown_task", "no task of that project has that id")
	ErrUnknownBOM       = refusal(ErrNotFound, "unknown_bom", "no bill of materials exists for that product")
	ErrUnknownVehicle   = refusal(ErrNotFound, "unknown_vehicle", "no vehicle has that code")
	ErrVehicleBusy      = refusal(ErrConflict, "vehicle_unavailable", "the vehicle is not available for dispatch")
	ErrNotRoadworthy    = refusal(ErrRejected, "vehicle_not_roadworthy", "the vehicle's insurance or compulsory motor cover has expired")
)

// expiryAlertDays flags calibration certificates and vehicle cover expiring this soon.
const expiryAlertDays = 30

// maxHourlyRateSatang (10 million THB an hour) keeps every timesheet sum exact.
const maxHourlyRateSatang = 10_000_000_00

var workOrderTypes = []string{"corrective", "preventive", "calibration"}

// workOrderDue is the time a work order gets to completion from its priority.
var workOrderDue = map[string]time.Duration{
	"urgent": 4 * time.Hour, "high": 24 * time.Hour, "normal": 72 * time.Hour, "low": 7 * 24 * time.Hour,
}

// SLAPolicy is the helpdesk response and resolution target of one priority.
type SLAPolicy struct {
	Priority        string `json:"priority"`
	ResponseMinutes int    `json:"response_minutes"`
	ResolveMinutes  int    `json:"resolve_minutes"`
}

// slaPolicies run from the most to the least urgent.
var slaPolicies = []SLAPolicy{
	{"critical", 15, 4 * 60},
	{"high", 60, 8 * 60},
	{"medium", 4 * 60, 24 * 60},
	{"low", 8 * 60, 72 * 60},
}

var ticketCategories = []string{"general", "hr", "finance", "it", "facility", "housekeeping", "biomedical"}

// Equipment is one asset in the maintenance programme.
type Equipment struct {
	Code              string `json:"code"`
	Name              string `json:"name"`
	Category          string `json:"category"` // biomedical or facility
	Location          string `json:"location"`
	Criticality       string `json:"criticality"` // high, medium or low
	PMIntervalDays    int    `json:"pm_interval_days"`
	LastPMOn          string `json:"last_pm_on"`
	CalibrationCertNo string `json:"calibration_cert_no,omitempty"`
	CalibrationExpiry string `json:"calibration_expiry,omitempty"` // empty when no calibration is required
}

// EquipmentStatus is an asset's preventive maintenance and calibration state.
type EquipmentStatus struct {
	Equipment
	NextPMDue           string `json:"next_pm_due"`
	PMDueInDays         int    `json:"pm_due_in_days"` // negative once overdue
	PMOverdue           bool   `json:"pm_overdue"`
	CalibrationDaysLeft *int   `json:"calibration_days_left,omitempty"`
	CalibrationStatus   string `json:"calibration_status"` // expired, due (within 30 days), valid, not_required
	OpenWorkOrders      int    `json:"open_work_orders"`
}

// WorkOrderRequest opens a maintenance work order on one asset.
type WorkOrderRequest struct {
	EquipmentCode string `json:"equipment_code"`
	Type          string `json:"type"`     // corrective, preventive or calibration
	Priority      string `json:"priority"` // urgent, high, normal or low
	Summary       string `json:"summary"`
}

// WorkOrder is a maintenance job; its due time follows from its priority.
type WorkOrder struct {
	No            string    `json:"no"`
	EquipmentCode string    `json:"equipment_code"`
	Type          string    `json:"type"`
	Priority      string    `json:"priority"`
	Summary       string    `json:"summary"`
	Status        string    `json:"status"`
	OpenedAt      time.Time `json:"opened_at"`
	DueBy         time.Time `json:"due_by"`
}

// TicketRequest opens a helpdesk or facility ticket.
type TicketRequest struct {
	Category string `json:"category"`
	Priority string `json:"priority"` // critical, high, medium or low
	Location string `json:"location"`
	Summary  string `json:"summary"`
}

type ResolveTicketRequest struct {
	No         string `json:"no"`
	Resolution string `json:"resolution"`
}

// Ticket is a helpdesk ticket with deadlines from its priority's SLA.
type Ticket struct {
	No          string    `json:"no"`
	Category    string    `json:"category"`
	Priority    string    `json:"priority"`
	Location    string    `json:"location"`
	Summary     string    `json:"summary"`
	Status      string    `json:"status"` // open, in_progress or resolved
	OpenedAt    time.Time `json:"opened_at"`
	ResponseDue time.Time `json:"response_due"`
	ResolveDue  time.Time `json:"resolve_due"`
	RespondedAt time.Time `json:"responded_at,omitzero"`
	ResolvedAt  time.Time `json:"resolved_at,omitzero"`
	Resolution  string    `json:"resolution,omitempty"`
}

// TicketStatus measures a ticket against its SLA.
type TicketStatus struct {
	Ticket
	ResponseBreached bool `json:"response_breached"`
	ResolveBreached  bool `json:"resolve_breached"`
	Escalated        bool `json:"escalated"`
	EscalationLevel  int  `json:"escalation_level"` // 1 response target missed, 2 resolution target missed
}

// ProjectTask is one task of a project.
type ProjectTask struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"` // todo, in_progress or done
}

// Project is a body of work time is logged against.
type Project struct {
	Code     string        `json:"code"`
	Name     string        `json:"name"`
	Customer string        `json:"customer"`
	Tasks    []ProjectTask `json:"tasks"`
}

// Timesheet is time one employee logged on one task.
type Timesheet struct {
	Date              string `json:"date"`
	EmployeeID        string `json:"employee_id"`
	ProjectCode       string `json:"project_code"`
	TaskID            string `json:"task_id"`
	Minutes           int64  `json:"minutes"`
	Billable          bool   `json:"billable"`
	RateSatangPerHour int64  `json:"rate_satang_per_hour"`
	AmountSatang      int64  `json:"amount_satang"` // minutes x hourly rate / 60, half up; 0 when not billable
}

// ProjectSummary is a project with its logged and billable time.
type ProjectSummary struct {
	Project
	LoggedMinutes   int64       `json:"logged_minutes"`
	BillableMinutes int64       `json:"billable_minutes"`
	BillableSatang  int64       `json:"billable_satang"`
	Timesheets      []Timesheet `json:"timesheets"`
}

// BOMLine is a component quantity per finished unit.
type BOMLine struct {
	SKU string `json:"sku"`
	Qty int64  `json:"qty"`
}

// BOM is a product's bill of materials.
type BOM struct {
	Product    string    `json:"product"`
	Name       string    `json:"name"`
	Components []BOMLine `json:"components"`
}

// Reservation is what a manufacturing order needs and holds of one component.
type Reservation struct {
	SKU         string `json:"sku"`
	RequiredQty int64  `json:"required_qty"`
	ReservedQty int64  `json:"reserved_qty"`
}

// ManufacturingOrder builds a product from its BOM in a production warehouse.
type ManufacturingOrder struct {
	No         string        `json:"no"`
	Product    string        `json:"product"`
	Qty        int64         `json:"qty"`
	Warehouse  string        `json:"warehouse"`
	Status     string        `json:"status"` // ready or waiting_components
	Components []Reservation `json:"components"`
}

// Vehicle is one fleet vehicle.
type Vehicle struct {
	Code            string `json:"code"`
	Plate           string `json:"plate"`
	Kind            string `json:"kind"`   // ambulance_als, ambulance_bls or van
	Status          string `json:"status"` // available, on_trip or maintenance
	OdometerKm      int64  `json:"odometer_km"`
	NextServiceKm   int64  `json:"next_service_km"`
	InsuranceExpiry string `json:"insurance_expiry"`
	ActExpiry       string `json:"act_expiry"` // compulsory motor insurance (Por Ror Bor)
}

// VehicleStatus is a vehicle with its document and service alerts.
type VehicleStatus struct {
	Vehicle
	Alerts []string `json:"alerts"` // insurance_expired, insurance_due, act_expired, act_due, service_due
}

// Trip is one dispatch.
type Trip struct {
	No           string    `json:"no"`
	Vehicle      string    `json:"vehicle"`
	Purpose      string    `json:"purpose"`
	Destination  string    `json:"destination"`
	DispatchedAt time.Time `json:"dispatched_at"`
	StartKm      int64     `json:"start_km"`
}

// OperationsOverview is the operations part of the overview.
type OperationsOverview struct {
	Equipment           []EquipmentStatus    `json:"equipment"`
	WorkOrders          []WorkOrder          `json:"work_orders"` // newest first
	SLAPolicies         []SLAPolicy          `json:"sla_policies"`
	Tickets             []TicketStatus       `json:"tickets"` // newest first
	EscalatedTickets    int                  `json:"escalated_tickets"`
	Projects            []ProjectSummary     `json:"projects"`
	BOMs                []BOM                `json:"boms"`
	ManufacturingOrders []ManufacturingOrder `json:"manufacturing_orders"`
	Vehicles            []VehicleStatus      `json:"vehicles"`
	Trips               []Trip               `json:"trips"` // newest first
}

type operations struct {
	equipment  []Equipment
	workOrders []WorkOrder
	tickets    []Ticket
	projects   []Project
	timesheets []Timesheet
	boms       []BOM
	mos        []ManufacturingOrder
	vehicles   []Vehicle
	trips      []Trip
}

func (o *operations) addEquipment(e Equipment) error {
	if err := checkRef(e.Code); err != nil {
		return err
	}
	for _, text := range []string{e.Name, e.Location} {
		if err := checkText(text, 120); err != nil {
			return err
		}
	}
	if !slices.Contains([]string{"biomedical", "facility"}, e.Category) || !slices.Contains([]string{"high", "medium", "low"}, e.Criticality) {
		return ErrBadChoice
	}
	if e.PMIntervalDays < 1 || e.PMIntervalDays > 730 {
		return ErrBadQuantity
	}
	if err := checkDate(e.LastPMOn); err != nil {
		return err
	}
	if e.CalibrationExpiry != "" {
		if err := checkDate(e.CalibrationExpiry); err != nil {
			return err
		}
	}
	o.equipment = append(o.equipment, e)
	return nil
}

// CreateWorkOrder opens a corrective, preventive or calibration work order on a
// registered asset; the due time follows from the priority.
func (b *Book) CreateWorkOrder(req WorkOrderRequest, now time.Time) (WorkOrder, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ops.openWorkOrder(req, now)
}

func (o *operations) openWorkOrder(req WorkOrderRequest, now time.Time) (WorkOrder, error) {
	if err := checkRef(req.EquipmentCode); err != nil {
		return WorkOrder{}, err
	}
	due, ok := workOrderDue[req.Priority]
	if !ok || !slices.Contains(workOrderTypes, req.Type) {
		return WorkOrder{}, ErrBadChoice
	}
	if err := checkText(req.Summary, 200); err != nil {
		return WorkOrder{}, err
	}
	if !slices.ContainsFunc(o.equipment, func(e Equipment) bool { return e.Code == req.EquipmentCode }) {
		return WorkOrder{}, ErrUnknownEquipment
	}
	if err := room(len(o.workOrders)); err != nil {
		return WorkOrder{}, err
	}
	at := stamp(now)
	wo := WorkOrder{
		No: fmt.Sprintf("WO-%05d", len(o.workOrders)+1), EquipmentCode: req.EquipmentCode, Type: req.Type,
		Priority: req.Priority, Summary: req.Summary, Status: "open", OpenedAt: at, DueBy: at.Add(due),
	}
	o.workOrders = append(o.workOrders, wo)
	return wo, nil
}

func equipmentStatus(e Equipment, today string, openOrders int) EquipmentStatus {
	next := addDays(e.LastPMOn, e.PMIntervalDays)
	st := EquipmentStatus{
		Equipment: e, NextPMDue: next, PMDueInDays: daysBetween(today, next),
		CalibrationStatus: "not_required", OpenWorkOrders: openOrders,
	}
	st.PMOverdue = st.PMDueInDays < 0
	if e.CalibrationExpiry != "" {
		left := daysBetween(today, e.CalibrationExpiry)
		st.CalibrationDaysLeft = &left
		switch {
		case left < 0:
			st.CalibrationStatus = "expired"
		case left <= expiryAlertDays:
			st.CalibrationStatus = "due"
		default:
			st.CalibrationStatus = "valid"
		}
	}
	return st
}

// CreateTicket opens a helpdesk ticket whose response and resolution deadlines
// come from its priority's SLA.
func (b *Book) CreateTicket(req TicketRequest, now time.Time) (Ticket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ops.openTicket(req, now)
}

func (o *operations) openTicket(req TicketRequest, now time.Time) (Ticket, error) {
	i := slices.IndexFunc(slaPolicies, func(p SLAPolicy) bool { return p.Priority == req.Priority })
	if i < 0 || !slices.Contains(ticketCategories, req.Category) {
		return Ticket{}, ErrBadChoice
	}
	if err := checkText(req.Location, 80); err != nil {
		return Ticket{}, err
	}
	if err := checkText(req.Summary, 200); err != nil {
		return Ticket{}, err
	}
	if err := room(len(o.tickets)); err != nil {
		return Ticket{}, err
	}
	at, p := stamp(now), slaPolicies[i]
	t := Ticket{
		No: fmt.Sprintf("HD-%05d", len(o.tickets)+1), Category: req.Category, Priority: req.Priority,
		Location: req.Location, Summary: req.Summary, Status: "open", OpenedAt: at,
		ResponseDue: at.Add(time.Duration(p.ResponseMinutes) * time.Minute),
		ResolveDue:  at.Add(time.Duration(p.ResolveMinutes) * time.Minute),
	}
	o.tickets = append(o.tickets, t)
	return t, nil
}

// ticket returns a pointer only while the book is locked.
func (o *operations) ticket(no string) (*Ticket, error) {
	i := slices.IndexFunc(o.tickets, func(t Ticket) bool { return t.No == no })
	if i < 0 {
		return nil, ErrUnknownTicket
	}
	return &o.tickets[i], nil
}

// Ticket returns a snapshot even if the ticket is older than the overview window.
func (b *Book) Ticket(no string) (Ticket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, err := b.ops.ticket(no)
	if err != nil {
		return Ticket{}, err
	}
	return *t, nil
}

func (b *Book) ResolveTicket(req ResolveTicketRequest, now time.Time) (Ticket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, err := b.ops.ticket(req.No)
	if err != nil {
		return Ticket{}, err
	}
	if t.Status == "resolved" {
		return Ticket{}, ErrTicketResolved
	}
	if err := checkText(req.Resolution, 2000); err != nil {
		return Ticket{}, err
	}
	t.Status, t.Resolution, t.ResolvedAt = "resolved", strings.TrimSpace(req.Resolution), stamp(now)
	if t.RespondedAt.IsZero() {
		t.RespondedAt = t.ResolvedAt
	}
	return *t, nil
}

// ticketStatus measures a ticket against its SLA at an instant. An unresolved
// ticket that has missed a target is escalated: level 1 for the response
// target, level 2 for the resolution target.
func ticketStatus(t Ticket, now time.Time) TicketStatus {
	st := TicketStatus{Ticket: t}
	st.ResponseBreached = t.RespondedAt.IsZero() && now.After(t.ResponseDue) || t.RespondedAt.After(t.ResponseDue)
	st.ResolveBreached = t.ResolvedAt.IsZero() && now.After(t.ResolveDue) || t.ResolvedAt.After(t.ResolveDue)
	if t.Status != "resolved" {
		switch {
		case st.ResolveBreached:
			st.EscalationLevel = 2
		case st.ResponseBreached:
			st.EscalationLevel = 1
		}
		st.Escalated = st.EscalationLevel > 0
	}
	return st
}

// logTime records time on a project task; billable time is valued at the
// hourly rate, rounded half up to the satang.
func (o *operations) logTime(t Timesheet) error {
	if err := checkDate(t.Date); err != nil {
		return err
	}
	if err := checkRef(t.EmployeeID); err != nil {
		return err
	}
	p := slices.IndexFunc(o.projects, func(p Project) bool { return p.Code == t.ProjectCode })
	if p < 0 || !slices.ContainsFunc(o.projects[p].Tasks, func(task ProjectTask) bool { return task.ID == t.TaskID }) {
		return ErrUnknownTask
	}
	if t.Minutes < 1 || t.Minutes > 24*60 {
		return ErrBadQuantity
	}
	if t.RateSatangPerHour < 0 || t.RateSatangPerHour > maxHourlyRateSatang || t.Billable && t.RateSatangPerHour == 0 {
		return ErrBadAmount
	}
	t.AmountSatang = 0
	if t.Billable {
		var err error
		if t.AmountSatang, err = mulDiv(t.Minutes, t.RateSatangPerHour, 60); err != nil {
			return err
		}
	}
	o.timesheets = append(o.timesheets, t)
	return nil
}

func (o *operations) addBOM(bom BOM, s *supplyChain) error {
	if err := checkRef(bom.Product); err != nil {
		return err
	}
	if err := checkText(bom.Name, 120); err != nil {
		return err
	}
	if len(bom.Components) == 0 || len(bom.Components) > 50 {
		return ErrOrderLines
	}
	for _, c := range bom.Components {
		if _, ok := s.item(c.SKU); !ok {
			return ErrUnknownItem
		}
		if c.Qty < 1 || c.Qty > 1_000_000 {
			return ErrBadQuantity
		}
	}
	o.boms = append(o.boms, bom)
	return nil
}

// confirmMO reserves every component from the production warehouse's usable,
// unreserved stock. A shortfall leaves the order waiting with what it could
// hold; FEFO issues and transfers cannot take reserved stock.
func (b *Book) confirmMO(product string, qty int64, warehouse, today string) (ManufacturingOrder, error) {
	o, s := &b.ops, &b.sc
	i := slices.IndexFunc(o.boms, func(x BOM) bool { return x.Product == product })
	if i < 0 {
		return ManufacturingOrder{}, ErrUnknownBOM
	}
	if !s.hasWarehouse(warehouse) {
		return ManufacturingOrder{}, ErrUnknownWarehouse
	}
	if qty < 1 || qty > 1_000_000 {
		return ManufacturingOrder{}, ErrBadQuantity
	}
	mo := ManufacturingOrder{
		No: fmt.Sprintf("MO-%05d", len(o.mos)+1), Product: product, Qty: qty, Warehouse: warehouse,
		Status: "ready", Components: []Reservation{},
	}
	for _, c := range o.boms[i].Components {
		need := qty * c.Qty // both are at most a million
		key := [2]string{c.SKU, warehouse}
		got := min(need, max(s.usable(c.SKU, warehouse, today)-s.reserved[key], 0))
		s.reserved[key] += got
		if got < need {
			mo.Status = "waiting_components"
		}
		mo.Components = append(mo.Components, Reservation{SKU: c.SKU, RequiredQty: need, ReservedQty: got})
	}
	o.mos = append(o.mos, mo)
	return mo, nil
}

func (o *operations) addVehicle(v Vehicle) error {
	if err := checkRef(v.Code); err != nil {
		return err
	}
	if err := checkText(v.Plate, 40); err != nil {
		return err
	}
	if !slices.Contains([]string{"ambulance_als", "ambulance_bls", "van"}, v.Kind) ||
		!slices.Contains([]string{"available", "on_trip", "maintenance"}, v.Status) {
		return ErrBadChoice
	}
	if checkDate(v.InsuranceExpiry) != nil || checkDate(v.ActExpiry) != nil {
		return ErrBadDate
	}
	if v.OdometerKm < 0 || v.NextServiceKm < 0 || v.OdometerKm > 10_000_000 || v.NextServiceKm > 10_000_000 {
		return ErrBadQuantity
	}
	o.vehicles = append(o.vehicles, v)
	return nil
}

// dispatch sends an available vehicle out. A vehicle whose voluntary insurance
// or compulsory motor cover has expired stays in the bay.
func (o *operations) dispatch(code, purpose, destination string, now time.Time) (Trip, error) {
	i := slices.IndexFunc(o.vehicles, func(v Vehicle) bool { return v.Code == code })
	if i < 0 {
		return Trip{}, ErrUnknownVehicle
	}
	for _, text := range []string{purpose, destination} {
		if err := checkText(text, 120); err != nil {
			return Trip{}, err
		}
	}
	v := &o.vehicles[i]
	if v.Status != "available" {
		return Trip{}, ErrVehicleBusy
	}
	if today := BusinessDate(now); v.InsuranceExpiry < today || v.ActExpiry < today {
		return Trip{}, ErrNotRoadworthy
	}
	if err := room(len(o.trips)); err != nil {
		return Trip{}, err
	}
	trip := Trip{
		No: fmt.Sprintf("TRIP-%05d", len(o.trips)+1), Vehicle: v.Code, Purpose: purpose, Destination: destination,
		DispatchedAt: stamp(now), StartKm: v.OdometerKm,
	}
	v.Status = "on_trip"
	o.trips = append(o.trips, trip)
	return trip, nil
}

func vehicleAlerts(v Vehicle, today string) []string {
	alerts := []string{}
	for _, doc := range []struct{ name, expiry string }{{"insurance", v.InsuranceExpiry}, {"act", v.ActExpiry}} {
		switch left := daysBetween(today, doc.expiry); {
		case left < 0:
			alerts = append(alerts, doc.name+"_expired")
		case left <= expiryAlertDays:
			alerts = append(alerts, doc.name+"_due")
		}
	}
	if v.OdometerKm >= v.NextServiceKm {
		alerts = append(alerts, "service_due")
	}
	return alerts
}

func (o *operations) overview(now time.Time) OperationsOverview {
	today := BusinessDate(now)
	ov := OperationsOverview{
		Equipment: []EquipmentStatus{}, WorkOrders: newest(o.workOrders, overviewLimit),
		SLAPolicies: append([]SLAPolicy{}, slaPolicies...), Tickets: []TicketStatus{},
		Projects: []ProjectSummary{}, BOMs: append([]BOM{}, o.boms...),
		ManufacturingOrders: append([]ManufacturingOrder{}, o.mos...), Vehicles: []VehicleStatus{},
		Trips: newest(o.trips, overviewLimit),
	}
	for _, e := range o.equipment {
		open := 0
		for _, wo := range o.workOrders {
			if wo.EquipmentCode == e.Code && wo.Status == "open" {
				open++
			}
		}
		ov.Equipment = append(ov.Equipment, equipmentStatus(e, today, open))
	}
	for _, t := range o.tickets {
		if ticketStatus(t, now).Escalated {
			ov.EscalatedTickets++
		}
	}
	for _, t := range newest(o.tickets, overviewLimit) {
		ov.Tickets = append(ov.Tickets, ticketStatus(t, now))
	}
	for _, p := range o.projects {
		sum := ProjectSummary{Project: p, Timesheets: []Timesheet{}}
		for _, t := range o.timesheets {
			if t.ProjectCode != p.Code {
				continue
			}
			sum.Timesheets = append(sum.Timesheets, t)
			sum.LoggedMinutes += t.Minutes
			if t.Billable {
				sum.BillableMinutes += t.Minutes
				sum.BillableSatang += t.AmountSatang
			}
		}
		ov.Projects = append(ov.Projects, sum)
	}
	for _, v := range o.vehicles {
		ov.Vehicles = append(ov.Vehicles, VehicleStatus{Vehicle: v, Alerts: vehicleAlerts(v, today)})
	}
	return ov
}

// seedOperations registers biomedical and facility assets with live PM and
// calibration alerts, opens work orders and SLA tickets (one breaching each
// target), logs project time, plans two CSSD pack builds against the seeded
// stock, and runs a small ambulance fleet.
func seedOperations(b *Book, now time.Time) error {
	o := &b.ops
	today := BusinessDate(now)
	at := func(days int) string { return addDays(today, days) }
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	for _, e := range []Equipment{
		{Code: "BME-VENT-01", Name: "ICU ventilator", Category: "biomedical", Location: "ICU bed 3", Criticality: "high", PMIntervalDays: 90, LastPMOn: at(-95), CalibrationCertNo: "CAL-26-0412", CalibrationExpiry: at(20)},
		{Code: "BME-DEFIB-03", Name: "Biphasic defibrillator", Category: "biomedical", Location: "Emergency room", Criticality: "high", PMIntervalDays: 180, LastPMOn: at(-30), CalibrationCertNo: "CAL-25-1187", CalibrationExpiry: at(-3)},
		{Code: "BME-INFP-12", Name: "Volumetric infusion pump", Category: "biomedical", Location: "Ward 5A", Criticality: "medium", PMIntervalDays: 365, LastPMOn: at(-200), CalibrationCertNo: "CAL-26-0233", CalibrationExpiry: at(250)},
		{Code: "BME-MRI-01", Name: "MRI 1.5T scanner", Category: "biomedical", Location: "Radiology", Criticality: "high", PMIntervalDays: 90, LastPMOn: at(-60), CalibrationCertNo: "QA-26-0098", CalibrationExpiry: at(300)},
		{Code: "FAC-CHILLER-02", Name: "Chiller plant 2", Category: "facility", Location: "Plant room B1", Criticality: "high", PMIntervalDays: 30, LastPMOn: at(-10)},
		{Code: "FAC-GEN-01", Name: "Standby generator 1 MVA", Category: "facility", Location: "Generator yard", Criticality: "high", PMIntervalDays: 30, LastPMOn: at(-40)},
	} {
		if err := o.addEquipment(e); err != nil {
			return err
		}
	}
	for _, w := range []struct {
		req WorkOrderRequest
		at  time.Time
	}{
		{WorkOrderRequest{"BME-DEFIB-03", "calibration", "urgent", "Calibration certificate expired - out of service until recalibrated"}, ago(26 * time.Hour)},
		{WorkOrderRequest{"BME-VENT-01", "preventive", "high", "Quarterly preventive maintenance overdue"}, ago(3 * time.Hour)},
		{WorkOrderRequest{"FAC-GEN-01", "preventive", "normal", "Monthly load-bank test"}, ago(50 * time.Minute)},
	} {
		if _, err := o.openWorkOrder(w.req, w.at); err != nil {
			return err
		}
	}
	for _, t := range []struct {
		req                   TicketRequest
		age, respond, resolve time.Duration // zero: not yet
	}{
		{TicketRequest{"hr", "low", "Head office", "How do I update my address?"}, 30 * time.Hour, 2 * time.Hour, 20 * time.Hour},
		{TicketRequest{"it", "high", "Reception", "Front desk computer will not start"}, 10 * time.Hour, 20 * time.Minute, 0},
		{TicketRequest{"housekeeping", "medium", "Meeting room 5", "Spill clean-up requested"}, 2 * time.Hour, 30 * time.Minute, 0},
		{TicketRequest{"facility", "critical", "Warehouse", "Power fluctuations near the loading bay"}, 30 * time.Minute, 0, 0},
	} {
		ticket, err := o.openTicket(t.req, ago(t.age))
		if err != nil {
			return err
		}
		stored := &o.tickets[len(o.tickets)-1]
		if t.respond > 0 {
			stored.RespondedAt, stored.Status = ticket.OpenedAt.Add(t.respond), "in_progress"
		}
		if t.resolve > 0 {
			stored.ResolvedAt, stored.Status = ticket.OpenedAt.Add(t.resolve), "resolved"
			stored.Resolution = "Submit the address change form to HR and check your profile after approval."
		}
	}
	o.projects = []Project{
		{Code: "PRJ-JCI-27", Name: "JCI 8th edition re-accreditation readiness", Customer: "Internal - Quality department", Tasks: []ProjectTask{
			{"T1", "Gap assessment against JCI 8th edition", "done"}, {"T2", "Policy and SOP update", "in_progress"}, {"T3", "Mock tracer surveys", "todo"},
		}},
		{Code: "PRJ-HIS-LINK", Name: "Partner clinic HIS interface", Customer: "Partner Clinic Network (demo)", Tasks: []ProjectTask{
			{"T1", "HL7 interface mapping", "in_progress"}, {"T2", "User acceptance testing", "todo"},
		}},
	}
	for _, t := range []Timesheet{
		{Date: at(-9), EmployeeID: "EMP-018", ProjectCode: "PRJ-JCI-27", TaskID: "T1", Minutes: 420},
		{Date: at(-6), EmployeeID: "EMP-018", ProjectCode: "PRJ-JCI-27", TaskID: "T2", Minutes: 300},
		{Date: at(-5), EmployeeID: "EMP-002", ProjectCode: "PRJ-JCI-27", TaskID: "T2", Minutes: 90},
		{Date: at(-4), EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T1", Minutes: 450, Billable: true, RateSatangPerHour: 1_800_00},
		{Date: at(-3), EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T1", Minutes: 195, Billable: true, RateSatangPerHour: 1_800_00},
		{Date: at(-1), EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T2", Minutes: 50, Billable: true, RateSatangPerHour: 1_850_00},
	} {
		if err := o.logTime(t); err != nil {
			return err
		}
	}
	for _, bom := range []BOM{
		{Product: "KIT-LAP", Name: "Laparotomy pack", Components: []BOMLine{{"SUP-GAUZE-4", 20}, {"SUP-DRAPE", 2}, {"SUP-GLOVE-7", 4}, {"SUP-SUTURE-30", 3}}},
		{Product: "KIT-CSEC", Name: "Caesarean section pack", Components: []BOMLine{{"SUP-GAUZE-4", 30}, {"SUP-DRAPE", 3}, {"SUP-GLOVE-7", 6}, {"SUP-SUTURE-30", 4}}},
	} {
		if err := o.addBOM(bom, &b.sc); err != nil {
			return err
		}
	}
	// The second order runs out of sutures, so it waits with a partial reservation.
	for _, mo := range []struct {
		product string
		qty     int64
	}{{"KIT-LAP", 40}, {"KIT-CSEC", 50}} {
		if _, err := b.confirmMO(mo.product, mo.qty, "WH-CSSD", today); err != nil {
			return err
		}
	}
	for _, v := range []Vehicle{
		{Code: "AMB-01", Plate: "1กข 1234 กรุงเทพมหานคร", Kind: "ambulance_als", Status: "available", OdometerKm: 48_210, NextServiceKm: 50_000, InsuranceExpiry: at(200), ActExpiry: at(15)},
		{Code: "AMB-02", Plate: "1กข 5678 กรุงเทพมหานคร", Kind: "ambulance_bls", Status: "available", OdometerKm: 91_450, NextServiceKm: 90_000, InsuranceExpiry: at(-2), ActExpiry: at(120)},
		{Code: "AMB-03", Plate: "2กค 2468 สมุทรปราการ", Kind: "ambulance_als", Status: "available", OdometerKm: 12_300, NextServiceKm: 20_000, InsuranceExpiry: at(310), ActExpiry: at(310)},
		{Code: "VAN-01", Plate: "3ขค 1357 กรุงเทพมหานคร", Kind: "van", Status: "maintenance", OdometerKm: 150_220, NextServiceKm: 150_000, InsuranceExpiry: at(90), ActExpiry: at(90)},
	} {
		if err := o.addVehicle(v); err != nil {
			return err
		}
	}
	_, err := o.dispatch("AMB-03", "Inter-facility ICU transfer", "Partner hospital ICU", ago(40*time.Minute))
	return err
}
