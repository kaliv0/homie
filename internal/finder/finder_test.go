package finder

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kaliv0/go-fzfx"

	"github.com/kaliv0/homie/internal/config"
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

			// close and Wait so the loader drains queued signals before we assert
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

	// trySignalLoadMore uses a buffered-1 channel, so duplicate sends coalesce.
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

type findFunc = func(slice any, itemFunc func(int) string, opts ...fzfx.Option) ([]int, error)

func withFindMulti(t *testing.T, fake findFunc) {
	t.Helper()
	orig := findMulti
	findMulti = fake
	t.Cleanup(func() { findMulti = orig })
}

func pick(idxs []int, err error) findFunc {
	return func(_ any, itemFunc func(int) string, _ ...fzfx.Option) ([]int, error) {
		for _, i := range idxs {
			_ = itemFunc(i)
		}
		return idxs, err
	}
}

func TestListHistory(t *testing.T) {
	tests := []struct {
		name    string
		find    findFunc
		readErr error
		want    string
		wantErr bool
	}{
		{name: "single selection", find: pick([]int{1}, nil), want: "item-2"},
		{name: "multi selection joined", find: pick([]int{0, 2}, nil), want: "item-1 item-3"},
		{name: "nothing selected", find: pick(nil, nil)},
		{name: "aborted", find: pick(nil, fzfx.ErrAbort)},
		{name: "finder error", find: pick(nil, errors.New("no tty")), wantErr: true},
		{name: "read error", find: pick(nil, nil), readErr: errors.New("db closed"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withFindMulti(t, tt.find)
			reader := &mockReader{pages: map[int][]storage.ClipboardItem{0: items(1, 2, 3)}, err: tt.readErr}

			got, err := ListHistory(reader, ListOptions{Limit: 5, MinSearchMatches: 1})
			if (err != nil) != tt.wantErr {
				t.Fatalf("ListHistory() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("ListHistory() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFindItemIdxs_options(t *testing.T) {
	var gotOpts int
	withFindMulti(t, func(_ any, _ func(int) string, opts ...fzfx.Option) ([]int, error) {
		gotOpts = len(opts)
		return nil, nil
	})
	s := &session{history: items(1)}

	tests := []struct {
		name string
		opts ListOptions
		want int
	}{
		{"defaults", ListOptions{PromptPosition: config.PromptBottom}, 7},
		{"top, exact, wrap", ListOptions{PromptPosition: config.PromptTop, ExactMatchOnly: true, PreviewLineWrap: true}, 9},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var done atomic.Bool
			if _, err := findItemIdxs(s, make(chan struct{}, 1), &done, tt.opts); err != nil {
				t.Fatalf("findItemIdxs() failed: %v", err)
			}
			if gotOpts != tt.want {
				t.Errorf("%d options, want %d", gotOpts, tt.want)
			}
		})
	}
}

func TestCallbacks(t *testing.T) {
	t.Parallel()

	newCallbacks := func() *callbacks {
		return &callbacks{
			s:          &session{history: items(1, 2)},
			loadMore:   make(chan struct{}, 1),
			done:       &atomic.Bool{},
			minMatches: 3,
		}
	}
	signalled := func(c *callbacks) bool {
		select {
		case <-c.loadMore:
			return true
		default:
			return false
		}
	}

	t.Run("preview", func(t *testing.T) {
		t.Parallel()
		c := newCallbacks()
		if got := c.preview(1, 0, 0); got != "item-2" {
			t.Errorf("preview(1) = %q, want %q", got, "item-2")
		}
		if got := c.preview(-1, 0, 0); got != "" {
			t.Errorf("preview(-1) = %q, want empty", got)
		}
		c.hidePreview.Store(true)
		if got := c.preview(1, 0, 0); got != "" {
			t.Errorf("hidden preview = %q, want empty", got)
		}
	})

	t.Run("onFilter needs more", func(t *testing.T) {
		t.Parallel()
		c := newCallbacks()
		c.onFilter("foo", 1)
		if !c.hidePreview.Load() || !signalled(c) {
			t.Fatal("expected hidden preview and a load signal")
		}
	})

	t.Run("onFilter has enough", func(t *testing.T) {
		t.Parallel()
		c := newCallbacks()
		c.hidePreview.Store(true)
		c.onFilter("foo", 3)
		if c.hidePreview.Load() || signalled(c) {
			t.Fatal("expected visible preview and no load signal")
		}
	})

	t.Run("onCursor at end", func(t *testing.T) {
		t.Parallel()
		c := newCallbacks()
		c.onCursor("", 1, 2, false)
		if !signalled(c) {
			t.Fatal("expected a load signal on overscroll")
		}
		c.onCursor("", 0, 2, false)
		if signalled(c) {
			t.Fatal("expected no load signal away from the end")
		}
	})
}
