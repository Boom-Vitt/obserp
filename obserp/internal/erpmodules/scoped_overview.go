package erpmodules

import "slices"

// scopeDepartments filters detached overview rows and recomputes payroll totals
// from the visible payslips. Saved runs share their source slice with the book.
func (ov *Overview) scopeDepartments(allowed func(module, dept string) bool) {
	departments := map[string]string{}
	hr := &ov.HR
	for _, e := range hr.Employees {
		departments[e.ID] = e.Department
	}
	staff := func(module, id string) bool { dept, ok := departments[id]; return ok && allowed(module, dept) }
	hr.Employees = slices.DeleteFunc(hr.Employees, func(e Employee) bool { return !staff("hr", e.ID) })
	for i, e := range hr.Employees {
		if !staff("payroll", e.ID) {
			hr.Employees[i].MonthlySalarySatang = 0
		}
	}
	hr.Leave = slices.DeleteFunc(hr.Leave, func(l LeaveRecord) bool { return !staff("hr", l.EmployeeID) })
	hr.Credentials = slices.DeleteFunc(hr.Credentials, func(c CredentialStatus) bool { return !staff("credentialing", c.EmployeeID) })
	hr.Documents = slices.DeleteFunc(hr.Documents, func(d DocumentStatus) bool { return !allowed("dms", d.Department) })
	hr.Roster.Violations = slices.DeleteFunc(hr.Roster.Violations, func(v RosterViolation) bool { return !staff("rosters", v.EmployeeID) })
	n := len(hr.Roster.Assignments)
	hr.Roster.Assignments = slices.DeleteFunc(hr.Roster.Assignments, func(a ShiftAssignment) bool { return !staff("rosters", a.EmployeeID) })
	if len(hr.Roster.Assignments) != n {
		hr.Roster.Coverage = nil
	}
	filterRun := func(run PayrollRun) PayrollRun {
		run.Payslips = slices.Clone(run.Payslips)
		run.Payslips = slices.DeleteFunc(run.Payslips, func(p Payslip) bool {
			if staff("payroll", p.EmployeeRef) {
				return false
			}
			run.GrossSatang -= p.GrossSatang
			run.SSOEmployeeSatang -= p.SSOEmployeeSatang
			run.SSOEmployerSatang -= p.SSOEmployerSatang
			run.WHTSatang -= p.WHTSatang
			run.NetPaySatang -= p.NetPaySatang
			return true
		})
		return run
	}
	hr.Payroll = filterRun(hr.Payroll)
	for i, run := range hr.SavedPayroll {
		hr.SavedPayroll[i] = filterRun(run)
	}
	sc := &ov.SupplyChain
	sc.Movements = slices.DeleteFunc(sc.Movements, func(m StockMove) bool { return !allowed("inventory", m.Department) })
}

// EmployeeDepartment reads the authoritative staff assignment for a write.
func (b *Book) EmployeeDepartment(id string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range b.hr.employees {
		if e.ID == id {
			return e.Department, nil
		}
	}
	return "", ErrUnknownEmployee
}
