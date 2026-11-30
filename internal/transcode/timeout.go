package transcode

import (
	"math"
	"time"
)

// TimeoutPolicy sizes a transcode job's deadline from the source duration.
//
//	timeout = clamp(Min + duration × Factor × renditions, Min, Max)
//
// Max is also River's hard job timeout, and RESCUE_STUCK_JOBS_AFTER must exceed it (validated
// at startup), so a job is only rescued when its worker is really gone.
type TimeoutPolicy struct {
	Min    time.Duration
	Max    time.Duration
	Factor float64 // seconds of budget per second of source, per rendition
}

// For returns the deadline for a source of durationSeconds producing renditions outputs.
func (p TimeoutPolicy) For(durationSeconds float64, renditions int) time.Duration {
	if renditions < 1 {
		renditions = 1
	}
	budget := durationSeconds * p.Factor * float64(renditions)
	if math.IsNaN(budget) || budget < 0 {
		budget = 0
	}
	if budget > p.Max.Seconds() { // avoid Duration overflow for absurd inputs
		return p.Max
	}
	d := p.Min + time.Duration(budget*float64(time.Second))
	return min(max(d, p.Min), p.Max)
}
