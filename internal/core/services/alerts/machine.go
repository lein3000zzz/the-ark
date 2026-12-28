package alerts

import (
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// verdict is what a rule makes of a reading.
type verdict int

const (
	good verdict = iota
	// between is neither bad enough to fire nor good enough for it to be over.
	between
	bad
)

// outcome is what a reading led to.
type outcome int

const (
	nothing outcome = iota
	// began means that it is bad for the first time.
	began
	fired
	// reminded means that an expiry reached the next milestone.
	reminded
	resolved
)

// reading is what a rule sees of one entity at one time.
type reading struct {
	entity string
	// label is what people call the entity.
	label   string
	verdict verdict
	value   *float64
	reason  string
	// signal is what was looked at, or nil for the source as a whole.
	signal *domain.Signal
	// since is when it was last heard of, for silence: that began then, and not when it was noticed.
	since time.Time
	// milestone is for an expiry: the one that was reached, or 0.
	milestone int
}

// step takes a state on by one reading. It is the same for what is measured now, for what was measured
// last week, and for a test, and touches nothing but the state it returns.
func step(rule domain.AlertRule, state domain.AlertState, seen reading, at time.Time) (domain.AlertState, outcome) {
	// For silence, this is when it was last heard of, which is not now.
	if rule.Type != domain.RuleNoData || seen.verdict != bad {
		state.LastEvalAt = at
	}

	state.LastValue, state.LastReason = seen.value, seen.reason
	if seen.label != "" {
		state.LastLabel = seen.label
	}

	if state.Phase.Firing() {
		if seen.verdict == good {
			return settled(state), resolved
		}

		state.BadSamples++

		if seen.milestone > 0 && (state.ExpiryBucket == 0 || seen.milestone < state.ExpiryBucket) {
			state.ExpiryBucket = seen.milestone

			return state, reminded
		}

		return state, nothing
	}

	if seen.verdict != bad {
		return settled(state), nothing
	}

	result := nothing

	if state.Phase != domain.PhasePending || state.FirstBadAt == nil {
		state.Phase, state.FirstBadAt, state.BadSamples = domain.PhasePending, &at, 0
		result = began
	}

	state.BadSamples++

	if state.BadSamples < rule.MinSamples() || at.Sub(*state.FirstBadAt) < rule.Hold() {
		return state, result
	}

	state.Phase, state.ExpiryBucket = domain.PhaseFiring, seen.milestone
	if rule.Type == domain.RuleNoData {
		state.Phase = domain.PhaseNoData
	}

	return state, fired
}

// settled is a state that is fine. A mute that was for as long as it was bad ends with that.
func settled(state domain.AlertState) domain.AlertState {
	state.Phase, state.FirstBadAt, state.BadSamples, state.ExpiryBucket = domain.PhaseOK, nil, 0, 0
	state.MuteUntilRecovered = false

	return state
}
