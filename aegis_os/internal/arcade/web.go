package arcade

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// WebManager serves the /arcade browser UI and /api/arcade/* endpoints on port 8765.
type WebManager struct {
	Repo       *Repository
	Launcher   *Launcher
	ScrapeBase string
	StatePath  string
	StatusMeta func() (ip string, pin string)

	scraping         atomic.Bool
	mu               sync.Mutex
	scrapeProgress   ScrapeProgress
}

// NewWebManager creates a WebManager wired to repo and optional launcher.
func NewWebManager(repo *Repository, launcher *Launcher, statusMeta func() (string, string)) *WebManager {
	return &WebManager{
		Repo:       repo,
		Launcher:   launcher,
		StatusMeta: statusMeta,
	}
}

// RegisterRoutes attaches all arcade routes to mux.
func (wm *WebManager) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/arcade", wm.handleArcadeHTML)
	mux.HandleFunc("/api/arcade/status", wm.handleStatus)
	mux.HandleFunc("/api/arcade/upload", wm.handleUpload)
	mux.HandleFunc("/api/arcade/delete", wm.handleDelete)
	mux.HandleFunc("/api/arcade/scrape", wm.handleScrape)
	mux.HandleFunc("/api/arcade/usb_import", wm.handleUSBImport)
	mux.HandleFunc("/api/arcade/refresh", wm.handleRefresh)
	mux.HandleFunc("/api/arcade/launch", wm.handleLaunch)
	mux.HandleFunc("/api/arcade/stop", wm.handleStop)
	mux.HandleFunc("/api/arcade/volumes", wm.handleVolumes)
	mux.HandleFunc("/api/arcade/browse", wm.handleBrowse)
	mux.HandleFunc("/api/arcade/smart_import", wm.handleSmartImport)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (wm *WebManager) handleStatus(w http.ResponseWriter, r *http.Request) {
	games := wm.Repo.ScanGames()
	counts := make(map[string]int)
	for _, g := range games {
		counts[g.SystemKey]++
	}
	type sysRow struct {
		Key          string `json:"key"`
		Label        string `json:"label"`
		Count        int    `json:"count"`
		RequiredBios string `json:"requiredBios"`
		BiosOK       bool   `json:"biosOk"`
	}
	systems := make([]sysRow, 0, len(SystemsOrder))
	for _, s := range SystemsOrder {
		biosOK := s.RequiredBios == "" || wm.Repo.IsBiosPresent(s.RequiredBios, "")
		systems = append(systems, sysRow{
			Key:          s.Key,
			Label:        s.Label,
			Count:        counts[s.Key],
			RequiredBios: s.RequiredBios,
			BiosOK:       biosOK,
		})
	}
	ip, pin := "127.0.0.1", "----"
	if wm.StatusMeta != nil {
		ip, pin = wm.StatusMeta()
	}
	wm.mu.Lock()
	prog := wm.scrapeProgress
	wm.mu.Unlock()

	var sess SessionInfo
	if wm.Launcher != nil {
		sess = wm.Launcher.Session()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"ip":               ip,
		"pin":              pin,
		"scraping":         wm.scraping.Load(),
		"scrapeDone":       prog.Done,
		"scrapeTotal":      prog.Total,
		"scrapeDownloaded": prog.Downloaded,
		"scrapeCurrent":    prog.Current,
		"usb":              CachedScanUSB(5 * time.Second),
		"session":          sess,
		"bios": map[string]bool{
			"neogeo": wm.Repo.IsBiosPresent("neogeo.zip", ""),
			"ps1":    wm.Repo.IsBiosPresent("scph5501.bin", "") || wm.Repo.IsBiosPresent("scph1001.bin", ""),
			"pcecd":  wm.Repo.IsBiosPresent("syscard3.pce", ""),
		},
		"biosGaps": BiosGaps(wm.Repo, counts),
		"systems":  systems,
		"games":    games,
	})
}

