// Package kstatus maps our video lifecycle onto the Kinescope-compatible status enum
// (docs/kinescope-compat/contract.md §7.1). It is a leaf package so both the compat handlers
// and the webhook publisher can use the same mapping.
package kstatus

import (
	"media-service/internal/video"
)

// Kinescope-compatible statuses (contract §7).
const (
	Pending       = "pending"
	Uploading     = "uploading"
	PreProcessing = "pre-processing"
	Processing    = "processing"
	Aborted       = "aborted"
	Done          = "done"
	Error         = "error"
)

// All is the enum in contract order.
var All = []string{Pending, Uploading, PreProcessing, Processing, Aborted, Done, Error}

// Of maps a video state. strictDone is the tenant's compat_strict_done setting (decision D2):
// off — a playable video with more qualities coming (ready, partial) is "done";
// on — it stays "processing" until every quality is ready.
func Of(st video.State, failureReason *string, strictDone bool) string {
	switch st.Status {
	case video.StatusCreated:
		return Pending
	case video.StatusUploading:
		return Uploading
	case video.StatusUploaded:
		return PreProcessing
	case video.StatusProcessing:
		return Processing
	case video.StatusReady:
		if st.Partial && strictDone {
			return Processing
		}
		return Done
	case video.StatusFailed:
		if failureReason != nil && *failureReason == video.ReasonUploadExpired {
			return Aborted
		}
		return Error
	}
	return Error
}

// Progress is the 0–100 processing progress: renditions finished out of planned while
// processing or partially ready, 100 when fully ready, 0 otherwise (contract §7.1).
func Progress(st video.State, renditionsDone, renditionsPlanned int) int {
	switch {
	case st.Status == video.StatusReady && !st.Partial:
		return 100
	case (st.Status == video.StatusProcessing || st.Status == video.StatusReady) && renditionsPlanned > 0:
		p := renditionsDone * 100 / renditionsPlanned
		if st.Partial && p >= 100 { // the last rendition is still being published
			p = 99
		}
		return min(max(p, 0), 100)
	}
	return 0
}
