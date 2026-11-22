// cmd/vice/dialogs.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"os"
	"strings"
	"time"

	"github.com/mmp/vice/client"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/util"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/pkg/browser"
)

var (
	activeModalDialogs []*gui.ModalDialog
	sadTowerTextureID  uint32

	//go:embed icons/sad-tower-alpha-128x128.png
	sadTowerPNG string
)

func hasActiveModalDialogs() bool {
	return len(activeModalDialogs) > 0
}

func dialogsInit(r renderer.Renderer, lg *log.Logger) {
	if sadTowerImage, err := png.Decode(bytes.NewReader([]byte(sadTowerPNG))); err != nil {
		lg.Errorf("Unable to decode sad tower PNG: %v", err)
	} else {
		sadTowerTextureID = r.CreateTextureFromImage(sadTowerImage, false)
	}
}

func uiShowModalDialog(d *gui.ModalDialog, atFront bool) {
	if atFront {
		activeModalDialogs = append([]*gui.ModalDialog{d}, activeModalDialogs...)
	} else {
		activeModalDialogs = append(activeModalDialogs, d)
	}
}

func uiShowConnectDialog(mgr *client.ConnectionManager, allowCancel bool, config *Config, p platform.Platform, lg *log.Logger) {
	client := &ScenarioSelectionModalClient{
		mgr:         mgr,
		lg:          lg,
		allowCancel: allowCancel,
		platform:    p,
		config:      config,
	}
	uiShowModalDialog(gui.NewModalDialog(client, p), false)
}

func uiShowDiscordOptInDialog(p platform.Platform, config *Config) {
	uiShowModalDialog(gui.NewModalDialog(&DiscordOptInModalClient{config: config}, p), true)
}

func uiShowDataSharingOptInDialog(p platform.Platform, config *Config) {
	uiShowModalDialog(gui.NewModalDialog(&DataSharingOptInModalClient{config: config}, p), true)
}

func uiShowTargetGenCommandModeDialog(p platform.Platform, config *Config) {
	client := &NotifyTargetGenModalClient{notifiedNew: &config.NotifiedTargetGenMode}
	uiShowModalDialog(gui.NewModalDialog(client, p), true)
}

func drawActiveDialogBoxes() {
	for len(activeModalDialogs) > 0 {
		d := activeModalDialogs[0]
		if !d.Closed() {
			d.Draw()
			break
		} else {
			activeModalDialogs = activeModalDialogs[1:]
		}
	}

	if ui.showAboutDialog {
		showAboutDialog()
	}
}

// ScenarioSelectionModalClient handles Screen 1: scenario selection and sim type choice
type ScenarioSelectionModalClient struct {
	mgr         *client.ConnectionManager
	lg          *log.Logger
	simConfig   *NewSimConfiguration
	allowCancel bool
	platform    platform.Platform
	config      *Config
}

func (c *ScenarioSelectionModalClient) Title() string { return "New Simulation" }

func (c *ScenarioSelectionModalClient) Opening() {
	if c.simConfig == nil {
		c.simConfig = MakeNewSimConfiguration(c.mgr, &c.config.LastTRACON, c.lg)
	}
}

func (c *ScenarioSelectionModalClient) Buttons() []gui.DialogButton {
	var b []gui.DialogButton
	if c.allowCancel {
		b = append(b, gui.DialogButton{Text: "Cancel"})
	}

	next := gui.DialogButton{
		Text:     c.simConfig.UIButtonText(),
		Disabled: c.simConfig.ScenarioSelectionDisabled(c.config),
		Action: func() bool {
			if c.simConfig.ShowConfigurationWindow() {
				// Go to configuration screen for create flows
				client := &ConfigurationModalClient{
					lg:          c.lg,
					simConfig:   c.simConfig,
					allowCancel: c.allowCancel,
					platform:    c.platform,
					config:      c.config,
					mgr:         c.mgr,
				}
				uiShowModalDialog(gui.NewModalDialog(client, c.platform), false)
				return true
			} else {
				// Join flow - start directly
				c.simConfig.displayError = c.simConfig.Start(c.config)
				return c.simConfig.displayError == nil
			}
		},
	}

	return append(b, next)
}

