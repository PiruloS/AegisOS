package arcade

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Launcher starts and tracks RetroArch sessions on Linux X11/DRM.
type Launcher struct {
	Repo         *Repository
	RetroArchBin string
	ConfigRoot   string
	OnConsole    func(systemKey string)
	CheckDRM     func() bool
	// ListPads returns the pads in RetroArch's joypad order. nil: ask "aegis-ui --list-pads" (same SDL).
	ListPads func() []PadInfo
	// SystemSDL is preloaded into RetroArch so it reads pads like the TV. "" = DefaultSystemSDL.
	SystemSDL string
	// PhoneSlots returns the pad slots phones are using (they keep their player number).
	PhoneSlots func() []int
	// PadDBFiles are SDL controller mapping files given to RetroArch, merged in this order (later wins).
	PadDBFiles []string
	// PadStorePath is the JSON file of user pad settings (custom mappings, swap A/B, player order).
	// "" = ConfigRoot/aegis_pads.json.
	PadStorePath string
	// ReadInputDevices returns /proc/bus/input/devices (to find the GUID of a pad). nil = read the real file.
	ReadInputDevices func() string
	// PadListTTL is how long the pad list stays cached for the pad commands (a burst of commands asks
	// "aegis-ui --list-pads" once). 0 = 2 s, negative = no cache. The launch itself never uses the cache.
	PadListTTL time.Duration
	// padNow is the clock of the cache (tests only). nil = time.Now.
	padNow       func() time.Time
	padCacheMu   sync.Mutex
	padCacheAt   time.Time
	padCacheList []PadInfo
	// PrefsPath is retro_prefs.json and RemapDir the folder of remap files (wave 7). Empty = off.
	PrefsPath string
	RemapDir  string
	// launchSys/launchFile name the game being started (set under mu); the fallback restart reuses them.
	launchSys, launchFile string
	mu                    sync.Mutex
	activeCmd             *exec.Cmd
	activeTitle           string
	activeSystem          string
	activeRom             string
	activeCore            string
	scaledDisplay         bool
	// done[cmd] is closed once cmd exited and watchRetroProcess finished its bookkeeping.
	done map[*exec.Cmd]chan struct{}
	// detached is a game being replaced on purpose: its exit must not clear the session or fire OnConsole.
	detached *exec.Cmd
	// stopping marks games that were asked to stop (Stop, replaced, hang): their exit is not a launch failure.
	stopping map[*exec.Cmd]bool
	// activeSoft: the running game was started without a real GPU.
	activeSoft bool
	// lastErr is the last launch error shown to the TV; errSeq is its counter.
	lastErr *LaunchError
	errSeq  int64
}

// SessionInfo describes any currently running RetroArch game.
type SessionInfo struct {
	Active bool   `json:"active"`
	Title  string `json:"title,omitempty"`
	System string `json:"system,omitempty"`
	Rom    string `json:"rom,omitempty"`
	Core   string `json:"core,omitempty"`
}

// NewLauncher initializes a Launcher for repo.
func NewLauncher(repo *Repository, onConsole func(string)) *Launcher {
	home, _ := os.UserHomeDir()
	if home == "" {
		home = "/home/tc"
	}
	return &Launcher{
		Repo:         repo,
		RetroArchBin: "/usr/local/bin/retroarch",
		ConfigRoot:   filepath.Join(home, ".config", "retroarch"),
		OnConsole:    onConsole,
		CheckDRM: func() bool {
			_, err := os.Stat("/dev/dri/card0")
			return err == nil
		},
	}
}

// Session returns the current active game session.
func (l *Launcher) Session() SessionInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return SessionInfo{
		Active: l.activeCmd != nil,
		Title:  l.activeTitle,
		System: l.activeSystem,
		Rom:    l.activeRom,
		Core:   l.activeCore,
	}
}

