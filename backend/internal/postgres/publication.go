package postgres

import (
	"context"
	"time"

	"example.com/activitylab/backend/internal/objects"
	"example.com/activitylab/backend/internal/operations"
	"example.com/activitylab/backend/internal/policy"
	"github.com/jackc/pgx/v5"
)

type publicationStore struct {
	*ObjectStore
	tx        pgx.Tx
	operation operations.Operation
}

func (s publicationStore) Update(ctx context.Context, id, state string, version int64) (objects.Object, error) {
	if state == policy.PublicationState {
		var ageSeconds *float64
		err := s.tx.QueryRow(ctx, `
			SELECT EXTRACT(EPOCH FROM (current.registered_at - (
				SELECT prior.registered_at
				FROM activity_events prior
				JOIN activity_operations op ON op.id = prior.operation_id
				JOIN activity_outcomes outcome ON outcome.operation_id = op.id
				WHERE prior.session_id = current.session_id AND prior.sequence < current.sequence
					AND prior.direction = 'outgoing' AND op.kind = 'read' AND outcome.status = 200
				ORDER BY prior.sequence DESC LIMIT 1
			)))::double precision
			FROM activity_events current WHERE current.operation_id = $1 AND current.direction = 'incoming'
		`, s.operation.ID).Scan(&ageSeconds)
		if err != nil {
			return objects.Object{}, err
		}
		allowed := ageSeconds != nil && policy.AllowPublication(time.Duration(*ageSeconds*float64(time.Second)), true)
		if _, err := s.tx.Exec(ctx, "INSERT INTO activity_recommendations (operation_id, allowed) VALUES ($1, $2)", s.operation.ID, allowed); err != nil {
			return objects.Object{}, err
		}
		if !allowed {
			return objects.Object{}, objects.ErrPolicyDenied
		}
	}
	return s.ObjectStore.Update(ctx, id, state, version)
}
