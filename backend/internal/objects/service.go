package objects

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrUnauthenticated = errors.New("unknown test account")
	ErrPolicyDenied    = errors.New("publication requires a review interval after reading")
	ErrForbidden       = errors.New("edit access required")
	ErrInvalidChange   = errors.New("state and positive expectedVersion are required")
	ErrNotFound        = errors.New("object not found")
	ErrConflict        = errors.New("object version conflict")
)

type Object struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Version int64  `json:"version"`
}

type Store interface {
	Get(ctx context.Context, id string) (Object, error)
	Update(ctx context.Context, id, state string, expectedVersion int64) (Object, error)
}

type Service struct {
	store Store
}

func NewService(store Store) *Service {
	return &Service{store: store}
}

type role int

const (
	observer role = iota + 1
	editor
)

func accountRole(token string) role {
	switch token {
	case "test-observer":
		return observer
	case "test-editor":
		return editor
	default:
		return 0
	}
}

func (s *Service) Get(ctx context.Context, token, id string) (Object, error) {
	if accountRole(token) == 0 {
		return Object{}, ErrUnauthenticated
	}
	return s.store.Get(ctx, id)
}

func (s *Service) Update(ctx context.Context, token, id, state string, expectedVersion int64) (Object, error) {
	switch accountRole(token) {
	case 0:
		return Object{}, ErrUnauthenticated
	case observer:
		return Object{}, ErrForbidden
	}
	if strings.TrimSpace(state) == "" || strings.ContainsRune(state, 0) || expectedVersion < 1 {
		return Object{}, ErrInvalidChange
	}
	return s.store.Update(ctx, id, state, expectedVersion)
}
