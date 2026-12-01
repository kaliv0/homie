package fuzzyfinder

// screenLayout holds chrome and item-band row coordinates for one frame.
// matched index 0 is always nearest the prompt.
type screenLayout struct {
	promptY      int
	headerY      int
	countY       int
	itemBaseY    int
	itemDir      int
	maxCursorY   int
	pageScrollBy int
	promptTop    bool
}

func chromeRows(hasHeader bool) int {
	n := 2
	if hasHeader {
		n++
	}
	return n
}

func newScreenLayout(height int, hasHeader bool, pos promptPosition) screenLayout {
	itemRows := max(0, height-chromeRows(hasHeader))
	maxCursorY := itemRows - 1
	pageScrollBy := max(0, itemRows-1)

	if pos == PromptPositionTop {
		y := 1
		headerY := -1
		if hasHeader {
			headerY = y
			y++
		}
		countY := y
		y++
		return screenLayout{
			promptY:      0,
			headerY:      headerY,
			countY:       countY,
			itemBaseY:    y,
			itemDir:      1,
			maxCursorY:   maxCursorY,
			pageScrollBy: pageScrollBy,
			promptTop:    true,
		}
	}

	y := height - 2
	headerY := -1
	if hasHeader {
		headerY = y
		y--
	}
	countY := y
	y--
	return screenLayout{
		promptY:      height - 1,
		headerY:      headerY,
		countY:       countY,
		itemBaseY:    y,
		itemDir:      -1,
		maxCursorY:   maxCursorY,
		pageScrollBy: pageScrollBy,
		promptTop:    false,
	}
}

func (l screenLayout) itemY(i int) int {
	return l.itemBaseY + l.itemDir*i
}
