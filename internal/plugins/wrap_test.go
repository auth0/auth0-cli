package plugins

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWrap(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		width int
		want  []string
	}{
		{"no width keeps one line", "a b  c", 0, []string{"a b  c"}},
		{"a text that fits stays as it is", "read:clients", 20, []string{"read:clients"}},
		{"words are moved to the next line", "one two three four", 9, []string{"one two", "three", "four"}},
		{"a long word is not cut", "keep $.resource_servers[*].token_encryption.encryption_key whole", 20,
			[]string{"keep", "$.resource_servers[*].token_encryption.encryption_key", "whole"}},
		{"color takes no cells", "\x1b[1mbold\x1b[0m text", 9, []string{"\x1b[1mbold\x1b[0m text"}},
		{"a wide character takes two cells", "日本 語", 4, []string{"日本", "語"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, Wrap(test.text, test.width))
		})
	}
}

func TestHang(t *testing.T) {
	text := strings.Repeat("word ", 12)

	got := Hang(text, 40, 20)

	for i, line := range strings.Split(got, "\n") {
		assert.LessOrEqual(t, Cells(line), 40, "line %d", i)

		if i > 0 {
			assert.True(t, strings.HasPrefix(line, strings.Repeat(" ", 20)), "line %d is indented", i)
		}
	}

	assert.Equal(t, strings.TrimSpace(text), strings.Join(strings.Fields(got), " "), "no word is lost")
	assert.Equal(t, "a b", Hang("a b", 0, 4), "no width means no wrapping")
}

func TestTextWidth_NotATerminal(t *testing.T) {
	assert.Equal(t, 0, TextWidth(&bytes.Buffer{}))
}
