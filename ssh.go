package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

const sshConnectTimeout = 8 * time.Second

func runOnTargets(ctx context.Context, targets []Target, command string, useSudo bool) []CommandResult {
	var wg sync.WaitGroup
	resultsCh := make(chan CommandResult, len(targets))

	for _, target := range targets {
		wg.Add(1)
		go func(target Target) {
			defer wg.Done()

			stdout, stderr, exitCode, err := runSSHCommand(ctx, target, command, useSudo)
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

func runSSHCommand(ctx context.Context, target Target, command string, useSudo bool) (string, string, int, error) {
	if err := ctx.Err(); err != nil {
		return "", "", -1, fmt.Errorf("commande annulée: %w", err)
	}

	password := target.Password
	if password == "" {
		password = os.Getenv("SOOMCAST_SSH_PASS")
	}
	authMethods := make([]ssh.AuthMethod, 0, 2)
	if target.KeyPath != "" {
		privateKey, err := os.ReadFile(target.KeyPath)
		if err != nil {
			return "", "", -1, fmt.Errorf("lecture de la clé SSH %q: %w", target.KeyPath, err)
		}
		signer, err := ssh.ParsePrivateKey(privateKey)
		if err != nil {
			return "", "", -1, fmt.Errorf("analyse de la clé SSH %q: %w", target.KeyPath, err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}
	if password != "" {
		authMethods = append(authMethods, ssh.Password(password))
	}
	if len(authMethods) == 0 {
		return "", "", -1, fmt.Errorf("aucune authentification fournie pour %s (clé SSH, mot de passe ou SOOMCAST_SSH_PASS)", target.Name)
	}
	if useSudo && password == "" {
		return "", "", -1, fmt.Errorf("sudo nécessite un mot de passe SSH ou SOOMCAST_SSH_PASS pour %s", target.Name)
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
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         sshConnectTimeout,
	}

	connectCtx, cancelConnect := context.WithTimeout(ctx, sshConnectTimeout)
	defer cancelConnect()
	netConn, err := (&net.Dialer{}).DialContext(connectCtx, "tcp", target.Addr)
	if err != nil {
		if ctxErr := connectCtx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return "", "", -1, fmt.Errorf("connexion à %s: %w", target.Addr, err)
	}

	stopHandshakeClose := context.AfterFunc(connectCtx, func() {
		_ = netConn.Close()
	})
	clientConn, chans, reqs, err := ssh.NewClientConn(netConn, target.Addr, config)
	stopHandshakeClose()
	if err != nil {
		_ = netConn.Close()
		if ctxErr := connectCtx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return "", "", -1, fmt.Errorf("connexion SSH à %s: %w", target.Addr, err)
	}
	if err := connectCtx.Err(); err != nil {
		_ = clientConn.Close()
		return "", "", -1, fmt.Errorf("connexion SSH à %s: %w", target.Addr, err)
	}
	cancelConnect()

	client := ssh.NewClient(clientConn, chans, reqs)
	stopClientClose := context.AfterFunc(ctx, func() {
		_ = client.Close()
	})
	defer func() {
		stopClientClose()
		_ = client.Close()
	}()

	session, err := client.NewSession()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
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
		if ctxErr := ctx.Err(); ctxErr != nil {
			return stdoutBuf.String(), stderrBuf.String(), -1, fmt.Errorf("exécution annulée: %w", ctxErr)
		}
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

func FormatResults(results []CommandResult) string {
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
