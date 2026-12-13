package apps

import (
	"aegis/internal/webui"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"aegis/internal/state"
)

// CreateCustomApp extracts favicon & title for rawURL, saves the icon PNG, and adds it to state.json.
// CustomAppOpts are the optional fields of a custom web app.
type CustomAppOpts struct {
	Kind         string // "" or "webapp" (default) | "youtube"
	Widevine720p bool
}

// faviconClient is the HTTP client CreateCustomApp uses for the icon lookup; nil means the default one. Tests set it.
var faviconClient *http.Client

// webKind maps a stored kind to the kind a web entry may carry: youtube or webapp.
func webKind(k string) string {
	if strings.EqualFold(strings.TrimSpace(k), "youtube") {
		return "youtube"
	}
	return "webapp"
}

func entryOpts(e ManifestAppEntry) CustomAppOpts {
	return CustomAppOpts{Kind: strings.TrimPrefix(webKind(e.Kind), "webapp"), Widevine720p: e.Widevine720p || templateWidevine(e.URL)}
}

// CreateCustomApp adds a web app. opts is optional (kind webapp|youtube, widevine_720p). Only https is accepted,
// except http to this machine or the local network. Errors: empty_url, invalid_url, url_requires_https, invalid_kind.
func CreateCustomApp(rawURL, rawName, rawColor, statePath string, opts ...CustomAppOpts) (state.CustomWebApp, state.State, error) {
	var o CustomAppOpts
	if len(opts) > 0 {
		o = opts[0]
	}
	kind := strings.ToLower(strings.TrimSpace(o.Kind))
	if kind != "" && kind != "webapp" && kind != "youtube" {
		return state.CustomWebApp{}, state.State{}, errors.New("invalid_kind")
	}
	if kind == "webapp" {
		kind = ""
	}
	if s := strings.ToLower(strings.TrimSpace(rawURL)); strings.Contains(s, "://") && !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		return state.CustomWebApp{}, state.State{}, errors.New("url_requires_https")
	}
	u, normURL, err := NormalizeWebURL(rawURL)
	if err != nil {
		return state.CustomWebApp{}, state.State{}, err
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isPrivateHost(u.Hostname())) {
		return state.CustomWebApp{}, state.State{}, errors.New("url_requires_https")
	}
	iconsDir := filepath.Join(state.DataDir(), "app_icons")
	if statePath != "" && state.DataDir() == "/mnt/sda1" {
		if _, serr := osStatDir(filepath.Dir(statePath)); serr == nil {
			iconsDir = filepath.Join(filepath.Dir(statePath), "app_icons")
		}
	}
	iconPath, pageTitle, _ := ExtractAndSaveFavicon(normURL, iconsDir, faviconClient)
	name := strings.TrimSpace(rawName)
	if name == "" {
		name = pageTitle
	}
	if name == "" {
		name = strings.TrimPrefix(u.Hostname(), "www.")
	}
	if len(name) > 22 {
		name = strings.TrimSpace(name[:22])
	}
	h := sha1.Sum([]byte(normURL))
	id := "web_" + hex.EncodeToString(h[:4])
	short := strings.ToUpper(strings.TrimPrefix(u.Hostname(), "www."))
	if len(short) > 3 {
		short = short[:3]
	}
	col := strings.TrimSpace(rawColor)
	if col == "" {
		col = "#E07A5F"
	}
	capp := state.CustomWebApp{
		ID:           id,
		Name:         name,
		Short:        short,
		Tag:          "Web App",
		ColorHex:     col,
		URL:          normURL,
		IconPath:     iconPath,
		Kind:         kind,
		Widevine720p: o.Widevine720p,
	}
	st := state.AddCustomApp(statePath, capp)
	return capp, st, nil
}

