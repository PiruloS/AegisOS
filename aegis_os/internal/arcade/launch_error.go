package arcade

import (
	"bytes"
	"os"
	"strings"
	"sync"
	"time"
)

// Launch error codes published in LaunchError.Code. Names are a contract with the TV: do not rename.
const (
	LaunchMissingBios = "missing_bios"
	LaunchCoreFailed  = "core_failed"
	LaunchNeedsGPU    = "needs_gpu"
	LaunchMissingCore = "missing_core"
	LaunchCrash       = "crash"
)

// earlyExitWindow is how long after the start an unwanted exit still counts as "the game failed to start".
const earlyExitWindow = 10 * time.Second

// LaunchError tells the TV why the last game did not run. Seq grows with every error (it starts from the daemon
// start time, so it also grows across daemon restarts): the TV shows a notice when Seq changes.
type LaunchError struct {
	Seq   int64  `json:"seq"`
	Code  string `json:"code"`
	Title string `json:"title"`
	Msg   string `json:"msg"`
	// Todo says what the owner can do about it ("Que hacer: ..."), one fixed sentence per Code.
	// The TV has the same sentences in its table (es/en); tests/test_i18n.py checks that they match.
	Todo string `json:"todo,omitempty"`
}

// launchTodo is the "what to do" sentence of every launch error code.
var launchTodo = map[string]string{
	LaunchMissingBios: "Que hacer: pon el archivo BIOS en la carpeta bios del USB, vuelve a importar y abre el juego otra vez.",
	LaunchCoreFailed:  "Que hacer: prueba otro juego de esta consola; si pasa con todos, reinicia la TV.",
	LaunchNeedsGPU:    "Que hacer: usa una consola mas liviana; esta necesita una tarjeta grafica real.",
	LaunchMissingCore: "Que hacer: este equipo no trae ese emulador; importa un paquete de emuladores desde un USB.",
	LaunchCrash:       "Que hacer: abre el juego otra vez; si se repite, prueba otra copia del juego.",
}

// LaunchTodo returns the "what to do" sentence of a code; unknown codes get the generic one.
func LaunchTodo(code string) string {
	if s, ok := launchTodo[code]; ok {
		return s
	}
	return launchTodo[LaunchCrash]
}

// LastLaunchError returns the last launch error, or nil when none happened since the daemon started.
func (l *Launcher) LastLaunchError() *LaunchError {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastErr == nil {
		return nil
	}
	cp := *l.lastErr
	return &cp
}

func (l *Launcher) setLaunchError(code, title, msg string) {
	l.mu.Lock()
	l.setLaunchErrorLocked(code, title, msg)
	l.mu.Unlock()
}

func (l *Launcher) setLaunchErrorLocked(code, title, msg string) {
	if l.errSeq == 0 {
		l.errSeq = time.Now().Unix()
	}
	l.errSeq++
	l.lastErr = &LaunchError{Seq: l.errSeq, Code: code, Title: title, Msg: msg, Todo: LaunchTodo(code)}
}

