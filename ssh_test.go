package main

import "testing"

func TestShellQuote(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "", want: "''"},
		{input: "docker ps", want: "'docker ps'"},
		{input: "echo 'quoted'", want: `'echo '\''quoted'\'''`},
	}

	for _, test := range tests {
		if got := shellQuote(test.input); got != test.want {
			t.Errorf("shellQuote(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}
