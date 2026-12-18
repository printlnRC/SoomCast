// SSH command execution, file transfer, and result formatting for SoomCast.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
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
	password := target.Password
	if password == "" {
		password = os.Getenv("SOOMCAST_SSH_PASS")
	}
	if useSudo && password == "" {
		return "", "", -1, fmt.Errorf("sudo nécessite un mot de passe SSH ou SOOMCAST_SSH_PASS pour %s", target.Name)
	}

	client, password, stopClientClose, err := dialSSHClient(ctx, target)
	if err != nil {
		return "", "", -1, err
	}
	defer func() {
		stopClientClose()
		_ = client.Close()
	}()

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

func writeFilesToTargets(ctx context.Context, targets []Target, remotePath, content string, useSudo bool) []FileWriteResult {
	var wg sync.WaitGroup
	resultsCh := make(chan FileWriteResult, len(targets))

	for _, target := range targets {
		wg.Add(1)
		go func(target Target) {
			defer wg.Done()
			err := writeSSHFile(ctx, target, remotePath, content, useSudo)
			resultsCh <- FileWriteResult{
				TargetID:   target.ID,
				TargetName: target.Name,
				Addr:       target.Addr,
				Path:       remotePath,
				Err:        err,
			}
		}(target)
	}

	go func() {
		wg.Wait()
		close(resultsCh)
	}()

	results := make([]FileWriteResult, 0, len(targets))
	for result := range resultsCh {
		results = append(results, result)
	}
	return results
}

func writeSSHFile(ctx context.Context, target Target, remotePath, content string, useSudo bool) (returnErr error) {
	if strings.TrimSpace(remotePath) == "" {
		return fmt.Errorf("le chemin distant du fichier est obligatoire")
	}
	password := target.Password
	if password == "" {
		password = os.Getenv("SOOMCAST_SSH_PASS")
	}
	if useSudo && password == "" {
		return fmt.Errorf("sudo nécessite un mot de passe SSH ou SOOMCAST_SSH_PASS pour %s", target.Name)
	}

	client, password, stopClientClose, err := dialSSHClient(ctx, target)
	if err != nil {
		return err
	}
	defer func() {
		stopClientClose()
		_ = client.Close()
	}()

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		return fmt.Errorf("ouverture de SFTP pour %s: %w", target.Name, err)
	}
	defer func() {
		if err := sftpClient.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("fermeture de SFTP: %w", err))
		}
	}()

	if !useSudo {
		file, err := sftpClient.OpenFile(remotePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
		if err != nil {
			return fmt.Errorf("ouverture du fichier distant %q: %w", remotePath, err)
		}
		_, writeErr := io.Copy(file, strings.NewReader(content))
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			return errors.Join(
				wrapError("écriture du fichier distant", writeErr),
				wrapError("fermeture du fichier distant", closeErr),
			)
		}
		return nil
	}

	randomPart := make([]byte, 16)
	if _, err := rand.Read(randomPart); err != nil {
		return fmt.Errorf("génération du nom temporaire: %w", err)
	}
	tempDir := "/tmp/soomcast-" + hex.EncodeToString(randomPart)
	if err := sftpClient.Mkdir(tempDir); err != nil {
		return fmt.Errorf("création du répertoire temporaire distant: %w", err)
	}
	tempFilePath := tempDir + "/content"
	tempFileCreated := false
	defer func() {
		if tempFileCreated {
			if err := sftpClient.Remove(tempFilePath); err != nil {
				returnErr = errors.Join(returnErr, fmt.Errorf("suppression du fichier temporaire distant: %w", err))
			}
		}
		if err := sftpClient.RemoveDirectory(tempDir); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("suppression du répertoire temporaire distant: %w", err))
		}
	}()
	if err := sftpClient.Chmod(tempDir, 0700); err != nil {
		return fmt.Errorf("protection du répertoire temporaire distant: %w", err)
	}

	tempFile, err := sftpClient.OpenFile(tempFilePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return fmt.Errorf("création du fichier temporaire distant: %w", err)
	}
	tempFileCreated = true
	_, writeErr := io.Copy(tempFile, strings.NewReader(content))
	closeErr := tempFile.Close()
	if writeErr != nil || closeErr != nil {
		return errors.Join(
			wrapError("écriture du fichier temporaire distant", writeErr),
			wrapError("fermeture du fichier temporaire distant", closeErr),
		)
	}

	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("création de session SSH pour l'écriture privilégiée: %w", err)
	}
	defer func() {
		if err := sessionCloseError(session.Close()); err != nil {
			returnErr = errors.Join(returnErr, err)
		}
	}()

	session.Stdin = strings.NewReader(password + "\n")
	var stderr bytes.Buffer
	session.Stderr = &stderr
	command := "sudo -S -p '' -- sh -c " +
		shellQuote("cat -- "+shellQuote(tempFilePath)+" > "+shellQuote(remotePath))
	if err := session.Run(command); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("écriture annulée: %w", ctxErr)
		}
		var exitErr *ssh.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("écriture avec sudo échouée (code %d): %s", exitErr.ExitStatus(), displayOutput(stderr.String()))
		}
		return fmt.Errorf("exécution de l'écriture avec sudo: %w", err)
	}
	return nil
}

func sessionCloseError(err error) error {
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	return fmt.Errorf("fermeture de session SSH: %w", err)
}

