// Package matching provides matching features that find appropriate strings
// by using a passed input string.
//
// Ranking is always tiered - equality, then prefix, then contiguous substring,
// then fuzzy Smith-Waterman. Within a tier, higher score wins, then higher Idx.
package matching

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kaliv0/go-fzfx/scoring"
)

// Match tiers - higher values sort first. Score is secondary within a tier.
const (
	tierFuzzy = iota
	tierContiguous
	tierPrefix
	tierEquality
)

// Matched represents a result of FindAll.
type Matched struct {
	// Idx is the index of an item of the original slice which was used to
	// search matched strings.
	Idx int
	// Pos is the inclusive rune range from-to of the match highlight.
	Pos [2]int
	// score is the value that indicates how it similar to the input string.
	// The bigger score, the more similar it is. Used only within a tier.
	score int
	// tier is the primary ranking key - see package ranking rules.
	tier int
}

// Option represents available matching options.
type Option func(*opt)

type Mode int

const (
	ModeSmart Mode = iota
	ModeCaseSensitive
	ModeCaseInsensitive
)

// MatchStrategy selects how items must match the query.
type MatchStrategy int

const (
	// MatchFuzzy keeps subsequence matches, including gappy hits.
	MatchFuzzy MatchStrategy = iota
	// MatchExact keeps only contiguous substring matches and skips Smith-Waterman.
	MatchExact
)

// opt represents available options and its default values.
type opt struct {
	mode     Mode
	strategy MatchStrategy
}

// WithMode specifies a matching mode. The default mode is ModeSmart.
func WithMode(m Mode) Option {
	return func(o *opt) {
		o.mode = m
	}
}

// WithMatchStrategy specifies MatchFuzzy or MatchExact. Default is MatchFuzzy.
func WithMatchStrategy(s MatchStrategy) Option {
	return func(o *opt) {
		o.strategy = s
	}
}

// FindAll tries to find out sub-strings from slice that match the passed argument in.
// The returned slice is sorted by tier, then score, then Idx, all descending.
func FindAll(in string, slice []string, opts ...Option) []Matched {
	return FindAllFrom(in, slice, 0, opts...)
}

// FindAllFrom is like FindAll but only scores slice entries from the given index onward.
// Idx values are absolute positions in slice.
func FindAllFrom(in string, slice []string, from int, opts ...Option) []Matched {
	opt := applyOptions(opts)
	if from < 0 {
		from = 0
	}
	if from > len(slice) {
		from = len(slice)
	}
	m := match(in, slice[from:], opt)
	for i := range m {
		m[i].Idx += from
	}
	sortMatched(m)
	return m
}

// MergeMatched concatenates a and b then sorts by the same rules as FindAll.
// The result is always a new slice.
func MergeMatched(a, b []Matched) []Matched {
	merged := make([]Matched, 0, len(a)+len(b))
	merged = append(merged, a...)
	merged = append(merged, b...)
	sortMatched(merged)
	return merged
}

// FindAllMatched re-scores prior matches against in.
// It scores slice entries at each previous Idx, keeps absolute Idx, and sorts like FindAll.
// Out-of-range Idx values are skipped.
func FindAllMatched(in string, slice []string, prev []Matched, opts ...Option) []Matched {
	opt := applyOptions(opts)
	candidates := make([]string, 0, len(prev))
	idxs := make([]int, 0, len(prev))
	for _, m := range prev {
		if m.Idx < 0 || m.Idx >= len(slice) {
			continue
		}
		candidates = append(candidates, slice[m.Idx])
		idxs = append(idxs, m.Idx)
	}
	scored := match(in, candidates, opt)
	for i := range scored {
		scored[i].Idx = idxs[scored[i].Idx]
	}
	sortMatched(scored)
	return scored
}

func applyOptions(opts []Option) opt {
	var o opt
	for _, fn := range opts {
		fn(&o)
	}
	return o
}

func sortMatched(m []Matched) {
	slices.SortFunc(m, func(a, b Matched) int {
		if a.tier != b.tier {
			return b.tier - a.tier
		}
		if a.score != b.score {
			return b.score - a.score
		}
		return b.Idx - a.Idx
	})
}

// normalize applies ModeSmart and returns the folded query plus the effective mode.
func normalize(input string, mode Mode) (string, Mode) {
	if mode == ModeSmart {
		if strings.IndexFunc(input, unicode.IsUpper) == -1 {
			return strings.ToLower(input), ModeCaseInsensitive
		}
		return input, ModeCaseSensitive
	}
	if mode == ModeCaseInsensitive {
		return strings.ToLower(input), ModeCaseInsensitive
	}
	return input, ModeCaseSensitive
}

func foldItem(s string, mode Mode) string {
	if mode == ModeCaseInsensitive {
		return strings.ToLower(s)
	}
	return s
}

func classifyTier(s, input string) int {
	switch {
	case s == input:
		return tierEquality
	case strings.HasPrefix(s, input):
		return tierPrefix
	case strings.Contains(s, input):
		return tierContiguous
	default:
		return tierFuzzy
	}
}

// contiguousPos returns the inclusive rune from-to of the first contiguous hit.
func contiguousPos(s, substr string) (ok bool, pos [2]int) {
	if substr == "" {
		return false, [2]int{-1, -1}
	}
	byteIdx := strings.Index(s, substr)
	if byteIdx < 0 {
		return false, [2]int{-1, -1}
	}
	from := utf8.RuneCountInString(s[:byteIdx])
	to := from + utf8.RuneCountInString(substr) - 1
	return true, [2]int{from, to}
}

func isSubsequence(s string, in []rune) bool {
	if len(in) == 0 {
		return false
	}
	idx := 0
	for _, r := range s {
		if r == in[idx] {
			idx++
			if idx == len(in) {
				return true
			}
		}
	}
	return false
}

// match iterates each string of slice for check whether it is matched to the input string.
func match(input string, slice []string, opt opt) (res []Matched) {
	input, opt.mode = normalize(input, opt.mode)
	if input == "" {
		return nil
	}
	inRunes := []rune(input)

	for idxOfSlice, s := range slice {
		s = foldItem(s, opt.mode)
		if ok, pos := contiguousPos(s, input); ok {
			res = append(res, Matched{
				Idx:  idxOfSlice,
				Pos:  pos,
				tier: classifyTier(s, input),
			})
			continue
		}
		if opt.strategy == MatchExact || !isSubsequence(s, inRunes) {
			continue
		}
		score, pos := scoring.Calculate(s, input)
		res = append(res, Matched{
			Idx:   idxOfSlice,
			Pos:   pos,
			score: score,
			tier:  tierFuzzy,
		})
	}
	return res
}
