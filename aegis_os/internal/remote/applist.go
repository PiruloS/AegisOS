package remote

import "encoding/json"

// AppInfo is one app of the TV as the phone sees it. ID is what "launch" accepts in its "pkg" field.
type AppInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Kind  string `json:"kind,omitempty"`
	Color string `json:"color,omitempty"`
}

const (
	maxAppsReply = 60
	maxAppsBytes = 48000 // the phone drops lines longer than 65536 characters
)

// AppsReply builds the one-line answer to the "apps" command:
// {"ok":true,"event":"apps","apps":[{"id":"...","name":"..."}]}. A nil list gives an empty "apps".
func AppsReply(list func() []AppInfo) string {
	out := []AppInfo{}
	if list != nil {
		for _, a := range list() {
			if a.ID == "" || a.Name == "" {
				continue
			}
			out = append(out, a)
			if len(out) >= maxAppsReply {
				break
			}
		}
	}
	for {
		b, _ := json.Marshal(map[string]any{"ok": true, "event": "apps", "apps": out})
		if len(b) <= maxAppsBytes || len(out) == 0 {
			return string(b)
		}
		out = out[:len(out)/2]
	}
}
