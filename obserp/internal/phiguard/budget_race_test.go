//go:build race

package phiguard

import "time"

// The race detector slows this scan about 5x; the budget keeps a linear-time check.
const spokenBudget = 20 * time.Second
