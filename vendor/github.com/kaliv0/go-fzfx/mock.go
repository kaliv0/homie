package fuzzyfinder

import (
	"fmt"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v2"
	runewidth "github.com/mattn/go-runewidth"
)

type simScreen tcell.SimulationScreen

// TerminalMock is a mocked terminal for testing.
// Most users should use it by calling UseMockedTerminal.
type TerminalMock struct {
	simScreen

	resultMu sync.RWMutex
}

// SetSize changes the pseudo-size of the window.
// Overlapping cells are kept. The cursor position is reset.
func (m *TerminalMock) SetSize(w, h int) {
	m.simScreen.SetSize(w, h)
}

// SetEventsV2 injects events into the mocked terminal.
// The escape key event must be last.
func (m *TerminalMock) SetEventsV2(events ...tcell.Event) {
	for _, event := range events {
		switch event := event.(type) {
		case *tcell.EventKey:
			ek := event
			m.simScreen.InjectKey(ek.Key(), ek.Rune(), ek.Modifiers())
		case *tcell.EventResize:
			er := event
			w, h := er.Size()
			m.simScreen.SetSize(w, h)
		}
	}
}

// GetResult returns a flushed string that is displayed to the actual terminal.
// It contains all escape sequences such that ANSI escape code.
func (m *TerminalMock) GetResult() string {
	var s string

	// set cursor for snapshot test
	setCursor := func() {
		cursorX, cursorY, _ := m.simScreen.GetCursor()
		mainc, _, _, _ := m.simScreen.GetContent(cursorX, cursorY)
		if mainc == ' ' {
			m.simScreen.SetContent(cursorX, cursorY, '\u2588', nil, tcell.StyleDefault.Foreground(tcell.ColorWhite).Background(tcell.ColorDefault))
		} else {
			m.simScreen.SetContent(cursorX, cursorY, mainc, nil, tcell.StyleDefault.Background(tcell.ColorWhite))
		}
		m.simScreen.Show()
	}

	setCursor()

	m.resultMu.Lock()

	cells, width, height := m.simScreen.GetContents()

	for h := 0; h < height; h++ {
		prevFg, prevBg := tcell.ColorDefault, tcell.ColorDefault

		for w := 0; w < width; w++ {
			cell := cells[h*width+w]
			fg, bg, attr := cell.Style.Decompose()
			if fg != prevFg || bg != prevBg {
				prevFg, prevBg = fg, bg

				s += "\x1b\x5b\x6d" // Reset previous color.
				v := parseAttrV2(fg, bg, attr)
				s += v
			}

			s += string(cell.Runes)
			rw := runewidth.RuneWidth(cell.Runes[0])
			if rw != 0 {
				w += rw - 1
			}
		}
		s += "\n"
	}
	s += "\x1b\x5b\x6d" // Reset previous color.

	m.resultMu.Unlock()

	return s
}

// UseMockedTerminal switches the terminal, which is used from
// this package to a mocked one.
func UseMockedTerminal() *TerminalMock {
	return UseMockedTerminalV2()
}

// UseMockedTerminalV2 switches the terminal, which is used from
// this package to a mocked one.
func UseMockedTerminalV2() *TerminalMock {
	f := newFinder()
	return f.UseMockedTerminalV2()
}

func (f *finder) UseMockedTerminal() *TerminalMock {
	return f.UseMockedTerminalV2()
}

func (f *finder) UseMockedTerminalV2() *TerminalMock {
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		panic(err)
	}
	m := &TerminalMock{
		simScreen: screen,
	}
	f.term = m
	return m
}

// parseAttrV2 parses color and attribute for testing.
func parseAttrV2(fg, bg tcell.Color, attr tcell.AttrMask) string {
	if attr == tcell.AttrInvalid {
		panic("invalid attribute")
	}

	var params []string
	if attr&tcell.AttrBold == tcell.AttrBold {
		params = append(params, "1")
		attr ^= tcell.AttrBold
	}
	if attr&tcell.AttrBlink == tcell.AttrBlink {
		params = append(params, "5")
		attr ^= tcell.AttrBlink
	}
	if attr&tcell.AttrReverse == tcell.AttrReverse {
		params = append(params, "7")
		attr ^= tcell.AttrReverse
	}
	if attr&tcell.AttrUnderline == tcell.AttrUnderline {
		params = append(params, "4")
		attr ^= tcell.AttrUnderline
	}
	if attr&tcell.AttrDim == tcell.AttrDim {
		params = append(params, "2")
		attr ^= tcell.AttrDim
	}
	if attr&tcell.AttrItalic == tcell.AttrItalic {
		params = append(params, "3")
		attr ^= tcell.AttrItalic
	}
	if attr&tcell.AttrStrikeThrough == tcell.AttrStrikeThrough {
		params = append(params, "9")
		attr ^= tcell.AttrStrikeThrough
	}

	switch {
	case fg == 0: // Ignore.
	case fg == tcell.ColorDefault:
		params = append(params, "39")
	case fg > tcell.Color255:
		r, g, b := fg.RGB()
		params = append(params, "38", "2", fmt.Sprint(r), fmt.Sprint(g), fmt.Sprint(b))
	default:
		params = append(params, "38", "5", fmt.Sprint(fg-tcell.ColorValid))
	}

	switch {
	case bg == 0: // Ignore.
	case bg == tcell.ColorDefault:
		params = append(params, "49")
	case bg > tcell.Color255:
		r, g, b := bg.RGB()
		params = append(params, "48", "2", fmt.Sprint(r), fmt.Sprint(g), fmt.Sprint(b))
	default:
		params = append(params, "48", "5", fmt.Sprint(bg-tcell.ColorValid))
	}

	return fmt.Sprintf("\x1b[%sm", strings.Join(params, ";"))
}

func toAnsi3bit(color tcell.Color) int {
	colors := []tcell.Color{
		tcell.ColorBlack, tcell.ColorRed, tcell.ColorGreen, tcell.ColorYellow, tcell.ColorBlue, tcell.ColorDarkMagenta, tcell.ColorDarkCyan, tcell.ColorWhite,
	}
	for i, c := range colors {
		if c == color {
			return i
		}
	}
	return 0
}