// Launch prepares BIOS/options/config and starts RetroArch for systemKey + romFileOrTitle.
func (l *Launcher) Launch(systemKey, romName string) (GameEntry, error) {
	games := l.Repo.ScanGames()
	var target *GameEntry
	wantSys := strings.ToLower(strings.TrimSpace(systemKey))
	wantRom := strings.ToLower(strings.TrimSpace(romName))
	for i := range games {
		g := &games[i]
		if wantSys != "" && g.SystemKey != wantSys {
			continue
		}
		if strings.ToLower(g.FileName) == wantRom ||
			strings.ToLower(stemOf(g.FileName)) == wantRom ||
			strings.ToLower(g.Title) == wantRom {
			target = g
			break
		}
	}
	if target == nil {
		return GameEntry{}, fmt.Errorf("rom_not_found: %s/%s", systemKey, romName)
	}

	if _, err := os.Stat(l.RetroArchBin); err != nil {
		return GameEntry{}, errors.New("retroarch_not_installed")
	}

	spec, _ := GetSystemSpec(target.SystemKey)
	if strings.EqualFold(spec.RequiredBios, "neogeo.zip") {
		if bios := l.Repo.FindNeoGeoBios(target.RomPath); bios != "" {
			_ = EnsureUniversalNeoGeoBios(bios, l.Repo.NeoGeoReplicaTargets()...)
		}
	}
	// The spec RequiredBios and every "required" catalog entry of the system block the launch (Sega CD, Lynx,
	// PC Engine CD, Atari 5200, Saturn...), with a notice for the TV.
	if missing := l.Repo.MissingRequiredBios(target.SystemKey, target.RomPath); len(missing) > 0 {
		l.setLaunchError(LaunchMissingBios, "Falta la BIOS ("+spec.Label+")", "Falta el archivo BIOS: "+strings.Join(missing, ", ")+". Copialo a la carpeta bios.")
		return GameEntry{}, fmt.Errorf("missing_bios: %s", strings.Join(missing, ", "))
	}

	ovr := ""
	if l.Repo.CoreOverrideFn != nil {
		ovr = l.Repo.CoreOverrideFn(target.SystemKey, target.FileName)
	}
	coreName := ResolveCoreForGame(l.Repo.CoreDir, target.RomPath, target.SystemKey, ovr)
	corePath := filepath.Join(l.Repo.CoreDir, coreName)
	if _, err := os.Stat(corePath); err != nil {
		l.setLaunchError(LaunchMissingCore, "Falta el emulador ("+spec.Label+")", "No esta instalado el emulador de esta consola ("+coreName+").")
		return GameEntry{}, fmt.Errorf("missing_core: %s", coreName)
	}
	_ = EnsureLightCoreOptions(l.ConfigRoot, coreName)

	if target.SystemKey == "neogeo" || target.SystemKey == "arcade" {
		neo := l.Repo.FindNeoGeoBios(target.RomPath)
		hasUnibios40 := neo != "" && ZipContainsEntry(neo, "uni-bios_4_0.rom")
		_ = EnsureMame2003PlusOptions(l.ConfigRoot, hasUnibios40)
	}

	hasDRM := l.CheckDRM != nil && l.CheckDRM()
	softGPU := !hasDRM || IsSoftwareOrVirtualGPU()
	cfgPath := filepath.Join(l.ConfigRoot, "retroarch.cfg")
	if err := EnsureRetroArchConfig(cfgPath, l.Repo.BiosDir(), l.ConfigRoot, 1280, 720, hasDRM); err != nil {
		return GameEntry{}, err
	}
	// OpenGL cores (N64, PSP, Dreamcast) get "gl" instead of "gl1" on a software GPU (llvmpipe): gl1 cannot run them.
	if softGPU && hasDRM && spec.NeedsGPU {
		_ = useGLDriver(cfgPath)
	}

	launchRom := prepareRetroRomPath("/tmp/aegis_roms", target.RomPath, l.Repo.FindNeoGeoBios(target.RomPath), target.SystemKey)
	const raLogPath = "/tmp/retroarch_last.log"

	// M3: end the previous game (SIGTERM, then SIGKILL) and wait for it before starting the next one.
	l.mu.Lock()
	prev := l.activeCmd
	if prev != nil {
		l.detached = prev
	}
	l.mu.Unlock()
	if prev != nil {
		l.stopAndWait(prev)
	}

	l.mu.Lock()
	if softGPU && !l.scaledDisplay {
		if setDisplayMode("640x480") {
			l.scaledDisplay = true
		}
	}
	l.launchSys, l.launchFile = target.SystemKey, target.FileName
	cmd, logFile, err := l.startRetroProcess(cfgPath, corePath, launchRom, raLogPath)
	if err != nil {
		l.setLaunchErrorLocked(LaunchCoreFailed, "El emulador no arranco ("+spec.Label+")", "No se pudo iniciar RetroArch.")
		restore := l.clearFailedLaunchLocked(prev)
		l.mu.Unlock()
		if restore {
			_ = setDisplayMode("0")
		}
		return GameEntry{}, err
	}
	l.detached = nil
	l.activeCmd = cmd
	l.activeTitle = target.Title
	l.activeSystem = target.SystemKey
	l.activeRom = target.FileName
	l.activeCore = coreName
	l.activeSoft = softGPU
	l.mu.Unlock()

	if l.OnConsole != nil {
		fam := spec.ProfileFamily
		if fam == "" {
			fam = target.SystemKey
		}
		l.OnConsole(fam)
	}

	l.watchRetroProcess(cmd, logFile)

	// Fallback bidireccional entre FBNeo y MAME2003-Plus para romsets mixtos de packs arcade/neogeo
	if target.SystemKey == "arcade" || target.SystemKey == "neogeo" {
		var altName string
		if coreName == CoreFBNeo {
			altName = CoreMame2003Plus
		} else if coreName == CoreMame2003Plus {
			altName = CoreFBNeo
		}
		altCore := filepath.Join(l.Repo.CoreDir, altName)
		if altName != "" {
			if _, stErr := os.Stat(altCore); stErr == nil {
				go l.monitorArcadeFallback(cmd, coreName, altName, cfgPath, altCore, launchRom, raLogPath)
			}
		}
	}

	return *target, nil
}

