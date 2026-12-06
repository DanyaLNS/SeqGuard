package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/activitylab/backend/internal/httpapi"
	"example.com/activitylab/backend/internal/objects"
	"example.com/activitylab/backend/internal/operations"
	"github.com/gorilla/websocket"
)

type delayedRead struct {
	*Journal
	started chan struct{}
	release chan struct{}
}

func (j delayedRead) Complete(ctx context.Context, op operations.Operation, execute func(objects.Store) (operations.RecordedResult, error)) error {
	if op.Protocol == operations.WebSocket && op.Kind == operations.Read {
		// Once released, later reads can pass through without blocking.
		select {
		case j.started <- struct{}{}:
		default:
		}
		select {
		case <-j.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return j.Journal.Complete(ctx, op, execute)
}

type testHTTPResponse struct {
	session, operation string
	data               []byte
}

func objectRequest(t *testing.T, ctx context.Context, client *http.Client, url, method, session, body string, status int) testHTTPResponse {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, method, url+"/api/objects/test-object", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer test-editor")
	request.Header.Set("Cookie", "s=private-cookie")
	request.Header.Set("User-Agent", "private-agent")
	request.Header.Set("X-Forwarded-For", "192.0.2.123")
	if body != "" {
		request.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if session != "" {
		request.Header.Set("X-Session-ID", session)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != status {
		t.Fatalf("HTTP status = %d, want %d, body = %s", response.StatusCode, status, data)
	}
	return testHTTPResponse{response.Header.Get("X-Session-ID"), response.Header.Get("X-Operation-ID"), data}
}

type testSocketResponse struct {
	RequestID   string          `json:"requestId"`
	OperationID string          `json:"operationId"`
	Status      int             `json:"status"`
	Data        json.RawMessage `json:"data"`
}

func openTestSocket(t *testing.T, ctx context.Context, url, session string) (*websocket.Conn, string) {
	t.Helper()
	headers := http.Header{"User-Agent": {"private-ws-agent"}, "Cookie": {"session=private-cookie"}}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(url, "http")+"/api/ws?session="+session, headers)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(deadline)
		_ = conn.SetWriteDeadline(deadline)
	}
	var hello struct {
		SessionID    string `json:"sessionId"`
		ConnectionID string `json:"connectionId"`
	}
	if err := conn.ReadJSON(&hello); err != nil {
		t.Fatal(err)
	}
	if hello.SessionID != session || hello.ConnectionID == "" {
		t.Fatalf("invalid WebSocket hello: %+v", hello)
	}
	return conn, hello.ConnectionID
}

func readSocketResponse(t *testing.T, socket *websocket.Conn, requestID string, status int) testSocketResponse {
	t.Helper()
	var response testSocketResponse
	if err := socket.ReadJSON(&response); err != nil {
		t.Fatal(err)
	}
	if response.RequestID != requestID || response.Status != status || response.OperationID == "" {
		t.Fatalf("unexpected WebSocket response: %+v", response)
	}
	return response
}

func TestMixedActivityJournal(t *testing.T) {
	ctx, pool, _ := testDatabase(t)
	journal := delayedRead{NewJournal(pool), make(chan struct{}, 1), make(chan struct{})}
	server := httptest.NewServer(httpapi.New(ctx, pool.Ping, "", operations.Service{Journal: journal}))
	t.Cleanup(server.Close)

	first := objectRequest(t, ctx, server.Client(), server.URL, http.MethodGet, "", "", http.StatusOK)
	if first.session == "" || first.operation == "" {
		t.Fatal("first HTTP request did not create an identified session and operation")
	}
	const patch = `{"state":"private-http-state","expectedVersion":1}`
	second := objectRequest(t, ctx, server.Client(), server.URL, http.MethodPatch, first.session, patch, http.StatusOK)
	if second.session != first.session {
		t.Fatal("second HTTP request did not reuse the session")
	}

	socket, connection := openTestSocket(t, ctx, server.URL, first.session)
	const read = `{"id": "test-object"}`
	const update = `{"id":"test-object","state":"private-ws-state","expectedVersion":2}`
	if err := socket.WriteMessage(websocket.TextMessage, []byte(`{"requestId":"slow","type":"read","token":"test-observer","data":`+read+`}`)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-journal.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	updateFrame := []byte(`{"requestId":"fast","type":"update","token":"test-editor","data":` + update + `}`)
	if err := socket.WriteMessage(websocket.TextMessage, updateFrame); err != nil {
		t.Fatal(err)
	}
	fast := readSocketResponse(t, socket, "fast", http.StatusOK)
	close(journal.release)
	slow := readSocketResponse(t, socket, "slow", http.StatusOK)
	if string(slow.Data) != string(fast.Data) {
		t.Fatalf("delayed read = %s, update = %s", slow.Data, fast.Data)
	}
	_ = socket.Close()
	reconnected, newConnection := openTestSocket(t, ctx, server.URL, first.session)
	if newConnection == connection {
		t.Fatal("the reconnected socket reused a connection ID")
	}
	if err := reconnected.WriteMessage(websocket.TextMessage, updateFrame); err != nil {
		t.Fatal(err)
	}
	repeated := readSocketResponse(t, reconnected, "fast", http.StatusConflict)
	if repeated.OperationID == fast.OperationID {
		t.Fatal("repeated client action reused its earlier operation ID")
	}
	deniedFrame := strings.ReplaceAll(strings.ReplaceAll(string(updateFrame), "test-editor", "test-observer"), "fast", "denied")
	if err := reconnected.WriteMessage(websocket.TextMessage, []byte(deniedFrame)); err != nil {
		t.Fatal(err)
	}
	denied := readSocketResponse(t, reconnected, "denied", http.StatusForbidden)

	duplicate := operations.Operation{
		ID: first.operation, SessionID: first.session, Protocol: operations.HTTP, Kind: operations.Read,
		Client: &operations.ClientContext{SourceIP: "127.0.0.1", UserAgentPresent: true},
	}
	if err := journal.Begin(ctx, duplicate); err != nil {
		t.Fatalf("duplicate incoming delivery: %v", err)
	}
	if err := journal.Complete(ctx, duplicate, func(objects.Store) (operations.RecordedResult, error) {
		t.Error("replayed outgoing event executed the operation")
		return operations.RecordedResult{}, nil
	}); !errors.Is(err, operations.ErrAlreadyCompleted) {
		t.Fatalf("duplicate outgoing delivery: %v", err)
	}

	type entry struct {
		operation, protocol, kind, direction, connection string
		size                                             int
	}
	want := []entry{
		{first.operation, "http", "read", "incoming", "", 0},
		{first.operation, "http", "read", "outgoing", "", len(first.data)},
		{second.operation, "http", "update", "incoming", "", len(patch)},
		{second.operation, "http", "update", "outgoing", "", len(second.data)},
		{slow.OperationID, "websocket", "read", "incoming", connection, len(read)},
		{fast.OperationID, "websocket", "update", "incoming", connection, len(update)},
		{fast.OperationID, "websocket", "update", "outgoing", connection, len(fast.Data)},
		{slow.OperationID, "websocket", "read", "outgoing", connection, len(slow.Data)},
		{repeated.OperationID, "websocket", "update", "incoming", newConnection, len(update)},
		{repeated.OperationID, "websocket", "update", "outgoing", newConnection, len(repeated.Data)},
		{denied.OperationID, "websocket", "update", "incoming", newConnection, len(update)},
		{denied.OperationID, "websocket", "update", "outgoing", newConnection, len(denied.Data)},
	}
	rows, err := pool.Query(ctx, `
		SELECT e.sequence, e.registered_at, e.operation_id, o.protocol, o.kind, e.direction,
		       COALESCE(o.connection_id, ''), e.payload_bytes
		FROM activity_events e JOIN activity_operations o ON o.id = e.operation_id
		WHERE e.session_id = $1 ORDER BY e.sequence
	`, first.session)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var count int
	for rows.Next() {
		var got entry
		var sequence int
		var registeredAt time.Time
		if err := rows.Scan(&sequence, &registeredAt, &got.operation, &got.protocol, &got.kind, &got.direction, &got.connection, &got.size); err != nil {
			t.Fatal(err)
		}
		if count >= len(want) || sequence != count+1 || registeredAt.IsZero() || got != want[count] {
			t.Fatalf("unexpected event %d at %v: %+v", sequence, registeredAt, got)
		}
		count++
	}
	if rows.Err() != nil || count != len(want) {
		t.Fatalf("event count = %d, want %d, err = %v", count, len(want), rows.Err())
	}

	var metadata string
	var sockets int
	err = pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM activity_connections WHERE session_id = $1),
		       (SELECT jsonb_agg(to_jsonb(o)) FROM activity_operations o WHERE session_id = $1)::text ||
		       (SELECT jsonb_agg(to_jsonb(c)) FROM activity_connections c WHERE session_id = $1)::text
	`, first.session).Scan(&sockets, &metadata)
	if err != nil || sockets != 2 || !strings.Contains(metadata, "127.0.0.1") {
		t.Fatalf("connection metadata: count = %d, metadata = %s, err = %v", sockets, metadata, err)
	}
	for _, withheld := range []string{"private-", "test-editor", "test-observer", "192.0.2.123", "test-object", "fast", "denied"} {
		if strings.Contains(metadata, withheld) {
			t.Fatalf("journal contains private data %q", withheld)
		}
	}
}

func TestResultJournalFailureRollsBackObject(t *testing.T) {
	ctx, pool, _ := testDatabase(t)
	server := httptest.NewServer(httpapi.New(ctx, pool.Ping, "", operations.Service{Journal: NewJournal(pool)}))
	t.Cleanup(server.Close)

	if _, err := pool.Exec(ctx, `
		ALTER TABLE activity_events ADD CONSTRAINT test_reject_result
		CHECK (direction <> 'outgoing')
	`); err != nil {
		t.Fatal(err)
	}
	failed := objectRequest(t, ctx, server.Client(), server.URL, http.MethodPatch, "",
		`{"state":"must-roll-back","expectedVersion":1}`, http.StatusServiceUnavailable)
	if failed.operation == "" {
		t.Fatal("failure lost the already registered operation ID")
	}
	object, err := NewObjectStore(pool).Get(ctx, "test-object")
	if err != nil || object.State != "initial" || object.Version != 1 {
		t.Fatalf("object changed despite journal failure: %+v, err = %v", object, err)
	}
	var directions []string
	var sequence int
	if err := pool.QueryRow(ctx, `
		SELECT array_agg(e.direction ORDER BY e.sequence), s.last_sequence
		FROM activity_sessions s JOIN activity_events e ON s.id = e.session_id
		WHERE s.id = $1 AND e.operation_id = $2 GROUP BY s.id
	`, failed.session, failed.operation).Scan(&directions, &sequence); err != nil {
		t.Fatal(err)
	}
	if len(directions) != 1 || directions[0] != "incoming" || sequence != 1 {
		t.Fatalf("unexpected journal after rollback: directions = %v, sequence = %d", directions, sequence)
	}
}
