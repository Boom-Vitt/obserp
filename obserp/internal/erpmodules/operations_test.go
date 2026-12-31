package erpmodules

import (
	"slices"
	"testing"
	"time"
)

func TestWorkOrdersAndMaintenanceAlerts(t *testing.T) {
	b := demoBook(t)
	for priority, due := range map[string]time.Duration{"urgent": 4 * time.Hour, "high": 24 * time.Hour, "normal": 72 * time.Hour, "low": 168 * time.Hour} {
		wo := must[WorkOrder](t)(b.CreateWorkOrder(WorkOrderRequest{EquipmentCode: "BME-INFP-12", Type: "corrective", Priority: priority, Summary: "Occlusion alarm on every start"}, testNow))
		if wo.Status != "open" || !wo.OpenedAt.Equal(testNow) || wo.DueBy.Sub(wo.OpenedAt) != due {
			t.Errorf("%s work order = %+v", priority, wo)
		}
	}
	for _, c := range []struct {
		req  WorkOrderRequest
		want error
	}{
		{WorkOrderRequest{"BME-NOPE", "corrective", "high", "x"}, ErrUnknownEquipment},
		{WorkOrderRequest{"BME-INFP-12", "replace", "high", "x"}, ErrBadChoice},
		{WorkOrderRequest{"BME-INFP-12", "corrective", "asap", "x"}, ErrBadChoice},
		{WorkOrderRequest{"BME-INFP-12", "corrective", "high", " "}, ErrBadText},
		{WorkOrderRequest{"", "corrective", "high", "x"}, ErrBadReference},
	} {
		_, err := b.CreateWorkOrder(c.req, testNow)
		wantErr(t, err, c.want)
	}
	ov := overviewOf(t, b, testNow).Operations
	if len(ov.WorkOrders) != 7 || ov.WorkOrders[0].No != "WO-00007" {
		t.Fatalf("work orders = %+v", ov.WorkOrders)
	}
	byCode := map[string]EquipmentStatus{}
	for _, e := range ov.Equipment {
		byCode[e.Code] = e
	}
	vent, defib, chiller, pump := byCode["BME-VENT-01"], byCode["BME-DEFIB-03"], byCode["FAC-CHILLER-02"], byCode["BME-INFP-12"]
	if !vent.PMOverdue || vent.PMDueInDays != -5 || vent.CalibrationStatus != "due" || *vent.CalibrationDaysLeft != 20 || vent.OpenWorkOrders != 1 {
		t.Errorf("ventilator = %+v", vent)
	}
	if defib.CalibrationStatus != "expired" || *defib.CalibrationDaysLeft != -3 || defib.PMOverdue {
		t.Errorf("defibrillator = %+v", defib)
	}
	if chiller.CalibrationStatus != "not_required" || chiller.CalibrationDaysLeft != nil || chiller.NextPMDue != "2027-01-10" {
		t.Errorf("chiller = %+v", chiller)
	}
	if pump.OpenWorkOrders != 4 {
		t.Errorf("pump open work orders = %d", pump.OpenWorkOrders)
	}
}

func TestHelpdeskSLAEscalation(t *testing.T) {
	b := NewBook()
	tk := must[Ticket](t)(b.CreateTicket(TicketRequest{Category: "facility", Priority: "critical", Location: "ICU wing", Summary: "Medical gas pressure low"}, testNow))
	if tk.No != "HD-00001" || tk.ResponseDue.Sub(tk.OpenedAt) != 15*time.Minute || tk.ResolveDue.Sub(tk.OpenedAt) != 4*time.Hour || tk.Status != "open" {
		t.Fatalf("ticket = %+v", tk)
	}
	at := func(d time.Duration) TicketStatus { return ticketStatus(tk, tk.OpenedAt.Add(d)) }
	if st := at(15 * time.Minute); st.Escalated || st.ResponseBreached {
		t.Errorf("at the response deadline = %+v", st)
	}
	if st := at(16 * time.Minute); !st.Escalated || st.EscalationLevel != 1 || !st.ResponseBreached || st.ResolveBreached {
		t.Errorf("after the response deadline = %+v", st)
	}
	if st := at(4*time.Hour + time.Minute); st.EscalationLevel != 2 || !st.ResolveBreached {
		t.Errorf("after the resolution deadline = %+v", st)
	}
	answered := tk
	answered.RespondedAt, answered.Status = tk.OpenedAt.Add(10*time.Minute), "in_progress"
	if st := ticketStatus(answered, tk.OpenedAt.Add(time.Hour)); st.Escalated || st.ResponseBreached {
		t.Errorf("answered in time = %+v", st)
	}
	late := tk
	late.RespondedAt, late.ResolvedAt, late.Status = tk.OpenedAt.Add(20*time.Minute), tk.OpenedAt.Add(5*time.Hour), "resolved"
	if st := ticketStatus(late, tk.OpenedAt.Add(6*time.Hour)); st.Escalated || !st.ResponseBreached || !st.ResolveBreached {
		t.Errorf("resolved late = %+v", st)
	}
	for _, req := range []TicketRequest{
		{Category: "catering", Priority: "low", Location: "x", Summary: "x"},
		{Category: "it", Priority: "p1", Location: "x", Summary: "x"},
	} {
		_, err := b.CreateTicket(req, testNow)
		wantErr(t, err, ErrBadChoice)
	}
	_, err := b.CreateTicket(TicketRequest{Category: "it", Priority: "low", Location: "OPD\r\n", Summary: "x"}, testNow)
	wantErr(t, err, ErrBadText)

	ov := overviewOf(t, demoBook(t), testNow).Operations
	if ov.EscalatedTickets != 2 || len(ov.SLAPolicies) != 4 || ov.SLAPolicies[0] != (SLAPolicy{"critical", 15, 240}) {
		t.Fatalf("seeded helpdesk = %+v", ov)
	}
	levels := map[string]int{}
	for _, s := range ov.Tickets {
		levels[s.Priority] = s.EscalationLevel
	}
	if levels["critical"] != 1 || levels["high"] != 2 || levels["medium"] != 0 || levels["low"] != 0 {
		t.Fatalf("escalation levels = %v", levels)
	}
}

