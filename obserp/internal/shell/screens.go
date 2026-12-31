package shell

import (
)

// FinanceScreen is a Next.js route the desktop window reaches after it
// opens the local ERP. These screens are the month-end close product.
// The brochure in site/ does not serve them.
type FinanceScreen struct {
	Path string
	Name string
}

// FinanceScreens are paths on the loopback Next server. The Wails window
// loads DefaultERPURL, then the operator uses these routes in that origin.
var FinanceScreens = []FinanceScreen{
	{Path: "/finance", Name: "Finance"},
	{Path: "/finance/bank", Name: "Bank lines"},
	{Path: "/finance/cash", Name: "Cash at close"},
	{Path: "/reports#month-end-close", Name: "Month-end close checklist"},
	{Path: "/reports/statements", Name: "Statements, VAT, and aging"},
	{Path: "/reports/accountant-pack", Name: "Accountant pack"},
	{Path: "/import", Name: "Sheet import"},
	{Path: "/settings", Name: "Settings and local backup"},
}
