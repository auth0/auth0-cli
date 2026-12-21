package plugins

import (
	"io"
	"regexp"
	"strings"

	"golang.org/x/term"
	"golang.org/x/text/width"
)

const (
	// MaxTextWidth is the widest that the plugin screens wrap text, however wide the
	// terminal is, because a long line of prose is hard to read.
	maxTextWidth = 100

	// MinTextWidth is the narrowest that the plugin screens wrap text, however
	// narrow the terminal is.
	minTextWidth = 40

	// DefaultTextWidth is the width of a terminal whose size is not known.
	defaultTextWidth = 80
)

// ansiSequence matches the color and style sequences that the ansi package
// writes, which take no cells on the screen.
var ansiSequence = regexp.MustCompile("\x1b\\[[0-9;]*m")

// TextWidth returns the width to wrap the text of a plugin screen at for w. It is
// 0 when w is not a terminal, so that a script that reads the output sees whole
// lines. For a terminal it is the width of the terminal, 80 when the size is not
// known, kept between 40 and 100.
func TextWidth(w io.Writer) int {
	f, ok := w.(interface{ Fd() uintptr })
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return 0
	}

	columns := defaultTextWidth
	if size, _, err := term.GetSize(int(f.Fd())); err == nil && size > 0 {
		columns = size
	}

	return min(max(columns, minTextWidth), maxTextWidth)
}

// Cells returns the number of terminal cells that text takes. Color and style
// sequences take none, and a wide East Asian character takes two.
func Cells(text string) int {
	cells := 0

	for _, r := range ansiSequence.ReplaceAllString(text, "") {
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			cells += 2
		default:
			cells++
		}
	}

	return cells
}

// Wrap breaks text into lines of at most width cells, on spaces. A word that is
// longer than a line is kept whole on a line of its own, so that a scope, a path
// or a URL is never cut. A width of 0 or less means no wrapping: the text is one
// line, with its runs of spaces kept. It always returns at least one line.
func Wrap(text string, width int) []string {
	if width <= 0 || Cells(text) <= width {
		return []string{text}
	}

	var (
		lines []string
		line  string
		used  int
	)

	for _, word := range strings.Fields(text) {
		cells := Cells(word)

		switch {
		case used == 0:
			line, used = word, cells
		case used+1+cells <= width:
			line, used = line+" "+word, used+1+cells
		default:
			lines, line, used = append(lines, line), word, cells
		}
	}

	return append(lines, line)
}

// Hang wraps text so that it fits in width cells after an indent of the given
// number of cells, and returns it with every line but the first indented by that
// many spaces. The caller writes whatever comes before the first line, such as a
// label of the same width, and the newline after the last. A width of 0 or less
// means no wrapping.
func Hang(text string, width, indent int) string {
	if width > 0 {
		width = max(width-indent, minTextWidth/2)
	}

	return strings.Join(Wrap(text, width), "\n"+strings.Repeat(" ", indent))
}
