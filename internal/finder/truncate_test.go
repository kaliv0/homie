package finder

import "testing"

func TestTruncateLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{name: "max zero unchanged", in: "a\nb\nc", max: 0, want: "a\nb\nc"},
		{name: "negative max unchanged", in: "a\nb", max: -1, want: "a\nb"},
		{name: "exact line count", in: "a\nb\nc", max: 3, want: "a\nb\nc"},
		{name: "under max", in: "a\nb", max: 5, want: "a\nb"},
		{name: "mid truncate", in: "a\nb\nc\nd", max: 2, want: "a\nb\n..."},
		{name: "single line keep", in: "only", max: 1, want: "only"},
		{name: "single line cut multi", in: "a\nb", max: 1, want: "a\n..."},
		{name: "empty string", in: "", max: 1, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := truncateLines(tt.in, tt.max)
			if got != tt.want {
				t.Errorf("truncateLines(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
			}
		})
	}
}
