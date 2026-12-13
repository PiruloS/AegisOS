package arcade

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// libretroSources lists, per AegisOS system key, the folders of the Libretro thumbnail server to search, in order.
// The first folder that has a match wins. Names are the real folder names of github.com/libretro-thumbnails.
var libretroSources = map[string][]string{
	"arcade":        {"FBNeo - Arcade Games", "MAME"},
	"neogeo":        {"SNK - Neo Geo", "FBNeo - Arcade Games", "MAME"},
	"nes":           {"Nintendo - Nintendo Entertainment System"},
	"fds":           {"Nintendo - Family Computer Disk System"},
	"snes":          {"Nintendo - Super Nintendo Entertainment System"},
	"n64":           {"Nintendo - Nintendo 64"},
	"gb":            {"Nintendo - Game Boy"},
	"gbc":           {"Nintendo - Game Boy Color"},
	"gba":           {"Nintendo - Game Boy Advance"},
	"virtualboy":    {"Nintendo - Virtual Boy"},
	"genesis":       {"Sega - Mega Drive - Genesis"},
	"sega32x":       {"Sega - 32X"},
	"segacd":        {"Sega - Mega-CD - Sega CD"},
	"saturn":        {"Sega - Saturn"},
	"sms":           {"Sega - Master System - Mark III"},
	"gg":            {"Sega - Game Gear"},
	"sg1000":        {"Sega - SG-1000"},
	"pce":           {"NEC - PC Engine - TurboGrafx 16", "NEC - PC Engine SuperGrafx"},
	"supergrafx":    {"NEC - PC Engine SuperGrafx", "NEC - PC Engine - TurboGrafx 16"},
	"ps1":           {"Sony - PlayStation"},
	"psp":           {"Sony - PlayStation Portable"},
	"dreamcast":     {"Sega - Dreamcast"},
	"naomi":         {"Sega - Naomi", "MAME"},
	"atomiswave":    {"Atomiswave", "MAME"},
	"ngp":           {"SNK - Neo Geo Pocket"},
	"ngpc":          {"SNK - Neo Geo Pocket Color"},
	"wswan":         {"Bandai - WonderSwan", "Bandai - WonderSwan Color"},
	"atari2600":     {"Atari - 2600"},
	"atari5200":     {"Atari - 5200"},
	"atari7800":     {"Atari - 7800"},
	"lynx":          {"Atari - Lynx"},
	"msx":           {"Microsoft - MSX", "Microsoft - MSX2"},
	"colecovision":  {"Coleco - ColecoVision"},
	"intellivision": {"Mattel - Intellivision"},
	"vectrex":       {"GCE - Vectrex"},
}

// libretroSystemFolders keeps the old one-folder-per-system view (first source) for callers and tests.
var libretroSystemFolders = func() map[string]string {
	m := map[string]string{}
	for k, v := range libretroSources {
		m[k] = v[0]
	}
	return m
}()

// folderNames is what the server has in one folder: the file names (without .png) of Named_Boxarts and Named_Snaps.
type folderNames struct {
	At       int64    `json:"at"`
	Complete bool     `json:"complete"`
	Box      []string `json:"box"`
	Snap     []string `json:"snap"`
	Title    []string `json:"title,omitempty"` // Named_Titles (title screens): second fallback when there is no boxart
	V        int      `json:"v,omitempty"`     // 2 = has Title; older caches are still read but refreshed
}

const indexTTL = 7 * 24 * time.Hour

//go:embed covers_index.json.gz
var embeddedIndexGz []byte

type folderIndex struct {
	box, snap, title *coverIndex
	source           string // cache, github, embedded
}

// githubAPIBase can be changed by tests.
var githubAPIBase = "https://api.github.com"

// indexStore loads each folder's index once per run: disk cache (7 days) -> GitHub tree API -> embedded snapshot.
type indexStore struct {
	mu       sync.Mutex
	dir      string
	custom   string
	client   *http.Client
	loaded   map[string]*folderIndex
	apiLimit bool // GitHub said "rate limit": do not ask again in this run
	Warnings []string
}

func newIndexStore(dir, customBase string, client *http.Client) *indexStore {
	return &indexStore{dir: dir, custom: customBase, client: client, loaded: map[string]*folderIndex{}}
}

func safeFolderFile(folder string) string {
	return strings.NewReplacer(" ", "_", "/", "_", "\\", "_", ":", "_").Replace(folder) + ".json"
}

func (s *indexStore) get(ctx context.Context, folder string) *folderIndex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fi, ok := s.loaded[folder]; ok {
		return fi
	}
	fi := s.load(ctx, folder)
	s.loaded[folder] = fi
	return fi
}

