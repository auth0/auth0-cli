package plugins

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSafeText(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{name: "keeps plain text", text: "Run a tenant audit, v1.0", want: "Run a tenant audit, v1.0"},
		{name: "keeps non-ASCII letters", text: "Zoë Müller 日本語", want: "Zoë Müller 日本語"},
		{name: "keeps an empty string", text: "", want: ""},
		{name: "replaces a control character (Cc)", text: "a\x1b[31mb", want: "a\ufffd[31mb"},
		{name: "replaces a newline (Cc)", text: "a\nb", want: "a\ufffdb"},
		{name: "replaces a bidirectional override (Cf)", text: "a\u202eb", want: "a\ufffdb"},
		{name: "replaces a zero-width space (Cf)", text: "a\u200bb", want: "a\ufffdb"},
		{name: "replaces a line separator (Zl)", text: "a\u2028b", want: "a\ufffdb"},
		{name: "replaces a paragraph separator (Zp)", text: "a\u2029b", want: "a\ufffdb"},
		{name: "replaces a hangul filler", text: "a\u3164b", want: "a\ufffdb"},
		{name: "replaces a hangul choseong filler", text: "a\u115fb", want: "a\ufffdb"},
		{name: "replaces a hangul jungseong filler", text: "a\u1160b", want: "a\ufffdb"},
		{name: "replaces a halfwidth hangul filler", text: "a\uffa0b", want: "a\ufffdb"},
		{name: "replaces the khmer inherent vowels", text: "a\u17b4\u17b5b", want: "a\ufffd\ufffdb"},
		{name: "replaces a braille pattern blank", text: "a\u2800b", want: "a\ufffdb"},
		{name: "replaces variation selectors", text: "a\ufe00\ufe0db", want: "a\ufffd\ufffdb"},
		{name: "keeps the emoji variation selectors", text: "a\ufe0e\ufe0fb", want: "a\ufe0e\ufe0fb"},
		{name: "keeps a warning sign with the emoji selector", text: "Replace \u26a0\ufe0f with care", want: "Replace \u26a0\ufe0f with care"},
		{name: "keeps a check mark with the emoji selector", text: "\u2714\ufe0f", want: "\u2714\ufe0f"},
		{name: "keeps a text made only of the emoji selector", text: "\ufe0f", want: "\ufe0f"},
		{name: "replaces variation selectors of the supplement", text: "a\U000e0100\U000e01efb", want: "a\ufffd\ufffdb"},
		{name: "replaces a text made only of a hangul filler", text: "\u3164", want: "\ufffd"},
		{name: "keeps the braille patterns that show dots", text: "\u2801\u28ff", want: "\u2801\u28ff"},
		{name: "keeps the characters next to the invisible ranges", text: "\u115e\u1161\u17b3\u17b6\u3163\u3165\ufdff\ufe10\uff9f\uffa1\U000e00ff\U000e01f0", want: "\u115e\u1161\u17b3\u17b6\u3163\u3165\ufdff\ufe10\uff9f\uffa1\U000e00ff\U000e01f0"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, SafeText(test.text))
		})
	}
}
