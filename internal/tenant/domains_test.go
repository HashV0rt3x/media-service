package tenant

import (
	"reflect"
	"testing"
)

func TestNormalizeDomains(t *testing.T) {
	tests := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{"simple", []string{"MyRobo.uz", "*.myrobo.uz"}, []string{"myrobo.uz", "*.myrobo.uz"}, false},
		{"scheme and slash stripped", []string{"https://myrobo.uz/", "http://localhost:3000"}, []string{"myrobo.uz", "localhost:3000"}, false},
		{"dedupe and blanks", []string{"a.uz", " a.uz ", ""}, []string{"a.uz"}, false},
		{"empty", nil, []string{}, false},
		{"csp injection", []string{"a.uz; script-src *"}, nil, true},
		{"space", []string{"a.uz b.uz"}, nil, true},
		{"path", []string{"a.uz/x"}, nil, true},
		{"bare wildcard", []string{"*"}, nil, true},
		{"quote", []string{"'self'"}, nil, true},
		{"mid wildcard", []string{"a.*.uz"}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeDomains(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if !tt.wantErr && !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFrameAncestors(t *testing.T) {
	tests := []struct {
		in   []string
		want string
	}{
		{nil, "frame-ancestors 'none'"},
		{[]string{"myrobo.uz", "*.myrobo.uz"}, "frame-ancestors myrobo.uz *.myrobo.uz"},
		{[]string{"bad; x"}, "frame-ancestors 'none'"},
	}
	for _, tt := range tests {
		if got := FrameAncestors(tt.in); got != tt.want {
			t.Errorf("FrameAncestors(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
