package apps

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	linkTagRe  = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	attrHrefRe = regexp.MustCompile(`(?is)href\s*=\s*["']([^"']+)["']`)
	attrRelRe  = regexp.MustCompile(`(?is)rel\s*=\s*["']([^"']+)["']`)
	titleTagRe = regexp.MustCompile(`(?is)<title[^>]*>([^<]+)</title>`)
)

// BraveExtensionsPolicy enforces ad/cookie extensions and suppresses telemetry, P3A infobars, and desktop prompts.
const BraveExtensionsPolicy = `{
  "ExtensionInstallForcelist": [
    "cjpalhdlnbpafiamejdnhcphjbkeiagm;https://clients2.google.com/service/update2/crx",
    "mnjggcdmjocbbbhaepdhchncahnbgone;https://clients2.google.com/service/update2/crx",
    "mdjildafknihdffpkfmmpnpoiajfjnjd;https://clients2.google.com/service/update2/crx"
  ],
  "BraveP3AEnabled": false,
  "BraveStatsPingEnabled": false,
  "BraveRewardsDisabled": true,
  "BraveWalletDisabled": true,
  "BraveVPNDisabled": true,
  "BraveNewsDisabled": true,
  "BraveAIChatEnabled": false,
  "ClipboardAllowedForUrls": [],
  "AudioCaptureAllowedUrls": [],
  "VideoCaptureAllowed": false,
  "MetricsReportingEnabled": false,
  "DefaultBrowserSettingEnabled": false,
  "PasswordManagerEnabled": false,
  "AutofillAddressEnabled": false,
  "AutofillCreditCardEnabled": false,
  "TranslateEnabled": false,
  "PromotionalTabsEnabled": false
}
`

// BravePolicyFor returns the policy with the clipboard open ONLY for the origin of the app that is being launched
// (review 0.9.0 M-1: it used to be every http and https site). An empty or odd URL leaves the clipboard closed.
func BravePolicyFor(appURL string) string { return bravePolicy(appURL, true) }

// bravePolicy builds the policy. allowMic false keeps the microphone on "ask" (the open "browser" app can go to any site).
func bravePolicy(appURL string, allowMic bool) string {
	list := "[]"
	if u, err := url.Parse(strings.TrimSpace(appURL)); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		if b, err := json.Marshal([]string{u.Scheme + "://" + u.Host}); err == nil {
			list = string(b)
		}
	}
	p := strings.Replace(BraveExtensionsPolicy, `"ClipboardAllowedForUrls": []`, `"ClipboardAllowedForUrls": `+list, 1)
	// 0.9.1: the microphone is allowed without a prompt only for this same origin; the camera is never allowed.
	if !allowMic {
		return p
	}
	return strings.Replace(p, `"AudioCaptureAllowedUrls": []`, `"AudioCaptureAllowedUrls": `+list, 1)
}

// EnsureBravePolicies writes managed extension policies when /etc/brave/policies/managed is writable.
// appURL is the app being launched (clipboard origin); "" keeps the clipboard closed.
func EnsureBravePolicies(appURL string) { EnsureBravePoliciesFor(appURL, true) }

// EnsureBravePoliciesFor is the same; allowMic false leaves the microphone prompt for sites the user opens freely.
func EnsureBravePoliciesFor(appURL string, allowMic bool) {
	dir := "/etc/brave/policies/managed"
	if err := os.MkdirAll(dir, 0o755); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "aegis_extensions.json"), []byte(bravePolicy(appURL, allowMic)), 0o644)
	}
}

// NormalizeWebURL adds a scheme when there is none (http:// for local-network addresses such as localhost:3000 or
// 192.168.1.5:8080, https:// for everything else) and returns the parsed URL.
func NormalizeWebURL(raw string) (*url.URL, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, "", fmt.Errorf("empty_url")
	}
	if !strings.HasPrefix(strings.ToLower(s), "http://") && !strings.HasPrefix(strings.ToLower(s), "https://") {
		s = guessScheme(s) + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return nil, "", fmt.Errorf("invalid_url")
	}
	return u, u.String(), nil
}

