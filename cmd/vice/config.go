// cmd/vice/config.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mmp/vice/client"
	"github.com/mmp/vice/eram"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/nav"
	"github.com/mmp/vice/platform"
	"github.com/mmp/vice/renderer"
	"github.com/mmp/vice/scope"
	"github.com/mmp/vice/server"
	"github.com/mmp/vice/sim"
	"github.com/mmp/vice/speech/tts"
	"github.com/mmp/vice/stars"

	"github.com/AllenDang/cimgui-go/imgui"
	"github.com/klauspost/compress/zstd"
	"github.com/mmp/vice/gui"
	"github.com/mmp/vice/util"
)

// Config holds the user's settings. It is saved as JSON in config.json. The
// sim that was running when vice last exited is saved separately; see
// writeSavedSim.
type Config struct {
	platform.Config

	Version       int
	ImGuiSettings string
	WhatsNewIndex int
	LastServer    string
	LastTRACON    string
	UIFontSize    int

	// Store individual scope and window instances. They give their JSON names
	// explicitly so that settings saved when they were called panes are still
	// read.
	STARSScope        *stars.Scope       `json:"STARSPane"`
	ERAMScope         *eram.Scope        `json:"ERAMPane"`
	MessagesWindow    *MessagesWindow    `json:"MessagesPane"`
	FlightStripWindow *FlightStripWindow `json:"FlightStripPane"`

	// Whether the floating windows are visible
	ShowMessages     bool
	ShowFlightStrips bool

	AskedDiscordOptIn      bool
	InhibitDiscordActivity bool
	AskedDataSharingOptIn  bool
	InhibitDataSharing     bool
	NotifiedTargetGenMode  bool
	DisableTextToSpeech    bool
	TTSPlaybackSpeed       float32
	EnableTowerGoArounds   bool

	// STTReporterID is a random ID that the voice transmissions that this
	// configuration reports carry, so that reviewers can group them.
	STTReporterID string

	// BenchmarkedModel is the speech recognition model that this
	// configuration last sent a benchmark of.
	BenchmarkedModel string

	ControllerInitials string

	OverlayDir string

	// DisplaySimLogs enables logging of basic information about a Sim's execution (notably, things
	// likely to be useful for facility engineering) in the MessagesWindow.
	DisplaySimLogs bool

	// The pilot delays last chosen in the new sim dialog; it offers them
	// again the next time.
	PilotDelayChoice  pilotDelayChoice
	CustomPilotDelays nav.PilotDelays

	NoBriefAtScenarioStart bool

	// Which child windows are open (persisted across sessions)
	ShowSettings     bool
	ShowLaunchCtrl   bool
	ShowScenarioInfo bool
	ShowKeyboardRef  bool

	// Set of child windows that have been unpinned (not always-on-top).
	// Windows absent from the set are pinned by default.
	UnpinnedWindows map[string]struct{}

	UserPTTKey         imgui.Key
	SelectedMicrophone string

	// WhisperGPUDisabled is set once speech recognition in whisper.cpp
	// failed on the GPU, so that later runs stay on the CPU.
	WhisperGPUDisabled bool
}

// savedSim is the contents of the saved sim file, which is zstd-compressed
// JSON. A large facility's sim is about 10 MB of JSON, mostly scenario data,
// and it compresses to a thirtieth of that.
type savedSim struct {
	// Version is the ViceSerializeVersion of the vice that saved Sim. A sim
	// saved by another version may no longer decode, and it is discarded
	// without being read.
	Version int
	Sim     json.RawMessage
}

func savedSimFilePath(lg *log.Logger) string {
	return filepath.Join(filepath.Dir(configFilePath(lg)), "sim.json.zst")
}

// readSavedSim returns the sim saved in the file fn, or nil if there is none
// or if another version of vice saved it.
func readSavedSim(fn string) (*sim.Sim, error) {
	b, err := os.ReadFile(fn)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	zr, err := zstd.NewReader(nil)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	if b, err = zr.DecodeAll(b, nil); err != nil {
		return nil, fmt.Errorf("%s: %w", fn, err)
	}

	var saved savedSim
	if err := json.Unmarshal(b, &saved); err != nil {
		return nil, fmt.Errorf("%s: %w", fn, err)
	}
	if saved.Version != server.ViceSerializeVersion {
		return nil, nil
	}

	var s *sim.Sim
	if err := json.Unmarshal(saved.Sim, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", fn, err)
	}
	return s, nil
}

