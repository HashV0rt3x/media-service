// Package video implements the video domain: lifecycle states and the service through which
// every state change must go.
package video

import (
	"errors"
	"fmt"
)

// Status is a video lifecycle state.
type Status string

const (
	StatusCreated    Status = "created"
	StatusUploading  Status = "uploading"
	StatusUploaded   Status = "uploaded"
	StatusProcessing Status = "processing"
	StatusReady      Status = "ready"
	StatusFailed     Status = "failed"
)

// AllStatuses lists every state, in lifecycle order.
var AllStatuses = []Status{StatusCreated, StatusUploading, StatusUploaded, StatusProcessing, StatusReady, StatusFailed}

// State is a status plus the fast-publish flag (only meaningful for ready).
type State struct {
	Status  Status
	Partial bool
}

func (s State) String() string {
	if s.Partial {
		return string(s.Status) + "(partial)"
	}
	return string(s.Status)
}

// ErrInvalidTransition is returned for transitions the state machine forbids.
var ErrInvalidTransition = errors.New("invalid video state transition")

// ReasonUploadExpired is the failure reason of an upload that was abandoned (not completed within
// the incomplete-upload TTL). The compatibility API reports such videos as "aborted".
const ReasonUploadExpired = "upload was not completed in time"

// allowed maps each status to the statuses it may move to.
//
//	created → uploading → uploaded → processing → ready | failed
//
// Any pre-ready state may fail (abandoned or rejected upload, enqueue error, bad input).
// ready(partial) → ready is the fast-publish completion. failed → uploaded is only used by the
// admin "retry transcode" action (Service.RetryTranscode), when the source file still exists.
var allowed = map[Status][]Status{
	StatusCreated:    {StatusUploading, StatusFailed},
	StatusUploading:  {StatusUploaded, StatusFailed},
	StatusUploaded:   {StatusProcessing, StatusFailed},
	StatusProcessing: {StatusReady, StatusFailed},
	StatusReady:      {StatusReady},
	StatusFailed:     {StatusUploaded},
}

// CheckTransition validates moving from one state to another.
func CheckTransition(from, to State) error {
	bad := func(why string) error {
		return fmt.Errorf("%w: %s → %s: %s", ErrInvalidTransition, from, to, why)
	}
	if _, ok := allowed[from.Status]; !ok {
		return bad("unknown source status")
	}
	if _, ok := allowed[to.Status]; !ok {
		return bad("unknown target status")
	}
	if from.Partial && from.Status != StatusReady {
		return bad("only ready can be partial")
	}
	if to.Partial && to.Status != StatusReady {
		return bad("only ready can be partial")
	}
	ok := false
	for _, s := range allowed[from.Status] {
		if s == to.Status {
			ok = true
			break
		}
	}
	if !ok {
		return bad("not allowed")
	}
	// ready → ready is only the partial → complete step of fast publish.
	if from.Status == StatusReady && (!from.Partial || to.Partial) {
		return bad("ready may only go from partial to complete")
	}
	return nil
}