// ExtractAndSaveFavicon discovers a site's icon & title, converts PNG/JPEG/ICO to 96x96 PNG, and writes to iconsDir.
func ExtractAndSaveFavicon(rawURL, iconsDir string, client *http.Client) (iconPath, pageTitle string, err error) {
	u, fullURL, err := NormalizeWebURL(rawURL)
	if err != nil {
		return "", "", err
	}
	if client == nil {
		client = newFetchClient(8 * time.Second)
	}

	var iconCandidates []string
	req, _ := http.NewRequest(http.MethodGet, fullURL, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36")
	if resp, derr := client.Do(req); derr == nil {
		rawHTML, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		resp.Body.Close()
		htmlStr := string(rawHTML)
		if tm := titleTagRe.FindStringSubmatch(htmlStr); len(tm) > 1 {
			pageTitle = strings.TrimSpace(tm[1])
		}
		var apple, std []string
		for _, tag := range linkTagRe.FindAllString(htmlStr, 40) {
			relM := attrRelRe.FindStringSubmatch(tag)
			hrefM := attrHrefRe.FindStringSubmatch(tag)
			if len(relM) < 2 || len(hrefM) < 2 {
				continue
			}
			rel := strings.ToLower(relM[1])
			href := strings.TrimSpace(hrefM[1])
			if href == "" || strings.HasPrefix(href, "data:") {
				continue
			}
			refU, perr := u.Parse(href)
			if perr != nil {
				continue
			}
			if strings.Contains(rel, "apple-touch-icon") {
				apple = append(apple, refU.String())
			} else if strings.Contains(rel, "icon") {
				std = append(std, refU.String())
			}
		}
		iconCandidates = append(iconCandidates, apple...)
		iconCandidates = append(iconCandidates, std...)
	}
	iconCandidates = append(iconCandidates, fmt.Sprintf("%s://%s/favicon.ico", u.Scheme, u.Host))

	if err := os.MkdirAll(iconsDir, 0o755); err != nil {
		return "", pageTitle, err
	}
	h := sha1.Sum([]byte(fullURL))
	outPath := filepath.Join(iconsDir, "app_"+hex.EncodeToString(h[:8])+".png")

	for _, cand := range iconCandidates {
		ireq, _ := http.NewRequest(http.MethodGet, cand, nil)
		ireq.Header.Set("User-Agent", "Mozilla/5.0 Chrome/131.0.0.0")
		resp, derr := client.Do(ireq)
		if derr != nil {
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(raw) < 16 {
			continue
		}
		img, derr := decodeIconBytes(raw)
		if derr != nil {
			continue
		}
		scaled := resizeNearest(img, 96, 96)
		tmp := outPath + ".tmp"
		f, ferr := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if ferr != nil {
			return "", pageTitle, ferr
		}
		perr := png.Encode(f, scaled)
		if cerr := f.Close(); perr == nil {
			perr = cerr
		}
		if perr != nil {
			_ = os.Remove(tmp)
			continue
		}
		if rerr := os.Rename(tmp, outPath); rerr != nil {
			_ = os.Remove(tmp)
			return "", pageTitle, rerr
		}
		return outPath, pageTitle, nil
	}
	return "", pageTitle, fmt.Errorf("favicon_not_found")
}

// SaveWallpaperPNG converts arbitrary uploaded/downloaded PNG/JPEG to a 1280x720 dark-toned PNG wallpaper.
func SaveWallpaperPNG(raw []byte, outPath string) error {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	scaled := resizeNearest(img, 1280, 720)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	tmp := outPath + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	encErr := png.Encode(f, scaled)
	if cerr := f.Close(); encErr == nil {
		encErr = cerr
	}
	if encErr != nil {
		_ = os.Remove(tmp)
		return encErr
	}
	return os.Rename(tmp, outPath)
}

func decodeIconBytes(raw []byte) (image.Image, error) {
	if len(raw) >= 6 && raw[0] == 0 && raw[1] == 0 && binary.LittleEndian.Uint16(raw[2:4]) == 1 {
		if img, err := decodeICO(raw); err == nil {
			return img, nil
		}
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}

func decodeICO(raw []byte) (image.Image, error) {
	count := int(binary.LittleEndian.Uint16(raw[4:6]))
	if count <= 0 || len(raw) < 6+count*16 {
		return nil, fmt.Errorf("bad_ico")
	}
	bestIdx := -1
	bestW := -1
	for i := 0; i < count; i++ {
		off := 6 + i*16
		w := int(raw[off])
		if w == 0 {
			w = 256
		}
		sz := int(binary.LittleEndian.Uint32(raw[off+8 : off+12]))
		imgOff := int(binary.LittleEndian.Uint32(raw[off+12 : off+16]))
		if imgOff+sz <= len(raw) && sz > 16 && w > bestW {
			bestW = w
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return nil, fmt.Errorf("no_ico_frame")
	}
	off := 6 + bestIdx*16
	sz := int(binary.LittleEndian.Uint32(raw[off+8 : off+12]))
	imgOff := int(binary.LittleEndian.Uint32(raw[off+12 : off+16]))
	frame := raw[imgOff : imgOff+sz]
	if bytes.HasPrefix(frame, []byte{0x89, 'P', 'N', 'G'}) {
		return png.Decode(bytes.NewReader(frame))
	}
	// Embedded 32bpp DIB BMP inside ICO
	if len(frame) < 40 {
		return nil, fmt.Errorf("short_dib")
	}
	hdrSz := int(binary.LittleEndian.Uint32(frame[0:4]))
	w := int(int32(binary.LittleEndian.Uint32(frame[4:8])))
	hFull := int(int32(binary.LittleEndian.Uint32(frame[8:12])))
	bpp := int(binary.LittleEndian.Uint16(frame[14:16]))
	h := hFull / 2
	if w <= 0 || h <= 0 || bpp != 32 || len(frame) < hdrSz+w*h*4 {
		return nil, fmt.Errorf("unsupported_ico_dib")
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	pix := frame[hdrSz:]
	for y := 0; y < h; y++ {
		srcY := h - 1 - y
		for x := 0; x < w; x++ {
			p := (srcY*w + x) * 4
			out.SetRGBA(x, y, color.RGBA{R: pix[p+2], G: pix[p+1], B: pix[p], A: pix[p+3]})
		}
	}
	return out, nil
}

func resizeNearest(src image.Image, dstW, dstH int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy := b.Min.Y + (y*sh)/dstH
		for x := 0; x < dstW; x++ {
			sx := b.Min.X + (x*sw)/dstW
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}