func (c *ScenarioSelectionModalClient) Draw() int {
	if enter := c.simConfig.DrawScenarioSelectionUI(c.platform, c.config); enter {
		return util.Select(c.allowCancel, 1, 0)
	}
	return -1
}

// ConfigurationModalClient handles Screen 2: configuration options and traffic rates
type ConfigurationModalClient struct {
	mgr         *client.ConnectionManager
	lg          *log.Logger
	simConfig   *NewSimConfiguration
	allowCancel bool
	platform    platform.Platform
	config      *Config
}

func (c *ConfigurationModalClient) Title() string {
	return c.simConfig.Facility + " - " + c.simConfig.ScenarioName
}

func (c *ConfigurationModalClient) Opening() {}

func (c *ConfigurationModalClient) Buttons() []gui.DialogButton {
	var b []gui.DialogButton

	// Previous button - go back to scenario selection
	prev := gui.DialogButton{
		Text: "Previous",
		Action: func() bool {
			client := &ScenarioSelectionModalClient{
				mgr:         c.mgr,
				lg:          c.lg,
				simConfig:   c.simConfig,
				allowCancel: c.allowCancel,
				platform:    c.platform,
				config:      c.config,
			}
			uiShowModalDialog(gui.NewModalDialog(client, c.platform), false)
			return true
		},
	}
	b = append(b, prev)

	if c.allowCancel {
		b = append(b, gui.DialogButton{Text: "Cancel"})
	}

	// Create button
	create := gui.DialogButton{
		Text:     "Create",
		Disabled: c.simConfig.ConfigurationDisabled(c.config),
		Action: func() bool {
			c.simConfig.displayError = c.simConfig.Start(c.config)
			return c.simConfig.displayError == nil
		},
	}
	b = append(b, create)

	return b
}

func (c *ConfigurationModalClient) Draw() int {
	if enter := c.simConfig.DrawConfigurationUI(c.platform, c.config); enter {
		return util.Select(c.allowCancel, 2, 1)
	}
	return -1
}

type YesOrNoModalClient struct {
	title, query string
	ok, notok    func()
}

func (yn *YesOrNoModalClient) Title() string { return yn.title }

func (yn *YesOrNoModalClient) Opening() {}

func (yn *YesOrNoModalClient) Buttons() []gui.DialogButton {
	var b []gui.DialogButton
	b = append(b, gui.DialogButton{Text: "No", Action: func() bool {
		if yn.notok != nil {
			yn.notok()
		}
		return true
	}})
	b = append(b, gui.DialogButton{Text: "Yes", Action: func() bool {
		if yn.ok != nil {
			yn.ok()
		}
		return true
	}})
	return b
}

func (yn *YesOrNoModalClient) Draw() int {
	imgui.Text(yn.query)
	return -1
}

func checkForNewRelease(newReleaseDialogChan chan *NewReleaseModalClient, lg *log.Logger) {
	defer close(newReleaseDialogChan)

	if release := util.NewerRelease(lg); release != nil {
		newReleaseDialogChan <- &NewReleaseModalClient{version: release.TagName, date: release.Created}
	}
}

type NewReleaseModalClient struct {
	version string
	date    time.Time
}

func (nr *NewReleaseModalClient) Title() string {
	return "A new vice release is available"
}
func (nr *NewReleaseModalClient) Opening() {}

func (nr *NewReleaseModalClient) Buttons() []gui.DialogButton {
	return []gui.DialogButton{
		{
			Text: "Quit and update",
			Action: func() bool {
				browser.OpenURL("https://pharr.org/vice/index.html#section-installation")
				os.Exit(0)
				return true
			},
		},
		{Text: "Update later"}}
}

