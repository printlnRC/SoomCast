// Interactive SSH terminal session support for the SoomCast package.
package main

import (
	"context"
	"errors"
	"fmt"

	fyneterminal "github.com/fyne-io/terminal"
	"golang.org/x/crypto/ssh"
)

func runInteractiveSSH(
	ctx context.Context,
	target Target,
	command string,
	terminalWidget *fyneterminal.Terminal,
) error {
	client, _, stopClientClose, err := dialSSHClient(ctx, target)
	if err != nil {
		return err
	}
	defer func() {
		stopClientClose()
		_ = client.Close()
	}()

	session, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("création de session SSH interactive: %w", err)
	}
	defer session.Close()

	configChanges := make(chan fyneterminal.Config, 1)
	terminalWidget.AddListener(configChanges)
	defer terminalWidget.RemoveListener(configChanges)

	if err := session.RequestPty(
		"xterm-256color",
		24,
		80,
		ssh.TerminalModes{
			ssh.ECHO:          1,
			ssh.TTY_OP_ISPEED: 14400,
			ssh.TTY_OP_OSPEED: 14400,
		},
	); err != nil {
		return fmt.Errorf("allocation du terminal SSH: %w", err)
	}

	input, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("ouverture de l'entrée du terminal SSH: %w", err)
	}
	output, err := session.StdoutPipe()
	if err != nil {
		return fmt.Errorf("ouverture de la sortie du terminal SSH: %w", err)
	}

	resizeErrors := make(chan error, 1)
	go func() {
		for {
			select {
			case config, ok := <-configChanges:
				if !ok {
					return
				}
				if config.Rows == 0 || config.Columns == 0 {
					continue
				}
				if err := session.WindowChange(int(config.Rows), int(config.Columns)); err != nil {
					if ctx.Err() == nil {
						resizeErrors <- fmt.Errorf("redimensionnement du terminal SSH: %w", err)
						_ = session.Close()
					}
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	if command == "" {
		err = session.Shell()
	} else {
		err = session.Start(command)
	}
	if err != nil {
		return fmt.Errorf("démarrage du terminal distant: %w", err)
	}

	stopSessionClose := context.AfterFunc(ctx, func() {
		_ = session.Close()
		terminalWidget.Close()
	})
	defer stopSessionClose()

	if err := terminalWidget.RunWithConnection(input, output); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("terminal SSH annulé: %w", ctxErr)
		}
		return fmt.Errorf("exécution du terminal graphique: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("terminal SSH annulé: %w", err)
	}
	select {
	case err := <-resizeErrors:
		return err
	default:
	}
	if err := session.Wait(); err != nil {
		var exitErr *ssh.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("le shell distant s'est terminé avec le code %d", exitErr.ExitStatus())
		}
		return fmt.Errorf("attente de la fin du shell distant: %w", err)
	}
	return nil
}
