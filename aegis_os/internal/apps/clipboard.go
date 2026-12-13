package apps

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// maxClipboardBytes caps the text put on the X clipboard (a phone paste, a link, a password).
const maxClipboardBytes = 64 << 10

// clipboardCmd runs xclip with text on stdin. It is a variable so tests do not need X.
var clipboardCmd = func(text string) error {
	bin, err := exec.LookPath("xclip")
	if err != nil {
		return errors.New("xclip_missing")
	}
	cmd := exec.Command(bin, "-selection", "clipboard", "-in")
	cmd.Env = append(os.Environ(), "DISPLAY=:0")
	cmd.Stdin = strings.NewReader(text)
	if err := cmd.Start(); err != nil {
		return err
	}
	// xclip stays alive in the background as the clipboard owner until someone else copies; it only
	// needs to survive the first moments. Wait with a limit so a stuck X server cannot block the caller.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		return nil // still running as the owner: that is the expected state
	}
}

// SetClipboard puts text on the X clipboard so Ctrl+V pastes it in the web app that is open.
// A caller (the phone "paste" button) then presses Ctrl+V with the keyboard sink.
// Errors: empty_text, text_too_long, xclip_missing (the xclip package is not on the TV).
func SetClipboard(text string) error {
	if text == "" {
		return errors.New("empty_text")
	}
	if len(text) > maxClipboardBytes {
		return errors.New("text_too_long")
	}
	return clipboardCmd(text)
}
