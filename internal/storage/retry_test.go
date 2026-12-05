package storage

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mattn/go-sqlite3"
)

func TestIsSQLiteBusy(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "plain error", err: errors.New("boom"), want: false},
		{name: "busy", err: sqlite3.Error{Code: sqlite3.ErrBusy}, want: true},
		{name: "locked", err: sqlite3.Error{Code: sqlite3.ErrLocked}, want: true},
		{name: "constraint", err: sqlite3.Error{Code: sqlite3.ErrConstraint}, want: false},
		{
			name: "wrapped busy",
			err:  fmt.Errorf("failed to insert: %w", sqlite3.Error{Code: sqlite3.ErrBusy}),
			want: true,
		},
		{
			name: "wrapped locked",
			err:  fmt.Errorf("failed to check: %w", sqlite3.Error{Code: sqlite3.ErrLocked}),
			want: true,
		},
		{
			name: "double wrapped busy",
			err: fmt.Errorf("outer: %w",
				fmt.Errorf("inner: %w", sqlite3.Error{Code: sqlite3.ErrBusy})),
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSQLiteBusy(tt.err); got != tt.want {
				t.Fatalf("isSQLiteBusy() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWithBusyRetry(t *testing.T) {
	busy := sqlite3.Error{Code: sqlite3.ErrBusy}
	locked := sqlite3.Error{Code: sqlite3.ErrLocked}
	other := errors.New("not busy")

	tests := []struct {
		name        string
		failTimes   int
		failErr     error
		wantNil     bool
		wantBusy    bool
		wantOther   error
		wantCalls   int
		wantBackoff []time.Duration
	}{
		{
			name:      "success first try",
			failTimes: 0,
			wantNil:   true,
			wantCalls: 1,
		},
		{
			name:        "success after 2 busy",
			failTimes:   2,
			failErr:     busy,
			wantNil:     true,
			wantCalls:   3,
			wantBackoff: []time.Duration{10 * time.Millisecond, 20 * time.Millisecond},
		},
		{
			name:        "success after locked",
			failTimes:   1,
			failErr:     locked,
			wantNil:     true,
			wantCalls:   2,
			wantBackoff: []time.Duration{10 * time.Millisecond},
		},
		{
			name:      "non-busy fail fast",
			failTimes: 1,
			failErr:   other,
			wantOther: other,
			wantCalls: 1,
		},
		{
			name:      "give up after max busy",
			failTimes: writeMaxAttempts + 5,
			failErr:   busy,
			wantBusy:  true,
			wantCalls: writeMaxAttempts,
			wantBackoff: []time.Duration{
				10 * time.Millisecond,
				20 * time.Millisecond,
				40 * time.Millisecond,
				80 * time.Millisecond,
			},
		},
		{
			name:        "wrapped busy then success",
			failTimes:   1,
			failErr:     fmt.Errorf("insert: %w", busy),
			wantNil:     true,
			wantCalls:   2,
			wantBackoff: []time.Duration{10 * time.Millisecond},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			var sleeps []time.Duration
			err := withBusyRetrySleep(func() error {
				calls++
				if calls <= tt.failTimes {
					return tt.failErr
				}
				return nil
			}, func(d time.Duration) {
				sleeps = append(sleeps, d)
			})

			switch {
			case tt.wantNil:
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
			case tt.wantBusy:
				if !isSQLiteBusy(err) {
					t.Fatalf("err = %v, want busy/locked", err)
				}
			case tt.wantOther != nil:
				if !errors.Is(err, tt.wantOther) {
					t.Fatalf("err = %v, want %v", err, tt.wantOther)
				}
			}

			if calls != tt.wantCalls {
				t.Fatalf("calls = %d, want %d", calls, tt.wantCalls)
			}
			if len(sleeps) != len(tt.wantBackoff) {
				t.Fatalf("sleeps = %v, want %v", sleeps, tt.wantBackoff)
			}
			for i, want := range tt.wantBackoff {
				if sleeps[i] != want {
					t.Fatalf("sleep[%d] = %v, want %v", i, sleeps[i], want)
				}
			}
		})
	}
}

func TestNextWriteBackoff(t *testing.T) {
	tests := []struct {
		name string
		in   time.Duration
		want time.Duration
	}{
		{name: "double", in: 10 * time.Millisecond, want: 20 * time.Millisecond},
		{name: "double again", in: 40 * time.Millisecond, want: 80 * time.Millisecond},
		{name: "cap", in: 80 * time.Millisecond, want: writeRetryCap},
		{name: "already at cap", in: writeRetryCap, want: writeRetryCap},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := nextWriteBackoff(tt.in); got != tt.want {
				t.Fatalf("nextWriteBackoff(%v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}
