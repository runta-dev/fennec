// Package wordcount is the one word-count method fen wrapped and fen
// diagnose share: each run of non-space characters counts as one word,
// except that every Han, Hiragana, Katakana, Hangul or Thai character
// counts as one word by itself, since those scripts don't put spaces
// between words.
package wordcount

import "unicode"

func perCharacter(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai)
}

// Count returns the number of words in text.
func Count(text string) int {
	n, inWord := 0, false
	for _, r := range text {
		switch {
		case unicode.IsSpace(r):
			inWord = false
		case perCharacter(r):
			n++
			inWord = false
		case !inWord:
			n++
			inWord = true
		}
	}
	return n
}
