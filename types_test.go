package main

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeAddress(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "192.0.2.10", want: "192.0.2.10:22"},
		{input: "example.com:2222", want: "example.com:2222"},
		{input: "2001:db8::1", want: "[2001:db8::1]:22"},
		{input: "[2001:db8::1]:2222", want: "[2001:db8::1]:2222"},
	}

	for _, test := range tests {
		got, err := normalizeAddress(test.input)
		if err != nil {
			t.Errorf("normalizeAddress(%q) returned error: %v", test.input, err)
			continue
		}
		if got != test.want {
			t.Errorf("normalizeAddress(%q) = %q, want %q", test.input, got, test.want)
		}
	}
}

func TestNormalizeAddressRejectsInvalidPort(t *testing.T) {
	for _, address := range []string{"host:abc", "host:0", "host:65536"} {
		if _, err := normalizeAddress(address); err == nil {
			t.Errorf("normalizeAddress(%q) accepted an invalid port", address)
		}
	}
}

func TestFormatResultsIncludesReturnCodeAndStreamsOnError(t *testing.T) {
	result := CommandResult{
		TargetName: "server",
		Addr:       "server.example:22",
		ExitCode:   -1,
		Stdout:     "partial output",
		Stderr:     "connection failed",
		Err:        errors.New("connection failed"),
	}

	got := formatResults([]CommandResult{result})
	for _, expected := range []string{
		"server (server.example:22)",
		"Erreur",
		"Code retour : -1",
		"STDOUT :\npartial output",
		"STDERR :\nconnection failed",
	} {
		if !strings.Contains(got, expected) {
			t.Errorf("formatResults() = %q, want it to contain %q", got, expected)
		}
	}
}
