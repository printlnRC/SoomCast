package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

type machineEntry struct {
	target    Target
	selection *widget.Check
	status    *widget.Label
}

type desktopApp struct {
	window        fyne.Window
	store         *targetStore
	machines      []*machineEntry
	nameEntry     *widget.Entry
	addressEntry  *widget.Entry
	userEntry     *widget.Entry
	passwordEntry *widget.Entry
	commandEntry  *widget.Entry
	historyEntry  *widget.Entry
	outputEntry   *widget.Entry
	machineList   *fyne.Container
	executeButton *widget.Button
	sudoCheck     *widget.Check
	running       bool
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (runErr error) {
	store, err := openTargetStore(databasePath)
	if err != nil {
		return err
	}
	defer func() {
		if err := store.close(); err != nil {
			runErr = errors.Join(runErr, err)
		}
	}()

	if err := store.persistFallbackPassword(os.Getenv("SOOMCAST_SSH_PASS")); err != nil {
		return err
	}
	targets, err := store.listTargets()
	if err != nil {
		return err
	}

	application := app.NewWithID("com.soomcast.desktop")
	window := application.NewWindow("SoomCast")
	window.Resize(fyne.NewSize(1180, 760))

	ui := newDesktopApp(window, store, targets)
	ui.build()
	window.ShowAndRun()
	return nil
}

func newDesktopApp(window fyne.Window, store *targetStore, targets []Target) *desktopApp {
	ui := &desktopApp{
		window: window,
		store:  store,
	}
	for _, target := range targets {
		ui.appendMachine(target)
	}
	return ui
}

func (ui *desktopApp) build() {
	ui.nameEntry = widget.NewEntry()
	ui.nameEntry.SetPlaceHolder("Nom")
	ui.addressEntry = widget.NewEntry()
	ui.addressEntry.SetPlaceHolder("Adresse IP:Port (port 22 par défaut)")
	ui.userEntry = widget.NewEntry()
	ui.userEntry.SetPlaceHolder("Utilisateur SSH")
	ui.passwordEntry = widget.NewPasswordEntry()
	ui.passwordEntry.SetPlaceHolder("Mot de passe (ou SOOMCAST_SSH_PASS)")

	addButton := widget.NewButton("Ajouter", ui.addMachineFromForm)
	form := container.NewGridWithColumns(5,
		ui.nameEntry,
		ui.addressEntry,
		ui.userEntry,
		ui.passwordEntry,
		addButton,
	)
	formCard := widget.NewCard("Ajouter une machine", "", form)

	ui.machineList = container.NewVBox()
	machineCard := widget.NewCard("Machines", "", container.NewScroll(ui.machineList))

	ui.historyEntry = widget.NewMultiLineEntry()
	ui.historyEntry.SetPlaceHolder("Les commandes saisies apparaîtront ici.")
	ui.historyEntry.Disable()
	historyCard := widget.NewCard("Historique des commandes", "", ui.historyEntry)

	ui.outputEntry = widget.NewMultiLineEntry()
	ui.outputEntry.SetPlaceHolder("Les résultats des machines sélectionnées apparaîtront ici.")
	ui.outputEntry.Disable()
	outputCard := widget.NewCard("Retour des machines", "", ui.outputEntry)

	ui.commandEntry = widget.NewEntry()
	ui.commandEntry.SetPlaceHolder("Commande à exécuter sur les machines sélectionnées")
	ui.commandEntry.OnSubmitted = func(command string) {
		ui.executeCommand(command)
	}
	ui.executeButton = widget.NewButton("Exécuter", func() {
		ui.executeCommand(ui.commandEntry.Text)
	})

	ui.sudoCheck = widget.NewCheck("Exécuter avec sudo (mot de passe SSH)", nil)
	quickCommands := container.NewHBox(
		widget.NewLabel("Rapide :"),
		ui.sudoCheck,
		widget.NewButton("uptime -p", func() { ui.executeCommand("uptime -p") }),
		widget.NewButton("df -h", func() { ui.executeCommand("df -h") }),
		widget.NewButton("docker ps", func() { ui.executeCommand("docker ps") }),
	)
	commandBar := container.NewBorder(nil, quickCommands, nil, ui.executeButton, ui.commandEntry)

	leftPanel := container.NewVSplit(machineCard, historyCard)
	leftPanel.Offset = 0.58
	mainPanel := container.NewHSplit(leftPanel, outputCard)
	mainPanel.Offset = 0.43

	ui.window.SetContent(container.NewBorder(
		formCard,
		commandBar,
		nil,
		nil,
		mainPanel,
	))
	ui.refreshMachineList()
}

func (ui *desktopApp) addMachineFromForm() {
	name := strings.TrimSpace(ui.nameEntry.Text)
	address, err := normalizeAddress(ui.addressEntry.Text)
	if err != nil {
		dialog.ShowError(err, ui.window)
		return
	}
	user := strings.TrimSpace(ui.userEntry.Text)
	if name == "" || user == "" {
		dialog.ShowError(fmt.Errorf("le nom et l'utilisateur SSH sont obligatoires"), ui.window)
		return
	}
	password := ui.passwordEntry.Text
	if password == "" && os.Getenv("SOOMCAST_SSH_PASS") == "" {
		dialog.ShowError(fmt.Errorf("saisissez un mot de passe ou définissez SOOMCAST_SSH_PASS"), ui.window)
		return
	}
	if password == "" {
		password = os.Getenv("SOOMCAST_SSH_PASS")
	}

	target, err := ui.store.addTarget(Target{
		Name:     name,
		Addr:     address,
		User:     user,
		Password: password,
	})
	if err != nil {
		dialog.ShowError(err, ui.window)
		return
	}
	ui.appendMachine(target)
	ui.nameEntry.SetText("")
	ui.addressEntry.SetText("")
	ui.userEntry.SetText("")
	ui.passwordEntry.SetText("")
	ui.refreshMachineList()
}

func (ui *desktopApp) appendMachine(target Target) {
	entry := &machineEntry{
		target: target,
		status: widget.NewLabel("Prêt"),
	}
	entry.selection = widget.NewCheck(target.Name, func(selected bool) {
		entry.target.Selected = selected
	})
	ui.machines = append(ui.machines, entry)
}

func (ui *desktopApp) refreshMachineList() {
	ui.machineList.Objects = nil
	for _, entry := range ui.machines {
		current := entry
		removeButton := widget.NewButton("Supprimer", func() {
			ui.removeMachine(current)
		})
		row := container.NewBorder(nil, nil, current.selection, removeButton,
			container.NewHBox(widget.NewLabel(current.target.Addr), current.status),
		)
		ui.machineList.Add(row)
	}
	ui.machineList.Refresh()
}

func (ui *desktopApp) removeMachine(target *machineEntry) {
	for i, entry := range ui.machines {
		if entry == target {
			if err := ui.store.deleteTarget(entry.target.ID); err != nil {
				dialog.ShowError(err, ui.window)
				return
			}
			ui.machines = append(ui.machines[:i], ui.machines[i+1:]...)
			ui.refreshMachineList()
			return
		}
	}
}

func (ui *desktopApp) executeCommand(command string) {
	command = strings.TrimSpace(command)
	if command == "" {
		dialog.ShowError(fmt.Errorf("saisissez une commande"), ui.window)
		return
	}
	if ui.running {
		return
	}

	targets := make([]Target, 0, len(ui.machines))
	for _, entry := range ui.machines {
		if entry.target.Selected {
			targets = append(targets, entry.target)
		}
	}
	if len(targets) == 0 {
		dialog.ShowError(fmt.Errorf("sélectionnez au moins une machine"), ui.window)
		return
	}

	ui.running = true
	ui.executeButton.Disable()
	ui.commandEntry.Disable()
	ui.sudoCheck.Disable()
	ui.commandEntry.SetText("")
	history := strings.TrimSpace(ui.historyEntry.Text)
	if history != "" {
		history += "\n"
	}
	historyCommand := command
	if ui.sudoCheck.Checked {
		historyCommand = "sudo " + command
	}
	ui.historyEntry.SetText(history + "$ " + historyCommand)
	ui.outputEntry.SetText("Exécution en cours…")
	useSudo := ui.sudoCheck.Checked

	go func(targets []Target, command string, useSudo bool) {
		results := runOnTargets(targets, command, useSudo)
		fyne.Do(func() {
			ui.running = false
			ui.executeButton.Enable()
			ui.commandEntry.Enable()
			ui.sudoCheck.Enable()
			for _, result := range results {
				for _, entry := range ui.machines {
					if entry.target.ID != result.TargetID {
						continue
					}
					if result.Err != nil {
						entry.status.SetText("Erreur")
					} else {
						entry.status.SetText(fmt.Sprintf("OK (code %d)", result.ExitCode))
					}
					break
				}
			}
			ui.outputEntry.SetText(formatResults(results))
			ui.refreshMachineList()
		})
	}(targets, command, useSudo)
}
