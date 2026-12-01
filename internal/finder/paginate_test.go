package finder

import "testing"

func TestShouldLoadMore(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		query      string
		matchCount int
		min        int
		loaded     int
		total      int
		want       bool
	}{
		{name: "empty query", query: "", matchCount: 0, min: 3, loaded: 20, total: 100, want: false},
		{name: "enough matches", query: "foo", matchCount: 3, min: 3, loaded: 20, total: 100, want: false},
		{name: "need more", query: "foo", matchCount: 1, min: 3, loaded: 20, total: 100, want: true},
		{name: "db exhausted", query: "foo", matchCount: 1, min: 3, loaded: 100, total: 100, want: false},
		{name: "zero matches", query: "foo", matchCount: 0, min: 1, loaded: 20, total: 100, want: true},
		{name: "min clamp zero", query: "foo", matchCount: 0, min: 0, loaded: 20, total: 100, want: true},
		{name: "min clamp negative", query: "foo", matchCount: 0, min: -2, loaded: 20, total: 100, want: true},
		{name: "loaded past total", query: "foo", matchCount: 0, min: 3, loaded: 120, total: 100, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := shouldLoadMore(tt.query, tt.matchCount, tt.min, tt.loaded, tt.total)
			if got != tt.want {
				t.Errorf("shouldLoadMore(...) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSignalLoad(t *testing.T) {
	t.Parallel()

	ch := make(chan struct{}, 1)
	signalLoad(ch)
	signalLoad(ch) // second send must not block

	select {
	case <-ch:
	default:
		t.Fatal("expected one queued signal")
	}
	select {
	case <-ch:
		t.Fatal("expected coalesced single signal")
	default:
	}
}
