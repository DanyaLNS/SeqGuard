// Package features calculates observation vectors from a single session's journal.
package features

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"example.com/activitylab/backend/internal/operations"
)

const SchemaVersion = "1"

type Direction string

const (
	Incoming Direction = "incoming"
	Outgoing Direction = "outgoing"
)

type Event struct {
	Sequence     int64
	RegisteredAt time.Time
	Direction    Direction
	Kind         operations.Kind
	PayloadBytes int64
	Client       *operations.ClientContext
}

// Window limits the prefix ending at the current request. Zero disables a limit.
// MaxAge uses the closed interval [current time - MaxAge, current time].
// MaxEvents keeps the last N eligible events by sequence, including the current event.
type Window struct {
	MaxAge    time.Duration
	MaxEvents int
}

type Availability uint8

const (
	Missing Availability = iota
	Measured
	InsufficientHistory
)

type Value struct {
	Number       float64
	Availability Availability
}

// FieldNames returns the fields in schema order. Extended fields follow the base fields.
func FieldNames(extended bool) []string {
	fields := []string{
		"event_count", "incoming_operation_count",
		"incoming_bytes", "outgoing_bytes",
		"read_count", "update_count",
		"payload_bytes_min", "payload_bytes_max", "payload_bytes_mean",
		"incoming_gap_seconds_min", "incoming_gap_seconds_max", "incoming_gap_seconds_mean",
		"source_ip_observed", "source_ip_is_ipv6",
		"user_agent_present", "json_content", "origin_present",
	}
	if extended {
		for _, name := range []string{"read_to_read", "read_to_update", "update_to_read", "update_to_update"} {
			fields = append(fields, name+"_frequency", name+"_mean_seconds")
		}
	}
	return fields
}

// Calculate includes the current incoming event and disregards every later sequence,
// even when its timestamp precedes the current timestamp. The input may be unordered.
func Calculate(events []Event, window Window, currentSequence int64) (base, extended []Value, err error) {
	prefix, err := selectWindow(events, window, currentSequence)
	if err != nil {
		return nil, nil, err
	}

	var sizes, gaps summary
	var incomingCount, reads, updates int
	var incomingBytes, outgoingBytes float64
	var previous Event
	var transitionCounts [4]int
	var transitionGaps [4]summary
	for _, event := range prefix {
		size := float64(event.PayloadBytes)
		sizes.add(size)
		if event.Direction == Outgoing {
			outgoingBytes += size
			continue
		}
		incomingBytes += size
		if event.Kind == operations.Read {
			reads++
		} else {
			updates++
		}
		if incomingCount > 0 {
			index := kindIndex(previous.Kind)*2 + kindIndex(event.Kind)
			transitionCounts[index]++
			if !previous.RegisteredAt.IsZero() && !event.RegisteredAt.IsZero() && !event.RegisteredAt.Before(previous.RegisteredAt) {
				gap := event.RegisteredAt.Sub(previous.RegisteredAt).Seconds()
				gaps.add(gap)
				transitionGaps[index].add(gap)
			}
		}
		previous = event
		incomingCount++
	}

	base = []Value{
		measured(float64(len(prefix))), measured(float64(incomingCount)),
		measured(incomingBytes), measured(outgoingBytes),
		measured(float64(reads)), measured(float64(updates)),
	}
	base = append(base, sizes.values(Missing)...)
	gapAvailability := Missing
	if incomingCount < 2 {
		gapAvailability = InsufficientHistory
	}
	base = append(base, gaps.values(gapAvailability)...)
	base = append(base, clientValues(prefix[len(prefix)-1].Client)...)

	extended = slices.Clone(base)
	pairs := incomingCount - 1
	for i, count := range transitionCounts {
		if pairs == 0 {
			unknown := Value{Availability: InsufficientHistory}
			extended = append(extended, unknown, unknown)
			continue
		}
		mean := Value{Availability: Missing}
		if transitionGaps[i].count > 0 {
			mean = measured(transitionGaps[i].mean)
		}
		extended = append(extended, measured(float64(count)/float64(pairs)), mean)
	}
	return base, extended, nil
}

func selectWindow(events []Event, window Window, currentSequence int64) ([]Event, error) {
	if window.MaxAge < 0 || window.MaxEvents < 0 || currentSequence < 1 {
		return nil, fmt.Errorf("invalid window or current sequence")
	}
	var prefix []Event
	for _, event := range events {
		if event.Sequence <= currentSequence {
			prefix = append(prefix, event)
		}
	}
	slices.SortFunc(prefix, func(a, b Event) int {
		return cmp.Compare(a.Sequence, b.Sequence)
	})
	if len(prefix) == 0 || prefix[len(prefix)-1].Sequence != currentSequence || prefix[len(prefix)-1].Direction != Incoming {
		return nil, fmt.Errorf("sequence %d must identify an incoming event", currentSequence)
	}
	for i, event := range prefix {
		if event.Sequence < 1 || (i > 0 && prefix[i-1].Sequence == event.Sequence) || event.PayloadBytes < 0 {
			return nil, fmt.Errorf("invalid or duplicate event at sequence %d", event.Sequence)
		}
		switch event.Direction {
		case Incoming:
			if event.Kind != operations.Read && event.Kind != operations.Update {
				return nil, fmt.Errorf("unknown operation kind at sequence %d", event.Sequence)
			}
		case Outgoing:
		default:
			return nil, fmt.Errorf("unknown event direction at sequence %d", event.Sequence)
		}
	}

	if window.MaxAge > 0 {
		anchor := prefix[len(prefix)-1].RegisteredAt
		if anchor.IsZero() {
			return nil, fmt.Errorf("a time window requires the current registration time")
		}
		lower := anchor.Add(-window.MaxAge)
		prefix = slices.DeleteFunc(prefix, func(event Event) bool {
			at := event.RegisteredAt
			return at.IsZero() || at.Before(lower) || at.After(anchor)
		})
	}
	if window.MaxEvents > 0 && len(prefix) > window.MaxEvents {
		prefix = prefix[len(prefix)-window.MaxEvents:]
	}
	return prefix, nil
}

type summary struct {
	count          int
	min, max, mean float64
}

func (s *summary) add(value float64) {
	if s.count == 0 {
		s.min, s.max = value, value
	}
	s.min, s.max = min(s.min, value), max(s.max, value)
	s.count++
	s.mean += (value - s.mean) / float64(s.count)
}

func (s summary) values(unavailable Availability) []Value {
	if s.count == 0 {
		value := Value{Availability: unavailable}
		return []Value{value, value, value}
	}
	return []Value{measured(s.min), measured(s.max), measured(s.mean)}
}

func kindIndex(kind operations.Kind) int {
	if kind == operations.Update {
		return 1
	}
	return 0
}

func clientValues(client *operations.ClientContext) []Value {
	if client == nil {
		return make([]Value, 5)
	}
	observed, family := measured(0), Value{Availability: Missing}
	if ip, err := netip.ParseAddr(client.SourceIP); err == nil {
		observed, family = measured(1), flag(ip.Unmap().Is6())
	}
	return []Value{
		observed, family, flag(client.UserAgentPresent), flag(client.JSONContent), flag(client.OriginPresent),
	}
}

func measured(number float64) Value {
	return Value{Number: number, Availability: Measured}
}

func flag(value bool) Value {
	if value {
		return measured(1)
	}
	return measured(0)
}
