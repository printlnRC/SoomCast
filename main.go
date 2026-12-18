// Package main implements the SoomCast desktop application for managing Linux
// machines over SSH.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	fyneterminal "github.com/fyne-io/terminal"
)

type machineEntry struct {
	target    Target
	selection *widget.Check
	status    *widget.Label
}

type monitorCard struct {
	cpuGauge    *usageGauge
	cpuLabel    *widget.Label
	memoryGauge *usageGauge
	memoryLabel *widget.Label
	diskGauge   *usageGauge
	diskLabel   *widget.Label
	dockerLabel *widget.Label
	status      *widget.Label
}

const dockerIndicatorPreferenceKey = "monitorDockerIndicator"

type desktopApp struct {
	window                fyne.Window
	preferences           fyne.Preferences
	store                 *targetStore
	machines              []*machineEntry
	monitorCards          map[uint64]*monitorCard
	monitorStates         map[uint64]ServerMetrics
	monitorContainer      *fyne.Container
	monitorStatus         *widget.Label
	monitorRefresh        *widget.Button
	monitorActive         bool
	monitorInFlight       bool
	monitorRefreshPending bool
	monitorCancel         context.CancelFunc
	monitorTimer          *time.Timer
	quickCommands         []string
	nameEntry             *widget.Entry
	addressEntry          *widget.Entry
	userEntry             *widget.Entry
	passwordEntry         *widget.Entry
	keyPathEntry          *widget.Entry
	commandEntry          *widget.Entry
	historyEntry          *widget.Label
	outputEntry           *widget.Label
	machineList           *fyne.Container
	quickCommandList      *fyne.Container
	executeButton         *widget.Button
	cancelButton          *widget.Button
	sudoCheck             *widget.Check
	running               bool
	cancelExecution       context.CancelFunc
}

const commandTimeout = 2 * time.Minute
const monitorRefreshInterval = 15 * time.Second
const quickCommandsPreferenceKey = "quickCommands"