func (s *indexStore) load(ctx context.Context, folder string) *folderIndex {
	path := filepath.Join(s.dir, ".thumb_index", safeFolderFile(folder))
	var cached *folderNames
	if raw, err := os.ReadFile(path); err == nil {
		var fn folderNames
		if json.Unmarshal(raw, &fn) == nil && len(fn.Box) > 0 {
			cached = &fn
			if fn.Complete && fn.V >= 2 && time.Since(time.Unix(fn.At, 0)) < indexTTL {
				return makeFolderIndex(&fn, "cache")
			}
		}
	}
	if fn, err := s.fetch(ctx, folder); err == nil {
		if raw, err := json.Marshal(fn); err == nil {
			if os.MkdirAll(filepath.Dir(path), 0o755) == nil {
				tmp := path + ".tmp"
				if os.WriteFile(tmp, raw, 0o644) == nil {
					if renameRetry(tmp, path) != nil {
						_ = os.Remove(tmp)
					}
				}
			}
		}
		return makeFolderIndex(fn, "server")
	} else if ctx.Err() == nil {
		s.Warnings = append(s.Warnings, fmt.Sprintf("%s: %v", folder, err))
	}
	if cached != nil {
		return makeFolderIndex(cached, "cache-old")
	}
	if fn := embeddedFolder(folder); fn != nil {
		return makeFolderIndex(fn, "embedded")
	}
	return nil
}

func makeFolderIndex(fn *folderNames, source string) *folderIndex {
	return &folderIndex{box: newCoverIndex(fn.Box), snap: newCoverIndex(fn.Snap), title: newCoverIndex(fn.Title), source: source}
}

// fetch reads the whole file list of one thumbnail repo with one request (GitHub git tree API).
// With a custom base (tests, local mirror) it reads <base>/_index/<folder>.json instead.
func (s *indexStore) fetch(ctx context.Context, folder string) (*folderNames, error) {
	var u string
	if s.custom != "" {
		u = fmt.Sprintf("%s/_index/%s", s.custom, escapePathSegment(folder))
	} else {
		if s.apiLimit {
			return nil, fmt.Errorf("github_rate_limit")
		}
		u = fmt.Sprintf("%s/repos/libretro-thumbnails/%s/git/trees/master?recursive=1", githubAPIBase, strings.ReplaceAll(folder, " ", "_"))
	}
	rctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "AegisOS-Launcher/2.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		s.apiLimit = true
		return nil, fmt.Errorf("http_%d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http_%d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if s.custom != "" {
		var fn folderNames
		if err := json.Unmarshal(body, &fn); err != nil {
			return nil, err
		}
		fn.At, fn.Complete, fn.V = time.Now().Unix(), true, 2
		return &fn, nil
	}
	var tree struct {
		Truncated bool `json:"truncated"`
		Tree      []struct {
			Path string `json:"path"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(body, &tree); err != nil {
		return nil, err
	}
	fn := &folderNames{At: time.Now().Unix(), Complete: !tree.Truncated, V: 2}
	for _, t := range tree.Tree {
		switch {
		case strings.HasPrefix(t.Path, "Named_Boxarts/") && strings.HasSuffix(t.Path, ".png"):
			fn.Box = append(fn.Box, strings.TrimSuffix(t.Path[len("Named_Boxarts/"):], ".png"))
		case strings.HasPrefix(t.Path, "Named_Titles/") && strings.HasSuffix(t.Path, ".png"):
			fn.Title = append(fn.Title, strings.TrimSuffix(t.Path[len("Named_Titles/"):], ".png"))
		case strings.HasPrefix(t.Path, "Named_Snaps/") && strings.HasSuffix(t.Path, ".png"):
			fn.Snap = append(fn.Snap, strings.TrimSuffix(t.Path[len("Named_Snaps/"):], ".png"))
		}
	}
	if len(fn.Box) == 0 {
		return nil, fmt.Errorf("empty_index")
	}
	return fn, nil
}

var (
	embeddedOnce sync.Once
	embeddedAll  map[string]*folderNames
)

// embeddedFolder returns the snapshot of names shipped inside the binary (covers_index.json.gz), or nil.
func embeddedFolder(folder string) *folderNames {
	embeddedOnce.Do(func() {
		embeddedAll = map[string]*folderNames{}
		zr, err := gzip.NewReader(bytes.NewReader(embeddedIndexGz))
		if err != nil {
			return
		}
		_ = json.NewDecoder(zr).Decode(&embeddedAll)
	})
	return embeddedAll[folder]
}
