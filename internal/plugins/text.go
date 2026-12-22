package plugins

import (
	"strings"
	"unicode"
)

// invisibleRanges are the characters outside the categories Cc, Cf, Zl and Zp
// that still show as blank space or nothing at all, and that a plugin could use
// to make text look empty or to hide data in it. They are the filler characters
// U+115F, U+1160, U+17B4, U+17B5, U+3164 and U+FFA0, the braille pattern blank
// U+2800, and the variation selectors U+FE00 to U+FE0D and U+E0100 to U+E01EF.
// The variation selectors U+FE0E and U+FE0F are left out because they select
// the text or emoji look of the character before them, as in a warning sign or
// a check mark. The text pattern of the manifest and registry schemas lists the
// same characters, and also rejects text made only of U+FE0E and U+FE0F.
var invisibleRanges = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x115f, Hi: 0x1160, Stride: 1},
		{Lo: 0x17b4, Hi: 0x17b5, Stride: 1},
		{Lo: 0x2800, Hi: 0x2800, Stride: 1},
		{Lo: 0x3164, Hi: 0x3164, Stride: 1},
		{Lo: 0xfe00, Hi: 0xfe0d, Stride: 1},
		{Lo: 0xffa0, Hi: 0xffa0, Stride: 1},
	},
	R32: []unicode.Range32{
		{Lo: 0xe0100, Hi: 0xe01ef, Stride: 1},
	},
}

// SafeText returns text with every control, format, line separator and
// paragraph separator character (Unicode categories Cc, Cf, Zl and Zp), and
// every invisible filler or variation selector character that those categories
// leave out, replaced by U+FFFD. The emoji variation selectors U+FE0E and
// U+FE0F are kept. Plugin names, descriptions and permission
// details come from outside the CLI, so they must not be printed as they are.
// Control characters can drive the terminal, bidirectional controls can reorder
// what the user reads, and zero-width and filler characters can hide text.
func SafeText(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, invisibleRanges) {
			return unicode.ReplacementChar
		}

		return r
	}, text)
}
