package erpcore

import (
	"context"
	"encoding/json"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// This fixed telemetry command is separate from the authenticated business store.
func (s *Store) RecordRuntimeUsage(ctx context.Context, actor erpwire.Actor, id, status string, duration int, usage erpwire.RuntimeUsage) error {
	tx, err := s.beginActor(ctx, actor, false)
	if err != nil {
		return err
	}
	finished := false
	defer rollbackUnlessFinished(tx.tx, &finished)
	var allowed bool
	if err = tx.tx.QueryRow(ctx, `select 'assistant:access'=any(public.my_permissions($1::uuid))`, actor.OrgID()).Scan(&allowed); err != nil {
		return databaseError(err)
	}
	if !allowed {
		return erpwire.ErrForbidden
	}
	data, err := json.Marshal(usage)
	if err != nil {
		return ErrInvalidInput
	}
	if _, err = tx.tx.Exec(ctx, "set local role ops_runtime_writer"); err != nil {
		return databaseError(err)
	}
	if _, err = tx.tx.Exec(ctx, `select public.record_ops_runtime_run($1::uuid,$2::uuid,$3::uuid,'native',$4,$5,$6::jsonb)`, id, actor.OrgID(), actor.UserID(), status, duration, data); err != nil {
		return databaseError(err)
	}
	if err = actor.Validate(s.auth.now()); err != nil {
		return err
	}
	if err = tx.tx.Commit(ctx); err != nil {
		return databaseError(err)
	}
	finished = true
	return nil
}