func (wm *WebManager) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	rawName := r.Header.Get("X-Filename")
	if dec, err := url.PathUnescape(rawName); err == nil && dec != "" {
		rawName = dec
	}
	target := r.URL.Query().Get("target")
	system := r.URL.Query().Get("system")
	if system == "auto" && target != "bios" {
		// The phone app sends a file without a console: detect it, or ask for the console.
		saved, sys, n, err := wm.Repo.SaveUploadAuto(rawName, r.Body)
		if errors.Is(err, ErrNeedSystem) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"ok": false, "error": "need_system"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "file": saved, "system": sys, "bytes": n})
		return
	}
	saved, bytesWritten, err := wm.Repo.SaveUpload(target, system, rawName, r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "file": saved, "bytes": bytesWritten})
}

func (wm *WebManager) handleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	q := r.URL.Query()
	ok := wm.Repo.DeleteRom(q.Get("system"), q.Get("file"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok})
}

func (wm *WebManager) handleScrape(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	if wm.scraping.CompareAndSwap(false, true) {
		base := r.URL.Query().Get("base")
		if base == "" {
			base = wm.ScrapeBase
		}
		wm.mu.Lock()
		wm.scrapeProgress = ScrapeProgress{Current: "Iniciando..."}
		wm.mu.Unlock()
		go func(scrapeURL string) {
			defer wm.scraping.Store(false)
			dl := RunScraper(wm.Repo, scrapeURL, nil, func(p ScrapeProgress) {
				wm.mu.Lock()
				wm.scrapeProgress = p
				wm.mu.Unlock()
			})
			wm.mu.Lock()
			wm.scrapeProgress.Downloaded = dl
			wm.mu.Unlock()
		}(base)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "started": true})
}

func (wm *WebManager) handleUSBImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	rep := ImportFromUSBReport(wm.Repo, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "copied": rep.Copied, "failed": rep.Failed, "errors": rep.Errors, "warnings": rep.Warnings})
}

func (wm *WebManager) handleRefresh(w http.ResponseWriter, r *http.Request) {
	wm.Repo.InvalidateCache()
	games := wm.Repo.ScanGames()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(games)})
}

func (wm *WebManager) handleLaunch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	if wm.Launcher == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "launcher_unavailable"})
		return
	}
	q := r.URL.Query()
	g, err := wm.Launcher.Launch(q.Get("system"), q.Get("file"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "title": g.Title, "core": g.CoreName})
}

func (wm *WebManager) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	stopped := wm.Launcher != nil && wm.Launcher.Stop()
	writeJSON(w, http.StatusOK, map[string]any{"ok": stopped})
}

func (wm *WebManager) handleVolumes(w http.ResponseWriter, r *http.Request) {
	vols := ListStorageVolumes(wm.Repo)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "volumes": vols})
}

func (wm *WebManager) handleBrowse(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if p == "" && wm.Repo != nil {
		p = wm.Repo.BaseDir
	}
	entries, err := BrowsePath(p)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "path": p})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": p, "entries": entries})
}

func (wm *WebManager) handleSmartImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	src := r.URL.Query().Get("src")
	dst := r.URL.Query().Get("target")
	rep, err := SmartImport(wm.Repo, wm.StatePath, src, dst, true)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "report": rep})
}

func (wm *WebManager) handleArcadeHTML(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(arcadeHTML))
}

