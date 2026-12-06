package postgres

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

	"example.com/activitylab/backend/internal/objects"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_objects.sql
var objectsMigration string

//go:embed migrations/002_journal.sql
var journalMigration string

//go:embed migrations/003_scenarios.sql
var scenariosMigration string

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Serialize startup migrations for servers sharing a database.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(60417001)"); err != nil {
			return fmt.Errorf("lock migrations: %w", err)
		}
		if _, err := tx.Exec(ctx, objectsMigration); err != nil {
			return fmt.Errorf("apply migration 001_objects: %w", err)
		}
		if _, err := tx.Exec(ctx, journalMigration); err != nil {
			return fmt.Errorf("apply migration 002_journal: %w", err)
		}
		if _, err := tx.Exec(ctx, scenariosMigration); err != nil {
			return fmt.Errorf("apply migration 003_scenarios: %w", err)
		}
		return nil
	})
}

type objectQueries interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

type ObjectStore struct {
	db objectQueries
}

func NewObjectStore(pool *pgxpool.Pool) *ObjectStore {
	return &ObjectStore{db: pool}
}

func (s *ObjectStore) Get(ctx context.Context, id string) (objects.Object, error) {
	var object objects.Object
	err := s.db.QueryRow(ctx, "SELECT id, state, version FROM objects WHERE id = $1", id).
		Scan(&object.ID, &object.State, &object.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return objects.Object{}, objects.ErrNotFound
	}
	return object, err
}

func (s *ObjectStore) Update(ctx context.Context, id, state string, expectedVersion int64) (objects.Object, error) {
	var object objects.Object
	err := s.db.QueryRow(ctx, `
		UPDATE objects
		SET state = $2, version = version + 1
		WHERE id = $1 AND version = $3
		RETURNING id, state, version
	`, id, state, expectedVersion).Scan(&object.ID, &object.State, &object.Version)
	if !errors.Is(err, pgx.ErrNoRows) {
		return object, err
	}
	if _, err := s.Get(ctx, id); err != nil {
		return objects.Object{}, err
	}
	return objects.Object{}, objects.ErrConflict
}