func (nr *NewReleaseModalClient) Draw() int {
	imgui.Text(fmt.Sprintf("vice version %s is the latest version", nr.version))
	imgui.Text("Would you like to quit and open the vice downloads page?")
	return -1
}

type WhatsNewModalClient struct {
	config *Config
}

func (wn *WhatsNewModalClient) Title() string {
	return "What's new in this version of vice"
}

func (wn *WhatsNewModalClient) Opening() {}

func (wn *WhatsNewModalClient) Buttons() []gui.DialogButton {
	return []gui.DialogButton{
		{
			Text: "View Release Notes",
			Action: func() bool {
				browser.OpenURL("https://pharr.org/vice/index.html#releases")
				return false
			},
		},
		{
			Text: "Ok",
			Action: func() bool {
				wn.config.WhatsNewIndex = len(whatsNew)
				return true
			},
		},
	}
}

func (wn *WhatsNewModalClient) Draw() int {
	for i := wn.config.WhatsNewIndex; i < len(whatsNew); i++ {
		imgui.Text(gui.Icons.Square + " " + whatsNew[i])
	}
	return -1
}

type BroadcastModalDialog struct {
	Message string
}

func (b *BroadcastModalDialog) Title() string {
	return "Server Broadcast Message"
}

func (b *BroadcastModalDialog) Opening() {}

func (b *BroadcastModalDialog) Buttons() []gui.DialogButton {
	return []gui.DialogButton{
		{
			Text: "Ok",
			Action: func() bool {
				return true
			},
		},
	}
}

func (b *BroadcastModalDialog) Draw() int {
	imgui.Text(b.Message)
	return -1
}

type DiscordOptInModalClient struct {
	config *Config
}

func (d *DiscordOptInModalClient) Title() string {
	return "Discord Activity Updates"
}

func (d *DiscordOptInModalClient) Opening() {}

func (d *DiscordOptInModalClient) Buttons() []gui.DialogButton {
	return []gui.DialogButton{
		{
			Text: "Ok",
			Action: func() bool {
				d.config.AskedDiscordOptIn = true
				return true
			},
		},
	}
}

func (d *DiscordOptInModalClient) Draw() int {
	style := imgui.CurrentStyle()
	spc := style.ItemSpacing()
	spc.Y -= 4
	imgui.PushStyleVarVec2(imgui.StyleVarItemSpacing, spc)

	imgui.Text("By default, vice will automatically update your Discord Activity to say")
	imgui.Text("that you are running vice, using information about your current session.")
	imgui.Text("If you do not want it to do this, you can disable this feature using the")
	imgui.Text("checkbox below. You can also change this setting any time in the future")
	imgui.Text("in the settings window " + gui.Icons.Cog + " via the menu bar.")

	imgui.PopStyleVar()

	imgui.Text("")

	update := !d.config.InhibitDiscordActivity
	imgui.Checkbox("Update Discord activity status", &update)
	d.config.InhibitDiscordActivity = !update

	return -1
}

type DataSharingOptInModalClient struct {
	config *Config
}

func (s *DataSharingOptInModalClient) Title() string {
	return "Data Sharing to Improve vice"
}

func (s *DataSharingOptInModalClient) Opening() {}

func (s *DataSharingOptInModalClient) Buttons() []gui.DialogButton {
	return []gui.DialogButton{
		{
			Text: "Ok",
			Action: func() bool {
				s.config.AskedDataSharingOptIn = true
				return true
			},
		},
	}
}