var defaultQuickCommands = []string{"uptime -p", "df -h", "docker ps"}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (runErr error) {
	store, err := openTargetStore(databasePath, os.Getenv("SOOMCAST_MASTER_KEY"))
	if err != nil {
		showStartupError(err)
		return err
	}
	defer func() {
		if err := store.close(); err != nil {
			runErr = errors.Join(runErr, err)
		}
	}()

	targets, err := store.listTargets()
	if err != nil {
		showStartupError(err)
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

func showStartupError(err error) {
	application := app.NewWithID("com.soomcast.desktop")
	window := application.NewWindow("SoomCast")
	window.SetContent(container.NewVBox(
		widget.NewLabel("Impossible d'ouvrir la base de données :"),
		widget.NewLabel(err.Error()),
		widget.NewButton("Quitter", application.Quit),
	))
	window.Resize(fyne.NewSize(640, 180))
	window.ShowAndRun()
}

func newDesktopApp(window fyne.Window, store *targetStore, targets []Target) *desktopApp {
	preferences := fyne.CurrentApp().Preferences()
	ui := &desktopApp{
		window:      window,
		preferences: preferences,
		store:       store,
		quickCommands: normalizeQuickCommands(preferences.StringListWithFallback(
			quickCommandsPreferenceKey,
			defaultQuickCommands,
		)),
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
	ui.passwordEntry.SetPlaceHolder("Mot de passe")
	ui.keyPathEntry = widget.NewEntry()
	ui.keyPathEntry.SetPlaceHolder("Chemin de la clé SSH (facultatif)")

	addButton := widget.NewButton("Ajouter", ui.addMachineFromForm)
	form := container.NewGridWithColumns(6,
		ui.nameEntry,
		ui.addressEntry,
		ui.userEntry,
		ui.passwordEntry,
		ui.keyPathEntry,
		addButton,
	)
	formContent := container.NewVBox(form)
	if !ui.store.hasEncryptionKey() {
		formContent.Add(widget.NewLabel(
			"SOOMCAST_MASTER_KEY n'est pas définie : les mots de passe enregistrés sont inaccessibles tant que la clé manque et aucun nouveau mot de passe ne sera sauvegardé. Configurez une clé maître pour les chiffrer.",
		))
	}
	formCard := widget.NewCard("Ajouter une machine", "", formContent)

	ui.machineList = container.NewVBox()
	machineCard := widget.NewCard("Machines", "", container.NewScroll(ui.machineList))

	ui.historyEntry = widget.NewLabel("")
	ui.historyEntry.Wrapping = fyne.TextWrapWord
	ui.historyEntry.Selectable = true
	historyCard := widget.NewCard(
		"Historique des commandes",
		"Les commandes saisies apparaîtront ici.",
		container.NewScroll(ui.historyEntry),
	)

	ui.outputEntry = widget.NewLabel("")
	ui.outputEntry.Wrapping = fyne.TextWrapWord
	ui.outputEntry.Selectable = true
	outputCard := widget.NewCard(
		"Retour des machines",
		"Les résultats des machines sélectionnées apparaîtront ici.",
		container.NewScroll(ui.outputEntry),
	)

	ui.monitorCards = make(map[uint64]*monitorCard)
	ui.monitorStates = make(map[uint64]ServerMetrics)
	ui.monitorContainer = container.NewVBox()
	ui.monitorStatus = widget.NewLabel("Ouvre cet onglet pour lancer la surveillance.")
	ui.monitorRefresh = widget.NewButton("Actualiser", ui.refreshMonitoring)
	ui.monitorRefresh.Disable()
	monitorHeader := container.NewBorder(
		nil,
		nil,
		widget.NewLabel("CPU, mémoire et espace utilisé sur /"),
		ui.monitorRefresh,
		ui.monitorStatus,
	)
	ui.refreshMonitorCards()
	monitorContent := container.NewBorder(
		monitorHeader,
		nil,
		nil,
		nil,
		container.NewScroll(ui.monitorContainer),
	)

	ui.commandEntry = widget.NewEntry()
	ui.commandEntry.SetPlaceHolder("Commande à exécuter sur les machines sélectionnées")
	ui.commandEntry.OnSubmitted = func(command string) {
		ui.executeCommand(command)
	}
	ui.executeButton = widget.NewButton("Exécuter", func() {
		ui.executeCommand(ui.commandEntry.Text)
	})
	ui.cancelButton = widget.NewButton("Annuler", ui.cancelCommand)
	ui.cancelButton.Disable()

	ui.sudoCheck = widget.NewCheck("Exécuter avec sudo (mot de passe SSH)", nil)
	ui.quickCommandList = container.NewHBox()
	ui.refreshQuickCommandButtons()
	manageQuickCommandsButton := widget.NewButtonWithIcon(
		"Modifier",
		theme.DocumentCreateIcon(),
		ui.openQuickCommandManager,
	)
	quickCommands := container.NewHBox(
		widget.NewLabel("Rapide :"),
		ui.sudoCheck,
		widget.NewButton("Terminal SSH", ui.openInteractiveTerminal),
		widget.NewButton("Éditeur multi-machines", ui.openMultiMachineEditor),
		ui.quickCommandList,
		manageQuickCommandsButton,
	)
	commandButtons := container.NewHBox(ui.cancelButton, ui.executeButton)
	commandEntryRow := container.NewBorder(nil, nil, nil, commandButtons, ui.commandEntry)
	commandBar := container.NewVBox(commandEntryRow, container.NewHScroll(quickCommands))

	leftPanel := container.NewVSplit(machineCard, historyCard)
	leftPanel.Offset = 0.58
	mainPanel := container.NewHSplit(leftPanel, outputCard)
	mainPanel.Offset = 0.43

	terminalContent := container.NewBorder(
		formCard,
		commandBar,
		nil,
		nil,
		mainPanel,
	)
	terminalTab := container.NewTabItem("Terminal", terminalContent)
	monitorTab := container.NewTabItem("État des serveurs", monitorContent)
	tabs := container.NewAppTabs(terminalTab, monitorTab)
	tabs.OnSelected = func(selected *container.TabItem) {
		if selected == monitorTab {
			ui.startMonitoring()
		}
	}
	tabs.OnUnselected = func(unselected *container.TabItem) {
		if unselected == monitorTab {
			ui.stopMonitoring()
		}
	}
	ui.window.SetOnClosed(ui.stopMonitoring)
	ui.window.SetContent(tabs)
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
	keyPath := strings.TrimSpace(ui.keyPathEntry.Text)
	if name == "" || user == "" {
		dialog.ShowError(fmt.Errorf("le nom et l'utilisateur SSH sont obligatoires"), ui.window)
		return
	}
	password := ui.passwordEntry.Text
	if password == "" && keyPath == "" && os.Getenv("SOOMCAST_SSH_PASS") == "" {
		dialog.ShowError(fmt.Errorf("saisissez un mot de passe, un chemin de clé SSH ou définissez SOOMCAST_SSH_PASS"), ui.window)
		return
	}

	target, err := ui.store.addTarget(Target{
		Name:     name,
		Addr:     address,
		User:     user,
		Password: password,
		KeyPath:  keyPath,
	})
	if err != nil {
		dialog.ShowError(err, ui.window)
		return
	}
	ui.appendMachine(target)
	ui.refreshMonitorCards()
	ui.nameEntry.SetText("")
	ui.addressEntry.SetText("")
	ui.userEntry.SetText("")
	ui.passwordEntry.SetText("")
	ui.keyPathEntry.SetText("")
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
			delete(ui.monitorStates, entry.target.ID)
			ui.preferences.SetBool(dockerIndicatorPreferenceKeyForTarget(entry.target.ID), false)
			ui.refreshMonitorCards()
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

	targets := ui.selectedTargets()
	if len(targets) == 0 {
		dialog.ShowError(fmt.Errorf("sélectionnez au moins une machine"), ui.window)
		return
	}

	ui.running = true
	ui.executeButton.Disable()
	ui.commandEntry.Disable()
	ui.sudoCheck.Disable()
	ui.cancelButton.Enable()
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
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	ui.cancelExecution = cancel

	go func(ctx context.Context, targets []Target, command string, useSudo bool) {
		results := runOnTargets(ctx, targets, command, useSudo)
		cancel()
		fyne.Do(func() {
			ui.running = false
			ui.cancelExecution = nil
			ui.executeButton.Enable()
			ui.commandEntry.Enable()
			ui.sudoCheck.Enable()
			ui.cancelButton.Disable()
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
			ui.outputEntry.SetText(FormatResults(results))
			ui.refreshMachineList()
		})
	}(ctx, targets, command, useSudo)
}

func (ui *desktopApp) selectedTargets() []Target {
	targets := make([]Target, 0, len(ui.machines))
	for _, entry := range ui.machines {
		if entry.target.Selected {
			targets = append(targets, entry.target)
		}
	}
	return targets
}

func (ui *desktopApp) startMonitoring() {
	ui.monitorActive = true
	ui.monitorRefresh.Enable()
	ui.refreshMonitoring()
}

func (ui *desktopApp) stopMonitoring() {
	ui.monitorActive = false
	ui.monitorRefreshPending = false
	if ui.monitorTimer != nil {
		ui.monitorTimer.Stop()
		ui.monitorTimer = nil
	}
	if ui.monitorCancel != nil {
		ui.monitorCancel()
	}
}

func (ui *desktopApp) refreshMonitoring() {
	if !ui.monitorActive || ui.monitorInFlight {
		return
	}
	targets := make([]Target, 0, len(ui.machines))
	for _, entry := range ui.machines {
		targets = append(targets, entry.target)
	}
	if len(targets) == 0 {
		ui.monitorStatus.SetText("Aucune machine enregistrée.")
		ui.refreshMonitorCards()
		return
	}
	dockerEnabledTargets := make(map[uint64]bool)
	for _, target := range targets {
		if ui.preferences.BoolWithFallback(dockerIndicatorPreferenceKeyForTarget(target.ID), false) {
			dockerEnabledTargets[target.ID] = true
		}
	}

	ui.monitorInFlight = true
	ui.monitorRefresh.Disable()
	ui.monitorStatus.SetText("Récupération des métriques…")
	ctx, cancel := context.WithTimeout(context.Background(), monitoringCommandTimeout)
	ui.monitorCancel = cancel

	go func() {
		results := collectMetricsOnTargets(ctx, targets, dockerEnabledTargets)
		cancel()
		fyne.Do(func() {
			ui.monitorInFlight = false
			ui.monitorCancel = nil
			if !ui.monitorActive {
				return
			}
			ui.monitorRefresh.Enable()
			now := time.Now()
			for _, result := range results {
				ui.monitorStates[result.TargetID] = result
				if result.Err != nil {
					continue
				}
				if result.CollectedAt.After(now) {
					now = result.CollectedAt
				}
			}
			ui.refreshMonitorCards()
			ui.monitorStatus.SetText("Dernière mise à jour : " + now.Format("15:04:05"))
			if ui.monitorRefreshPending {
				ui.monitorRefreshPending = false
				ui.refreshMonitoring()
				return
			}
			ui.monitorTimer = time.AfterFunc(monitorRefreshInterval, func() {
				fyne.Do(func() {
					ui.refreshMonitoring()
				})
			})
		})
	}()
}

func (ui *desktopApp) refreshMonitorCards() {
	if ui.monitorContainer == nil {
		return
	}
	ui.monitorContainer.Objects = nil
	ui.monitorCards = make(map[uint64]*monitorCard, len(ui.machines))
	if len(ui.machines) == 0 {
		ui.monitorContainer.Add(widget.NewLabel("Ajoute une machine pour afficher ses métriques."))
		ui.monitorContainer.Refresh()
		return
	}

	cards := make([]fyne.CanvasObject, 0, len(ui.machines))
	for _, machine := range ui.machines {
		metricsCard := &monitorCard{
			cpuGauge:    newUsageGauge("CPU"),
			cpuLabel:    widget.NewLabel("En attente"),
			memoryGauge: newUsageGauge("RAM"),
			memoryLabel: widget.NewLabel("En attente"),
			diskGauge:   newUsageGauge("DISQUE /"),
			diskLabel:   widget.NewLabel("En attente"),
			status:      widget.NewLabel("En attente de mesures"),
		}
		dockerEnabled := ui.preferences.BoolWithFallback(
			dockerIndicatorPreferenceKeyForTarget(machine.target.ID),
			false,
		)
		dockerButtonText := "Ajouter Docker"
		dockerButtonIcon := theme.ContentAddIcon()
		if dockerEnabled {
			dockerButtonText = "Retirer Docker"
			dockerButtonIcon = theme.DeleteIcon()
			metricsCard.dockerLabel = widget.NewLabel("Docker : en attente")
		}
		targetID := machine.target.ID
		dockerButton := widget.NewButtonWithIcon(dockerButtonText, dockerButtonIcon, func() {
			ui.toggleDockerIndicator(targetID)
		})
		ui.monitorCards[machine.target.ID] = metricsCard
		metricsContent := container.NewVBox(
			container.NewGridWithColumns(3,
				container.NewVBox(metricsCard.cpuGauge, metricsCard.cpuLabel),
				container.NewVBox(metricsCard.memoryGauge, metricsCard.memoryLabel),
				container.NewVBox(metricsCard.diskGauge, metricsCard.diskLabel),
			),
			metricsCard.status,
		)
		footer := container.NewHBox(dockerButton)
		if dockerEnabled {
			footer.Add(metricsCard.dockerLabel)
		}
		cardContent := container.NewBorder(nil, footer, nil, nil, metricsContent)
		cards = append(cards, widget.NewCard(
			machine.target.Name,
			machine.target.Addr,
			cardContent,
		))
	}
	ui.monitorContainer.Add(container.NewVBox(cards...))
	for id, metricsCard := range ui.monitorCards {
		if metrics, ok := ui.monitorStates[id]; ok {
			updateMonitorCard(metricsCard, metrics)
		}
	}
	ui.monitorContainer.Refresh()
}

func dockerIndicatorPreferenceKeyForTarget(targetID uint64) string {
	return fmt.Sprintf("%s.%d", dockerIndicatorPreferenceKey, targetID)
}

func (ui *desktopApp) toggleDockerIndicator(targetID uint64) {
	key := dockerIndicatorPreferenceKeyForTarget(targetID)
	enabled := !ui.preferences.BoolWithFallback(key, false)
	ui.preferences.SetBool(key, enabled)
	ui.refreshMonitorCards()
	if ui.monitorActive {
		if ui.monitorInFlight {
			ui.monitorRefreshPending = true
		} else {
			ui.refreshMonitoring()
		}
	}
}

func updateMonitorCard(card *monitorCard, metrics ServerMetrics) {
	if metrics.Err != nil {
		card.cpuGauge.SetUnavailable()
		card.memoryGauge.SetUnavailable()
		card.diskGauge.SetUnavailable()
		card.cpuLabel.SetText("Indisponible")
		card.memoryLabel.SetText("Indisponible")
		card.diskLabel.SetText("Indisponible")
		if card.dockerLabel != nil {
			card.dockerLabel.SetText("Docker : indisponible")
		}
		card.status.SetText("Erreur : " + metrics.Err.Error())
		return
	}

	card.cpuGauge.SetValue(metrics.CPUPercent)
	card.cpuLabel.SetText("Utilisation processeur")
	card.memoryGauge.SetValue(metrics.MemoryPercent)
	card.memoryLabel.SetText(fmt.Sprintf(
		"%.0f / %.0f Gio",
		float64(metrics.MemoryUsedKB)/1024/1024,
		float64(metrics.MemoryTotalKB)/1024/1024,
	))
	card.diskGauge.SetValue(metrics.DiskPercent)
	card.diskLabel.SetText(fmt.Sprintf(
		"%.1f / %.1f Gio",
		float64(metrics.DiskUsedKB)/1024/1024,
		float64(metrics.DiskTotalKB)/1024/1024,
	))
	if card.dockerLabel != nil {
		if metrics.DockerErr != nil {
			card.dockerLabel.SetText("Docker : " + metrics.DockerErr.Error())
		} else if !metrics.DockerCollected {
			card.dockerLabel.SetText("Docker : en attente")
		} else {
			card.dockerLabel.SetText(fmt.Sprintf(
				"Docker : %d total / %d en cours",
				metrics.DockerTotal,
				metrics.DockerRunning,
			))
		}
	}
	card.status.SetText("Mesure reçue")
}

func (ui *desktopApp) openQuickCommandManager() {
	commandList := container.NewVBox()
	commandEntry := widget.NewEntry()
	commandEntry.SetPlaceHolder("Saisissez une commande à ajouter")
	var refresh func()
	refresh = func() {
		commandList.Objects = nil
		if len(ui.quickCommands) == 0 {
			commandList.Add(widget.NewLabel("Aucune commande rapide enregistrée."))
		}
		for i, command := range ui.quickCommands {
			index := i
			removeButton := widget.NewButtonWithIcon("", theme.DeleteIcon(), func() {
				ui.quickCommands, _ = removeQuickCommand(ui.quickCommands, index)
				ui.saveQuickCommands()
				ui.refreshQuickCommandButtons()
				refresh()
			})
			commandList.Add(container.NewBorder(nil, nil, nil, removeButton, widget.NewLabel(command)))
		}
		commandList.Refresh()
	}
	refresh()
	addCommand := func() {
		command := strings.TrimSpace(commandEntry.Text)
		if command == "" {
			dialog.ShowError(fmt.Errorf("saisissez une commande à ajouter"), ui.window)
			return
		}
		commands, added := appendQuickCommand(ui.quickCommands, command)
		if !added {
			dialog.ShowInformation("Commandes rapides", "Cette commande est déjà enregistrée.", ui.window)
			return
		}
		ui.quickCommands = commands
		ui.saveQuickCommands()
		ui.refreshQuickCommandButtons()
		commandEntry.SetText("")
		refresh()
	}
	commandEntry.OnSubmitted = func(string) {
		addCommand()
	}
	addButton := widget.NewButtonWithIcon("", theme.ContentAddIcon(), addCommand)
	content := container.NewVBox(
		container.NewBorder(nil, nil, nil, addButton, commandEntry),
		widget.NewLabel("Supprimez une commande avec l’icône de corbeille."),
		container.NewGridWrap(fyne.NewSize(520, 320), container.NewScroll(commandList)),
	)
	dialog.NewCustom("Commandes rapides", "Fermer", content, ui.window).Show()
}

func (ui *desktopApp) refreshQuickCommandButtons() {
	ui.quickCommandList.Objects = nil
	for _, command := range ui.quickCommands {
		savedCommand := command
		ui.quickCommandList.Add(widget.NewButton(savedCommand, func() {
			ui.executeCommand(savedCommand)
		}))
	}
	ui.quickCommandList.Refresh()
}

func (ui *desktopApp) saveQuickCommands() {
	ui.preferences.SetStringList(quickCommandsPreferenceKey, ui.quickCommands)
}

func normalizeQuickCommands(commands []string) []string {
	normalized := make([]string, 0, len(commands))
	for _, command := range commands {
		if next, added := appendQuickCommand(normalized, command); added {
			normalized = next
		}
	}
	return normalized
}

func appendQuickCommand(commands []string, command string) ([]string, bool) {
	command = strings.TrimSpace(command)
	if command == "" {
		return commands, false
	}
	for _, existing := range commands {
		if existing == command {
			return commands, false
		}
	}
	updated := append(append([]string(nil), commands...), command)
	return updated, true
}

func removeQuickCommand(commands []string, index int) ([]string, bool) {
	if index < 0 || index >= len(commands) {
		return commands, false
	}
	updated := append([]string(nil), commands[:index]...)
	updated = append(updated, commands[index+1:]...)
	return updated, true
}

func (ui *desktopApp) openMultiMachineEditor() {
	if ui.running {
		dialog.ShowInformation("Éditeur multi-machines", "Attendez la fin de l'opération en cours.", ui.window)
		return
	}

	pathEntry := widget.NewEntry()
	pathEntry.SetPlaceHolder("/etc/mon-application/config.conf")
	contentEntry := widget.NewMultiLineEntry()
	contentEntry.SetPlaceHolder("Contenu du fichier à écrire sur chaque machine sélectionnée")
	contentEntry.Wrapping = fyne.TextWrapOff
	contentEntry.SetMinRowsVisible(16)
	useSudo := widget.NewCheck("Écrire avec sudo (mot de passe SSH)", nil)
	useSudo.SetChecked(true)
	status := widget.NewLabel("Le fichier existant sera remplacé.")
	saveButton := widget.NewButton("Écrire sur les machines sélectionnées", nil)
	editorWindow := fyne.CurrentApp().NewWindow("Éditeur multi-machines")
	editorWindow.Resize(fyne.NewSize(800, 620))
	saveButton.OnTapped = func() {
		remotePath := strings.TrimSpace(pathEntry.Text)
		if remotePath == "" {
			dialog.ShowError(fmt.Errorf("saisissez le chemin distant du fichier"), editorWindow)
			return
		}
		if ui.running {
			dialog.ShowInformation("Éditeur multi-machines", "Une opération est déjà en cours.", editorWindow)
			return
		}
		targets := ui.selectedTargets()
		if len(targets) == 0 {
			dialog.ShowError(fmt.Errorf("sélectionnez au moins une machine"), editorWindow)
			return
		}

		names := make([]string, 0, len(targets))
		for _, target := range targets {
			names = append(names, target.Name)
		}
		dialog.ShowConfirm(
			"Confirmer l'écriture",
			fmt.Sprintf("Remplacer %q sur %d machine(s) : %s ?", remotePath, len(targets), strings.Join(names, ", ")),
			func(confirmed bool) {
				if !confirmed {
					return
				}
				ui.writeFileToSelectedTargets(status, saveButton, pathEntry, contentEntry, useSudo, targets, remotePath)
			},
			editorWindow,
		)
	}

	editorWindow.SetContent(container.NewBorder(
		container.NewVBox(
			widget.NewLabel("Chemin distant"),
			pathEntry,
			useSudo,
			status,
		),
		saveButton,
		nil,
		nil,
		contentEntry,
	))
	editorWindow.Show()
}

func (ui *desktopApp) writeFileToSelectedTargets(
	status *widget.Label,
	saveButton *widget.Button,
	pathEntry *widget.Entry,
	contentEntry *widget.Entry,
	useSudo *widget.Check,
	targets []Target,
	remotePath string,
) {
	ui.running = true
	ui.executeButton.Disable()
	ui.commandEntry.Disable()
	ui.sudoCheck.Disable()
	ui.cancelButton.Enable()
	saveButton.Disable()
	pathEntry.Disable()
	contentEntry.Disable()
	useSudo.Disable()

	history := strings.TrimSpace(ui.historyEntry.Text)
	if history != "" {
		history += "\n"
	}
	mode := ""
	if useSudo.Checked {
		mode = " (sudo)"
	}
	ui.historyEntry.SetText(history + "$ Écriture du fichier " + remotePath + mode)
	ui.outputEntry.SetText("Écriture en cours…")
	status.SetText("Écriture en cours…")
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	ui.cancelExecution = cancel
	content := contentEntry.Text
	withSudo := useSudo.Checked

	go func() {
		results := writeFilesToTargets(ctx, targets, remotePath, content, withSudo)
		cancel()
		fyne.Do(func() {
			ui.running = false
			ui.cancelExecution = nil
			ui.executeButton.Enable()
			ui.commandEntry.Enable()
			ui.sudoCheck.Enable()
			ui.cancelButton.Disable()
			saveButton.Enable()
			pathEntry.Enable()
			contentEntry.Enable()
			useSudo.Enable()
			successCount := 0
			for _, result := range results {
				for _, entry := range ui.machines {
					if entry.target.ID != result.TargetID {
						continue
					}
					if result.Err != nil {
						entry.status.SetText("Erreur")
					} else {
						successCount++
						entry.status.SetText("OK (fichier écrit)")
					}
					break
				}
			}
			resultText := FormatFileWriteResults(results)
			ui.outputEntry.SetText(resultText)
			status.SetText(fmt.Sprintf(
				"Terminé : %d réussite(s), %d échec(s). Résultats dans le panneau principal.",
				successCount,
				len(results)-successCount,
			))
			ui.refreshMachineList()
		})
	}()
}

func (ui *desktopApp) cancelCommand() {
	if ui.cancelExecution == nil {
		return
	}
	ui.cancelExecution()
	ui.cancelButton.Disable()
	ui.outputEntry.SetText("Annulation en cours…")
}

func (ui *desktopApp) openInteractiveTerminal() {
	if ui.running {
		dialog.ShowInformation("Terminal SSH", "Attendez la fin de la commande en cours.", ui.window)
		return
	}

	selected := make([]Target, 0, 1)
	for _, entry := range ui.machines {
		if entry.target.Selected {
			selected = append(selected, entry.target)
		}
	}
	if len(selected) != 1 {
		dialog.ShowInformation("Terminal SSH", "Sélectionnez exactement une machine.", ui.window)
		return
	}
	target := selected[0]

	ctx, cancel := context.WithCancel(context.Background())
	terminalWindow := fyne.CurrentApp().NewWindow("Terminal SSH — " + target.Name)
	terminalWidget := fyneterminal.New()
	status := widget.NewLabel("Connexion en cours… Vous pouvez saisir sudo nano test.txt dans ce terminal.")
	closed := make(chan struct{})
	terminalWindow.SetOnClosed(func() {
		close(closed)
		cancel()
		terminalWidget.Close()
	})
	terminalWindow.SetContent(container.NewBorder(
		status,
		widget.NewButton("Déconnecter", terminalWindow.Close),
		nil,
		nil,
		terminalWidget,
	))
	terminalWindow.Resize(fyne.NewSize(900, 600))
	terminalWindow.Show()

	go func() {
		err := runInteractiveSSH(ctx, target, "", terminalWidget)
		cancel()
		fyne.Do(func() {
			select {
			case <-closed:
				return
			default:
			}
			if err != nil {
				status.SetText("La session SSH s'est terminée avec une erreur.")
				dialog.ShowError(err, terminalWindow)
				return
			}
			status.SetText("La session SSH est terminée.")
		})
	}()
}
