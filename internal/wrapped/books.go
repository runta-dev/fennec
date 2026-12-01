package wrapped

import "fmt"

// Book is a famous book and its widely cited word count, for the fun
// comparisons on the tokens and words cards. The counts are the commonly
// published figures (for example wordcounttool.com/book-word-counts and
// brokebybooks.com): War and Peace 587,287, Moby-Dick 206,052, The Hobbit
// 95,356, The Great Gatsby 47,094 and The Little Prince 16,535.
type Book struct {
	Title string
	Words int
}

// Books is longest first.
var Books = []Book{{"War and Peace", 587287}, {"Moby-Dick", 206052}, {"The Hobbit", 95356}, {"The Great Gatsby", 47094}, {"The Little Prince", 16535}}

// BookTokens is a book's length in tokens by the common rule of thumb that
// a token is about three quarters of an English word (100 tokens for 75
// words), rounded.
func BookTokens(b Book) int64 { return (int64(b.Words)*4 + 1) / 3 }

// TokenBook is the tokens card's equivalence: how many copies of the
// longest book that fits at least twice, rounded, else the longest that
// fits once. ok is false below the shortest book.
func TokenBook(tokens int64) (b Book, copies int64, ok bool) {
	for _, min := range []int64{2, 1} {
		for _, b := range Books {
			n := BookTokens(b)
			if c := (tokens + n/2) / n; c >= min && tokens >= n {
				return b, c, true
			}
		}
	}
	return Book{}, 0, false
}

// TokenBookLine is "That's about 392 copies of War and Peace." or, for one
// copy, "That's about the length of The Hobbit."; the number is the token
// headline divided by the book's tokens.
func TokenBookLine(tokens int64) string {
	b, c, ok := TokenBook(tokens)
	switch {
	case !ok:
		return ""
	case c == 1:
		return "That's about the length of " + b.Title + "."
	}
	return "That's about " + grouped(int(c)) + " copies of " + b.Title + "."
}

// WordBook is the words card's comparison: the longest book the person's
// words outgrew, and how many whole times over.
func WordBook(words int) (b Book, times int, ok bool) {
	for _, b := range Books {
		if words >= b.Words {
			return b, words / b.Words, true
		}
	}
	return Book{}, 0, false
}

var smallNumbers = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten",
	"eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty"}

// numberWord spells zero to twenty; above that it says "more than twenty".
func numberWord(n int) string {
	if n >= 0 && n < len(smallNumbers) {
		return smallNumbers[n]
	}
	return "more than twenty"
}

// WordBookLine is "You out-wrote The Hobbit." or "You out-wrote Moby-Dick,
// three times over."; below the shortest book it is a short story.
func WordBookLine(words int) string {
	b, times, ok := WordBook(words)
	switch {
	case !ok:
		return "That's a short story already, and counting."
	case times == 1:
		return "You out-wrote " + b.Title + "."
	case times == 2:
		return "You out-wrote " + b.Title + ", twice over."
	}
	return fmt.Sprintf("You out-wrote %s, %s times over.", b.Title, numberWord(times))
}
