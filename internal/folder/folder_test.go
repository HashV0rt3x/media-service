package folder

import "testing"

func TestCleanName(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"Week 1", "Week 1", true},
		{"  Week 1  ", "Week 1", true},
		{"a/b", "a_b", true},
		{`a\b`, "a_b", true},
		{"tab\there", "tab_here", true},
		{"", "", false},
		{"   ", "", false},
		{".", ".", false},
		{"..", "..", false},
	}
	for _, tc := range tests {
		got, ok := CleanName(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("CleanName(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	long := make([]rune, 300)
	for i := range long {
		long[i] = 'ж'
	}
	if got, ok := CleanName(string(long)); !ok || len([]rune(got)) != 255 {
		t.Errorf("long name: %d runes", len([]rune(got)))
	}
}
