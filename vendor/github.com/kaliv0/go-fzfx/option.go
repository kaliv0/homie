package fuzzyfinder

import (
	"context"
	"sync"
)

type opt struct {
	mode                mode
	matchStrategy       matchStrategy
	previewFunc         func(i, width, height int) string
	previewWidthPercent int
	multi               bool
	hotReload           bool
	hotReloadLock       sync.Locker
	promptString        string
	header              string
	promptPosition      promptPosition
	beginAtTop          bool
	context             context.Context
	query               string
	selectOne           bool
	preselected         func(i int) bool
	onFilter            func(query string, matchCount int)
}

type mode int

const (
	// ModeSmart enables a smart matching. It is the default matching mode.
	// At the beginning, matching mode is ModeCaseInsensitive, but it switches
	// over to ModeCaseSensitive if an upper case character is inputted.
	ModeSmart mode = iota
	// ModeCaseSensitive enables a case-sensitive matching.
	ModeCaseSensitive
	// ModeCaseInsensitive enables a case-insensitive matching.
	ModeCaseInsensitive
)

var defaultOption = opt{
	promptString:        "> ",
	hotReloadLock:       &sync.Mutex{}, // this won't resolve the race condition but avoid nil panic
	preselected:         func(i int) bool { return false },
	previewWidthPercent: 50,
}

// Option represents available fuzzy-finding options.
type Option func(*opt)

// WithMode specifies a matching mode. The default mode is ModeSmart.
func WithMode(m mode) Option {
	return func(o *opt) {
		o.mode = m
	}
}

type matchStrategy int

const (
	// MatchFuzzy keeps subsequence matches, including gappy hits.
	MatchFuzzy matchStrategy = iota
	// MatchExact keeps only contiguous substring matches and skips Smith-Waterman.
	MatchExact
)

// WithMatchStrategy specifies MatchFuzzy or MatchExact. Default is MatchFuzzy.
func WithMatchStrategy(s matchStrategy) Option {
	return func(o *opt) {
		o.matchStrategy = s
	}
}

// WithPreviewWindow enables to display a preview for the selected item.
// The argument f receives i, width and height. i is the same as Find's one.
// width and height are the size of the terminal so that you can use these to adjust
// a preview content. Note that width and height are calculated as a rune-based length.
//
// If there is no selected item, previewFunc passes -1 to previewFunc.
//
// If f is nil, the preview feature is disabled.
func WithPreviewWindow(f func(i, width, height int) string) Option {
	return func(o *opt) {
		o.previewFunc = f
	}
}

// WithPreviewWidthPercent sets the preview pane width as a percent of the terminal width.
// Values are clamped to 1-99. Default is 50. This does not enable the preview by itself.
// Preview callback width and height stay the full terminal size.
func WithPreviewWidthPercent(p int) Option {
	return func(o *opt) {
		o.previewWidthPercent = min(99, max(1, p))
	}
}

// WithHotReloadLock reloads the passed slice automatically when some entries are appended.
// The caller must pass a pointer of the slice instead of the slice itself.
// The caller must pass a RLock which is used to synchronize access to the slice.
// The caller MUST NOT lock in the itemFunc passed to Find / FindMulti because it will be locked by the fuzzyfinder.
// If used together with WithPreviewWindow, the caller MUST use the RLock only in the previewFunc passed to WithPreviewWindow.
func WithHotReloadLock(lock sync.Locker) Option {
	return func(o *opt) {
		o.hotReload = true
		o.hotReloadLock = lock
	}
}

type cursorPosition int

const (
	CursorPositionBottom cursorPosition = iota
	CursorPositionTop
)

type promptPosition int

const (
	PromptPositionBottom promptPosition = iota
	PromptPositionTop
)

// WithCursorPosition sets which matched item starts selected.
// CursorPositionBottom selects matched index 0 nearest the prompt.
// CursorPositionTop selects the last matched index farthest from the prompt.
// With prompt-top Bottom is visual top and Top is visual bottom.
// With prompt-bottom Bottom is visual bottom and Top is visual top.
// Default begin-at stays near-prompt for prompt-bottom.
// If Find is called with WithCursorPosition and WithPreselected the cursor is at the first preselected item.
func WithCursorPosition(position cursorPosition) Option {
	return func(o *opt) {
		switch position {
		case CursorPositionTop:
			o.beginAtTop = true
		case CursorPositionBottom:
			o.beginAtTop = false
		}
	}
}

// WithPromptPosition places the prompt, header and count block at the top or bottom.
// Zero-value and PromptPositionBottom keep the default bottom layout.
func WithPromptPosition(p promptPosition) Option {
	return func(o *opt) {
		o.promptPosition = p
	}
}

// WithPromptString changes the prompt string. The default value is "> ".
func WithPromptString(s string) Option {
	return func(o *opt) {
		o.promptString = s
	}
}

// withMulti enables to select multiple items by tab key.
func withMulti() Option {
	return func(o *opt) {
		o.multi = true
	}
}

// WithHeader enables to set the header.
func WithHeader(s string) Option {
	return func(o *opt) {
		o.header = s
	}
}

// WithContext enables closing the fuzzy finder from parent.
func WithContext(ctx context.Context) Option {
	return func(o *opt) {
		o.context = ctx
	}
}

// WithQuery enables to set the initial query.
func WithQuery(s string) Option {
	return func(o *opt) {
		o.query = s
	}
}

// WithSelectOne returns immediately when exactly one item matches.
func WithSelectOne() Option {
	return func(o *opt) {
		o.selectOne = true
	}
}

// WithPreselected enables to specify which items should be preselected.
// The argument f is a function that returns true for items that should be preselected.
// i is the same index value passed to itemFunc in Find or FindMulti.
// This option is effective in both Find and FindMulti, but in Find mode only
// the first preselected item will be considered.
//
// If Find is called with WithCursorPosition and WithPreselected, the cursor will be positioned at the first preselected item.
func WithPreselected(f func(i int) bool) Option {
	return func(o *opt) {
		o.preselected = f
	}
}

// WithOnFilter calls f after each filter pass with the current query and match count.
// f runs on the filter or event goroutine. It must not take finder locks, must not block,
// and must not do IO. Safe to signal a buffered channel with a non-blocking send.
func WithOnFilter(f func(query string, matchCount int)) Option {
	return func(o *opt) {
		o.onFilter = f
	}
}