func TestTimesheetsValueBillableTime(t *testing.T) {
	b := demoBook(t)
	o := &b.ops
	ov := overviewOf(t, b, testNow).Operations
	link := ov.Projects[1]
	// 450 + 195 minutes at 1,800 THB/h and 50 at 1,850 THB/h: 13,500 + 5,850 + 1,541.67.
	if link.Code != "PRJ-HIS-LINK" || link.BillableMinutes != 695 || link.BillableSatang != 20_891_67 || len(link.Timesheets) != 3 {
		t.Fatalf("billable project = %+v", link)
	}
	if jci := ov.Projects[0]; jci.LoggedMinutes != 810 || jci.BillableMinutes != 0 || jci.BillableSatang != 0 {
		t.Fatalf("internal project = %+v", jci)
	}
	for _, c := range []struct {
		ts   Timesheet
		want error
	}{
		{Timesheet{Date: testToday, EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T9", Minutes: 60}, ErrUnknownTask},
		{Timesheet{Date: testToday, EmployeeID: "EMP-019", ProjectCode: "PRJ-NOPE", TaskID: "T1", Minutes: 60}, ErrUnknownTask},
		{Timesheet{Date: testToday, EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T1", Minutes: 0}, ErrBadQuantity},
		{Timesheet{Date: testToday, EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T1", Minutes: 1_441}, ErrBadQuantity},
		{Timesheet{Date: testToday, EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T1", Minutes: 60, Billable: true}, ErrBadAmount},
		{Timesheet{Date: testToday, EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T1", Minutes: 60, Billable: true, RateSatangPerHour: maxHourlyRateSatang + 1}, ErrBadAmount},
	} {
		wantErr(t, o.logTime(c.ts), c.want)
	}
	if err := o.logTime(Timesheet{Date: testToday, EmployeeID: "EMP-019", ProjectCode: "PRJ-HIS-LINK", TaskID: "T2", Minutes: 1, Billable: true, RateSatangPerHour: 1_00}); err != nil {
		t.Fatal(err)
	}
	if got := o.timesheets[len(o.timesheets)-1].AmountSatang; got != 2 { // 100 satang / 60 rounds to 2
		t.Fatalf("one billable minute at 1 THB/h = %d satang", got)
	}
}

func TestFleetDispatchNeedsValidCover(t *testing.T) {
	b := demoBook(t)
	o := &b.ops
	_, err := o.dispatch("AMB-02", "ER pick-up", "Bang Na", testNow)
	wantErr(t, err, ErrNotRoadworthy)
	_, err = o.dispatch("AMB-03", "ER pick-up", "Bang Na", testNow)
	wantErr(t, err, ErrVehicleBusy)
	_, err = o.dispatch("AMB-99", "ER pick-up", "Bang Na", testNow)
	wantErr(t, err, ErrUnknownVehicle)
	_, err = o.dispatch("AMB-01", "", "Bang Na", testNow)
	wantErr(t, err, ErrBadText)
	trip := must[Trip](t)(o.dispatch("AMB-01", "ER pick-up", "Bang Na", testNow))
	if trip.No != "TRIP-00002" || trip.StartKm != 48_210 || !trip.DispatchedAt.Equal(testNow) {
		t.Fatalf("trip = %+v", trip)
	}
	_, err = o.dispatch("AMB-01", "Second call", "Samut Prakan", testNow)
	wantErr(t, err, ErrVehicleBusy)
	// Cover that expires today still holds today; the day after it does not.
	v := Vehicle{Code: "AMB-T", Plate: "test", Kind: "van", Status: "available", InsuranceExpiry: testToday, ActExpiry: testToday}
	if err := o.addVehicle(v); err != nil {
		t.Fatal(err)
	}
	_, err = o.dispatch("AMB-T", "Shuttle", "Depot", testNow.Add(24*time.Hour))
	wantErr(t, err, ErrNotRoadworthy)
	must[Trip](t)(o.dispatch("AMB-T", "Shuttle", "Depot", testNow))

	alerts := map[string][]string{}
	for _, v := range overviewOf(t, b, testNow).Operations.Vehicles {
		alerts[v.Code] = v.Alerts
	}
	if !slices.Equal(alerts["AMB-01"], []string{"act_due"}) || !slices.Equal(alerts["AMB-02"], []string{"insurance_expired", "service_due"}) ||
		len(alerts["AMB-03"]) != 0 || !slices.Equal(alerts["VAN-01"], []string{"service_due"}) {
		t.Fatalf("alerts = %v", alerts)
	}
	wantErr(t, o.addVehicle(Vehicle{Code: "X-1", Plate: "x", Kind: "tank", Status: "available", InsuranceExpiry: testToday, ActExpiry: testToday}), ErrBadChoice)
}
