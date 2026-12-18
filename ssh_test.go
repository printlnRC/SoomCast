// Tests for SSH operations and result formatting.
package main

import (
	"context"
	"errors"
	"io"
	"reflect"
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

func TestHostKeyAlgorithmsForKnownKeyTypes(t *testing.T) {
	got := hostKeyAlgorithmsForKnownKeyTypes([]string{
		"ssh-ed25519",
		"ecdsa-sha2-nistp256",
		"ssh-rsa",
		"ssh-ed25519",
	})
	want := []string{
		"ssh-ed25519",
		"ecdsa-sha2-nistp256",
		"rsa-sha2-512",
		"rsa-sha2-256",
		"ssh-rsa",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hostKeyAlgorithmsForKnownKeyTypes() = %#v, want %#v", got, want)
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

func TestWriteFilesToTargetsReturnsCanceledResults(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results := writeFilesToTargets(ctx, []Target{
		{ID: 1, Name: "one", Addr: "one.example:22", Password: "test"},
		{ID: 2, Name: "two", Addr: "two.example:22", Password: "test"},
	}, "/etc/example.conf", "content", true)

	if len(results) != 2 {
		t.Fatalf("writeFilesToTargets returned %d results, want 2", len(results))
	}
	for _, result := range results {
		if !errors.Is(result.Err, context.Canceled) {
			t.Errorf("writeFilesToTargets error = %v, want context.Canceled", result.Err)
		}
	}
}

func TestWriteSSHFileRejectsEmptyPath(t *testing.T) {
	err := writeSSHFile(context.Background(), Target{Name: "server"}, "  ", "", false)
	if err == nil || !strings.Contains(err.Error(), "chemin distant") {
		t.Fatalf("writeSSHFile error = %v, want an empty-path error", err)
	}
}

func TestSessionCloseError(t *testing.T) {
	t.Run("EOF after remote session completion is benign", func(t *testing.T) {
		if err := sessionCloseError(io.EOF); err != nil {
			t.Fatalf("sessionCloseError(io.EOF) = %v, want nil", err)
		}
	})

	t.Run("other close errors are retained", func(t *testing.T) {
		closeErr := errors.New("connection reset")
		err := sessionCloseError(closeErr)
		if !errors.Is(err, closeErr) {
			t.Fatalf("sessionCloseError() = %v, want wrapped %v", err, closeErr)
		}
	})
}

func TestFormatFileWriteResults(t *testing.T) {
	results := []FileWriteResult{
		{
			TargetName: "server",
			Addr:       "server.example:22",
			Path:       "/etc/example.conf",
		},
		{
			TargetName: "offline",
			Addr:       "offline.example:22",
			Path:       "/etc/example.conf",
			Err:        errors.New("connection refused"),
		},
	}

	got := FormatFileWriteResults(results)
	for _, expected := range []string{
		"Machine : server (server.example:22)",
		"Fichier : /etc/example.conf\nStatut : Fichier écrit",
		"Machine : offline (offline.example:22)",
		"Statut : Erreur — connection refused",
	} {
		if !strings.Contains(got, expected) {
			t.Errorf("FormatFileWriteResults() = %q, want it to contain %q", got, expected)
		}
	}
}

func TestRunInteractiveSSHReturnsIfAlreadyCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := runInteractiveSSH(ctx, Target{Name: "test"}, "", nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("runInteractiveSSH error = %v, want context.Canceled", err)
	}
}