func (s *DataSharingOptInModalClient) Draw() int {
	style := imgui.CurrentStyle()
	spc := style.ItemSpacing()
	spc.Y -= 4
	imgui.PushStyleVarVec2(imgui.StyleVarItemSpacing, spc)

	imgui.Text("By default, vice sends information about vice sessions to the vice server.")
	imgui.Text("The vice developers use this to test and improve vice.")
	imgui.Text("")
	imgui.Text("When you give instructions by voice, vice sends a recording of each")
	imgui.Text("transmission, its transcript, and information about the aircraft in your sim.")
	imgui.Text("")
	imgui.Text("It also sends a record of each aircraft's flight path and the instructions that")
	imgui.Text("were issued to it.")
	imgui.Text("")
	imgui.Text("Neither one contains information about you other than your voice.")
	imgui.Text("")
	imgui.Text("If you do not want vice to do this, you can disable this feature using the")
	imgui.Text("checkbox below. You can also change this setting any time in the future in")
	imgui.Text("the settings window " + gui.Icons.Cog + " via the menu bar.")

	imgui.PopStyleVar()

	imgui.Text("")

	send := !s.config.InhibitDataSharing
	imgui.Checkbox("Send voice recordings and flight records to the vice server", &send)
	s.config.InhibitDataSharing = !send

	return -1
}

type NotifyTargetGenModalClient struct {
	notifiedNew *bool
}

func (ns *NotifyTargetGenModalClient) Title() string {
	return "Aircraft Control Command Entry Has Changed"
}

func (ns *NotifyTargetGenModalClient) Opening() {}

func (ns *NotifyTargetGenModalClient) Buttons() []gui.DialogButton {
	return []gui.DialogButton{
		{
			Text: "Ok",
			Action: func() bool {
				*ns.notifiedNew = true
				return true
			},
		},
	}
}

func (ns *NotifyTargetGenModalClient) Draw() int {
	style := imgui.CurrentStyle()
	spc := style.ItemSpacing()
	spc.Y -= 4
	imgui.PushStyleVarVec2(imgui.StyleVarItemSpacing, spc)

	imgui.Text(`Aircraft control commands are now entered in STARS and not in the messages`)
	imgui.Text(`window at the bottom of the screen. Enter a semicolon ";" to enable control`)
	imgui.Text(`command entry mode. Then, either enter a callsign followed by control commands`)
	imgui.Text(`or enter control commands and click on an aircraft's track to issue an instruction.`)

	imgui.PopStyleVar()

	return -1
}

///////////////////////////////////////////////////////////////////////////

type MessageModalClient struct {
	title   string
	message string
}

func (m *MessageModalClient) Title() string { return m.title }
func (m *MessageModalClient) Opening()      {}

func (m *MessageModalClient) Buttons() []gui.DialogButton {
	return []gui.DialogButton{{Text: "Ok", Action: func() bool { return true }}}
}

func (m *MessageModalClient) Draw() int {
	text, _ := util.TextWrapConfig{
		ColumnLimit: 80,
		WrapAll:     true,
	}.Wrap(m.message)
	imgui.Text("\n\n" + text + "\n\n")
	return -1
}

type ErrorModalClient struct {
	message string
}

func (e *ErrorModalClient) Title() string { return "Vice Error" }
func (e *ErrorModalClient) Opening()      {}

func (e *ErrorModalClient) Buttons() []gui.DialogButton {
	var b []gui.DialogButton
	b = append(b, gui.DialogButton{Text: "Ok", Action: func() bool {
		return true
	}})
	return b
}

func (e *ErrorModalClient) Draw() int {
	if imgui.BeginTableV("Error", 2, 0, imgui.Vec2{}, 0) {
		imgui.TableSetupColumn("icon")
		imgui.TableSetupColumn("text")

		imgui.TableNextRow()
		imgui.TableNextColumn()
		imgui.Image(*imgui.NewTextureRefTextureID(imgui.TextureID(sadTowerTextureID)), imgui.Vec2{128, 128})

		imgui.TableNextColumn()
		text, _ := util.TextWrapConfig{
			ColumnLimit: 80,
			WrapAll:     true,
		}.Wrap(e.message)
		imgui.Text("\n\n" + text)

		imgui.EndTable()
	}
	return -1
}

