package wrapped

// Book is a famous book and its widely cited word count, for the words
// card's comparison (all sizes here are approximate). The counts are the commonly
// published figures (for example wordcounttool.com/book-word-counts and
// brokebybooks.com): The Lord of the Rings 481,103, Dune 187,240, The Hobbit
// 95,356, The Great Gatsby 47,094 and The Little Prince 16,535.
type Book struct {
	Title string
	Words int
}

// Books is longest first.
var Books = []Book{{"The Lord of the Rings", 481103}, {"Dune", 187240}, {"The Hobbit", 95356}, {"The Great Gatsby", 47094}, {"The Little Prince", 16535}}

// Equation is a book comparison as "<count> <sign> <book>": the person's
// real number, a big sign, then the book. These two lines are the only
// copy besides headlines allowed to hold digits.
type Equation struct {
	Left  string `json:"left"`
	Sign  string `json:"sign"`
	Right string `json:"right"`
}

// String joins the parts with spaces.
func (e Equation) String() string { return e.Left + " " + e.Sign + " " + e.Right }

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

// numberWord spells zero to thirty; above that it says "more than thirty".
func numberWord(n int) string {
	if n >= 0 && n < len(smallNumbers) {
		return smallNumbers[n]
	}
	if n > 20 && n < 30 {
		return "twenty-" + smallNumbers[n-20]
	}
	if n == 30 {
		return "thirty"
	}
	return "more than thirty"
}

// WordEquation is "106,232 words = more than The Hobbit 📖", or for
// whole multiples "... = more than twice Dune 📖".
func WordEquation(words int) Equation {
	left := grouped(words) + " words"
	b, times, ok := WordBook(words)
	switch {
	case !ok:
		return Equation{left, "=", "the start of a great short story \U0001F4D6"}
	case times == 1:
		return Equation{left, "=", "more than " + b.Title + " \U0001F4D6"}
	case times == 2:
		return Equation{left, "=", "more than twice " + b.Title + " \U0001F4D6"}
	}
	n := numberWord(times)
	if times >= len(smallNumbers) {
		n = grouped(times) // digits are allowed on this line
	}
	return Equation{left, "=", "more than " + n + " times " + b.Title + " \U0001F4D6"}
}
