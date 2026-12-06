package features

import (
	"slices"
	"testing"
	"time"

	"example.com/activitylab/backend/internal/operations"
)

func controlTrace(kinds ...operations.Kind) []Event {
	start := time.Unix(1000, 0)
	client := &operations.ClientContext{SourceIP: "127.0.0.1", UserAgentPresent: true}
	trace := make([]Event, 0, len(kinds)+1)
	for i, kind := range kinds {
		trace = append(trace, Event{
			Sequence: int64(len(trace) + 1), RegisteredAt: start.Add(time.Duration(i) * time.Second),
			Direction: Incoming, Kind: kind, PayloadBytes: 40, Client: client,
		})
		if i == 1 {
			trace = append(trace, Event{
				Sequence: int64(len(trace) + 1), RegisteredAt: start.Add(1500 * time.Millisecond),
				Direction: Outgoing, Kind: kind, PayloadBytes: 20,
			})
		}
	}
	return trace
}

func TestControlTrace(t *testing.T) {
	a := controlTrace(operations.Read, operations.Read, operations.Update, operations.Update)
	b := controlTrace(operations.Read, operations.Update, operations.Read, operations.Update)
	baseA, extA, err := Calculate(a, Window{}, 5)
	if err != nil {
		t.Fatal(err)
	}
	baseB, extB, err := Calculate(b, Window{}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(baseA, baseB) || !slices.Equal(extA[:len(baseA)], baseA) || !slices.Equal(extB[:len(baseB)], baseB) {
		t.Fatalf("base vectors differ: %v, %v", baseA, baseB)
	}
	assertFeature(t, baseA, false, "event_count", 5, Measured)
	assertFeature(t, baseA, false, "incoming_operation_count", 4, Measured)
	assertFeature(t, baseA, false, "incoming_bytes", 160, Measured)
	assertFeature(t, baseA, false, "outgoing_bytes", 20, Measured)
	assertFeature(t, baseA, false, "read_count", 2, Measured)
	assertFeature(t, baseA, false, "update_count", 2, Measured)
	assertFeature(t, baseA, false, "payload_bytes_min", 20, Measured)
	assertFeature(t, baseA, false, "payload_bytes_max", 40, Measured)
	assertFeature(t, baseA, false, "payload_bytes_mean", 36, Measured)
	assertFeature(t, baseA, false, "incoming_gap_seconds_mean", 1, Measured)
	assertFeature(t, baseA, false, "source_ip_observed", 1, Measured)
	assertFeature(t, baseA, false, "source_ip_is_ipv6", 0, Measured)
	assertFeature(t, extA, true, "read_to_update_frequency", 1.0/3, Measured)
	assertFeature(t, extB, true, "read_to_update_frequency", 2.0/3, Measured)
	assertFeature(t, extA, true, "read_to_update_mean_seconds", 1, Measured)
	assertFeature(t, extB, true, "read_to_update_mean_seconds", 1, Measured)
	assertFeature(t, extB, true, "update_to_read_frequency", 1.0/3, Measured)
	assertFeature(t, extB, true, "read_to_read_frequency", 0, Measured)
	assertFeature(t, extB, true, "read_to_read_mean_seconds", 0, Missing)
}

func TestWindowUsesRegistrationSequenceBeforeTime(t *testing.T) {
	start := time.Unix(2000, 0)
	events := []Event{
		// Its timestamp is within the window but its registration is not yet visible.
		{Sequence: 6, RegisteredAt: start.Add(2 * time.Second), Direction: Outgoing, PayloadBytes: 100},
		{Sequence: 5, RegisteredAt: start.Add(4 * time.Second), Direction: Incoming, Kind: operations.Update},
		{Sequence: 1, RegisteredAt: start, Direction: Incoming, Kind: operations.Read},
		{Sequence: 4, RegisteredAt: start.Add(3 * time.Second), Direction: Outgoing, PayloadBytes: 5},
		{Sequence: 2, RegisteredAt: start.Add(time.Second), Direction: Incoming, Kind: operations.Update},
		{Sequence: 3, RegisteredAt: start.Add(2 * time.Second), Direction: Incoming, Kind: operations.Read},
	}
	before := slices.Clone(events)
	base, extended, err := Calculate(events, Window{MaxAge: 2 * time.Second, MaxEvents: 3}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before, events) {
		t.Fatal("input slice was modified")
	}
	assertFeature(t, base, false, "event_count", 3, Measured)
	assertFeature(t, base, false, "outgoing_bytes", 5, Measured)
	assertFeature(t, base, false, "incoming_gap_seconds_min", 2, Measured)
	assertFeature(t, extended, true, "read_to_update_frequency", 1, Measured)

	base, extended, err = Calculate(events, Window{MaxAge: 2 * time.Second, MaxEvents: 2}, 5)
	if err != nil {
		t.Fatal(err)
	}
	assertFeature(t, base, false, "event_count", 2, Measured)
	assertFeature(t, base, false, "incoming_operation_count", 1, Measured)
	assertFeature(t, extended, true, "read_to_update_frequency", 0, InsufficientHistory)
	assertFeature(t, extended, true, "read_to_update_mean_seconds", 0, InsufficientHistory)
}

func TestAvailability(t *testing.T) {
	start := time.Unix(3000, 0)
	events := []Event{
		{Sequence: 1, Direction: Incoming, Kind: operations.Read},
		{Sequence: 2, RegisteredAt: start, Direction: Incoming, Kind: operations.Read},
		{Sequence: 3, RegisteredAt: start, Direction: Incoming, Kind: operations.Update, Client: &operations.ClientContext{}},
	}
	base, ext, err := Calculate(events, Window{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertFeature(t, base, false, "payload_bytes_min", 0, Measured)
	assertFeature(t, base, false, "outgoing_bytes", 0, Measured)
	assertFeature(t, base, false, "incoming_gap_seconds_min", 0, InsufficientHistory)
	assertFeature(t, base, false, "user_agent_present", 0, Missing)

	base, ext, err = Calculate(events, Window{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	assertFeature(t, base, false, "incoming_gap_seconds_mean", 0, Measured)
	assertFeature(t, base, false, "user_agent_present", 0, Measured)
	assertFeature(t, base, false, "source_ip_observed", 0, Measured)
	assertFeature(t, base, false, "source_ip_is_ipv6", 0, Missing)
	assertFeature(t, ext, true, "read_to_read_frequency", 0.5, Measured)
	assertFeature(t, ext, true, "read_to_read_mean_seconds", 0, Missing)
	assertFeature(t, ext, true, "read_to_update_mean_seconds", 0, Measured)
}

func TestRejectsInvalidAnchor(t *testing.T) {
	events := controlTrace(operations.Read, operations.Read)
	for _, sequence := range []int64{0, 3, 4} {
		if _, _, err := Calculate(events, Window{}, sequence); err == nil {
			t.Errorf("sequence %d accepted as an incoming anchor", sequence)
		}
	}
}

func assertFeature(t *testing.T, vector []Value, extended bool, name string, number float64, availability Availability) {
	t.Helper()
	fields := FieldNames(extended)
	if len(fields) != len(vector) {
		t.Fatalf("schema has %d fields, vector has %d", len(fields), len(vector))
	}
	index := slices.Index(fields, name)
	if index < 0 {
		t.Fatalf("unknown field %q", name)
	}
	if want := (Value{Number: number, Availability: availability}); vector[index] != want {
		t.Errorf("%s = %+v, want %+v", name, vector[index], want)
	}
}
