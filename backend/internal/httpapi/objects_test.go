package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"example.com/activitylab/backend/internal/objects"
	"example.com/activitylab/backend/internal/operations"
)

type memoryObjectStore struct {
	object objects.Object
}

func (s *memoryObjectStore) Get(_ context.Context, id string) (objects.Object, error) {
	if s.object.ID != id {
		return objects.Object{}, objects.ErrNotFound
	}
	return s.object, nil
}

func (s *memoryObjectStore) Update(ctx context.Context, id, state string, version int64) (objects.Object, error) {
	object, err := s.Get(ctx, id)
	if err != nil {
		return objects.Object{}, err
	}
	if object.Version != version {
		return objects.Object{}, objects.ErrConflict
	}
	object.State = state
	object.Version++
	s.object = object
	return object, nil
}

func TestObjectHTTP(t *testing.T) {
	store := &memoryObjectStore{object: objects.Object{ID: "test-object", State: "initial", Version: 1}}
	handler := New(t.Context(), func(context.Context) error { return nil }, "", operations.Service{Journal: memoryJournal{store: store}})
	const path = "/api/objects/test-object"

	for _, tc := range []struct {
		name, method, path, token, body string
		status                          int
		want                            objects.Object
	}{
		{name: "observer reads", method: http.MethodGet, path: path, token: "test-observer", status: 200, want: store.object},
		{name: "editor reads", method: http.MethodGet, path: path, token: "test-editor", status: 200, want: store.object},
		{name: "unknown account", method: http.MethodGet, path: path, token: "editor", status: 401},
		{name: "observer cannot edit", method: http.MethodPatch, path: path, token: "test-observer", body: `{"state":"denied","expectedVersion":1,"role":"editor"}`, status: 403},
		{name: "missing version", method: http.MethodPatch, path: path, token: "test-editor", body: `{"state":"changed"}`, status: 400},
		{name: "editor updates", method: http.MethodPatch, path: path, token: "test-editor", body: `{"state":"changed","expectedVersion":1}`, status: 200, want: objects.Object{ID: "test-object", State: "changed", Version: 2}},
		{name: "stale version", method: http.MethodPatch, path: path, token: "test-editor", body: `{"state":"stale","expectedVersion":1}`, status: 409},
		{name: "observer sees update", method: http.MethodGet, path: path, token: "test-observer", status: 200, want: objects.Object{ID: "test-object", State: "changed", Version: 2}},
		{name: "missing object", method: http.MethodGet, path: "/api/objects/missing", token: "test-editor", status: 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			request.Header.Set("Authorization", "Bearer "+tc.token)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.status {
				t.Fatalf("status = %d, want %d, body = %s", response.Code, tc.status, response.Body)
			}
			if tc.status == http.StatusOK {
				var got objects.Object
				if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got != tc.want {
					t.Fatalf("object = %+v, want %+v", got, tc.want)
				}
			}
		})
	}
}

type memoryJournal struct {
	store objects.Store
}

func (j memoryJournal) Session(_ context.Context, _ string) (string, error) {
	return "session", nil
}

func (j memoryJournal) OpenSocket(context.Context, string, operations.ClientContext) (string, error) {
	return "connection", nil
}

func (j memoryJournal) Begin(context.Context, operations.Operation) error {
	return nil
}

func (j memoryJournal) Complete(_ context.Context, _ operations.Operation, execute func(objects.Store) (operations.RecordedResult, error)) error {
	_, err := execute(j.store)
	return err
}