func ShowErrorDialog(p platform.Platform, lg *log.Logger, s string, args ...any) {
	d := gui.NewModalDialog(&ErrorModalClient{message: fmt.Sprintf(s, args...)}, p)
	uiShowModalDialog(d, true)

	lg.Errorf(s, args...)
}

// ShowBlockingErrorDialog shows an error message and returns once the user
// has dismissed it.
func ShowBlockingErrorDialog(p platform.Platform, lg *log.Logger, s string, args ...any) {
	if lg != nil {
		lg.Errorf(s, args...)
	}

	d := gui.NewModalDialog(&ErrorModalClient{message: fmt.Sprintf(s, args...)}, p)
	gui.RunDialogEventLoop(p, ui.font, d, func() bool { return d.Closed() })
}

func ShowFatalErrorDialog(r renderer.Renderer, p platform.Platform, lg *log.Logger, s string, args ...any) {
	ShowBlockingErrorDialog(p, lg, s, args...)
	os.Exit(1)
}

// disableOverlayModalClient is an ErrorModalClient with an additional
// button that requests that the overlay directory be removed from the
// configuration.
type disableOverlayModalClient struct {
	ErrorModalClient
	disableRequested bool
}

func (c *disableOverlayModalClient) Buttons() []gui.DialogButton {
	return []gui.DialogButton{
		{Text: "Disable Overlay Directory and Exit", Action: func() bool {
			c.disableRequested = true
			return true
		}},
		{Text: "Exit", Action: func() bool { return true }},
	}
}

// ShowFatalErrorOverlayDialog is the variant of ShowFatalErrorDialog for
// startup errors hit while an overlay directory was in use: since its files
// may themselves be the cause and the settings window is unreachable when
// startup fails, it offers to disable it so that the user isn't stuck
// editing the config file by hand to recover.
func ShowFatalErrorOverlayDialog(r renderer.Renderer, p platform.Platform, config *Config, lg *log.Logger, s string, args ...any) {
	msg := fmt.Sprintf(s, args...) +
		"\n\nAn overlay directory is selected in the settings window; " +
		"its files may be the cause of these errors. You can disable it and then relaunch vice."

	mc := &disableOverlayModalClient{ErrorModalClient: ErrorModalClient{message: msg}}
	d := gui.NewModalDialog(mc, p)
	gui.RunDialogEventLoop(p, ui.font, d, func() bool { return d.Closed() })

	if mc.disableRequested {
		config.OverlayDir = ""
		if err := config.Save(lg); err != nil {
			lg.Errorf("Error saving configuration file: %v", err)
		}
	}
	os.Exit(1)
}

// setUpOverlayDir prepares the overlay directory dir that vice was launched
// with, if any. One that has been removed is disabled rather than made
// again.
func setUpOverlayDir(dir string, config *Config, p platform.Platform, lg *log.Logger) {
	if dir == "" {
		return
	}
	if util.IsDir(dir) {
		mirrorOverlayDir(dir, p, lg)
		return
	}

	util.SetResourcesOverlay("")
	if config.OverlayDir == dir {
		config.OverlayDir = ""
	}
	msg := "The overlay directory " + dir + " doesn't exist, so it has been disabled."
	lg.Warn(msg)
	uiShowModalDialog(gui.NewModalDialog(&MessageModalClient{title: "Overlay Directory", message: msg}, p), false)
}

// mirrorOverlayDir creates the resources directory's directories in the
// overlay directory dir, if there is one.
func mirrorOverlayDir(dir string, p platform.Platform, lg *log.Logger) {
	if dir == "" {
		return
	}
	if err := util.MirrorResourceDirs(dir); err != nil {
		ShowErrorDialog(p, lg, "Unable to set up the overlay directory %s: %v", dir, err)
	}
}