// readLogTail returns the last max bytes of the file at path, lowercased.
func readLogTail(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	off := int64(0)
	if st, err := f.Stat(); err == nil && st.Size() > max {
		off = st.Size() - max
	}
	buf := make([]byte, max)
	n, _ := f.ReadAt(buf, off)
	return string(bytes.ToLower(buf[:n]))
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

// logSaysMissingBios looks line by line, because every RetroArch log names the "bios" system folder.
func logSaysMissingBios(log string) bool {
	if strings.Contains(log, "required files are missing") {
		return true
	}
	for _, ln := range strings.Split(log, "\n") {
		if strings.Contains(ln, "directory") || strings.Contains(ln, "path:") {
			continue
		}
		if containsAny(ln, "bios", "lynxboot", "syscard", "disksys", "firmware") &&
			containsAny(ln, "not found", "missing", "required", "unable to open", "could not", "failed to open", "failed to load") {
			return true
		}
	}
	return false
}

// classifyLaunchFailure picks the code for a game that ended early. log is the lowercase tail of RetroArch's log.
// Order: a clearly named missing firmware first, then a GL core on a software GPU, then a core that did not load,
// else a crash.
func classifyLaunchFailure(sysKey string, softGPU bool, log string) (code, title, msg string) {
	spec, _ := GetSystemSpec(sysKey)
	label := spec.Label
	if label == "" {
		label = sysKey
	}
	switch {
	case logSaysMissingBios(log):
		return LaunchMissingBios, "Falta la BIOS (" + label + ")", "Este juego necesita un archivo BIOS que no esta instalado. Copialo a la carpeta bios."
	case containsAny(log, "failed to load libretro core", "failed to open libretro core", "cannot open shared object", "undefined symbol"):
		// The core itself did not load: that is the real cause, whatever the GPU is.
		return LaunchCoreFailed, "El emulador no arranco (" + label + ")", "El emulador no pudo abrir este juego. Puede estar danado o ser de otra consola."
	case softGPU && spec.NeedsGPU:
		return LaunchNeedsGPU, "Necesita tarjeta grafica (" + label + ")", "Esta consola necesita una tarjeta grafica real y este equipo no la tiene."
	case containsAny(log, "failed to load content", "failed to load game"):
		return LaunchCoreFailed, "El emulador no arranco (" + label + ")", "El emulador no pudo abrir este juego. Puede estar danado o ser de otra consola."
	}
	return LaunchCrash, "El juego se cerro (" + label + ")", "El juego se cerro solo al arrancar."
}

// failedEarly decides whether an exit is a launch failure: it came inside earlyExitWindow, nobody asked for the
// stop, and either the process ended with an error or its log says the content did not load.
func failedEarly(elapsed time.Duration, stopped, exitErr bool, log string) bool {
	if stopped || elapsed >= earlyExitWindow {
		return false
	}
	return exitErr || containsAny(log, "failed to load content", "failed to load libretro core", "failed to open libretro core")
}

// droppedMidGame is true when a game that had been running for a while ended with an error and nobody asked
// it to stop (a crash or a kill from outside). A normal quit from the RetroArch menu exits with code 0.
func droppedMidGame(elapsed time.Duration, stopped, exitErr bool) bool {
	return !stopped && exitErr && elapsed >= earlyExitWindow
}

// publishEarlyExit records the launch error of a game that ended early. Called by watchRetroProcess.
func (l *Launcher) publishEarlyExit(sysKey string, softGPU bool, logPath string) {
	log := readLogTail(logPath, 24<<10)
	code, title, msg := classifyLaunchFailure(sysKey, softGPU, log)
	l.setLaunchError(code, title, msg)
}

var (
	softRenderOnce sync.Once
	softRenderVal  bool
)

// SoftwareRendering is true when there is no real GPU (no DRM card, or a virtual / software one). Checked once.
func SoftwareRendering() bool {
	softRenderOnce.Do(func() {
		_, err := os.Stat("/dev/dri/card0")
		softRenderVal = err != nil || IsSoftwareOrVirtualGPU()
	})
	return softRenderVal
}

// NeedsGPUSystems lists the system keys whose core renders with OpenGL and may not open on this machine.
// It is empty when a real GPU exists.
func NeedsGPUSystems() []string {
	if !SoftwareRendering() {
		return nil
	}
	var out []string
	for _, s := range SystemsOrder {
		if s.NeedsGPU {
			out = append(out, s.Key)
		}
	}
	return out
}

// SystemFlag is one entry of arcade.systems in the daemon status: the key the TV wheel uses and whether the
// console cannot be expected to run on this machine (needs a real GPU and there is none).
type SystemFlag struct {
	Key      string `json:"key"`
	NeedsGPU bool   `json:"needs_gpu"`
}

// SystemFlags lists every system with its needs_gpu flag (true only when the machine has no real GPU).
func SystemFlags() []SystemFlag {
	soft := SoftwareRendering()
	out := make([]SystemFlag, 0, len(SystemsOrder))
	for _, s := range SystemsOrder {
		out = append(out, SystemFlag{Key: s.Key, NeedsGPU: soft && s.NeedsGPU})
	}
	return out
}
