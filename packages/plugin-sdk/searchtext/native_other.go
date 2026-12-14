//go:build !darwin || !cgo

package searchtext

import (
	"strings"
	"unicode"

	"github.com/mozillazg/go-pinyin"
)

var pinyinArgs = pinyin.NewArgs()

func transliterate(text string) string {
	var b strings.Builder
	b.Grow(len(text) * 2)
	converted := false
	prevHan := false
	lastSpace := true

	writeSpace := func() {
		if b.Len() > 0 && !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}

	for _, r := range text {
		if unicode.IsSpace(r) {
			writeSpace()
			prevHan = false
			continue
		}
		if unicode.Is(unicode.Han, r) {
			if syllables := pinyin.SinglePinyin(r, pinyinArgs); len(syllables) > 0 && syllables[0] != "" {
				writeSpace()
				b.WriteString(syllables[0])
				lastSpace = false
				prevHan = true
				converted = true
				continue
			}
		}
		if prevHan && unicode.IsLetter(r) {
			writeSpace()
		}
		b.WriteRune(r)
		lastSpace = false
		prevHan = false
	}
	if !converted {
		return ""
	}
	return strings.TrimSpace(b.String())
}