// writeSavedSim saves simJSON, a sim encoded as JSON, in the file fn. If
// simJSON is nil, it removes the file.
func writeSavedSim(fn string, simJSON []byte) error {
	if simJSON == nil {
		if err := os.Remove(fn); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}

	b, err := json.Marshal(savedSim{Version: server.ViceSerializeVersion, Sim: simJSON})
	if err != nil {
		return err
	}
	zw, err := zstd.NewWriter(nil)
	if err != nil {
		return err
	}
	defer zw.Close()
	return writeFileAtomic(fn, zw.EncodeAll(b, nil))
}

func configFilePath(lg *log.Logger) string {
	dir, err := log.ConfigDir()
	if err != nil {
		lg.Errorf("%v", err)
		dir = "."
	}

	err = os.MkdirAll(dir, 0o700)
	if err != nil {
		lg.Errorf("%s: unable to make directory for config file: %v", dir, err)
	}

	return filepath.Join(dir, "config.json")
}

// configBackupFilePath returns the path where Save keeps the previous
// version of the configuration file fn.
func configBackupFilePath(fn string) string {
	return fn + ".bak"
}

// Save writes the configuration file, keeping the previous one as a backup
// for LoadOrMakeDefaultConfig to fall back on.
func (c *Config) Save(lg *log.Logger) error {
	fn := configFilePath(lg)
	lg.Infof("Saving config to: %s", fn)

	b, err := json.Marshal(c)
	if err != nil {
		return err
	}

	// Only a config.json that loads may replace the backup.
	if old, err := os.ReadFile(fn); err == nil {
		if _, err := decodeConfig(old); err == nil {
			if err := writeFileAtomic(configBackupFilePath(fn), old); err != nil {
				lg.Warnf("%s: unable to back up config: %v", fn, err)
			}
		}
	}

	return writeFileAtomic(fn, b)
}

// writeFileAtomic writes b to fn by way of a temporary file in the same
// directory, so that fn holds either its previous contents or b even if
// vice or the OS crashes partway through.
func writeFileAtomic(fn string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(fn), filepath.Base(fn)+"-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	// Without the sync, a power loss or OS crash soon after the rename can
	// leave an empty file: the rename may reach the disk before the file's
	// contents do.
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}

	if err := os.Rename(tmpName, fn); err != nil {
		return err
	}

	// The rename also needs to reach disk. Windows does not support syncing
	// directory handles.
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(filepath.Dir(fn))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// SaveAtExit records the window layout and imgui settings and saves the
// configuration. If saveSim is set, it also saves the running sim. Vice
// exits right after, so a failure is shown in a dialog that the user
// dismisses before this returns.
func (c *Config) SaveAtExit(platform platform.Platform, client *client.ControlClient, saveSim bool,
	lg *log.Logger) {
	var simJSON []byte
	if saveSim {
		var err error
		if simJSON, err = client.GetSerializeSimJSON(); err != nil {
			lg.Errorf("%v", err)
		}
	}

	// Grab assorted things that may have changed during this session.
	c.ImGuiSettings = imgui.SaveIniSettingsToMemory()
	c.StartInFullScreen = platform.IsFullScreen()
	if !c.StartInFullScreen {
		c.InitialWindowSize = platform.WindowSize()
		c.InitialWindowPosition = platform.WindowPosition()
	}

	if err := c.Save(lg); err != nil {
		ShowBlockingErrorDialog(platform, lg, "Error saving configuration file: %v", err)
	}
	if err := writeSavedSim(savedSimFilePath(lg), simJSON); err != nil {
		ShowBlockingErrorDialog(platform, lg, "Error saving the simulation: %v", err)
	}
}

// ActiveRadarScope returns the STARS or ERAM scope based on the sim type.
func (c *Config) ActiveRadarScope(isSTARSSim bool) scope.Scope {
	if isSTARSSim {
		return c.STARSScope
	}
	return c.ERAMScope
}

type pilotDelayChoice int

const (
	pilotDelaysBrief pilotDelayChoice = iota
	pilotDelaysRealistic
	pilotDelaysCustom
)

