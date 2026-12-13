package apps

import (
	"encoding/json"
	"testing"
)

func TestIsStremioWeb(t *testing.T) {
	for u, want := range map[string]bool{
		"https://web.stremio.com":      true,
		"https://web.stremio.com/#/":   true,
		"https://app.strem.io":         true,
		"https://www.netflix.com":      false,
		"https://evil.com/stremio.com": false,
	} {
		if got := isStremioWeb(u); got != want {
			t.Errorf("isStremioWeb(%q)=%v want %v", u, got, want)
		}
	}
	if n := stremioNotice(); n.Code != LaunchStremioNoSrv || n.MsgEN == "" || n.Msg == "" {
		t.Errorf("bad notice %+v", n)
	}
}

func TestSetClipboard(t *testing.T) {
	old := clipboardCmd
	defer func() { clipboardCmd = old }()
	var got string
	clipboardCmd = func(s string) error { got = s; return nil }
	if err := SetClipboard(""); err == nil || err.Error() != "empty_text" {
		t.Errorf("empty: %v", err)
	}
	if err := SetClipboard(string(make([]byte, maxClipboardBytes+1))); err == nil || err.Error() != "text_too_long" {
		t.Errorf("long: %v", err)
	}
	if err := SetClipboard("hola"); err != nil || got != "hola" {
		t.Errorf("ok: %v %q", err, got)
	}
}

func TestBravePolicyClipboardOnlyForTheApp(t *testing.T) {
	if contains(BraveExtensionsPolicy, "http://*") || contains(BraveExtensionsPolicy, "https://*") {
		t.Error("policy opens the clipboard to every site")
	}
	p := BravePolicyFor("https://music.youtube.com/watch?v=1")
	if !contains(p, `"ClipboardAllowedForUrls": ["https://music.youtube.com"]`) {
		t.Errorf("origin missing: %s", p)
	}
	if !json.Valid([]byte(p)) {
		t.Error("policy is not valid JSON")
	}
	for _, bad := range []string{"", "javascript:alert(1)", "file:///etc/passwd", "not a url"} {
		if !contains(BravePolicyFor(bad), `"ClipboardAllowedForUrls": []`) {
			t.Errorf("%q should keep the clipboard closed", bad)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestBravePolicyMicrophoneOnlyForTheApp(t *testing.T) {
	p := BravePolicyFor("https://meet.example.com/room")
	if !contains(p, `"AudioCaptureAllowedUrls": ["https://meet.example.com"]`) || !contains(p, `"VideoCaptureAllowed": false`) {
		t.Errorf("microphone origin or camera block missing: %s", p)
	}
	if !contains(bravePolicy("https://x.com", false), `"AudioCaptureAllowedUrls": []`) || !json.Valid([]byte(bravePolicy("https://x.com", false))) {
		t.Error("open browser must keep the microphone closed")
	}
	if !contains(BravePolicyFor("not a url"), `"AudioCaptureAllowedUrls": []`) {
		t.Error("odd URL must keep the microphone closed")
	}
}
