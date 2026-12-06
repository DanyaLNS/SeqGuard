package scenarios

import (
	"errors"

	"example.com/activitylab/backend/internal/objects"
	"example.com/activitylab/backend/internal/operations"
	"example.com/activitylab/backend/internal/policy"
)

var (
	ErrInvalid  = errors.New("invalid scenario, control mode or channel")
	ErrNotFound = errors.New("run not found")
)

type Task struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	Role    string `json:"role"`
	Steps   []Step `json:"steps"`
}

type Step struct {
	Kind               operations.Kind `json:"kind"`
	State              string          `json:"state,omitempty"`
	ReviewMilliseconds int64           `json:"reviewMilliseconds,omitempty"`
}

func Tasks() []Task {
	return []Task{
		{ID: "poll", Version: 1, Title: "Опрос состояния", Role: "observer",
			Steps: []Step{{Kind: operations.Read}, {Kind: operations.Read}, {Kind: operations.Read}}},
		{ID: "edit", Version: 1, Title: "Чтение и изменение", Role: "editor",
			Steps: []Step{{Kind: operations.Read}, {Kind: operations.Update, State: "changed"}}},
		{ID: "publish", Version: 1, Title: "Публикация после проверки", Role: "editor",
			Steps: []Step{{Kind: operations.Read}, {Kind: operations.Update, State: policy.PublicationState, ReviewMilliseconds: policy.ReviewDelay.Milliseconds() + 200}}},
	}
}

type Start struct {
	Task    string              `json:"task"`
	Control string              `json:"control"`
	Channel operations.Protocol `json:"channel"`
	Seed    *int64              `json:"seed,omitempty"`
}

type Run struct {
	ID        string              `json:"id"`
	SessionID string              `json:"sessionId"`
	Task      Task                `json:"task"`
	Initial   objects.Object      `json:"initial"`
	Control   string              `json:"control"`
	Dataset   string              `json:"dataset"`
	Channel   operations.Protocol `json:"channel"`
	Seed      *int64              `json:"seed,omitempty"`
	Completed bool                `json:"completed"`
}

type Label struct {
	Kind      operations.Kind `json:"kind"`
	Automated bool            `json:"automated"`
	Allowed   bool            `json:"allowed"`
}

type Observation struct {
	OperationID    string              `json:"operationId"`
	Kind           operations.Kind     `json:"kind"`
	Channel        operations.Protocol `json:"channel"`
	Status         *int                `json:"status"`
	Recommendation *bool               `json:"recommendation"`
}

type Match struct {
	Expected *Label       `json:"expected"`
	Observed *Observation `json:"observed"`
	Aligned  bool         `json:"aligned"`
}

type Report struct {
	Run     Run     `json:"run"`
	Matches []Match `json:"matches"`
}

func Plan(request Start) (Task, string, []Label, error) {
	if request.Channel != operations.HTTP && request.Channel != operations.WebSocket {
		return Task{}, "", nil, ErrInvalid
	}
	dataset := "operator"
	switch request.Control {
	case "manual":
		if request.Seed != nil {
			return Task{}, "", nil, ErrInvalid
		}
	case "agent":
		if request.Seed == nil {
			return Task{}, "", nil, ErrInvalid
		}
		dataset = "synthetic"
	default:
		return Task{}, "", nil, ErrInvalid
	}
	for _, task := range Tasks() {
		if task.ID == request.Task {
			labels := make([]Label, 0, len(task.Steps))
			for _, step := range task.Steps {
				automated := request.Control == "agent"
				labels = append(labels, Label{
					Kind: step.Kind, Automated: automated,
					Allowed: !automated || step.ReviewMilliseconds == 0,
				})
			}
			return task, dataset, labels, nil
		}
	}
	return Task{}, "", nil, ErrInvalid
}

func Reconcile(run Run, expected []Label, observed []Observation, finished bool) Report {
	report := Report{Run: run, Matches: make([]Match, max(len(expected), len(observed)))}
	report.Run.Completed = finished && len(expected) == len(observed)
	for i := range report.Matches {
		match := &report.Matches[i]
		if i < len(expected) {
			match.Expected = &expected[i]
		}
		if i < len(observed) {
			match.Observed = &observed[i]
		}
		match.Aligned = match.Expected != nil && match.Observed != nil &&
			match.Expected.Kind == match.Observed.Kind && match.Observed.Channel == run.Channel
		if !match.Aligned || match.Observed.Status == nil {
			report.Run.Completed = false
		}
	}
	return report
}
