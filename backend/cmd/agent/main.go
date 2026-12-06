package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"example.com/activitylab/backend/internal/objects"
	"example.com/activitylab/backend/internal/operations"
	"example.com/activitylab/backend/internal/scenarios"
	"github.com/gorilla/websocket"
)

func main() {
	base := flag.String("url", "http://127.0.0.1:8080", "public stand URL")
	task := flag.String("task", "poll", "poll, edit or publish")
	channel := flag.String("channel", "http", "http or websocket")
	seed := flag.Int64("seed", 1, "seed for step delays")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := run(ctx, strings.TrimRight(*base, "/"), scenarios.Start{
		Task: *task, Channel: operations.Protocol(*channel), Control: "agent", Seed: seed,
	}, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type standClient struct {
	base   string
	http   *http.Client
	run    scenarios.Run
	socket *websocket.Conn
}

func run(ctx context.Context, base string, request scenarios.Start, output io.Writer) error {
	if _, _, _, err := scenarios.Plan(request); err != nil {
		return err
	}
	client := standClient{base: base, http: &http.Client{Timeout: 5 * time.Second}}
	if err := client.control(ctx, "/api/runs", request, http.StatusCreated, &client.run); err != nil {
		return err
	}
	executionErr := client.execute(ctx, *request.Seed)
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var report scenarios.Report
	if err := client.control(finishCtx, "/api/runs/"+url.PathEscape(client.run.ID)+"/finish",
		map[string]bool{"finished": executionErr == nil}, http.StatusOK, &report); err != nil {
		return fmt.Errorf("finish run %s: %w (execution: %v)", client.run.ID, err, executionErr)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		return err
	}
	if executionErr != nil {
		return executionErr
	}
	if !report.Run.Completed {
		return fmt.Errorf("run %s is incomplete", client.run.ID)
	}
	for _, match := range report.Matches {
		allowed := *match.Observed.Status >= 200 && *match.Observed.Status < 300
		if allowed != match.Expected.Allowed || (!allowed && *match.Observed.Status != http.StatusForbidden) {
			return fmt.Errorf("run %s: observed status %d differs from expected admissibility %t", client.run.ID, *match.Observed.Status, match.Expected.Allowed)
		}
	}
	return nil
}

func (c *standClient) execute(ctx context.Context, seed int64) error {
	if c.run.Channel == operations.WebSocket {
		endpoint, err := url.Parse(c.base + "/api/ws")
		if err != nil {
			return err
		}
		switch endpoint.Scheme {
		case "http":
			endpoint.Scheme = "ws"
		case "https":
			endpoint.Scheme = "wss"
		default:
			return fmt.Errorf("unsupported URL scheme")
		}
		endpoint.RawQuery = url.Values{"session": {c.run.SessionID}}.Encode()
		socket, response, err := websocket.DefaultDialer.DialContext(ctx, endpoint.String(), nil)
		if err != nil {
			if response != nil {
				_ = response.Body.Close()
			}
			return err
		}
		c.socket = socket
		defer socket.Close()
		var hello struct {
			SessionID string `json:"sessionId"`
		}
		deadline, _ := ctx.Deadline()
		_ = socket.SetReadDeadline(deadline)
		_ = socket.SetWriteDeadline(deadline)
		if err := socket.ReadJSON(&hello); err != nil {
			return err
		}
		if hello.SessionID != c.run.SessionID {
			return fmt.Errorf("stand returned another session")
		}
	}

	random := rand.New(rand.NewSource(seed))
	current := c.run.Initial
	for i, step := range c.run.Task.Steps {
		timer := time.NewTimer(time.Duration(15+random.Intn(35)) * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		status, data, err := c.operation(ctx, i+1, step, current)
		if err != nil {
			return err
		}
		if status == http.StatusOK {
			var observed objects.Object
			if err := json.Unmarshal(data, &observed); err != nil {
				return err
			}
			if i == 0 && observed != c.run.Initial {
				return fmt.Errorf("initial object differs from fixture")
			}
			current = observed
		} else if status != http.StatusForbidden || step.ReviewMilliseconds == 0 {
			return fmt.Errorf("step %d: unexpected status %d", i+1, status)
		}
	}
	return nil
}

func (c *standClient) operation(ctx context.Context, stepNumber int, step scenarios.Step, current objects.Object) (int, json.RawMessage, error) {
	token := "test-" + c.run.Task.Role
	data := map[string]any{}
	if step.Kind == operations.Update {
		data["state"], data["expectedVersion"] = step.State, current.Version
	}
	if c.socket != nil {
		data["id"] = current.ID
		requestID := fmt.Sprint(stepNumber)
		if err := c.socket.WriteJSON(map[string]any{"requestId": requestID, "type": step.Kind, "token": token, "data": data}); err != nil {
			return 0, nil, err
		}
		var response struct {
			RequestID string          `json:"requestId"`
			Status    int             `json:"status"`
			Data      json.RawMessage `json:"data"`
		}
		if err := c.socket.ReadJSON(&response); err != nil {
			return 0, nil, err
		}
		if response.RequestID != requestID {
			return 0, nil, fmt.Errorf("unexpected response ID")
		}
		return response.Status, response.Data, nil
	}
	method := http.MethodGet
	var body io.Reader
	if step.Kind == operations.Update {
		method = http.MethodPatch
		raw, err := json.Marshal(data)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+"/api/objects/"+url.PathEscape(current.ID), body)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-Session-ID", c.run.SessionID)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	return response.StatusCode, raw, err
}

func (c *standClient) control(ctx context.Context, path string, body any, status int, output any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != status {
		return fmt.Errorf("%s returned HTTP %d", path, response.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(output)
}
