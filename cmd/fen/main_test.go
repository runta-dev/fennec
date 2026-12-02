package main

import (
	"reflect"
	"testing"
)

func TestArgumentsRouteLikeTheBundledFen(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{nil, []string{"fen"}},
		{[]string{"login"}, []string{"fen", "login"}},
		{[]string{"projects"}, []string{"fen", "projects"}},
		{[]string{"transport-worker", "/x.json"}, []string{"transport-worker", "/x.json"}},
		{[]string{"ssh-proxy", "ssh.runta.com", "22"}, []string{"ssh-proxy", "ssh.runta.com", "22"}},
		{[]string{"hc"}, []string{"hc"}},
	} {
		if got := arguments(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("arguments(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
