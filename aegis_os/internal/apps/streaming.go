package apps

import (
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
	}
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
