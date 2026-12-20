package display

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/auth0/go-auth0/management"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVariationViewAsTableRow_UTF8Truncation(t *testing.T) {
	t.Run("does not truncate multi-byte string within rune limit", func(t *testing.T) {
		// 30 Japanese characters = 90 bytes (> 60 bytes), but only 30 runes (<= 60 runes).
		overrides := strings.Repeat("あ", 30)
		v := &variationView{
			ID:        "var_1",
			Name:      "test",
			Overrides: overrides,
			UpdatedAt: "2026-01-01",
		}

		row := v.AsTableRow()
		assert.True(t, utf8.ValidString(row[2]))
		assert.Equal(t, overrides, row[2])
	})

	t.Run("truncates multi-byte string on rune boundary", func(t *testing.T) {
		// 1 ASCII byte + 65 3-byte runes -> byte 57 splits a 3-byte rune.
		overrides := "a" + strings.Repeat("あ", 65)
		v := &variationView{
			ID:        "var_2",
			Name:      "test",
			Overrides: overrides,
			UpdatedAt: "2026-01-01",
		}

		row := v.AsTableRow()
		assert.True(t, utf8.ValidString(row[2]))
		assert.Equal(t, "a"+strings.Repeat("あ", 56)+"...", row[2])
	})
}

func TestSegmentViewAsTableRow_UTF8Truncation(t *testing.T) {
	t.Run("does not truncate multi-byte string within rune limit", func(t *testing.T) {
		// 25 Japanese characters = 75 bytes (> 50 bytes), but only 25 runes (<= 50 runes).
		rules := strings.Repeat("あ", 25)
		v := &segmentView{
			ID:        "seg_1",
			Name:      "test",
			Type:      "standard",
			Status:    "active",
			Rules:     rules,
			UpdatedAt: "2026-01-01",
		}

		row := v.AsTableRow()
		assert.True(t, utf8.ValidString(row[4]))
		assert.Equal(t, rules, row[4])
	})

	t.Run("truncates multi-byte string on rune boundary", func(t *testing.T) {
		// 55 3-byte runes -> byte 47 splits a 3-byte rune (47 % 3 == 2).
		rules := strings.Repeat("あ", 55)
		v := &segmentView{
			ID:        "seg_2",
			Name:      "test",
			Type:      "standard",
			Status:    "active",
			Rules:     rules,
			UpdatedAt: "2026-01-01",
		}

		row := v.AsTableRow()
		assert.True(t, utf8.ValidString(row[4]))
		assert.Equal(t, strings.Repeat("あ", 47)+"...", row[4])
	})
}

func TestRenderDeliveryAttempts_UTF8Truncation(t *testing.T) {
	t.Run("does not truncate multi-byte error message within rune limit", func(t *testing.T) {
		var msgBuf, resBuf bytes.Buffer
		r := &Renderer{
			MessageWriter: &msgBuf,
			ResultWriter:  &resBuf,
		}
		// 30 Japanese characters = 90 bytes (> 60 bytes), but only 30 runes (<= 60 runes).
		errMsg := strings.Repeat("あ", 30)
		status := "failed"
		attempts := []*management.DeliveryAttempt{
			{
				Status:       &status,
				ErrorMessage: &errMsg,
			},
		}

		r.RenderDeliveryAttempts(attempts)

		out := resBuf.String()
		require.True(t, utf8.ValidString(out))
		assert.Contains(t, out, errMsg)
		assert.NotContains(t, out, "...")
	})

	t.Run("truncates multi-byte error message on rune boundary", func(t *testing.T) {
		var msgBuf, resBuf bytes.Buffer
		r := &Renderer{
			MessageWriter: &msgBuf,
			ResultWriter:  &resBuf,
		}
		// 1 ASCII byte + 65 3-byte runes -> byte 60 splits a 3-byte rune ((60-1) % 3 == 2).
		errMsg := "a" + strings.Repeat("あ", 65)
		status := "failed"
		attempts := []*management.DeliveryAttempt{
			{
				Status:       &status,
				ErrorMessage: &errMsg,
			},
		}

		r.RenderDeliveryAttempts(attempts)

		out := resBuf.String()
		require.True(t, utf8.ValidString(out))
		assert.Contains(t, out, "a"+strings.Repeat("あ", 59)+"...")
	})
}

func TestTruncate_UTF8Truncation(t *testing.T) {
	t.Run("does not truncate multi-byte string within rune limit", func(t *testing.T) {
		// 5 Japanese characters = 15 bytes (>= 10 bytes), but only 5 runes (< 10 runes).
		input := strings.Repeat("あ", 5)
		got := truncate(input, 10)

		assert.True(t, utf8.ValidString(got))
		assert.Equal(t, input+strings.Repeat(" ", 5), got)
	})

	t.Run("truncates multi-byte string on rune boundary", func(t *testing.T) {
		// 12 Japanese characters = 36 bytes; maxLen 10 -> keep 7 runes + "...".
		// Byte slicing at 7 splits a 3-byte rune (7 % 3 == 1).
		input := strings.Repeat("あ", 12)
		got := truncate(input, 10)

		assert.True(t, utf8.ValidString(got))
		assert.Equal(t, strings.Repeat("あ", 7)+"...", got)
	})
}