// pilotDelays returns the pilot delays that the user has chosen for new sims.
func (c *Config) pilotDelays() nav.PilotDelays {
	switch c.PilotDelayChoice {
	case pilotDelaysRealistic:
		return nav.RealisticPilotDelays
	case pilotDelaysCustom:
		return c.CustomPilotDelays
	default:
		return nav.BriefPilotDelays
	}
}

func getDefaultConfig() *Config {
	return &Config{
		Config: platform.Config{
			InitialWindowPosition: [2]int{100, 100},
		},
		Version:               server.ViceSerializeVersion,
		WhatsNewIndex:         len(whatsNew),
		NotifiedTargetGenMode: true, // don't warn for new installs
		UserPTTKey:            imgui.KeySemicolon,
		STARSScope:            stars.NewScope(),
		ERAMScope:             eram.NewScope(),
		MessagesWindow:        NewMessagesWindow(),
		FlightStripWindow:     NewFlightStripWindow(),
		ShowMessages:          true,
		ShowFlightStrips:      true,
		CustomPilotDelays:     nav.BriefPilotDelays,
	}
}

// readConfig reads and decodes the configuration file fn.
func readConfig(fn string) (*Config, error) {
	b, err := os.ReadFile(fn)
	if err != nil {
		return nil, err
	}
	return decodeConfig(b)
}

// decodeConfig decodes the contents of a configuration file.
func decodeConfig(b []byte) (*Config, error) {
	// A config saved before custom pilot delays were stored starts them at
	// the brief ones. Zero delays are valid, so they can't be filled in after
	// decoding the way zero values of other settings are.
	c := &Config{CustomPilotDelays: nav.BriefPilotDelays}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	return c, nil
}

func LoadOrMakeDefaultConfig(lg *log.Logger) (config *Config, configErr error) {
	fn := configFilePath(lg)
	lg.Infof("Loading config from: %s", fn)

	config = getDefaultConfig()

	defer func() {
		if err := recover(); err != nil {
			configErr = fmt.Errorf("%v", err)
			lg.ReportCrash(err)
		}
	}()

	if c, err := readConfig(fn); err == nil {
		config = c
	} else if !errors.Is(err, fs.ErrNotExist) {
		bak := configBackupFilePath(fn)
		if c, bakErr := readConfig(bak); bakErr == nil {
			config = c
			configErr = fmt.Errorf("%w; restored the configuration from the previous save", err)
		} else {
			lg.Warnf("%s: %v", bak, bakErr)
			configErr = fmt.Errorf("%w; using the default configuration", err)
		}
	}

	if config.Version < 1 {
		config.Version = 1
	}

	// Ensure all scope and window instances are initialized
	if config.STARSScope == nil {
		config.STARSScope = stars.NewScope()
	}
	if config.ERAMScope == nil {
		config.ERAMScope = eram.NewScope()
	}
	if config.MessagesWindow == nil {
		config.MessagesWindow = NewMessagesWindow()
	}
	if config.FlightStripWindow == nil {
		config.FlightStripWindow = NewFlightStripWindow()
	}

	if config.Version < server.ViceSerializeVersion {
		// Upgrade scopes
		for _, sc := range []any{config.STARSScope, config.ERAMScope} {
			if up, ok := sc.(scope.Upgrader); ok && sc != nil {
				up.Upgrade(config.Version, server.ViceSerializeVersion)
			}
		}
	}

	if config.UnpinnedWindows == nil {
		config.UnpinnedWindows = make(map[string]struct{})
	}
	if config.UIFontSize == 0 {
		config.UIFontSize = 16
	}
	if config.STTReporterID == "" {
		config.STTReporterID = rand.Text()
	}
	if config.TTSPlaybackSpeed == 0 {
		config.TTSPlaybackSpeed = tts.DefaultPlaybackSpeed
	}
	tts.SetPlaybackSpeed(config.TTSPlaybackSpeed)
	config.Version = server.ViceSerializeVersion

	imgui.LoadIniSettingsFromMemory(config.ImGuiSettings)

	return
}

func (c *Config) Activate(r renderer.Renderer, p platform.Platform, lg *log.Logger) {
	// Activate all scopes and windows
	c.STARSScope.Activate(r, p, lg)
	c.ERAMScope.Activate(r, p, lg)
	c.MessagesWindow.Activate(r, p, lg)
	c.FlightStripWindow.Activate(r, p, lg)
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
