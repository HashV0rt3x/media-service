package video

import (
	"errors"
	"testing"
)

// allStates enumerates every valid State (ready appears twice: partial and complete).
func allStates() []State {
	var out []State
	for _, s := range AllStatuses {
		out = append(out, State{Status: s})
		if s == StatusReady {
			out = append(out, State{Status: s, Partial: true})
		}
	}
	return out
}

func st(s Status, partial bool) State { return State{Status: s, Partial: partial} }

func TestCheckTransitionAllowed(t *testing.T) {
	tests := []struct{ from, to State }{
		{st(StatusCreated, false), st(StatusUploading, false)},
		{st(StatusCreated, false), st(StatusFailed, false)},
		{st(StatusUploading, false), st(StatusUploaded, false)},
		{st(StatusUploading, false), st(StatusFailed, false)},
		{st(StatusUploaded, false), st(StatusProcessing, false)},
		{st(StatusUploaded, false), st(StatusFailed, false)},
		{st(StatusProcessing, false), st(StatusReady, true)},  // fast publish: 360p ready
		{st(StatusProcessing, false), st(StatusReady, false)}, // single-rendition source
		{st(StatusProcessing, false), st(StatusFailed, false)},
		{st(StatusReady, true), st(StatusReady, false)},      // all renditions done
		{st(StatusFailed, false), st(StatusUploaded, false)}, // admin retry
	}
	for _, tt := range tests {
		t.Run(tt.from.String()+"->"+tt.to.String(), func(t *testing.T) {
			if err := CheckTransition(tt.from, tt.to); err != nil {
				t.Fatalf("expected allowed, got %v", err)
			}
		})
	}
}

// TestCheckTransitionForbidden checks every pair of states not in the allowed list,
// so a new transition can only be enabled deliberately.
func TestCheckTransitionForbidden(t *testing.T) {
	allowedPairs := map[[2]State]bool{}
	for _, p := range []struct{ from, to State }{
		{st(StatusCreated, false), st(StatusUploading, false)},
		{st(StatusCreated, false), st(StatusFailed, false)},
		{st(StatusUploading, false), st(StatusUploaded, false)},
		{st(StatusUploading, false), st(StatusFailed, false)},
		{st(StatusUploaded, false), st(StatusProcessing, false)},
		{st(StatusUploaded, false), st(StatusFailed, false)},
		{st(StatusProcessing, false), st(StatusReady, true)},
		{st(StatusProcessing, false), st(StatusReady, false)},
		{st(StatusProcessing, false), st(StatusFailed, false)},
		{st(StatusReady, true), st(StatusReady, false)},
		{st(StatusFailed, false), st(StatusUploaded, false)},
	} {
		allowedPairs[[2]State{p.from, p.to}] = true
	}
	n := 0
	for _, from := range allStates() {
		for _, to := range allStates() {
			if allowedPairs[[2]State{from, to}] {
				continue
			}
			n++
			t.Run(from.String()+"->"+to.String(), func(t *testing.T) {
				err := CheckTransition(from, to)
				if !errors.Is(err, ErrInvalidTransition) {
					t.Fatalf("expected ErrInvalidTransition, got %v", err)
				}
			})
		}
	}
	if n != 49-11 {
		t.Fatalf("checked %d forbidden pairs, want %d", n, 49-11)
	}
}

func TestCheckTransitionMalformed(t *testing.T) {
	tests := []struct {
		name     string
		from, to State
	}{
		{"unknown from", st("bogus", false), st(StatusFailed, false)},
		{"unknown to", st(StatusCreated, false), st("bogus", false)},
		{"partial non-ready source", st(StatusProcessing, true), st(StatusReady, false)},
		{"partial non-ready target", st(StatusUploaded, false), st(StatusProcessing, true)},
		{"partial failed target", st(StatusProcessing, false), st(StatusFailed, true)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckTransition(tt.from, tt.to); !errors.Is(err, ErrInvalidTransition) {
				t.Fatalf("expected ErrInvalidTransition, got %v", err)
			}
		})
	}
}
