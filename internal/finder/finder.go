package finder

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/kaliv0/go-fzfx"

	"github.com/kaliv0/homie/internal/config"
	"github.com/kaliv0/homie/internal/log"
	"github.com/kaliv0/homie/internal/storage"
)

// HistoryReader provides paginated access to clipboard history.
type HistoryReader interface {
	Read(after *storage.ClipboardItem, limit int) ([]storage.ClipboardItem, error)
}

// ListOptions configures history listing and the fuzzy finder UI.
type ListOptions struct {
	PromptPosition      string
	Limit               int
	MinSearchMatches    int
	PreviewWidthPercent int
	ExactMatchOnly      bool
	PreviewLineWrap     bool
}

type session struct {
	mu      sync.RWMutex
	history []storage.ClipboardItem
}

// browseNearEnd is how close the cursor must be to the last matched row on overscroll to fetch another page.
const browseNearEnd = 1

// findFunc matches fzfx.FindMulti.
type findFunc = func(slice any, itemFunc func(i int) string, opts ...fzfx.Option) ([]int, error)

// ListHistory loads clipboard history and presents a fuzzy finder.
// Caller owns db open/close. ListHistory stops pagination before return -> safe to Close after.
func ListHistory(db HistoryReader, opts ListOptions) (string, error) {
	return listHistory(db, opts, fzfx.FindMulti)
}

// listHistory is ListHistory with the finder UI passed in, so tests can run it without a terminal.
func listHistory(db HistoryReader, opts ListOptions, find findFunc) (string, error) {
	history, last, err := readPage(db, nil, opts.Limit)
	if err != nil {
		return "", err
	}

	s := &session{history: history}
	var done atomic.Bool
	done.Store(last)

	// stop the pagination goroutine before the caller closes db ->
	// an in-flight db.Read() isn't interrupted by a closed connection.
	var (
		wg   sync.WaitGroup
		once sync.Once
	)
	loadMore := handleLoadChannel(s, db, opts.Limit, &wg, &done)
	stop := func() {
		once.Do(func() {
			close(loadMore)
			wg.Wait()
		})
	}
	defer stop()

	idxs, err := findItemIdxs(s, loadMore, &done, opts, find)
	if err != nil {
		return "", err
	}
	// return selected item (from preview window)
	if len(idxs) == 0 {
		return "", nil
	}
	stop()

	out := make([]string, 0, len(idxs))
	for _, i := range idxs {
		out = append(out, s.history[i].ClipText)
	}
	return strings.Join(out, " "), nil
}

// readPage reads the next page and reports whether it is the last one.
func readPage(db HistoryReader, after *storage.ClipboardItem, limit int) ([]storage.ClipboardItem, bool, error) {
	if limit < 1 {
		return nil, true, nil
	}
	page, err := db.Read(after, limit+1)
	if err != nil {
		return nil, false, err
	}
	if len(page) > limit {
		return page[:limit], false, nil
	}
	return page, true, nil
}

func handleLoadChannel(s *session, db HistoryReader, limit int, wg *sync.WaitGroup, done *atomic.Bool) chan struct{} {
	// signal more items needed -> triggered from fzfx.WithOnFilter or WithOnCursor
	loadMore := make(chan struct{}, 1)
	wg.Go(func() {
		for range loadMore {
			if done.Load() {
				continue
			}
			// only this goroutine appends, reading the last item needs no lock
			if len(s.history) == 0 {
				done.Store(true)
				continue
			}
			after := s.history[len(s.history)-1]
			page, last, err := readPage(db, &after, limit)
			if err != nil {
				log.Printf("failed to load more history items (after id=%d, limit=%d): %v\n", after.ID, limit, err)
				continue
			}
			s.mu.Lock()
			done.Store(last) // set before hot reload sees the page, OnFilter reads the final state
			s.history = append(s.history, page...)
			s.mu.Unlock()
		}
	})
	return loadMore
}

func (s *session) item(i int) string {
	return s.history[i].ClipText
}

// callbacks are the go-fzfx hooks for one session.
type callbacks struct {
	s          *session
	loadMore   chan struct{}
	done       *atomic.Bool
	minMatches int
	// hide preview while min_search_matches pagination is still fetching pages,
	// weak first-page hits do not flash before the settled match set
	hidePreview atomic.Bool
}

func (c *callbacks) preview(i, _, _ int) string {
	if i == -1 || c.hidePreview.Load() {
		return ""
	}
	// WithHotReloadLock covers itemFunc only -> preview must RLock itself
	c.s.mu.RLock()
	defer c.s.mu.RUnlock()
	return c.s.history[i].ClipText
}

func (c *callbacks) onFilter(query string, matchCount int) {
	more := shouldLoadMore(query, matchCount, c.minMatches, c.done.Load())
	c.hidePreview.Store(more)
	if more {
		trySignalLoadMore(c.loadMore)
	}
}

func (c *callbacks) onCursor(query string, cursorIndex, matchCount int, moved bool) {
	if shouldLoadMoreBrowse(query, cursorIndex, matchCount, browseNearEnd, c.done.Load(), moved) {
		trySignalLoadMore(c.loadMore)
	}
}

func findItemIdxs(s *session, loadMore chan struct{}, done *atomic.Bool, opts ListOptions, find findFunc) ([]int, error) {
	cb := &callbacks{s: s, loadMore: loadMore, done: done, minMatches: opts.MinSearchMatches}
	findOpts := []fzfx.Option{
		fzfx.WithPreviewWindow(cb.preview),
		// reloads passed history slice automatically when items appended
		fzfx.WithHotReloadLock(s.mu.RLocker()),
		// configure UX
		fzfx.WithBorderedLayout(),
		fzfx.WithPreviewWidthPercent(opts.PreviewWidthPercent),
		fzfx.WithOnFilter(cb.onFilter),
		fzfx.WithOnCursor(cb.onCursor),
	}

	if opts.PromptPosition == config.PromptTop {
		findOpts = append(findOpts, fzfx.WithPromptPosition(fzfx.PromptPositionTop))
	} else {
		findOpts = append(findOpts, fzfx.WithPromptPosition(fzfx.PromptPositionBottom))
	}

	if opts.ExactMatchOnly {
		findOpts = append(findOpts, fzfx.WithMatchStrategy(fzfx.MatchExact))
	}
	if opts.PreviewLineWrap {
		findOpts = append(findOpts, fzfx.WithPreviewLineWrap())
	}

	idxs, err := find(&s.history, s.item, findOpts...)
	if err != nil && !errors.Is(err, fzfx.ErrAbort) {
		return nil, err
	}
	return idxs, nil
}

// trySignalLoadMore queues a load request without blocking when one is already pending.
func trySignalLoadMore(loadMore chan struct{}) {
	select {
	case loadMore <- struct{}{}:
	default:
	}
}

// shouldLoadMore reports whether another DB page should be fetched while searching.
func shouldLoadMore(query string, matchCount, minMatches int, done bool) bool {
	if query == "" || matchCount >= minMatches {
		return false
	}
	return !done
}

// shouldLoadMoreBrowse reports whether another DB page should be fetched while browsing
func shouldLoadMoreBrowse(query string, cursorIndex, matchCount, nearEnd int, done, moved bool) bool {
	if moved || query != "" || done || matchCount == 0 {
		return false
	}
	if nearEnd < 1 {
		nearEnd = 1
	}
	return cursorIndex >= matchCount-nearEnd
}
