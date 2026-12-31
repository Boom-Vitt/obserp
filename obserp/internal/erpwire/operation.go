package erpwire

import "errors"

var ErrBadArguments = errors.New("invalid application operation arguments")

// ActionResponse separates navigation/invalidation from the original action's
// value. Queries may return their DTO directly. The transport never interprets
// an arbitrary returned object as navigation or as executable instructions.
type ActionResponse struct {
	Value    any
	Redirect string
	Refresh  []string
}
