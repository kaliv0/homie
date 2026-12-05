package cmd

import (
	"testing"
	"time"
)

func TestShouldSkipSensitiveSweep(t *testing.T) {
	base := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	idle := time.Second

	tests := []struct {
		name      string
		now       time.Time
		lastWrite time.Time
		want      bool
	}{
		{
			name:      "never written",
			now:       base,
			lastWrite: time.Time{},
			want:      false,
		},
		{
			name:      "write just now",
			now:       base,
			lastWrite: base,
			want:      true,
		},
		{
			name:      "within idle window",
			now:       base.Add(500 * time.Millisecond),
			lastWrite: base,
			want:      true,
		},
		{
			name:      "exactly idle window",
			now:       base.Add(idle),
			lastWrite: base,
			want:      false,
		},
		{
			name:      "past idle window",
			now:       base.Add(idle + time.Millisecond),
			lastWrite: base,
			want:      false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shouldSkipSensitiveSweep(tt.now, tt.lastWrite, idle)
			if got != tt.want {
				t.Fatalf("shouldSkipSensitiveSweep() = %v, want %v", got, tt.want)
			}
		})
	}
}
