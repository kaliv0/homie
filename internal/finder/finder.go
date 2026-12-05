package finder

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"

	fzfx "github.com/kaliv0/go-fzfx"

	"github.com/kaliv0/homie/internal/log"
	"github.com/kaliv0/homie/internal/storage"
)

// Mask shown in list and preview for sensitive rows. Fuzzy search matches this label only.
const SensitiveMask = "[sensitive]"

// HistoryReader provides paginated access to clipboard history.
type HistoryReader interface {
	Read(offset, limit int) ([]storage.ClipboardItem, error)
	Count() (int, error)
}

// ListOptions configures history listing and the fuzzy finder UI.
type ListOptions struct {
	PromptPosition      string
	Limit               int
	MinSearchMatches    int
	PreviewWidthPercent int
	PreviewMaxLines     int
	ExactMatchOnly      bool
	PreviewLineWrap     bool
}

type session struct {
	mu      sync.RWMutex
	history []storage.ClipboardItem
}

// ListHistory loads clipboard history and presents a fuzzy finder.
// Caller owns db open/close. ListHistory stops pagination before return -> safe to Close after.
func ListHistory(db HistoryReader, opts ListOptions) (string, error) {
	offset := 0
	history, err := db.Read(offset, opts.Limit)
	if err != nil {
		return "", err
	}
	total, err := db.Count()
	if err != nil {
		return "", err
	}

	s := &session{history: history}
	var loaded atomic.Int64
	loaded.Store(int64(len(history)))

	// stop the pagination goroutine before the caller closes db so an in-flight db.Read()
	// isn't interrupted by a closed connection.
	var (
		wg   sync.WaitGroup
		once sync.Once
	)
	loadMore := handleLoadChannel(s, db, offset, opts.Limit, total, &wg, &loaded)
	stop := func() {
		once.Do(func() {
			close(loadMore)
			wg.Wait()
		})
	}
	defer stop()

	idxs, err := findItemIdxs(s, loadMore, &loaded, total, opts)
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

func handleLoadChannel(s *session, db HistoryReader,
	offset, limit, total int, wg *sync.WaitGroup, loaded *atomic.Int64) chan struct{} {
	// signal more items needed -> triggered from fzfx.WithOnFilter
	loadMore := make(chan struct{}, 1)
	wg.Go(func() {
		loadedOffset := offset
		for range loadMore {
			candidateOffset := loadedOffset + limit
			if candidateOffset >= total {
				continue
			}
			loadedOffset = candidateOffset
			page, err := db.Read(loadedOffset, limit)
			if err != nil {
				log.Printf("failed to load more history items (offset=%d, limit=%d, total=%d): %v\n",
					loadedOffset, limit, total, err)
				continue
			}
			if len(page) > 0 {
				s.mu.Lock()
				s.history = append(s.history, page...)
				loaded.Store(int64(len(s.history)))
				s.mu.Unlock()
			}
		}
	})
	return loadMore
}

func findItemIdxs(s *session, loadMore chan struct{}, loaded *atomic.Int64, total int, opts ListOptions) ([]int, error) {
	findOpts := []fzfx.Option{
		fzfx.WithPreviewWindow(func(i, width, height int) string {
			if i == -1 {
				return ""
			}
			// WithHotReloadLock covers itemFunc only -> preview must RLock itself
			s.mu.RLock()
			defer s.mu.RUnlock()
			return truncateLines(displayText(s.history[i]), opts.PreviewMaxLines)
		}),

		// reloads passed history slice automatically when items appended
		fzfx.WithHotReloadLock(s.mu.RLocker()),
		// configure UX
		fzfx.WithBorderedLayout(),
		fzfx.WithPreviewWidthPercent(opts.PreviewWidthPercent),
		fzfx.WithPreviewMaxLines(opts.PreviewMaxLines),

		fzfx.WithOnFilter(func(query string, matchCount int) {
			if shouldLoadMore(query, matchCount, opts.MinSearchMatches, int(loaded.Load()), total) {
				select {
				case loadMore <- struct{}{}:
				default:
				}
			}
		}),
	}

	if opts.PromptPosition == "top" {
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

	idxs, err := fzfx.FindMulti(
		&s.history,
		// itemFunc -> returns items in main history list
		func(i int) string {
			return displayText(s.history[i])
		},
		findOpts...,
	)
	if err != nil && !errors.Is(err, fzfx.ErrAbort) {
		return nil, err
	}
	return idxs, nil
}

// shouldLoadMore reports whether another DB page should be fetched while searching.
func shouldLoadMore(query string, matchCount, minMatches, loaded, total int) bool {
	if query == "" || matchCount >= minMatches {
		return false
	}
	return loaded < total
}

// displayText returns the finder label for an item. Sensitive rows stay masked.
func displayText(item storage.ClipboardItem) string {
	if item.Sensitive {
		return SensitiveMask
	}
	return item.ClipText
}

// truncateLines keeps at most max lines. max == 0 leaves s unchanged.
// When cut, appends a trailing "..." line.
func truncateLines(s string, max int) string {
	if max == 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= max {
		return s
	}
	return strings.Join(lines[:max], "\n") + "\n..."
}
