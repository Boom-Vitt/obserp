//go:build !race

package phiguard

import "time"

// Linear bounded scan stays around 0.1-1.2s even on a busy CI runner; an unbounded
// regression blows past 25s.
const spokenBudget = 5 * time.Second
