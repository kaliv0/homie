package finder

// shouldLoadMore reports whether another DB page should be fetched while searching.
func shouldLoadMore(query string, matchCount, minMatches, loaded, total int) bool {
	if query == "" {
		return false
	}
	if minMatches < 1 {
		minMatches = 1
	}
	if matchCount >= minMatches {
		return false
	}
	return loaded < total
}

// signalLoad coalesces load requests on a buffered channel.
func signalLoad(loadMore chan<- struct{}) {
	select {
	case loadMore <- struct{}{}:
	default:
	}
}
