package erpwire

import (
	"context"
)

// DataAccess contains references and field names only, never personal values.
type DataAccess struct {
	View        string
	TargetType  string
	TargetIDs   []string
	Fields      []string
	RecordCount *int
}

// DataAccessRecorder grants only access-log recording to read-only tools.
type DataAccessRecorder func(context.Context, Actor, DataAccess) error
