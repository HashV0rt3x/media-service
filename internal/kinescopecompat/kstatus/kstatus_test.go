package kstatus

import (
	"testing"

	"media-service/internal/video"
)

// The mapping table of contract §7.1, in both compat_strict_done modes (decision D2).
func TestOf(t *testing.T) {
	expired, transcode := video.ReasonUploadExpired, "transcoding failed: no video stream"
	tests := []struct {
		st           video.State
		reason       *string
		fast, strict string
	}{
		{video.State{Status: video.StatusCreated}, nil, Pending, Pending},
		{video.State{Status: video.StatusUploading}, nil, Uploading, Uploading},
		{video.State{Status: video.StatusUploaded}, nil, PreProcessing, PreProcessing},
		{video.State{Status: video.StatusProcessing}, nil, Processing, Processing},
		{video.State{Status: video.StatusReady, Partial: true}, nil, Done, Processing},
		{video.State{Status: video.StatusReady}, nil, Done, Done},
		{video.State{Status: video.StatusFailed}, &transcode, Error, Error},
		{video.State{Status: video.StatusFailed}, nil, Error, Error},
		{video.State{Status: video.StatusFailed}, &expired, Aborted, Aborted},
	}
	for _, tt := range tests {
		if got := Of(tt.st, tt.reason, false); got != tt.fast {
			t.Errorf("%+v fast publish: %s, want %s", tt.st, got, tt.fast)
		}
		if got := Of(tt.st, tt.reason, true); got != tt.strict {
			t.Errorf("%+v strict done: %s, want %s", tt.st, got, tt.strict)
		}
	}
	for _, s := range video.AllStatuses {
		for _, p := range []bool{false, true} {
			if s != video.StatusReady && p {
				continue
			}
			got := Of(video.State{Status: s, Partial: p}, nil, false)
			found := false
			for _, k := range All {
				found = found || k == got
			}
			if !found {
				t.Errorf("%s/%v maps to %q, outside the enum", s, p, got)
			}
		}
	}
}

func TestProgress(t *testing.T) {
	tests := []struct {
		st         video.State
		done, plan int
		want       int
	}{
		{video.State{Status: video.StatusCreated}, 0, 0, 0},
		{video.State{Status: video.StatusProcessing}, 0, 3, 0},
		{video.State{Status: video.StatusProcessing}, 2, 3, 66},
		{video.State{Status: video.StatusReady, Partial: true}, 1, 3, 33},
		{video.State{Status: video.StatusReady, Partial: true}, 3, 3, 99},
		{video.State{Status: video.StatusReady}, 3, 3, 100},
		{video.State{Status: video.StatusReady}, 0, 0, 100},
		{video.State{Status: video.StatusFailed}, 1, 3, 0},
	}
	for _, tt := range tests {
		if got := Progress(tt.st, tt.done, tt.plan); got != tt.want {
			t.Errorf("%+v %d/%d: %d, want %d", tt.st, tt.done, tt.plan, got, tt.want)
		}
	}
}
