package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/activitylab/backend/internal/objects"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testDatabase(t *testing.T) (context.Context, *pgxpool.Pool, *pgxpool.Config) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run the PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := pgx.Identifier{"objects_test_" + strings.ToLower(rand.Text())}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanup, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop test schema: %v", err)
		}
	})

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	return ctx, pool, config
}

func TestObjectsPostgres(t *testing.T) {
	ctx, pool, config := testDatabase(t)

	service := objects.NewService(NewObjectStore(pool))
	initial, err := service.Get(ctx, "test-observer", "test-object")
	if err != nil || initial.State != "initial" || initial.Version != 1 {
		t.Fatalf("initial object = %+v, err = %v", initial, err)
	}

	type updateResult struct {
		state  string
		object objects.Object
		err    error
	}
	start := make(chan struct{})
	results := make(chan updateResult, 2)
	for _, state := range []string{"first", "second"} {
		go func() {
			<-start
			object, err := service.Update(ctx, "test-editor", initial.ID, state, initial.Version)
			results <- updateResult{state: state, object: object, err: err}
		}()
	}
	close(start)

	var winner objects.Object
	var successes, conflicts int
	for range 2 {
		result := <-results
		switch {
		case result.err == nil:
			successes++
			winner = result.object
			if winner.ID != initial.ID || winner.State != result.state {
				t.Errorf("updated object = %+v, want id %q and state %q", winner, initial.ID, result.state)
			}
		case errors.Is(result.err, objects.ErrConflict):
			conflicts++
		default:
			t.Errorf("update failed: %v", result.err)
		}
	}
	if successes != 1 || conflicts != 1 || winner.Version != initial.Version+1 {
		t.Fatalf("successes = %d, conflicts = %d, winner = %+v", successes, conflicts, winner)
	}

	pool.Close()
	reopened, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := Migrate(ctx, reopened); err != nil {
		t.Fatal(err)
	}
	persisted, err := NewObjectStore(reopened).Get(ctx, initial.ID)
	if err != nil || persisted != winner {
		t.Fatalf("persisted = %+v, want %+v, err = %v", persisted, winner, err)
	}
}