// RegisterRoutes exposes /apps studio + /api/apps/* management and playback routes on mux.
func (l *Launcher) RegisterRoutes(mux *http.ServeMux, onPreLaunch func(), getHDMI720p func() bool, statePaths ...string) {
	statePath := ""
	if len(statePaths) > 0 {
		statePath = statePaths[0]
	}

	mux.HandleFunc("/apps", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(appsStudioHTML))
	})

	mux.HandleFunc("/api/apps/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		list := DefaultCatalog()
		var st state.State
		if statePath != "" {
			list = Catalog(statePath)
			st = state.Load(statePath)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":           true,
			"apps":         list,
			"active":       l.Session(),
			"bg_streaming": st.BgStreaming,
			"bg_arcade":    st.BgArcade,
		})
	})

	mux.HandleFunc("/api/apps/custom", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		var req struct {
			URL          string `json:"url"`
			Name         string `json:"name"`
			Color        string `json:"color"`
			Kind         string `json:"kind"`
			Widevine720p bool   `json:"widevine_720p"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		capp, st, err := CreateCustomApp(req.URL, req.Name, req.Color, statePath, CustomAppOpts{Kind: req.Kind, Widevine720p: req.Widevine720p})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "apps": Catalog(statePath), "added": capp.ID, "icon_path": capp.IconPath, "state": st})
	})

	// R2 P1-08: is the Widevine module already in the profile? (read only; Aegis never ships it)
	mux.HandleFunc("/api/apps/widevine", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "widevine": CheckWidevine(l.ProfileDir)})
	})

	// R2 P1-10: shortcut to the user's own Jellyfin or Plex server.
	mux.HandleFunc("/api/apps/media_server", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		var req struct {
			Kind    string `json:"kind"`
			Address string `json:"address"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		capp, err := AddMediaServerApp(req.Kind, req.Address, statePath)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "apps": Catalog(statePath), "added": capp.ID})
	})

	mux.HandleFunc("/api/apps/install_native", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		var req struct {
			Package string `json:"package"`
			Name    string `json:"name"`
			Color   string `json:"color"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		// Over the network only package names are accepted; a path would let any device on the LAN register a program.
		res, err := InstallNativePackage(req.Package, req.Name, req.Color, statePath)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "apps": Catalog(statePath), "added": res.App.ID, "warning": res.Warning, "state": res.State})
	})

	mux.HandleFunc("/api/apps/import_manifest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		var req struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		rep, st, err := ImportManifestURLReport(req.URL, statePath, nil)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "added_count": rep.Added, "pending": rep.Pending, "pending_id": rep.PendingID, "failed": rep.Failed, "errors": rep.Errors, "apps": Catalog(statePath), "state": st})
	})

	mux.HandleFunc("/api/apps/pending", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pending": ListPending()})
	})

	mux.HandleFunc("/api/apps/pending/approve", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		rep, err := ApprovePending(r.URL.Query().Get("id"), statePath, nil)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "report": rep, "apps": Catalog(statePath), "pending": ListPending()})
	})

	mux.HandleFunc("/api/apps/export", func(w http.ResponseWriter, r *http.Request) {
		// Downloads a bundle. Passwords never travel over HTTP: wifi=names lists network names only.
		q := r.URL.Query()
		opts := ExportOptions{StatePath: statePath, Repo: BundleRepo, Name: q.Get("name")}
		flags := []string{}
		for _, k := range []string{"bios", "roms", "covers"} {
			if q.Get(k) == "1" {
				flags = append(flags, k)
			}
		}
		if q.Get("wifi") == "names" {
			flags = append(flags, "wifi_names")
		}
		opts = ParseExportFlags(strings.Join(flags, ","), opts, false)
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="aegis_bundle.zip"`)
		if _, err := ExportBundle(w, opts); err != nil {
			// Headers are already sent; the truncated zip makes the failure visible to the downloader.
			return
		}
	})

	mux.HandleFunc("/api/apps/config/undo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		if err := UndoBundleConfig(statePath); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": state.Load(statePath)})
	})

	mux.HandleFunc("/api/apps/pending/reject", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		if err := RejectPending(r.URL.Query().Get("id")); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "pending": ListPending()})
	})

	mux.HandleFunc("/api/apps/custom/delete", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		state.RemoveCustomApp(statePath, req.ID)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "apps": Catalog(statePath)})
	})

	mux.HandleFunc("/api/apps/reorder", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		var req struct {
			Order []string `json:"order"`
			ID    string   `json:"id"`
			Delta int      `json:"delta"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		order := req.Order
		if len(order) == 0 && req.ID != "" && req.Delta != 0 {
			cur := Catalog(statePath)
			for _, a := range cur {
				order = append(order, a.ID)
			}
			for i, oid := range order {
				if oid == req.ID {
					j := i + req.Delta
					if j >= 0 && j < len(order) {
						order[i], order[j] = order[j], order[i]
					}
					break
				}
			}
		}
		state.SaveAppOrder(statePath, order)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "apps": Catalog(statePath)})
	})

	mux.HandleFunc("/api/apps/wallpaper", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = r.ParseMultipartForm(16 << 20)
		mode := r.FormValue("mode")
		if mode != "arcade" {
			mode = "streaming"
		}
		if r.FormValue("reset") == "1" {
			st := state.SetWallpapers(statePath, "", "", mode == "streaming", mode == "arcade")
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "state": st})
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "file_required"})
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(file, 16<<20))
		_ = file.Close()
		outPath := filepath.Join(state.DataDir(), "wallpapers", "bg_"+mode+".png")
		if err := SaveWallpaperPNG(raw, outPath); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var st state.State
		if mode == "arcade" {
			st = state.SetWallpapers(statePath, "", outPath, false, false)
		} else {
			st = state.SetWallpapers(statePath, outPath, "", false, false)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "path": outPath, "state": st})
	})

	mux.HandleFunc("/api/apps/launch", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if onPreLaunch != nil {
			onPreLaunch()
		}
		id := r.URL.Query().Get("id")
		u := r.URL.Query().Get("url")
		hdmi720 := getHDMI720p != nil && getHDMI720p()
		app, err := l.LaunchAppWithState(id, u, statePath, hdmi720)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "app": app, "active": l.Session()})
	})
	mux.HandleFunc("/api/apps/play_youtube", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if onPreLaunch != nil {
			onPreLaunch()
		}
		u := r.URL.Query().Get("url")
		if err := l.PlayVideoURL(u, "YouTube Video"); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "active": l.Session()})
	})
	mux.HandleFunc("/api/apps/stop", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		stopped := l.Stop()
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "stopped": stopped})
	})
}

func osStatDir(p string) (string, error) {
	return p, nil
}

const appsStudioHTML = `<!doctype html><html><head><meta charset='utf-8'>
<meta name='viewport' content='width=device-width,initial-scale=1'>
<title>Personalizar Aegis OS</title>
<style>` + webui.Root + `
body{background:var(--bg);color:var(--text);font-family:sans-serif;margin:0;padding:18px}
.wrap{max-width:560px;margin:0 auto}
.card{background:var(--surface);border:1px solid var(--border);border-radius:14px;padding:16px;margin-bottom:14px}
h2,h3{margin:0 0 10px 0}.muted{color:var(--muted);font-size:13px}
input,select{width:100%;box-sizing:border-box;padding:10px;border-radius:8px;border:1px solid var(--border);background:var(--bg);color:var(--text);margin:6px 0}
button{background:var(--accent);color:var(--on-accent);border:0;border-radius:8px;padding:8px 12px;font-weight:700;cursor:pointer;margin-right:4px}
button.sec{background:var(--surface);color:var(--text);border:1px solid var(--border)}
button.del{background:var(--surface);color:var(--err);border:1px solid var(--err)}
.row{display:flex;justify-content:space-between;align-items:center;padding:8px 0;border-bottom:1px solid var(--border);gap:8px}
.row:last-child{border-bottom:0}
</style></head><body><div class='wrap'>
<div class='card'><h2>Instalador Universal de Apps y Personalizacion</h2>
<p class='muted'>Instala cualquier Web App (con auto-favicon), paquete Tiny Core (.tcz), AppImage o catalogo JSON.</p></div>
<div class='card'><h3>1. Agregar Web App por URL</h3>
<input id='wurl' placeholder='https://ejemplo.com'>
<input id='wname' placeholder='Nombre opcional (ej. Twitch)'>
<button onclick='addApp()'>Agregar y extraer icono</button><div id='add_msg' class='muted'></div></div>
<div class='card' id='pend_card' style='display:none'><h3>Instalaciones pendientes</h3>
<p class='muted'>Estas apps o ajustes vienen de un USB o de un enlace. No se instalan hasta que los aceptes.</p><div id='pend_list'></div></div>
<div class='card'><h3>Exportar paquete</h3>
<p class='muted'>Guarda tus apps, ajustes y fondos en un archivo para llevarlos a otro equipo. Las claves de Wi-Fi no se incluyen.</p>
<label><input type='checkbox' id='ex_bios'> BIOS</label> <label><input type='checkbox' id='ex_roms'> ROMs (puede pesar mucho)</label>
<label><input type='checkbox' id='ex_covers'> Caratulas</label> <label><input type='checkbox' id='ex_wifi'> Nombres de redes Wi-Fi</label><br>
<button onclick='exportBundle()'>Descargar paquete</button></div>
<div class='card'><h3>Ajustes de un paquete</h3>
<p class='muted'>Si un paquete cambio el tema, el tamano, el cursor o el orden de apps, puedes volver a los valores de antes.</p>
<button class='sec' onclick='undoCfg()'>Deshacer ajustes del ultimo paquete</button><div id='undo_msg' class='muted'></div></div>
<div class='card'><h3>Ordenar Apps en Pantalla</h3><div id='apps_list'></div></div>
<div class='card'><h3>Fondo de Pantalla (1280x720 PNG/JPG)</h3>
<select id='bgmode'><option value='streaming'>Fondo Streaming</option><option value='arcade'>Fondo Arcade</option></select>
<input id='bgfile' type='file' accept='image/png,image/jpeg'>
<button onclick='uploadBg()'>Aplicar fondo</button><button class='sec' onclick='resetBg()'>Restaurar defecto</button></div>
<a href='/' style='color:var(--accent);text-decoration:none'>&lt; Volver al Control Remoto</a>
</div><script>
function esc(s){return String(s==null?"":s).split("&").join("&amp;").split("<").join("&lt;").split(">").join("&gt;").split('"').join("&quot;").split("'").join("&#39;");}
function exportBundle(){
  const on=id=>document.getElementById(id).checked?'1':'0';
  window.location='/api/apps/export?bios='+on('ex_bios')+'&roms='+on('ex_roms')+'&covers='+on('ex_covers')+(on('ex_wifi')==='1'?'&wifi=names':'');
}
async function undoCfg(){
  const r=await fetch('/api/apps/config/undo',{method:'POST'}); const d=await r.json();
  document.getElementById('undo_msg').textContent=d.ok?'Ajustes restaurados.':(d.error==='no_backup'?'No hay ajustes guardados para deshacer.':'Error: '+d.error);
}
async function loadPending(){
  let r=await fetch('/api/apps/pending'); let d=await r.json(); let list=d.pending||[];
  document.getElementById('pend_card').style.display=list.length?'block':'none';
  document.getElementById('pend_list').innerHTML=list.map(p=>{
    let apps=(p.apps||[]).map(a=>'<li>'+esc(a.name)+' <small class=muted>('+(a.kind==='native'?'programa nativo':'web')+': '+esc(a.target)+')</small></li>').join('');
    let cfg=(p.config_keys&&p.config_keys.length)?'<div class=muted>Cambia: '+esc(p.config_keys.join(', '))+'</div>':'';
    if(p.config_ignored&&p.config_ignored.length){cfg+='<div class=muted>Se ignorara (valor no valido): '+esc(p.config_ignored.join(' | '))+'</div>';}
    return '<div class=row style="display:block"><b>'+esc(p.bundle_name)+'</b> <small class=muted>'+esc(p.source)+'</small><ul>'+apps+'</ul>'+cfg+
      '<button data-pid="'+esc(p.id)+'" data-act="ok">Aceptar</button><button class=del data-pid="'+esc(p.id)+'" data-act="no">Rechazar</button></div>';
  }).join('');
}
document.addEventListener('click',async ev=>{
  const b=ev.target.closest('button[data-pid]'); if(!b)return;
  const url='/api/apps/pending/'+(b.dataset.act==='ok'?'approve':'reject')+'?id='+encodeURIComponent(b.dataset.pid);
  const r=await fetch(url,{method:'POST'}); const d=await r.json();
  if(d.ok&&d.report&&d.report.failed){alert('Se instalo con fallas: '+(d.report.errors||[]).join(' | '));}
  else if(!d.ok){alert('Error: '+d.error);}
  load(); loadPending();
});
async function load(){
  loadPending();
  let r=await fetch('/api/apps/status'); let d=await r.json();
  document.getElementById('apps_list').innerHTML=(d.apps||[]).map(a=>'<div class=row><span><b>'+a.name+'</b> <small class=muted>'+a.tag+'</small></span><span><button class=sec onclick="mv(\''+a.id+'\',-1)">Subir</button><button class=sec onclick="mv(\''+a.id+'\',1)">Bajar</button>'+(a.custom?'<button class=del onclick="rm(\''+a.id+'\')">Quitar</button>':'')+'</span></div>').join('');
}
async function addApp(){
  document.getElementById('add_msg').textContent='Extrayendo favicon...';
  let r=await fetch('/api/apps/custom',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({url:document.getElementById('wurl').value,name:document.getElementById('wname').value})});
  let d=await r.json(); document.getElementById('add_msg').textContent=d.ok?'Agregada con exito':'Error: '+d.error; load();
}
async function mv(id,delta){await fetch('/api/apps/reorder',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id,delta})}); load();}
async function rm(id){await fetch('/api/apps/custom/delete',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id})}); load();}
async function uploadBg(){
  let f=document.getElementById('bgfile').files[0]; if(!f)return;
  let fd=new FormData(); fd.append('mode',document.getElementById('bgmode').value); fd.append('file',f);
  await fetch('/api/apps/wallpaper',{method:'POST',body:fd}); alert('Fondo actualizado en TV');
}
async function resetBg(){
  let fd=new FormData(); fd.append('mode',document.getElementById('bgmode').value); fd.append('reset','1');
  await fetch('/api/apps/wallpaper',{method:'POST',body:fd}); alert('Fondo restaurado');
}
load();
</script></body></html>`