const arcadeHTML = `<!doctype html><html><head><meta charset='utf-8'>
<meta name='viewport' content='width=device-width,initial-scale=1'>
<title>Aegis OS // Gestor Arcade</title>
<style>
*{box-sizing:border-box}body{background:#070A12;color:#F1F5F9;font-family:system-ui,sans-serif;margin:0;padding:20px}
.wrap{max-width:880px;margin:0 auto}
.top{display:flex;justify-content:space-between;align-items:center;margin-bottom:18px;flex-wrap:wrap;gap:10px}
.brand{font-size:22px;font-weight:700}.brand span{color:#38BDF8}
.pill{background:#121826;border:1px solid #263147;padding:7px 14px;border-radius:999px;font-size:13px;color:#94A3B8;text-decoration:none}
.card{background:#101624;border:1px solid #222D44;border-radius:18px;padding:20px;margin-bottom:16px}
h3{margin:0 0 12px 0;font-size:16px;color:#38BDF8}
.row{display:flex;gap:10px;flex-wrap:wrap;align-items:center}
select,input[type=file]{background:#090D16;color:#F1F5F9;border:1px solid #2B3954;border-radius:10px;padding:10px 12px;font-size:14px;flex:1;min-width:190px}
button{background:#38BDF8;color:#06101B;border:none;border-radius:10px;padding:11px 18px;font-weight:700;font-size:14px;cursor:pointer}
button.alt{background:#1B253A;color:#E2E8F0;border:1px solid #2E3D59}
button.play{background:#16A34A;color:#F8FAFC;padding:6px 12px;font-size:12px;margin-right:6px}
button.del{background:#3F1D24;color:#FCA5A5;padding:6px 10px;font-size:12px}
.bios{display:flex;gap:10px;flex-wrap:wrap;margin-top:8px}
.tag{padding:6px 12px;border-radius:999px;font-size:12px;font-weight:600;border:1px solid #2A354D;background:#0B101B}
.ok{border-color:#16A34A;color:#86EFAC;background:#0B2616}.miss{border-color:#EF4444;color:#FCA5A5;background:#2A1016}
.bar{height:8px;background:#090D16;border-radius:99px;overflow:hidden;margin-top:12px;display:none}
.fill{height:100%;width:0%;background:linear-gradient(90deg,#EF4444,#38BDF8);transition:width .15s}
.msg{font-size:13px;color:#94A3B8;margin-top:10px}
table{width:100%;border-collapse:collapse;font-size:13px;margin-top:8px}
th,td{text-align:left;padding:9px 8px;border-bottom:1px solid #1C2538}
th{color:#94A3B8;font-weight:600}
</style></head><body><div class='wrap'>
<div class='top'><div class='brand'>Aegis <span>OS</span> // Gestor Arcade</div>
<a class='pill' href='/'>Control Remoto APK</a></div>
<div class='card'><h3>Subir Juegos (ROMs) o BIOS por Wi-Fi</h3>
<div class='row'><select id='dest'>
<option value='rom:neogeo'>Neo Geo (.zip/.7z)</option>
<option value='rom:arcade'>Arcade FBNeo (.zip/.7z)</option>
<option value='rom:snes'>Super Nintendo (.smc/.sfc/.zip)</option>
<option value='rom:nes'>NES (.nes/.zip)</option>
<option value='rom:gba'>Game Boy Advance (.gba/.zip)</option>
<option value='rom:gb'>Game Boy (.gb/.zip)</option>
<option value='rom:gbc'>Game Boy Color (.gbc/.zip)</option>
<option value='rom:genesis'>Mega Drive (.md/.bin/.gen/.zip)</option>
<option value='rom:sms'>Master System (.sms/.zip)</option>
<option value='rom:gg'>Game Gear (.gg/.zip)</option>
<option value='rom:pce'>PC Engine (.pce/.cue/.chd/.zip)</option>
<option value='rom:ps1'>PlayStation 1 (.chd/.cue/.bin/.iso/.pbp)</option>
<option value='rom:atari2600'>Atari 2600 (.a26/.bin/.zip)</option>
<option value='bios:bios'>BIOS (neogeo.zip, scph5501.bin, syscard3.pce)</option>
</select><input id='files' type='file' multiple>
<button onclick='uploadAll()'>Subir a Aegis OS</button>
<button class='alt' onclick='usbImport()'>Importar USB</button></div>
<div id='bar' class='bar'><div id='fill' class='fill'></div></div>
<div id='status' class='msg'>Selecciona una consola y arrastra o elige archivos.</div>
<div id='bios' class='bios'></div></div>
<div class='card'><h3>Explorador Multi-Disco y Packs (.zip / .7z / .rar)</h3>
<div class='row' style='margin-bottom:10px'>
<select id='expVol' onchange='loadBrowse(this.value)'></select>
<select id='expDest'></select>
<button onclick='importPath(curExpPath)'>Importar Carpeta Actual</button>
</div>
<div id='expPath' class='msg' style='margin-bottom:8px'></div>
<div id='expList'>Cargando discos...</div>
</div>
<div class='card'><div class='top' style='margin-bottom:8px'><h3>Catalogo & Caratulas</h3>
<button onclick='runScraper()'>Buscar Caratulas (Internet)</button></div>
<div id='games'>Cargando...</div></div></div>
<script>
async function refresh(){
const r=await fetch('/api/arcade/status');const d=await r.json();
const b=d.bios;document.getElementById('bios').innerHTML=
"<span class='tag "+(b.neogeo?"ok":"miss")+"'>Neo Geo BIOS (neogeo.zip): "+(b.neogeo?"Lista":"Falta")+"</span>"
+"<span class='tag ok'>PS1 BIOS: "+(b.ps1?"Externa OK":"HLE Lista")+"</span>"
+"<span class='tag "+(b.pcecd?"ok":"miss")+"'>PCE-CD (syscard3): "+(b.pcecd?"Lista":"Opcional")+"</span>"
+(d.biosGaps||[]).map(g=>"<span class='tag miss'>"+(g.level==="required"?"Falta BIOS":"BIOS recomendada")+" - "+esc(g.label)+": "+esc(g.files.join(" o "))+"</span>").join("");
if(!d.games.length){document.getElementById('games').innerHTML='<p class=msg>Sin juegos cargados aun.</p>';return;}
let h='<table><tr><th>Juego</th><th>Consola</th><th>Jug.</th><th>Core</th><th>Caratula</th><th></th></tr>';
for(const g of d.games){h+="<tr><td>"+esc(g.title)+"</td><td>"+esc(g.systemLabel)+"</td><td>"+(g.playersKnown?g.players:g.players+"?")+"</td><td>"+esc(g.coreName)+"</td><td>"+(g.hasCover?'Si':'Pendiente')+"</td>"
+"<td><button class='play' onclick=\"playRom('"+g.systemKey+"','"+encodeURIComponent(g.fileName)+"')\">Jugar</button>"
+"<button class='del' onclick=\"delRom('"+g.systemKey+"','"+encodeURIComponent(g.fileName)+"')\">Quitar</button></td></tr>";}
h+='</table>';document.getElementById('games').innerHTML=h;}
function sendOne(file,target,sys,idx,tot){return new Promise((res,rej)=>{
const xhr=new XMLHttpRequest();xhr.open('POST','/api/arcade/upload?target='+target+'&system='+sys);
xhr.setRequestHeader('X-Filename',encodeURIComponent(file.name));
xhr.upload.onprogress=(e)=>{if(e.lengthComputable){const p=Math.round((e.loaded/e.total)*100);
document.getElementById('fill').style.width=p+'%';
document.getElementById('status').textContent='Subiendo ('+(idx+1)+'/'+tot+') '+file.name+': '+p+'%';}};
xhr.onload=()=>xhr.status===200?res():rej(xhr.responseText);
xhr.onerror=()=>rej('error red');xhr.send(file);});}
async function uploadAll(){const inp=document.getElementById('files');if(!inp.files.length){alert('Elige archivos primero');return;}
const v=document.getElementById('dest').value.split(':');const bar=document.getElementById('bar');bar.style.display='block';
for(let i=0;i<inp.files.length;i++){await sendOne(inp.files[i],v[0],v[1],i,inp.files.length);}
document.getElementById('status').textContent='Subida completada.';inp.value='';refresh();}
async function runScraper(){document.getElementById('status').textContent='Buscando caratulas en libretro-thumbnails...';
await fetch('/api/arcade/scrape',{method:'POST'});
const t=setInterval(async()=>{const r=await fetch('/api/arcade/status');const d=await r.json();
if(d.scraping){document.getElementById('status').textContent='Scraper ('+d.scrapeDone+'/'+d.scrapeTotal+'): '+d.scrapeCurrent+' - Nuevas: '+d.scrapeDownloaded;}
else{clearInterval(t);document.getElementById('status').textContent='Scraper finalizado: '+d.scrapeDownloaded+' caratulas nuevas.';refresh();}},800);}
function esc(s){return String(s==null?"":s).split("&").join("&amp;").split("<").join("&lt;").split(">").join("&gt;").split('"').join("&quot;").split("'").join("&#39;");}
function errTxt(x){if(!x)return "";let s="";
if(x.failed){const e=(x.errors||[]).slice(0,3).join(" | ");s+=" | FALLARON "+x.failed+": "+e+((x.errors||[]).length>3?" ...":"");}
const w=(x.warnings||[]).concat(x.bios_warnings||[]);
if(w.length){s+=" | AVISO BIOS: "+w.slice(0,2).join(" | ")+(w.length>2?" ...":"");}
const u=x.unclassified||[];
if(u.length){s+=" | SIN CLASIFICAR "+u.length+": "+u.slice(0,3).join(", ")+(u.length>3?" ...":"")+" (ponlos en una carpeta con el nombre de la consola, ej. atari2600)";}
return s;}
async function usbImport(){const r=await fetch('/api/arcade/usb_import',{method:'POST'});const d=await r.json();
document.getElementById('status').textContent='USB importados: '+d.copied+' archivos.'+errTxt(d);refresh();}
async function playRom(sys,fn){await fetch('/api/arcade/launch?system='+sys+'&file='+fn,{method:'POST'});}
async function delRom(sys,fn){await fetch('/api/arcade/delete?system='+sys+'&file='+fn,{method:'POST'});refresh();}
let curExpPath='';
async function initExplorer(){
const r=await fetch('/api/arcade/volumes');const d=await r.json();
const vs=d.volumes||[];
const sSrc=document.getElementById('expVol'), sDst=document.getElementById('expDest');
sSrc.innerHTML=vs.map(v=>"<option value='"+esc(v.mount_point)+"'>Origen: "+esc(v.label)+" ("+esc(v.size_label)+")</option>").join('');
sDst.innerHTML=vs.filter(v=>!v.read_only||v.fs_type).map(v=>"<option value='"+esc(v.id)+"'>Destino: "+esc(v.label)+" ("+v.free_mb+" MB libres)</option>").join('');
if(vs.length){const usb=vs.find(v=>v.removable)||vs[0];sSrc.value=usb.mount_point;loadBrowse(usb.mount_point);}
}
async function loadBrowse(p){
curExpPath=p;document.getElementById('expPath').textContent='Ruta: '+p;
const r=await fetch('/api/arcade/browse?path='+encodeURIComponent(p));const d=await r.json();
if(!d.ok){document.getElementById('expList').textContent='Error: '+d.error;return;}
const up=p.replace(/\/[^\/]+$/,'')||'/';
let h="<table><tr><th>Nombre</th><th>Tipo</th><th></th></tr>";
if(p!=='/') h+="<tr><td>.. (Subir)</td><td>Carpeta</td><td><button class='alt' data-act='open' data-path='"+esc(up)+"'>Abrir</button></td></tr>";
for(const e of (d.entries||[])){
const act=e.is_dir?"<button class='alt' data-act='open' data-path='"+esc(e.path)+"'>Abrir</button> ":"" ;
const imp=(e.is_dir||e.kind==='rom'||e.kind==='archive'||e.kind==='bios')?"<button data-act='import' data-path='"+esc(e.path)+"'>Importar</button>":"";
const tag=e.detected_sys?("["+e.detected_sys.toUpperCase()+"]"):(e.kind==='archive'?'[PACK]':(e.is_dir?'Carpeta':'Archivo'));
h+="<tr><td>"+esc(e.name)+"</td><td>"+esc(tag)+"</td><td>"+act+imp+"</td></tr>";}
h+="</table>";document.getElementById('expList').innerHTML=h;}
async function importPath(p){
const dst=document.getElementById('expDest').value||'primary';
document.getElementById('status').textContent='Importando y clasificando desde '+p+'...';
const r=await fetch('/api/arcade/smart_import?src='+encodeURIComponent(p)+'&target='+encodeURIComponent(dst),{method:'POST'});
const d=await r.json();
if(d.ok){const rp=d.report;document.getElementById('status').textContent='Importados: '+rp.imported_roms+' ROMs, '+rp.extracted_packs+' packs, '+rp.copied_bios+' BIOS -> '+rp.target_root+errTxt(rp);refresh();}
else{document.getElementById('status').textContent='Error importando: '+d.error;}}
document.getElementById('expList').addEventListener('click',ev=>{const b=ev.target.closest('button[data-path]');if(!b)return;
if(b.dataset.act==='open')loadBrowse(b.dataset.path);else importPath(b.dataset.path);});
initExplorer();
refresh();
</script></body></html>`