// warnUnreadOverlayFiles lists the files in the overlay directory that
// weren't read when the resources were loaded, which are likely misnamed or
// misplaced.
func warnUnreadOverlayFiles(p platform.Platform, lg *log.Logger) {
	unread, err := util.UnreadOverlayFiles()
	if err != nil {
		lg.Errorf("Unable to check the overlay directory: %v", err)
	} else if len(unread) > 0 {
		msg := "These files in the overlay directory weren't loaded; check that their names and " +
			"directories match the ones in vice's resources:\n\n" + strings.Join(unread, "\n")
		lg.Warn(msg)
		uiShowModalDialog(gui.NewModalDialog(&MessageModalClient{title: "Overlay Directory", message: msg}, p), false)
	}
}

///////////////////////////////////////////////////////////////////////////
// WhisperBenchmarkModalClient - shows progress while whisper model benchmark runs

type WhisperBenchmarkModalClient struct {
	mgr         *client.ConnectionManager
	lg          *log.Logger
	allowCancel bool
	platform    platform.Platform
	config      *Config
}

func (w *WhisperBenchmarkModalClient) Title() string {
	return "Initializing Speech Recognition"
}

func (w *WhisperBenchmarkModalClient) Opening() {}

func (w *WhisperBenchmarkModalClient) Buttons() []gui.DialogButton {
	// No buttons - dialog auto-closes when benchmark completes
	return nil
}

func (w *WhisperBenchmarkModalClient) Draw() int {
	imgui.Text("\nBenchmarking whisper models to find the best one for your system...\n\n")

	status := client.GetWhisperBenchmarkStatus()
	if status != "" {
		imgui.Text("Status: ")
		imgui.SameLine()
		imgui.TextColored(imgui.Vec4{X: 0.5, Y: 0.8, Z: 0.5, W: 1}, status)
	}

	imgui.Text("\n")

	// Check if benchmark is done
	if !client.IsWhisperBenchmarking() {
		// Show connect dialog now
		uiShowConnectDialog(w.mgr, w.allowCancel, w.config, w.platform, w.lg)
		return 0 // Close this dialog
	}

	return -1
}

// uiShowConnectOrBenchmarkDialog shows the benchmark progress dialog if actual benchmarking
// is in progress, otherwise shows the normal connect dialog.
func uiShowConnectOrBenchmarkDialog(mgr *client.ConnectionManager, allowCancel bool, config *Config, p platform.Platform, lg *log.Logger) {
	if client.IsWhisperBenchmarking() {
		// Show benchmark progress dialog first
		benchClient := &WhisperBenchmarkModalClient{
			mgr:         mgr,
			lg:          lg,
			allowCancel: allowCancel,
			platform:    p,
			config:      config,
		}
		uiShowModalDialog(gui.NewModalDialog(benchClient, p), false)
	} else {
		// Not benchmarking, show connect dialog directly
		uiShowConnectDialog(mgr, allowCancel, config, p, lg)
	}
}

// rebenchmarkModalClient is used when the user triggers a re-benchmark from settings
type rebenchmarkModalClient struct {
	config *Config
	lg     *log.Logger
}

func (r *rebenchmarkModalClient) Title() string {
	return "Re-benchmarking Speech Recognition"
}

func (r *rebenchmarkModalClient) Opening() {}

func (r *rebenchmarkModalClient) Buttons() []gui.DialogButton {
	return nil
}

func (r *rebenchmarkModalClient) Draw() int {
	imgui.Text("\nRe-benchmarking whisper models...\n\n")

	status := client.GetWhisperBenchmarkStatus()
	if status != "" {
		imgui.Text("Status: ")
		imgui.SameLine()
		imgui.TextColored(imgui.Vec4{X: 0.5, Y: 0.8, Z: 0.5, W: 1}, status)
	}

	imgui.Text("\n")

	// Close when benchmarking completes
	if !client.IsWhisperBenchmarking() {
		return 0
	}
	return -1
}
