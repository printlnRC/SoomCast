package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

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

func TestFormatResults(t *testing.T) {
	tests := []struct {
		name     string
		result   CommandResult
		contains []string
	}{
		{
			name: "successful command",
			result: CommandResult{
				TargetName: "server",
				Addr:       "server.example:22",
				Stdout:     "uptime",
				ExitCode:   0,
			},
			contains: []string{
				"Machine : server (server.example:22)",
				"Statut : OK (code 0)",
				"Code retour : 0",
				"STDOUT :\nuptime",
				"STDERR :\n(vide)",
			},
		},
		{
			name: "connection error",
			result: CommandResult{
				TargetName: "offline",
				Addr:       "offline.example:22",
				ExitCode:   -1,
				Err:        errors.New("connection refused"),
			},
			contains: []string{
				"Statut : Erreur — connection refused",
				"Code retour : -1",
				"STDOUT :\n(vide)",
				"STDERR :\n(vide)",
			},
		},
		{
			name: "nonzero exit code and stderr",
			result: CommandResult{
				TargetName: "server",
				Addr:       "server.example:22",
				ExitCode:   2,
				Stdout:     "partial output",
				Stderr:     "permission denied",
			},
			contains: []string{
				"Statut : OK (code 2)",
				"Code retour : 2",
				"STDOUT :\npartial output",
				"STDERR :\npermission denied",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := FormatResults([]CommandResult{test.result})
			for _, expected := range test.contains {
				if !strings.Contains(got, expected) {
					t.Errorf("FormatResults() = %q, want it to contain %q", got, expected)
				}
			}
		})
	}
}

func TestRunOnTargetsReturnsCanceledResults(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results := runOnTargets(ctx, []Target{
		{ID: 1, Name: "one", Addr: "one.example:22"},
		{ID: 2, Name: "two", Addr: "two.example:22"},
	}, "uptime", false)

	if len(results) != 2 {
		t.Fatalf("runOnTargets returned %d results, want 2", len(results))
	}
	for _, result := range results {
		if !errors.Is(result.Err, context.Canceled) {
			t.Errorf("runOnTargets error = %v, want context.Canceled", result.Err)
		}
	}
}
