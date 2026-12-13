// Package webui holds the one colour palette shared by every web page of Aegis OS (0.8.7).
// Pages put Root inside their <style> block and use only var(--name); no loose hex colours.
// The same tokens are documented in docs/bigupdate/paleta_087.md for the TV and the phone app.
package webui

// Root is the single :root block. Dark is the default; a light variant follows prefers-color-scheme.
// It must stay free of the percent sign: some pages go through fmt.Sprintf.
const Root = `:root{color-scheme:dark light;--bg:#12141A;--surface:#1A1E26;--border:#2A303B;--text:#F2F0EB;--muted:#A8ADB8;--accent:#E07A5F;--on-accent:#12141A;--ok:#6BBF8A;--warn:#E3B341;--err:#D96C6C;--info:#6CA6D9}
@media (prefers-color-scheme:light){:root{--bg:#F6F3EE;--surface:#FFFFFF;--border:#D6D0C6;--text:#1F2229;--muted:#575C66;--accent:#B5452B;--on-accent:#FFFFFF;--ok:#2B7A4B;--warn:#8A5F00;--err:#B03333;--info:#245F99}}
button,.btn,.pill,select,input[type=text],input[type=password],input[type=number],input[type=file],input[type=color],input:not([type]){min-height:48px}
.btn{display:flex;align-items:center;justify-content:center}
.pill{display:inline-flex;align-items:center}
#tv .pill{min-height:0}
input[type=range]{min-height:48px}
input[type=checkbox]{width:24px;height:24px;margin:12px}
a:not(.btn){display:inline-flex;align-items:center;min-height:48px}
:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
`

// Palette lists every colour a page may contain (dark first, then the light variant).
var Palette = map[string]string{
	"bg": "#12141A", "surface": "#1A1E26", "border": "#2A303B", "text": "#F2F0EB", "muted": "#A8ADB8",
	"accent": "#E07A5F", "on-accent": "#12141A", "ok": "#6BBF8A", "warn": "#E3B341", "err": "#D96C6C", "info": "#6CA6D9",
	"light-bg": "#F6F3EE", "light-surface": "#FFFFFF", "light-border": "#D6D0C6", "light-text": "#1F2229",
	"light-muted": "#575C66", "light-accent": "#B5452B", "light-on-accent": "#FFFFFF", "light-ok": "#2B7A4B",
	"light-warn": "#8A5F00", "light-err": "#B03333", "light-info": "#245F99",
}