// DefaultSystemSDL is the SDL 2.24 of the Aegis runtime, the one the TV uses.
//
// The RetroArch package carries its own, older libSDL2 (in /usr/local/lib/retroarch/lib, put first by the
// retroarch wrapper). Measured in the VM with that old copy: the virtual pads were numbered by sysfs path as text
// (index 0 = Pad 3) and read as plain joysticks (Select = button 10, not the game controller "Back" = 4), so the
// Aegis binds and player list did not match. With the system SDL preloaded, RetroArch numbers the pads 1, 2, 3, 4
// like the TV and reads them as game controllers (Select = 4): one bind set fits every pad SDL knows.
const DefaultSystemSDL = "/usr/local/lib/libSDL2-2.0.so.0"

// listPadsWithUI runs "aegis-ui --list-pads": the TV's SDL (the same library RetroArch is given) prints
// "index<TAB>name" for each pad, in the order RetroArch will use. No window is opened.
func listPadsWithUI() []PadInfo {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/local/bin/aegis-ui", "--list-pads").Output()
	if err != nil {
		return nil
	}
	return ParsePadList(string(out))
}

// padSetup writes, for this launch, which pad each player uses and one file with every controller mapping.
// It returns the extra RetroArch arguments and environment. Any failure only means the defaults stay.
func (l *Launcher) padSetup() (args []string, env []string) { return l.padSetupFor("", "", "", "") }

// padSetupFor is padSetup for one game: the advanced settings and remaps of sys/file join the one appended file.
func (l *Launcher) padSetupFor(sys, file, corePath, launchRom string) (args []string, env []string) {
	extra := l.gameConfig(sys, file, corePath, launchRom)
	sdl := l.SystemSDL
	if sdl == "" {
		sdl = DefaultSystemSDL
	}
	if _, err := os.Stat(sdl); err == nil {
		env = append(env, "LD_PRELOAD="+sdl)
	}
	list := l.ListPads
	if list == nil {
		list = listPadsWithUI
	}
	var slots []int
	if l.PhoneSlots != nil {
		slots = l.PhoneSlots()
	}
	pads := l.padsWithGUID(list())
	ps := l.PadStore().Load()
	if idx := OrderPlayers(AssignPlayers(pads, slots), pads, slots, ps.Order); idx != nil {
		cfg := PlayerIndexConfig(idx)
		// Swap A/B: per player, by the pad that player got.
		swapped := make([]bool, len(idx))
		for p, i := range idx {
			for _, pad := range pads {
				// Phone pads never swap: their layout is Aegis's own. A pad with no known GUID follows the global switch.
				if pad.Index == i && virtualPadSlot(pad.Name) == 0 {
					swapped[p] = ps.SwapFor(pad.GUID)
				}
			}
		}
		cfg = extra + cfg + SwapABConfig(swapped) // the pad A/B swap comes last, so it wins
		extra = ""
		p := filepath.Join(l.ConfigRoot, "aegis_players.cfg")
		if err := os.WriteFile(p, []byte(cfg), 0o644); err == nil {
			args = append(args, "--appendconfig", p)
		}
	}
	if extra != "" {
		p := filepath.Join(l.ConfigRoot, "aegis_players.cfg")
		if err := os.WriteFile(p, []byte(extra), 0o644); err == nil {
			args = append(args, "--appendconfig", p)
		}
	}
	var merged []byte
	for _, f := range l.PadDBFiles {
		if raw, err := os.ReadFile(f); err == nil && len(raw) < 4<<20 {
			merged = append(merged, raw...)
			merged = append(merged, '\n')
		}
	}
	// The user's own mappings go last, so they win over every file.
	merged = append(merged, ps.MappingLines()...)
	if len(merged) > 0 {
		p := filepath.Join(l.ConfigRoot, "aegis_gamecontrollerdb.txt")
		if err := os.WriteFile(p, merged, 0o644); err == nil {
			env = append(env, "SDL_GAMECONTROLLERCONFIG_FILE="+p)
		}
	}
	return args, env
}

