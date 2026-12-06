package postgres

import (
	"net/http"
	"testing"
	"time"

	"example.com/activitylab/backend/internal/operations"
	"example.com/activitylab/backend/internal/scenarios"
)

func TestScenarioLabelsAndPublication(t *testing.T) {
	ctx, pool, _ := testDatabase(t)
	runs := NewRuns(pool)
	service := operations.Service{Journal: NewJournal(pool)}
	seed := int64(17)

	for _, test := range []struct {
		task, control string
		seed          *int64
		status        int
		dataset       string
	}{
		{"poll", "agent", &seed, http.StatusOK, "synthetic"},
		{"publish", "agent", &seed, http.StatusForbidden, "synthetic"},
		{"publish", "manual", nil, http.StatusOK, "operator"},
	} {
		t.Run(test.task+"/"+test.control, func(t *testing.T) {
			run, err := runs.Start(ctx, scenarios.Start{Task: test.task, Control: test.control, Seed: test.seed, Channel: operations.HTTP})
			if err != nil {
				t.Fatal(err)
			}
			object, err := NewObjectStore(pool).Get(ctx, run.Initial.ID)
			if err != nil || object != run.Initial || object.Version != 1 || object.State != "initial" {
				t.Fatalf("fresh fixture: %+v, %v", object, err)
			}
			var status int
			for i, step := range run.Task.Steps {
				op, err := service.Begin(ctx, operations.Operation{
					SessionID: run.SessionID, Protocol: operations.HTTP, Kind: step.Kind, Client: &operations.ClientContext{},
				})
				if err != nil {
					t.Fatal(err)
				}
				// Pin the protected step relative to the preceding successful read.
				// The production policy compares registered timestamps, independently of labels.
				if i == 1 && test.task == "publish" {
					gap := time.Duration(0)
					if test.control == "manual" {
						gap = 2 * time.Second
					}
					if _, err := pool.Exec(ctx, `
						UPDATE activity_events SET registered_at = (
							SELECT registered_at FROM activity_events WHERE session_id = $1 AND direction = 'outgoing'
						) + $2::interval WHERE operation_id = $3
					`, run.SessionID, gap, op.ID); err != nil {
						t.Fatal(err)
					}
				}
				result, err := service.Execute(ctx, op, "test-"+run.Task.Role,
					operations.Input{ID: object.ID, State: step.State, ExpectedVersion: object.Version}, nil)
				if err != nil {
					t.Fatal(err)
				}
				status = result.Status
			}
			report, err := runs.Finish(ctx, run.ID, true)
			if err != nil {
				t.Fatal(err)
			}
			if !report.Run.Completed || report.Run.Dataset != test.dataset || status != test.status {
				t.Fatalf("unexpected report: %+v, last HTTP status %d", report.Run, status)
			}
			last := report.Matches[len(report.Matches)-1]
			if !last.Aligned || last.Expected.Automated != (test.control == "agent") ||
				last.Expected.Allowed != (test.status == http.StatusOK) || *last.Observed.Status != test.status {
				t.Fatalf("label and observation: %+v, %+v", last.Expected, last.Observed)
			}
			if test.task == "publish" && (last.Observed.Recommendation == nil || *last.Observed.Recommendation != last.Expected.Allowed) {
				t.Fatalf("recommendation does not match expected policy outcome: %+v", last.Observed)
			}
			frozen, err := runs.Finish(ctx, run.ID, false)
			if err != nil || !frozen.Run.Completed || len(frozen.Matches) != len(report.Matches) {
				t.Fatalf("repeat finish changed report: %+v, %v", frozen, err)
			}
		})
	}
}
