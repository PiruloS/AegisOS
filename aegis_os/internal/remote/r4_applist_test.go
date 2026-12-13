package remote

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAppsReplyListsRealAppsAndDropsEmpty(t *testing.T) {
	line := AppsReply(func() []AppInfo {
		return []AppInfo{{ID: "browser", Name: "Navegador", Kind: "browser"}, {ID: "", Name: "x"}, {ID: "jf", Name: "Jellyfin", Kind: "webapp", Color: "#112233"}}
	})
	var got struct {
		OK    bool      `json:"ok"`
		Event string    `json:"event"`
		Apps  []AppInfo `json:"apps"`
	}
	if err := json.Unmarshal([]byte(line), &got); err != nil || !got.OK || got.Event != "apps" || len(got.Apps) != 2 || got.Apps[1].ID != "jf" {
		t.Fatalf("bad reply %q err=%v", line, err)
	}
	if empty := AppsReply(nil); !strings.Contains(empty, `"apps":[]`) {
		t.Fatalf("nil list must give an empty array: %s", empty)
	}
}

func TestAppsReplyStaysUnderPhoneLineLimit(t *testing.T) {
	long := strings.Repeat("n", 2000)
	line := AppsReply(func() []AppInfo {
		var l []AppInfo
		for i := 0; i < 200; i++ {
			l = append(l, AppInfo{ID: "a" + long, Name: long})
		}
		return l
	})
	if len(line) > 60000 {
		t.Fatalf("reply is %d bytes: the phone would drop it", len(line))
	}
}

func TestLaunchKeepsAppIDsAndOldPhoneNames(t *testing.T) {
	if MapLaunchPackage("jellyfin") != "jellyfin" || MapLaunchPackage("com.retroarch") != "retroarch" {
		t.Fatal("app id must pass through; the 1.2.3 retroarch name must map")
	}
}