func (l *Launcher) startRetroProcess(cfgPath, corePath, launchRom, logPath string) (*exec.Cmd, *os.File, error) {
	padArgs, padEnv := l.padSetupFor(l.launchSys, l.launchFile, corePath, launchRom)
	argv := append([]string{"-v", "-c", cfgPath}, padArgs...)
	argv = append(argv, "-L", corePath, launchRom)
	cmd := exec.Command(l.RetroArchBin, argv...)
	prepareGameCmd(cmd)
	env := append(os.Environ(), padEnv...)
	if os.Getenv("DISPLAY") == "" {
		env = append(env, "DISPLAY=:0")
	}
	cmd.Env = env
	logFile, _ := os.Create(logPath)
	if logFile != nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}
	if err := cmd.Start(); err != nil {
		if logFile != nil {
			_ = logFile.Close()
		}
		return nil, nil, err
	}
	if l.done == nil {
		l.done = make(map[*exec.Cmd]chan struct{})
	}
	l.done[cmd] = make(chan struct{})
	return cmd, logFile, nil
}

// closeGrace is how long a game gets after SIGTERM to write its SRAM before SIGKILL (slow SD/USB cards).
const closeGrace = 4 * time.Second

// stopAndWait sends SIGTERM to the game group, waits up to closeGrace, then SIGKILL, and waits for the exit.
func (l *Launcher) stopAndWait(cmd *exec.Cmd) {
	l.mu.Lock()
	ch := l.done[cmd]
	if l.stopping == nil {
		l.stopping = make(map[*exec.Cmd]bool)
	}
	l.stopping[cmd] = true
	l.mu.Unlock()
	if ch == nil {
		signalGameCmd(cmd, true)
		return
	}
	signalGameCmd(cmd, false)
	select {
	case <-ch:
		return
	case <-time.After(closeGrace):
	}
	signalGameCmd(cmd, true)
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
	}
}

// clearFailedLaunchLocked (l.mu held) drops the session of the game that was stopped for a launch that then
// failed to start. It reports whether the screen mode must be restored.
func (l *Launcher) clearFailedLaunchLocked(prev *exec.Cmd) bool {
	l.detached = nil
	if l.activeCmd == prev {
		l.activeCmd = nil
		l.activeTitle, l.activeSystem, l.activeRom, l.activeCore = "", "", "", ""
	}
	if l.activeCmd == nil && l.scaledDisplay {
		l.scaledDisplay = false
		return true
	}
	return false
}

func (l *Launcher) watchRetroProcess(c *exec.Cmd, lf *os.File) {
	begun := time.Now()
	logPath := ""
	if lf != nil {
		logPath = lf.Name()
		go l.watchHang(c, logPath)
	}
	go func() {
		waitErr := c.Wait()
		if lf != nil {
			_ = lf.Close()
		}
		l.mu.Lock()
		wasCurrent := l.activeCmd == c && l.detached != c
		stopped := l.stopping[c]
		delete(l.stopping, c)
		sysKey, soft := l.activeSystem, l.activeSoft
		l.mu.Unlock()
		if wasCurrent && logPath != "" {
			// Ended inside the first seconds with an error: tell the TV why (log tail).
			tail := readLogTail(logPath, 24<<10)
			if failedEarly(time.Since(begun), stopped, waitErr != nil, tail) {
				l.publishEarlyExit(sysKey, soft, logPath)
			} else if droppedMidGame(time.Since(begun), stopped, waitErr != nil) {
				// P1-10: the game died on its own after it had started: tell the TV (it shows the same notice).
				l.publishEarlyExit(sysKey, soft, logPath)
			}
		}
		l.mu.Lock()
		ch := l.done[c]
		needRestore := false
		if wasCurrent {
			l.activeCmd = nil
			l.activeTitle = ""
			l.activeSystem = ""
			l.activeRom = ""
			l.activeCore = ""
			if l.scaledDisplay {
				l.scaledDisplay = false
				needRestore = true
			}
		}
		l.mu.Unlock()
		if needRestore {
			_ = setDisplayMode("0")
		}
		if wasCurrent && l.OnConsole != nil {
			l.OnConsole("tv")
		}
		l.mu.Lock()
		delete(l.done, c)
		if l.detached == c {
			l.detached = nil
		}
		l.mu.Unlock()
		if ch != nil {
			close(ch)
		}
	}()
}

