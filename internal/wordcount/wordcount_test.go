package wordcount

import "testing"

func TestCount(t *testing.T) {
	for text, want := range map[string]int{
		"":                          0,
		"  alpha  bravo\tcharlie\n": 3,
		"修复登录":                      4,
		"fix 登录 bug":                4,
		"ログイン直して":                   7,
		"แก้ไข":                     5,
		"hello,world":               1,
	} {
		if got := Count(text); got != want {
			t.Errorf("Count(%q) = %d, want %d", text, got, want)
		}
	}
}
