package finder

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kaliv0/homie/internal/storage"
)

type mockReader struct {
	pages map[int][]storage.ClipboardItem
	err   error
	calls int // safe to read after the loader goroutine exits
}

func (m *mockReader) Read(offset, _ int) ([]storage.ClipboardItem, error) {
	m.calls++
	if m.err != nil {
		return nil, m.err
	}
	return m.pages[offset], nil
}

func (m *mockReader) Count() (int, error) {
	return 0, nil
}

func TestHandleLoadChannel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		pages     map[int][]storage.ClipboardItem
		err       error
		initLen   int
		offset    int
		limit     int
		total     int
		signals   int
		wantCalls int
		wantTexts []string // when set, verify loaded items after init
		wantLen   int
	}{
		{
			name: "loads pages until total",
			pages: map[int][]storage.ClipboardItem{
				5:  {{ID: 6, ClipText: "p2-1"}, {ID: 7, ClipText: "p2-2"}},
				10: {{ID: 8, ClipText: "p3-1"}},
			},
			// third signal -> next offset 15 == total -> no Read
			initLen: 1, offset: 0, limit: 5, total: 15, signals: 3,
			wantCalls: 2, wantLen: 4, wantTexts: []string{"p2-1", "p2-2", "p3-1"},
		},
		{
			name: "limit one sequential loads",
			pages: map[int][]storage.ClipboardItem{
				1: {{ID: 2, ClipText: "second"}},
				2: {{ID: 3, ClipText: "third"}},
			},
			initLen: 1, offset: 0, limit: 1, total: 3, signals: 2,
			wantCalls: 2, wantLen: 3, wantTexts: []string{"second", "third"},
		},
		{
			name: "partial page",
			pages: map[int][]storage.ClipboardItem{
				5: {{ID: 6, ClipText: "partial-1"}, {ID: 7, ClipText: "partial-2"}},
			},
			initLen: 1, offset: 0, limit: 5, total: 7, signals: 1,
			wantCalls: 1, wantLen: 3,
		},
		{
			name:   "stops at total",
			offset: 5, limit: 5, total: 5, signals: 1,
			wantCalls: 0, wantLen: 0,
		},
		{
			name:   "offset already at end",
			offset: 10, limit: 5, total: 10, signals: 1,
			wantCalls: 0, wantLen: 0,
		},
		{
			name:   "read error keeps history",
			err:    errors.New("db error"),
			offset: 0, limit: 5, total: 100, signals: 1,
			wantCalls: 1, wantLen: 0,
		},
		{
			name:   "channel close without signals",
			offset: 0, limit: 5, total: 100, signals: 0,
			wantCalls: 0, wantLen: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reader := &mockReader{pages: tt.pages, err: tt.err}
			s := &session{history: make([]storage.ClipboardItem, tt.initLen)}

			// close + Wait -> loader drains queued signals before we assert
			var (
				wg     sync.WaitGroup
				loaded atomic.Int64
			)
			loaded.Store(int64(tt.initLen))
			loadMore := handleLoadChannel(s, reader, tt.offset, tt.limit, tt.total, &wg, &loaded)
			for range tt.signals {
				loadMore <- struct{}{}
			}
			close(loadMore)
			wg.Wait()

			if reader.calls != tt.wantCalls {
				t.Errorf("Read calls = %d, want %d", reader.calls, tt.wantCalls)
			}
			if len(s.history) != tt.wantLen {
				t.Fatalf("history len = %d, want %d", len(s.history), tt.wantLen)
			}
			if got := loaded.Load(); got != int64(tt.wantLen) {
				t.Errorf("loaded atomic = %d, want %d", got, tt.wantLen)
			}
			if tt.wantTexts != nil {
				var got []string
				for _, item := range s.history[tt.initLen:] {
					got = append(got, item.ClipText)
				}
				if !slices.Equal(got, tt.wantTexts) {
					t.Errorf("loaded texts = %q, want %q", got, tt.wantTexts)
				}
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
		loaded     int
		total      int
		want       bool
	}{
		{name: "empty query", query: "", matchCount: 0, min: 3, loaded: 20, total: 100, want: false},
		{name: "enough matches", query: "foo", matchCount: 3, min: 3, loaded: 20, total: 100, want: false},
		{name: "need more", query: "foo", matchCount: 1, min: 3, loaded: 20, total: 100, want: true},
		{name: "db exhausted", query: "foo", matchCount: 1, min: 3, loaded: 100, total: 100, want: false},
		{name: "zero matches", query: "foo", matchCount: 0, min: 1, loaded: 20, total: 100, want: true},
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

func TestShouldLoadMoreBrowse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		query       string
		cursorIndex int
		matchCount  int
		loaded      int
		total       int
		nearEnd     int
		moved       bool
		want        bool
	}{
		{name: "overscroll at end", query: "", cursorIndex: 9, matchCount: 10, loaded: 10, total: 100, nearEnd: 1, moved: false, want: true},
		{name: "land on last row", query: "", cursorIndex: 9, matchCount: 10, loaded: 10, total: 100, nearEnd: 1, moved: true, want: false},
		{name: "non empty query", query: "foo", cursorIndex: 9, matchCount: 10, loaded: 10, total: 100, nearEnd: 1, moved: false, want: false},
		{name: "loaded at total", query: "", cursorIndex: 9, matchCount: 10, loaded: 100, total: 100, nearEnd: 1, moved: false, want: false},
		{name: "far from end", query: "", cursorIndex: 0, matchCount: 10, loaded: 10, total: 100, nearEnd: 1, moved: false, want: false},
		{name: "zero matches", query: "", cursorIndex: 0, matchCount: 0, loaded: 10, total: 100, nearEnd: 1, moved: false, want: false},
		{name: "nearEnd clamp", query: "", cursorIndex: 9, matchCount: 10, loaded: 10, total: 100, nearEnd: 0, moved: false, want: true},
		{name: "nearEnd larger than matchCount", query: "", cursorIndex: 0, matchCount: 3, loaded: 3, total: 100, nearEnd: 10, moved: false, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := shouldLoadMoreBrowse(tt.query, tt.cursorIndex, tt.matchCount, tt.loaded, tt.total, tt.nearEnd, tt.moved)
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

func TestTruncateLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{name: "max zero unchanged", in: "a\nb\nc", max: 0, want: "a\nb\nc"},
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
