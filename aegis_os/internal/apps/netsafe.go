package apps

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

// isPrivateIP is true for loopback, private (RFC 1918 / ULA), link-local and unspecified addresses.
func isPrivateIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified()
}

// isPrivateHost reports whether host names this machine or the local network: localhost, a private IP,
// a single-label name, or a .local/.lan/.home/.internal name. It does not resolve DNS.
func isPrivateHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if h == "" {
		return false
	}
	if h == "localhost" {
		return true
	}
	for _, suffix := range []string{".local", ".lan", ".home", ".internal", ".localdomain"} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	if ip := net.ParseIP(h); ip != nil {
		return isPrivateIP(ip)
	}
	return !strings.Contains(h, ".")
}

// resolvesToPrivate reports whether any address of host is private. A failed lookup counts as not private.
func resolvesToPrivate(host string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if isPrivateIP(a.IP) {
			return true
		}
	}
	return false
}

// safeRedirect stops a public site from bouncing the device to an address on the local network, and caps the hops.
// A request that started on a private host (a user's own server) may redirect anywhere.
func safeRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too_many_redirects")
	}
	if isPrivateHost(via[0].URL.Hostname()) {
		return nil
	}
	target := req.URL.Hostname()
	if isPrivateHost(target) || resolvesToPrivate(target) {
		return errors.New("redirect_to_private_network")
	}
	return nil
}

// newFetchClient returns the HTTP client used to read favicons and manifests.
func newFetchClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: safeRedirect}
}

// guessScheme picks http:// for local-network targets (localhost:3000, 192.168.1.5:8080, mediabox.local)
// and https:// for everything else. raw must not carry a scheme yet.
func guessScheme(raw string) string {
	host := raw
	if i := strings.IndexAny(host, "/?#"); i >= 0 {
		host = host[:i]
	}
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if strings.HasPrefix(host, "[") {
		if end := strings.Index(host, "]"); end > 0 {
			host = host[1:end]
		}
	} else if i := strings.LastIndex(host, ":"); i >= 0 && strings.Count(host, ":") == 1 {
		host = host[:i]
	}
	if isPrivateHost(host) {
		return "http://"
	}
	return "https://"
}