func (l *Launcher) monitorArcadeFallback(origCmd *exec.Cmd, origCore, altName, cfgPath, altCore, launchRom, logPath string) {
	deadline := time.Now().Add(2500 * time.Millisecond)
	// M4: read only the bytes written since the last tick (max 64 KB per tick). A short tail is kept
	// so a phrase split between two reads is still found.
	var f *os.File
	defer func() {
		if f != nil {
			f.Close()
		}
	}()
	var tail []byte
	for time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		l.mu.Lock()
		stillOrig := l.activeCmd == origCmd
		l.mu.Unlock()
		if !stillOrig {
			return
		}
		if f == nil {
			nf, err := os.Open(logPath)
			if err != nil {
				continue
			}
			f = nf
		}
		chunk, _ := io.ReadAll(io.LimitReader(f, 64<<10))
		if len(chunk) == 0 {
			continue
		}
		win := append(tail, bytes.ToLower(chunk)...)
		if len(win) > 64 {
			tail = append([]byte(nil), win[len(win)-64:]...)
		} else {
			tail = append([]byte(nil), win...)
		}
		has := func(s string) bool { return bytes.Contains(win, []byte(s)) }
		bad := (origCore == CoreFBNeo && (has("romset is unknown") || has("is not the bios") || has("required files are missing") || has("failed to load content"))) ||
			(origCore == CoreMame2003Plus && (has("game driver not found") || has("is not the bios") || has("failed to load content") || has("required files are missing")))
		if bad {
			l.mu.Lock()
			if l.activeCmd != origCmd {
				l.mu.Unlock()
				return
			}
			l.detached = origCmd
			l.mu.Unlock()
			if raw, err := os.ReadFile(logPath); err == nil {
				_ = os.WriteFile("/tmp/retroarch_prev.log", raw, 0o644)
			}
			l.stopAndWait(origCmd)
			l.mu.Lock()
			nextCmd, nextLog, rerr := l.startRetroProcess(cfgPath, altCore, launchRom, logPath)
			l.detached = nil
			if rerr == nil {
				l.activeCmd = nextCmd
				l.activeCore = altName
				l.mu.Unlock()
				l.watchRetroProcess(nextCmd, nextLog)
			} else {
				// the original is gone and nothing replaced it: clear the session.
				l.activeCmd = nil
				l.activeTitle, l.activeSystem, l.activeRom, l.activeCore = "", "", "", ""
				l.mu.Unlock()
			}
			return
		}
	}
}

func prepareRetroRomPath(tmpRoot, romPath, biosPath, sysKey string) string {
	if sysKey != "arcade" && sysKey != "neogeo" {
		return romPath
	}
	base := filepath.Base(romPath)
	lowerBase := strings.ToLower(base)
	if base == lowerBase && biosPath == "" {
		return romPath
	}
	dir := filepath.Join(tmpRoot, sysKey)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return romPath
	}
	dst := filepath.Join(dir, lowerBase)
	_ = os.Remove(dst)
	if err := os.Symlink(romPath, dst); err != nil {
		if lerr := os.Link(romPath, dst); lerr != nil {
			return romPath
		}
	}
	if biosPath != "" {
		bdst := filepath.Join(dir, "neogeo.zip")
		_ = os.Remove(bdst)
		if err := os.Symlink(biosPath, bdst); err != nil {
			_ = os.Link(biosPath, bdst)
		}
	}
	return dst
}

// Stop kills any active RetroArch child process.
func (l *Launcher) Stop() bool {
	l.mu.Lock()
	cmd := l.activeCmd
	l.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return false
	}
	go l.stopAndWait(cmd)
	return true
}

func setDisplayMode(mode string) bool {
	if _, err := exec.LookPath("xrandr"); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), xrandrTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "xrandr", "-s", mode)
	env := os.Environ()
	if os.Getenv("DISPLAY") == "" {
		env = append(env, "DISPLAY=:0")
	}
	cmd.Env = env
	return cmd.Run() == nil
}

// useGLDriver rewrites the video driver of cfgPath from gl1 to gl (used for OpenGL cores on llvmpipe).
func useGLDriver(cfgPath string) error {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return err
	}
	out := strings.Replace(string(raw), `video_driver = "gl1"`, `video_driver = "gl"`, 1)
	return os.WriteFile(cfgPath, []byte(out), 0o644)
}