func wrapError(message string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", message, err)
}

func dialSSHClient(ctx context.Context, target Target) (*ssh.Client, string, func() bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", nil, fmt.Errorf("commande annulée: %w", err)
	}

	password := target.Password
	if password == "" {
		password = os.Getenv("SOOMCAST_SSH_PASS")
	}
	authMethods := make([]ssh.AuthMethod, 0, 2)
	if target.KeyPath != "" {
		privateKey, err := os.ReadFile(target.KeyPath)
		if err != nil {
			return nil, "", nil, fmt.Errorf("lecture de la clé SSH %q: %w", target.KeyPath, err)
		}
		signer, err := ssh.ParsePrivateKey(privateKey)
		if err != nil {
			return nil, "", nil, fmt.Errorf("analyse de la clé SSH %q: %w", target.KeyPath, err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}
	if password != "" {
		authMethods = append(authMethods, ssh.Password(password))
	}
	if len(authMethods) == 0 {
		return nil, "", nil, fmt.Errorf("aucune authentification fournie pour %s (clé SSH, mot de passe ou SOOMCAST_SSH_PASS)", target.Name)
	}

	knownHostsPath, err := knownHostsFile()
	if err != nil {
		return nil, "", nil, err
	}
	hostKeyCallback, err := knownhosts.New(knownHostsPath)
	if err != nil {
		return nil, "", nil, fmt.Errorf("chargement de %s: %w", knownHostsPath, err)
	}

	config := &ssh.ClientConfig{
		User:            target.User,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         sshConnectTimeout,
	}

	connectCtx, cancelConnect := context.WithTimeout(ctx, sshConnectTimeout)
	defer cancelConnect()
	clientConn, chans, reqs, err := dialSSHConnection(connectCtx, target.Addr, config)
	if err != nil {
		var keyErr *knownhosts.KeyError
		if errors.As(err, &keyErr) && len(keyErr.Want) > 0 {
			keyTypes := make([]string, 0, len(keyErr.Want))
			for _, knownKey := range keyErr.Want {
				keyTypes = append(keyTypes, knownKey.Key.Type())
			}
			algorithms := hostKeyAlgorithmsForKnownKeyTypes(keyTypes)
			if len(algorithms) > 0 {
				retryConfig := *config
				retryConfig.HostKeyAlgorithms = algorithms
				clientConn, chans, reqs, err = dialSSHConnection(connectCtx, target.Addr, &retryConfig)
			}
		}
	}
	if err != nil {
		if ctxErr := connectCtx.Err(); ctxErr != nil {
			err = ctxErr
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return nil, "", nil, fmt.Errorf("connexion SSH à %s: %w", target.Addr, err)
	}
	if err := connectCtx.Err(); err != nil {
		_ = clientConn.Close()
		return nil, "", nil, fmt.Errorf("connexion SSH à %s: %w", target.Addr, err)
	}
	cancelConnect()

	client := ssh.NewClient(clientConn, chans, reqs)
	stopClientClose := context.AfterFunc(ctx, func() {
		_ = client.Close()
	})
	if err := ctx.Err(); err != nil {
		stopClientClose()
		_ = client.Close()
		return nil, "", nil, fmt.Errorf("connexion SSH annulée: %w", err)
	}
	return client, password, stopClientClose, nil
}

func dialSSHConnection(ctx context.Context, address string, config *ssh.ClientConfig) (ssh.Conn, <-chan ssh.NewChannel, <-chan *ssh.Request, error) {
	netConn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, nil, nil, err
	}

	stopHandshakeClose := context.AfterFunc(ctx, func() {
		_ = netConn.Close()
	})
	clientConn, chans, reqs, err := ssh.NewClientConn(netConn, address, config)
	stopHandshakeClose()
	if err != nil {
		_ = netConn.Close()
		return nil, nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = clientConn.Close()
		return nil, nil, nil, err
	}
	return clientConn, chans, reqs, nil
}

func hostKeyAlgorithmsForKnownKeyTypes(keyTypes []string) []string {
	algorithms := make([]string, 0, len(keyTypes))
	seen := make(map[string]struct{}, len(keyTypes))
	add := func(algorithm string) {
		if _, exists := seen[algorithm]; exists {
			return
		}
		seen[algorithm] = struct{}{}
		algorithms = append(algorithms, algorithm)
	}

	for _, keyType := range keyTypes {
		if keyType == ssh.KeyAlgoRSA {
			add(ssh.KeyAlgoRSASHA512)
			add(ssh.KeyAlgoRSASHA256)
			add(ssh.KeyAlgoRSA)
			continue
		}
		add(keyType)
	}
	return algorithms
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

// FormatResults returns a readable summary of command results.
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

// FormatFileWriteResults returns a readable summary of remote file writes.
func FormatFileWriteResults(results []FileWriteResult) string {
	var output strings.Builder
	for i, result := range results {
		if i > 0 {
			output.WriteString("\n\n")
		}
		fmt.Fprintf(&output, "Machine : %s (%s)\nFichier : %s\n", result.TargetName, result.Addr, result.Path)
		if result.Err != nil {
			fmt.Fprintf(&output, "Statut : Erreur — %v", result.Err)
		} else {
			output.WriteString("Statut : Fichier écrit")
		}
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
