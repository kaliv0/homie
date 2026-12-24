package finder

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kaliv0/homie/internal/storage"
)

// mockReader serves pages keyed by the after item's ID, 0 is the first page.
type mockReader struct {
	pages     map[int][]storage.ClipboardItem
	err       error
	calls     int // safe to read after the loader goroutine exits
	lastLimit int
}

func (m *mockReader) Read(after *storage.ClipboardItem, limit int) ([]storage.ClipboardItem, error) {
	m.calls++
	m.lastLimit = limit
	if m.err != nil {
		return nil, m.err
	}
	key := 0
	if after != nil {
		key = after.ID
	}
	return m.pages[key], nil
}

func items(ids ...int) []storage.ClipboardItem {
	out := make([]storage.ClipboardItem, 0, len(ids))
	for _, id := range ids {
		out = append(out, storage.ClipboardItem{ID: id, ClipText: fmt.Sprintf("item-%d", id)})
	}
	return out
}

func ids(page []storage.ClipboardItem) []int {
	out := make([]int, 0, len(page))
	for _, it := range page {
		out = append(out, it.ID)
	}
	return out
}

func TestReadPage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		rows     []storage.ClipboardItem // what Read returns for limit+1
		limit    int
		wantIDs  []int
		wantDone bool
	}{
		{"extra row means more remain", items(1, 2, 3), 2, []int{1, 2}, false},
		{"full page without extra row is done", items(1, 2), 2, []int{1, 2}, true},
		{"short page is done", items(1), 2, []int{1}, true},
		{"empty page is done", nil, 2, []int{}, true},
		{"zero limit is done without reading", items(1), 0, []int{}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader := &mockReader{pages: map[int][]storage.ClipboardItem{0: tt.rows}}
			page, done, err := readPage(reader, nil, tt.limit)
			if err != nil {
				t.Fatalf("readPage() failed: %v", err)
			}
			if got := ids(page); !slices.Equal(got, tt.wantIDs) {
				t.Errorf("page ids = %v, want %v", got, tt.wantIDs)
			}
			if done != tt.wantDone {
				t.Errorf("done = %v, want %v", done, tt.wantDone)
			}
			if tt.limit > 0 && reader.lastLimit != tt.limit+1 {
				t.Errorf("Read limit = %d, want %d", reader.lastLimit, tt.limit+1)
			}
		})
	}
}

func TestHandleLoadChannel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		pages     map[int][]storage.ClipboardItem
		err       error
		initIDs   []int
		initDone  bool
		limit     int
		signals   int
		wantCalls int
		wantIDs   []int
		wantDone  bool
	}{
		{
			name:    "loads pages until the last one",
			pages:   map[int][]storage.ClipboardItem{2: items(3, 4, 5), 4: items(5)},
			initIDs: []int{1, 2}, limit: 2, signals: 3,
			// third signal: already done, so no Read
			wantCalls: 2, wantIDs: []int{1, 2, 3, 4, 5}, wantDone: true,
		},
		{
			name:    "full last page needs no empty read",
			pages:   map[int][]storage.ClipboardItem{2: items(3, 4)},
			initIDs: []int{1, 2}, limit: 2, signals: 2,
			wantCalls: 1, wantIDs: []int{1, 2, 3, 4}, wantDone: true,
		},
		{
			name:    "already done",
			initIDs: []int{1}, initDone: true, limit: 2, signals: 1,
			wantCalls: 0, wantIDs: []int{1}, wantDone: true,
		},
		{
			name:    "rows deleted meanwhile give an empty page",
			initIDs: []int{1, 2}, limit: 2, signals: 1,
			wantCalls: 1, wantIDs: []int{1, 2}, wantDone: true,
		},
		{
			name:    "read error keeps history",
			err:     errors.New("db error"),
			initIDs: []int{1, 2}, limit: 2, signals: 1,
			wantCalls: 1, wantIDs: []int{1, 2}, wantDone: false,
		},
		{
			name:  "empty history is done",
			limit: 2, signals: 1,
			wantCalls: 0, wantIDs: []int{}, wantDone: true,
		},
		{
			name:    "channel close without signals",
			initIDs: []int{1, 2}, limit: 2, signals: 0,
			wantCalls: 0, wantIDs: []int{1, 2}, wantDone: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader := &mockReader{pages: tt.pages, err: tt.err}
			s := &session{history: items(tt.initIDs...)}

			// close + Wait -> loader drains queued signals before we assert
			var (
				wg   sync.WaitGroup
				done atomic.Bool
			)
			done.Store(tt.initDone)
			loadMore := handleLoadChannel(s, reader, tt.limit, &wg, &done)
			for range tt.signals {
				loadMore <- struct{}{}
			}
			close(loadMore)
			wg.Wait()

			if reader.calls != tt.wantCalls {
				t.Errorf("Read calls = %d, want %d", reader.calls, tt.wantCalls)
			}
			if got := ids(s.history); !slices.Equal(got, tt.wantIDs) {
				t.Errorf("history ids = %v, want %v", got, tt.wantIDs)
			}
			if done.Load() != tt.wantDone {
				t.Errorf("done = %v, want %v", done.Load(), tt.wantDone)
			}
		})
	}
}

func TestShouldLoadMore(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		query      string
		matchCount int
		min        int
		done       bool
		want       bool
	}{
		{name: "empty query", query: "", matchCount: 0, min: 3, want: false},
		{name: "enough matches", query: "foo", matchCount: 3, min: 3, want: false},
		{name: "need more", query: "foo", matchCount: 1, min: 3, want: true},
		{name: "db exhausted", query: "foo", matchCount: 1, min: 3, done: true, want: false},
		{name: "zero matches", query: "foo", matchCount: 0, min: 1, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := shouldLoadMore(tt.query, tt.matchCount, tt.min, tt.done)
			if got != tt.want {
				t.Errorf("shouldLoadMore(...) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShouldLoadMoreBrowse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		query       string
		cursorIndex int
		matchCount  int
		nearEnd     int
		done        bool
		moved       bool
		want        bool
	}{
		{name: "overscroll at end", query: "", cursorIndex: 9, matchCount: 10, nearEnd: 1, want: true},
		{name: "land on last row", query: "", cursorIndex: 9, matchCount: 10, nearEnd: 1, moved: true, want: false},
		{name: "non empty query", query: "foo", cursorIndex: 9, matchCount: 10, nearEnd: 1, want: false},
		{name: "db exhausted", query: "", cursorIndex: 9, matchCount: 10, nearEnd: 1, done: true, want: false},
		{name: "far from end", query: "", cursorIndex: 0, matchCount: 10, nearEnd: 1, want: false},
		{name: "zero matches", query: "", cursorIndex: 0, matchCount: 0, nearEnd: 1, want: false},
		{name: "nearEnd clamp", query: "", cursorIndex: 9, matchCount: 10, nearEnd: 0, want: true},
		{name: "nearEnd larger than matchCount", query: "", cursorIndex: 0, matchCount: 3, nearEnd: 10, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := shouldLoadMoreBrowse(tt.query, tt.cursorIndex, tt.matchCount, tt.nearEnd, tt.done, tt.moved)
			if got != tt.want {
				t.Errorf("shouldLoadMoreBrowse(...) = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoadMoreSignalCoalesce(t *testing.T) {
	t.Parallel()

	// trySignalLoadMore uses a buffered-1 channel -> duplicate sends coalesce.
	ch := make(chan struct{}, 1)
	trySignalLoadMore(ch)
	trySignalLoadMore(ch)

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
