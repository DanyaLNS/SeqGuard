package postgres

import (
	"context"
	"crypto/rand"
	"errors"

	"example.com/activitylab/backend/internal/objects"
	"example.com/activitylab/backend/internal/operations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Journal struct {
	pool *pgxpool.Pool
}

func NewJournal(pool *pgxpool.Pool) *Journal {
	return &Journal{pool: pool}
}

func (j *Journal) Session(ctx context.Context, id string) (string, error) {
	if id == "" {
		id = rand.Text()
		_, err := j.pool.Exec(ctx, "INSERT INTO activity_sessions (id) VALUES ($1)", id)
		return id, err
	}
	err := j.pool.QueryRow(ctx, "SELECT id FROM activity_sessions WHERE id = $1", id).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", operations.ErrUnknownSession
	}
	return id, err
}

func (j *Journal) OpenSocket(ctx context.Context, sessionID string, client operations.ClientContext) (string, error) {
	id := rand.Text()
	_, err := j.pool.Exec(ctx, `
		INSERT INTO activity_connections (id, session_id, client_context)
		VALUES ($1, $2, $3)
	`, id, sessionID, client)
	return id, err
}

func (j *Journal) Begin(ctx context.Context, op operations.Operation) error {
	return pgx.BeginFunc(ctx, j.pool, func(tx pgx.Tx) error {
		inserted, err := tx.Exec(ctx, `
			INSERT INTO activity_operations (id, session_id, connection_id, protocol, kind, client_context)
			VALUES ($1, $2, NULLIF($3, ''), $4, $5, $6)
			ON CONFLICT (id) DO NOTHING
		`, op.ID, op.SessionID, op.ConnectionID, op.Protocol, op.Kind, op.Client)
		if err != nil || inserted.RowsAffected() == 0 {
			return err
		}
		return appendEvent(ctx, tx, op, "incoming", op.InputSize)
	})
}

func (j *Journal) Complete(ctx context.Context, op operations.Operation, execute func(objects.Store) (operations.RecordedResult, error)) error {
	return pgx.BeginFunc(ctx, j.pool, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, `
			SELECT id FROM activity_operations WHERE id = $1 AND session_id = $2 FOR UPDATE
		`, op.ID, op.SessionID).Scan(&id); err != nil {
			return err
		}

		var done bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM activity_events WHERE operation_id = $1 AND direction = 'outgoing')
		`, op.ID).Scan(&done); err != nil {
			return err
		}
		if done {
			return operations.ErrAlreadyCompleted
		}

		result, err := execute(publicationStore{ObjectStore: &ObjectStore{db: tx}, tx: tx, operation: op})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO activity_outcomes (operation_id, status) VALUES ($1, $2)", op.ID, result.Status); err != nil {
			return err
		}
		return appendEvent(ctx, tx, op, "outgoing", result.Size)
	})
}

func appendEvent(ctx context.Context, tx pgx.Tx, op operations.Operation, direction string, size int) error {
	// The row lock orders committed registrations within this session.
	_, err := tx.Exec(ctx, `
		WITH allocated AS (
			UPDATE activity_sessions SET last_sequence = last_sequence + 1
			WHERE id = $1 RETURNING last_sequence
		)
		INSERT INTO activity_events (session_id, operation_id, sequence, direction, payload_bytes)
		SELECT $1, $2, last_sequence, $3, $4 FROM allocated
	`, op.SessionID, op.ID, direction, size)
	return err
}
