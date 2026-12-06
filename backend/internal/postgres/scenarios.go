package postgres

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"

	"example.com/activitylab/backend/internal/objects"
	"example.com/activitylab/backend/internal/scenarios"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Runs struct{ pool *pgxpool.Pool }

func NewRuns(pool *pgxpool.Pool) *Runs { return &Runs{pool: pool} }

func (s *Runs) Start(ctx context.Context, request scenarios.Start) (scenarios.Run, error) {
	task, dataset, labels, err := scenarios.Plan(request)
	if err != nil {
		return scenarios.Run{}, err
	}
	run := scenarios.Run{
		ID: rand.Text(), SessionID: rand.Text(), Task: task,
		Initial: objects.Object{ID: rand.Text(), State: "initial", Version: 1},
		Control: request.Control, Dataset: dataset, Channel: request.Channel, Seed: request.Seed,
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO objects (id, state, version) VALUES ($1, $2, $3)", run.Initial.ID, run.Initial.State, run.Initial.Version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO activity_sessions (id) VALUES ($1)", run.SessionID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO scenario_runs (id, session_id, dataset, metadata) VALUES ($1, $2, $3, $4)", run.ID, run.SessionID, run.Dataset, run); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO scenario_expectations (run_id, labels) VALUES ($1, $2)", run.ID, labels)
		return err
	})
	return run, err
}

func (s *Runs) Finish(ctx context.Context, id string, finished bool) (scenarios.Report, error) {
	var report scenarios.Report
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var run scenarios.Run
		var previous []byte
		err := tx.QueryRow(ctx, "SELECT metadata, report FROM scenario_runs WHERE id = $1 FOR UPDATE", id).Scan(&run, &previous)
		if errors.Is(err, pgx.ErrNoRows) {
			return scenarios.ErrNotFound
		}
		if err != nil {
			return err
		}
		if previous != nil {
			return json.Unmarshal(previous, &report)
		}

		// Freeze the observed prefix while activity registration for this session waits.
		var sessionID string
		if err := tx.QueryRow(ctx, "SELECT id FROM activity_sessions WHERE id = $1 FOR NO KEY UPDATE", run.SessionID).Scan(&sessionID); err != nil {
			return err
		}
		var expected []scenarios.Label
		if err := tx.QueryRow(ctx, "SELECT labels FROM scenario_expectations WHERE run_id = $1", id).Scan(&expected); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT o.id, o.kind, o.protocol, outcome.status, recommendation.allowed
			FROM activity_events incoming
			JOIN activity_operations o ON o.id = incoming.operation_id
			LEFT JOIN activity_outcomes outcome ON outcome.operation_id = o.id
			LEFT JOIN activity_recommendations recommendation ON recommendation.operation_id = o.id
			WHERE incoming.session_id = $1 AND incoming.direction = 'incoming'
			ORDER BY incoming.sequence
		`, run.SessionID)
		if err != nil {
			return err
		}
		observed, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (scenarios.Observation, error) {
			var observation scenarios.Observation
			err := row.Scan(&observation.OperationID, &observation.Kind, &observation.Channel, &observation.Status, &observation.Recommendation)
			return observation, err
		})
		if err != nil {
			return err
		}
		report = scenarios.Reconcile(run, expected, observed, finished)
		_, err = tx.Exec(ctx, "UPDATE scenario_runs SET report = $2, metadata = $3 WHERE id = $1", id, report, report.Run)
		return err
	})
	return report, err
}
