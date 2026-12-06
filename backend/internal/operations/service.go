package operations

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"

	"example.com/activitylab/backend/internal/objects"
)

type Kind string
type Protocol string

const (
	Read   Kind = "read"
	Update Kind = "update"

	HTTP      Protocol = "http"
	WebSocket Protocol = "websocket"
)

var (
	ErrUnknownSession   = errors.New("unknown session")
	ErrAlreadyCompleted = errors.New("operation already completed")
	ErrInvalidJSON      = errors.New("invalid JSON body")
)

type ClientContext struct {
	SourceIP         string `json:"sourceIp"`
	UserAgentPresent bool   `json:"userAgentPresent"`
	JSONContent      bool   `json:"jsonContent"`
	OriginPresent    bool   `json:"originPresent"`
}

type Operation struct {
	ID           string
	SessionID    string
	ConnectionID string
	Protocol     Protocol
	Kind         Kind
	Client       *ClientContext
	InputSize    int
}

type Input struct {
	ID              string `json:"id"`
	State           string `json:"state"`
	ExpectedVersion int64  `json:"expectedVersion"`
}

type Result struct {
	Status int
	Data   json.RawMessage
}

type RecordedResult struct {
	Size   int
	Status int
}

type Journal interface {
	Session(ctx context.Context, id string) (string, error)
	OpenSocket(ctx context.Context, sessionID string, client ClientContext) (string, error)
	Begin(ctx context.Context, operation Operation) error
	Complete(ctx context.Context, operation Operation, execute func(objects.Store) (RecordedResult, error)) error
}

type Service struct {
	Journal Journal
}

func (s Service) Begin(ctx context.Context, operation Operation) (Operation, error) {
	operation.ID = rand.Text()
	return operation, s.Journal.Begin(ctx, operation)
}

func (s Service) Execute(ctx context.Context, operation Operation, token string, input Input, inputErr error) (Result, error) {
	var result Result
	err := s.Journal.Complete(ctx, operation, func(store objects.Store) (RecordedResult, error) {
		object, err := objects.Object{}, inputErr
		if err == nil {
			service := objects.NewService(store)
			if operation.Kind == Read {
				object, err = service.Get(ctx, token, input.ID)
			} else {
				object, err = service.Update(ctx, token, input.ID, input.State, input.ExpectedVersion)
			}
		}

		var data any = object
		status := http.StatusOK
		if err != nil {
			switch {
			case errors.Is(err, objects.ErrUnauthenticated):
				status = http.StatusUnauthorized
			case errors.Is(err, objects.ErrForbidden), errors.Is(err, objects.ErrPolicyDenied):
				status = http.StatusForbidden
			case errors.Is(err, objects.ErrInvalidChange), errors.Is(err, ErrInvalidJSON):
				status = http.StatusBadRequest
			case errors.Is(err, objects.ErrNotFound):
				status = http.StatusNotFound
			case errors.Is(err, objects.ErrConflict):
				status = http.StatusConflict
			default:
				return RecordedResult{}, err
			}
			data = struct {
				Error string `json:"error"`
			}{err.Error()}
		}
		encoded, err := json.Marshal(data)
		result = Result{Status: status, Data: encoded}
		return RecordedResult{Size: len(encoded), Status: status}, err
	})
	return result, err
}
