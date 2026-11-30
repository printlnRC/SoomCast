package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func runOnTargets(targets []Target, command string, useSudo bool) []CommandResult {
	var wg sync.WaitGroup
	resultsCh := make(chan CommandResult, len(targets))

	for _, target := range targets {
		wg.Add(1)
		go func(target Target) {
			defer wg.Done()

			stdout, stderr, exitCode, err := runSSHCommand(target, command, useSudo)
			resultsCh <- CommandResult{
				TargetID:   target.ID,
				TargetName: target.Name,
				Addr:       target.Addr,
				Stdout:     stdout,
				Stderr:     stderr,
				ExitCode:   exitCode,
				Err:        err,
			}
		}(target)
	}

	go func() {
		wg.Wait()
		close(resultsCh)
	}()

	results := make([]CommandResult, 0, len(targets))
	for result := range resultsCh {
		results = append(results, result)
	}
	return results
}

func runSSHCommand(target Target, command string, useSudo bool) (string, string, int, error) {
	password := target.Password
	if password == "" {
		password = os.Getenv("SOOMCAST_SSH_PASS")
	}
	if password == "" {
		return "", "", -1, fmt.Errorf("aucun mot de passe fourni pour %s (renseignez le champ ou SOOMCAST_SSH_PASS)", target.Name)
	}

	knownHostsPath, err := knownHostsFile()
	if err != nil {
		return "", "", -1, err
	}
	hostKeyCallback, err := knownhosts.New(knownHostsPath)
	if err != nil {
		return "", "", -1, fmt.Errorf("chargement de %s: %w", knownHostsPath, err)
	}

	config := &ssh.ClientConfig{
		User:            target.User,
		Auth:            []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: hostKeyCallback,
		Timeout:         8 * time.Second,
	}

	client, err := ssh.Dial("tcp", target.Addr, config)
	if err != nil {
		return "", "", -1, fmt.Errorf("connexion à %s: %w", target.Addr, err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", "", -1, fmt.Errorf("création de session SSH: %w", err)
	}
	defer session.Close()

	var stdoutBuf, stderrBuf bytes.Buffer
	session.Stdout = &stdoutBuf
	session.Stderr = &stderrBuf
	if useSudo {
		session.Stdin = strings.NewReader(password + "\n")
		command = "sudo -S -p '' -- sh -c " + shellQuote(command)
	}

	exitCode := 0
	if err := session.Run(command); err != nil {
		var exitErr *ssh.ExitError
		if !errors.As(err, &exitErr) {
			return stdoutBuf.String(), stderrBuf.String(), -1, fmt.Errorf("exécution de la commande: %w", err)
		}
		exitCode = exitErr.ExitStatus()
	}

	return stdoutBuf.String(), stderrBuf.String(), exitCode, nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func knownHostsFile() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("détermination du répertoire personnel: %w", err)
	}
	return filepath.Join(home, ".ssh", "known_hosts"), nil
}

func formatResults(results []CommandResult) string {
	var output strings.Builder
	for i, result := range results {
		if i > 0 {
			output.WriteString("\n\n")
		}
		fmt.Fprintf(&output, "Machine : %s (%s)\n", result.TargetName, result.Addr)
		if result.Err != nil {
			fmt.Fprintf(&output, "Statut : Erreur — %v\n", result.Err)
		} else {
			fmt.Fprintf(&output, "Statut : OK (code %d)\n", result.ExitCode)
		}
		fmt.Fprintf(&output, "Code retour : %d\n", result.ExitCode)
		fmt.Fprintf(&output, "STDOUT :\n%s\n", displayOutput(result.Stdout))
		fmt.Fprintf(&output, "STDERR :\n%s", displayOutput(result.Stderr))
	}
	return output.String()
}

func displayOutput(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "(vide)"
	}
	return value
}
