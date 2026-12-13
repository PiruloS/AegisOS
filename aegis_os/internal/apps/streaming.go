package apps

import (
	"errors"
	"net/url"
	"strings"

	"aegis/internal/state"
)

// StreamingTemplates returns the seven streaming apps the old bundle carried. They are templates: nothing is
// installed until AddStreamingApps (the "Agregar apps de streaming" button) or a bundle uses them.
// Widevine720p is true where the site only plays Widevine L3 at 720p (Netflix, Disney+, Max, Prime Video).
// YouTube is kind "youtube" (TV user-agent). Colors are the brand colors of the old bundle.
func StreamingTemplates() []ManifestAppEntry {
	return []ManifestAppEntry{
		{ID: "stream_youtube", Name: "YouTube", Kind: "youtube", URL: "https://www.youtube.com/tv", Color: "#FF0000"},
		{ID: "stream_netflix", Name: "Netflix", Kind: "webapp", URL: "https://www.netflix.com", Color: "#E50914", Widevine720p: true},
		{ID: "stream_disney", Name: "Disney+", Kind: "webapp", URL: "https://www.disneyplus.com", Color: "#113CCF", Widevine720p: true},
		{ID: "stream_max", Name: "Max", Kind: "webapp", URL: "https://play.max.com", Color: "#002BE7", Widevine720p: true},
		{ID: "stream_prime", Name: "Prime Video", Kind: "webapp", URL: "https://www.primevideo.com", Color: "#00A8E1", Widevine720p: true},
		{ID: "stream_crunchyroll", Name: "Crunchyroll", Kind: "webapp", URL: "https://www.crunchyroll.com", Color: "#F47521"},
		{ID: "stream_pluto", Name: "Pluto TV", Kind: "webapp", URL: "https://pluto.tv", Color: "#FFD400"},
		// R2 (P1-10). R3 (B-4): Widevine720p is true only for Netflix, Disney+, Max and Prime Video (known L3 720p cap). Spotify, Apple TV+ and Paramount+ stay false until a real-TV test says otherwise.
		{ID: "stream_twitch", Name: "Twitch", Kind: "webapp", URL: "https://www.twitch.tv", Color: "#9146FF"},
		{ID: "stream_spotify", Name: "Spotify", Kind: "webapp", URL: "https://open.spotify.com", Color: "#1DB954"},
		{ID: "stream_ytmusic", Name: "YouTube Music", Kind: "webapp", URL: "https://music.youtube.com", Color: "#FF0033"},
		{ID: "stream_kick", Name: "Kick", Kind: "webapp", URL: "https://kick.com", Color: "#53FC18"},
		{ID: "stream_appletv", Name: "Apple TV+", Kind: "webapp", URL: "https://tv.apple.com", Color: "#1D1D1F"},
		{ID: "stream_paramount", Name: "Paramount+", Kind: "webapp", URL: "https://www.paramountplus.com", Color: "#0064FF"},
		{ID: "stream_stremio", Name: "Stremio", Kind: "webapp", URL: "https://web.stremio.com", Color: "#7B5BF5"},
	}
}

// AddMediaServerApp adds a shortcut to the user's own Jellyfin or Plex server. kind is "jellyfin" or "plex";
// address is what the user typed (192.168.1.20, nas.local:8096 or a full URL). Only https or a local-network
// address is accepted (CreateCustomApp enforces it). Errors: invalid_kind, empty_url and CreateCustomApp's errors.
func AddMediaServerApp(kind, address, statePath string) (state.CustomWebApp, error) {
	addr := strings.TrimSpace(address)
	if addr == "" {
		return state.CustomWebApp{}, errors.New("empty_url")
	}
	var name, color, port, path string
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "jellyfin":
		name, color, port = "Jellyfin", "#00A4DC", "8096"
	case "plex":
		name, color, port, path = "Plex", "#E5A00D", "32400", "/web"
	default:
		return state.CustomWebApp{}, errors.New("invalid_kind")
	}
	if !strings.Contains(addr, "://") {
		host := addr
		if !strings.Contains(strings.TrimSuffix(host, "/"), ":") {
			host = strings.TrimSuffix(host, "/") + ":" + port
		}
		addr = "http://" + host
	}
	if u, err := url.Parse(addr); err == nil && (u.Path == "" || u.Path == "/") {
		addr = strings.TrimSuffix(addr, "/") + path
	}
	capp, _, err := CreateCustomApp(addr, name, color, statePath)
	return capp, err
}

// AddStreamingApps installs the seven streaming templates into state.json without any network access.
// Apps already present (same id or same URL) are left alone. It returns the ids it added.
func AddStreamingApps(statePath string) ([]string, state.State) {
	st := state.Load(statePath)
	have := map[string]bool{}
	for _, c := range st.CustomApps {
		have[strings.ToLower(c.ID)] = true
		have[strings.ToLower(strings.TrimRight(c.URL, "/"))] = true
	}
	var added []string
	for _, t := range StreamingTemplates() {
		if have[t.ID] || have[strings.ToLower(t.URL)] {
			continue
		}
		kind := ""
		if t.Kind == "youtube" {
			kind = "youtube"
		}
		st = state.AddCustomApp(statePath, state.CustomWebApp{
			ID: t.ID, Name: t.Name, Tag: "Streaming", ColorHex: t.Color, URL: t.URL,
			Kind: kind, Widevine720p: t.Widevine720p,
		})
		added = append(added, t.ID)
	}
	return added, st
}

// templateWidevine tells whether rawURL belongs to one of the streaming templates that needs 720p. The old bundle
// had no widevine_720p field, so an old entry for Netflix, Disney+, Max or Prime Video gets it from here.
func templateWidevine(rawURL string) bool {
	u, _, err := NormalizeWebURL(rawURL)
	if err != nil {
		return false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	for _, t := range StreamingTemplates() {
		if !t.Widevine720p {
			continue
		}
		tu, _, terr := NormalizeWebURL(t.URL)
		if terr != nil {
			continue
		}
		th := strings.TrimPrefix(strings.ToLower(tu.Hostname()), "www.")
		// Same site or one of its subdomains (play.max.com is a subdomain of max.com).
		if host == th || strings.HasSuffix(host, "."+th) || strings.HasSuffix(th, "."+host) {
			return true
		}
	}
	return false
}
