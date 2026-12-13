package hardware

import (
	"aegis/internal/webui"
	"encoding/json"
	"net/http"
)

// RegisterRoutes exposes /hw portal and /api/hw/* JSON controls on :8765.
func (m *Service) RegisterRoutes(mux *http.ServeMux, statePath string) {
	mux.HandleFunc("/hw", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(hwHTML))
	})

	mux.HandleFunc("/api/hw/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "hardware": m.Snapshot(statePath)})
	})

	mux.HandleFunc("/api/hw/autodetect", func(w http.ResponseWriter, r *http.Request) {
		if !postOnly(w, r) {
			return
		}
		rep := m.AutoDetectAndInstall()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "report": rep, "hardware": m.Snapshot(statePath)})
	})

	mux.HandleFunc("/api/hw/wifi/scan", func(w http.ResponseWriter, r *http.Request) {
		ws, err := m.ScanWiFi()
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "wifi": ws})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "wifi": ws})
	})

	mux.HandleFunc("/api/hw/wifi/connect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			SSID     string `json:"ssid"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		ws, err := m.ConnectWiFi(req.SSID, req.Password)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "wifi": ws})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "wifi": ws})
	})

	mux.HandleFunc("/api/hw/wifi/disconnect", func(w http.ResponseWriter, r *http.Request) {
		if !postOnly(w, r) {
			return
		}
		ws, err := m.DisconnectWiFi()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "wifi": ws})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "wifi": ws})
	})

	mux.HandleFunc("/api/hw/bt/power", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			On bool `json:"on"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		bt, err := m.SetBTPower(req.On)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "bt": bt})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bt": bt})
	})

	mux.HandleFunc("/api/hw/bt/scan", func(w http.ResponseWriter, r *http.Request) {
		bt, err := m.ScanBT(5)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "bt": bt})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bt": bt})
	})

	mux.HandleFunc("/api/hw/bt/connect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			MAC string `json:"mac"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		bt, err := m.ConnectBT(req.MAC)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "bt": bt})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bt": bt})
	})

	mux.HandleFunc("/api/hw/bt/disconnect", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			MAC string `json:"mac"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		bt, err := m.DisconnectBT(req.MAC)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "bt": bt})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bt": bt})
	})

	mux.HandleFunc("/api/hw/display", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "display": m.DisplayInfo()})
	})

	mux.HandleFunc("/api/hw/display/mode", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		st, err := m.SetDisplayMode(req.Mode, statePath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "display": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "display": st})
	})

	mux.HandleFunc("/api/hw/display/resolution", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Output string  `json:"output"`
			Mode   string  `json:"mode"`
			Rate   float64 `json:"rate"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		st, err := m.SetResolution(req.Output, req.Mode, req.Rate, statePath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "display": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "display": st})
	})

	mux.HandleFunc("/api/hw/display/confirm", func(w http.ResponseWriter, r *http.Request) {
		if !postOnly(w, r) {
			return
		}
		st, err := m.ConfirmDisplay()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "display": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "display": st})
	})

	mux.HandleFunc("/api/hw/display/revert", func(w http.ResponseWriter, r *http.Request) {
		if !postOnly(w, r) {
			return
		}
		if err := m.RevertDisplay(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "display": m.DisplayInfo()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "display": m.DisplayInfo()})
	})

	mux.HandleFunc("/api/hw/audio/select", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		au, err := m.SelectAudioSink(req.ID, statePath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "audio": au})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "audio": au})
	})

	mux.HandleFunc("/api/hw/audio/volume", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Percent int `json:"percent"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		au, err := m.SetVolume(req.Percent, statePath)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "audio": au})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "audio": au})
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

const hwHTML = `<!doctype html><html><head><meta charset='utf-8'>
<meta name='viewport' content='width=device-width,initial-scale=1'>
<title>Aegis OS Hardware</title>
<style>` + webui.Root + `
body{background:var(--bg);color:var(--text);font-family:sans-serif;margin:0;padding:18px}
.wrap{max-width:560px;margin:0 auto}
.card{background:var(--surface);border:1px solid var(--border);border-radius:14px;padding:16px;margin-bottom:14px}
h2,h3{margin:0 0 10px 0}.muted{color:var(--muted);font-size:13px}
input{width:100%;box-sizing:border-box;padding:10px;border-radius:8px;border:1px solid var(--border);background:var(--bg);color:var(--text);margin:6px 0}
button{background:var(--accent);color:var(--on-accent);border:0;border-radius:8px;padding:9px 13px;font-weight:700;cursor:pointer;margin-right:6px;margin-top:4px}
button.sec{background:var(--surface);color:var(--text);border:1px solid var(--border)}
button.active{background:var(--ok);color:var(--on-accent)}
.row{display:flex;justify-content:space-between;align-items:center;padding:8px 0;border-bottom:1px solid var(--border);gap:8px}
.row:last-child{border-bottom:0}
</style></head><body><div class='wrap'>
<div class='card'><h2>Aegis OS Hardware y Red</h2><div id='sys' class='muted'>Cargando...</div>
<button style='margin-top:8px' onclick='autodetect()'>Autodetectar e instalar drivers</button><div id='ad_msg' class='muted'></div></div>
<div class='card'><h3>Audio HDMI / Jack / Bluetooth</h3>
<div style='margin-bottom:8px'>Volumen: <input id='vol' type='range' min='0' max='100' value='100' onchange='setVol(this.value)'></div>
<div id='audio'></div></div>
<div class='card'><h3>Pantallas</h3>
<div id='disp_confirm' style='display:none;background:var(--surface);border-radius:10px;padding:10px;margin-bottom:10px'>
<b>¿Mantener esta configuracion?</b> <span id='disp_left' class='muted'></span><br>
<button onclick='dispConfirm(true)'>Mantener</button><button class='sec' onclick='dispConfirm(false)'>Volver a la anterior</button></div>
<div id='disp_modes'></div><div id='disp_outs' style='margin-top:8px'></div></div>
<div class='card'><h3>Wi-Fi</h3>
<button onclick='scanWifi()'>Escanear redes</button>
<div id='wifi_list' style='margin-top:8px'></div>
<input id='ssid' placeholder='SSID'><input id='psk' type='password' placeholder='Clave Wi-Fi (vacio si abierta)'>
<button onclick='connectWifi()'>Conectar Wi-Fi</button></div>
<div class='card'><h3>Bluetooth</h3>
<button onclick='btPower(true)'>Encender</button><button class='sec' onclick='btPower(false)'>Apagar</button><button onclick='scanBt()'>Buscar</button>
<div id='bt_list' style='margin-top:8px'></div></div>
<a href='/' style='color:var(--accent);text-decoration:none'>&lt; Volver al Control Remoto</a>
</div><script>
async function api(u, b){let r=await fetch(u,{method:b?'POST':'GET',headers:{'Content-Type':'application/json'},body:b?JSON.stringify(b):undefined});return r.json();}
function esc(s){return (s||'').replace(/&/g,'&amp;').replace(/</g,'&lt;');}
async function load(){
  let d = await api('/api/hw/status'); let h = d.hardware||{};
  document.getElementById('sys').innerHTML='CPU: <b>'+esc(h.cpu)+'</b><br>GPU: <b>'+esc(h.gpu_driver)+'</b> | VA-API: <b>'+esc(h.vaapi)+'</b> | Audio: <b>'+esc((h.audio||{}).backend)+'</b>';
  let au=h.audio||{}; document.getElementById('vol').value=au.volume_pct||100;
  document.getElementById('audio').innerHTML=(au.sinks||[]).map(s=>'<div class=row><span>'+esc(s.label)+' <small class=muted>('+esc(s.kind)+')</small></span><button class='+(s.default?'active':'sec')+' onclick="selSink(\''+esc(s.id)+'\')">'+(s.default?'Activo':'Usar')+'</button></div>').join('')||'<div class=muted>Sin dispositivos de audio</div>';
  let wf=h.wifi||{};
  document.getElementById('wifi_list').innerHTML=(wf.available?(wf.connected?'<b>Conectado: '+esc(wf.ssid)+' ('+esc(wf.ip)+')</b>':'<span class=muted>Interfaz '+esc(wf.iface)+' desconectada</span>'):'<span class=muted>Sin adaptador Wi-Fi detectado</span>')+(wf.networks||[]).map(n=>'<div class=row><span>'+esc(n.ssid)+' <small class=muted>'+n.signal_pct+'% '+esc(n.security)+'</small></span><button class=sec onclick="document.getElementById(\'ssid\').value=\''+esc(n.ssid)+'\'">Elegir</button></div>').join('');
  let bt=h.bt||{};
  document.getElementById('bt_list').innerHTML=(bt.available?'':'<span class=muted>Sin controlador Bluetooth</span>')+(bt.devices||[]).map(x=>'<div class=row><span>'+esc(x.name)+' <small class=muted>'+esc(x.mac)+'</small></span><button class='+(x.connected?'active':'sec')+' onclick="connBt(\''+esc(x.mac)+'\','+(!x.connected)+')">'+(x.connected?'Desconectar':'Conectar')+'</button></div>').join('');
}
const DISP_MODES=[['primary_only','Solo pantalla principal'],['duplicate','Duplicado'],['extend','Ampliar'],['secondary_only','Solo segunda pantalla']];
let dispTimer=null;
async function loadDisp(){
  let d=(await api('/api/hw/display')).display||{};
  const box=document.getElementById('disp_modes'), outs=document.getElementById('disp_outs');
  if(!d.available){box.innerHTML='<span class=muted>No se pudo leer las pantallas ('+esc(d.error||'sin X11')+')</span>';outs.innerHTML='';return;}
  const conn=(d.outputs||[]).filter(o=>o.connected);
  box.innerHTML=DISP_MODES.map(m=>'<button class="'+(d.layout===m[0]?'active':'sec')+'" '+((m[0]!=='primary_only'&&conn.length<2)?'disabled ':'')+'onclick="setDispMode(\''+m[0]+'\')">'+m[1]+'</button>').join(' ')+(conn.length<2?'<div class=muted>Conecta una segunda pantalla para usar Duplicado, Ampliar o Solo segunda pantalla.</div>':'');
  outs.innerHTML=conn.map(o=>'<div class=row><span>'+esc(o.name)+(o.primary?' <small class=muted>(principal)</small>':'')+(o.active?'':' <small class=muted>(apagada)</small>')+'</span><select onchange="setRes(\''+esc(o.name)+'\',this.value)">'+(o.modes||[]).map(m=>'<option value="'+esc(m.size)+'"'+(m.size===o.mode?' selected':'')+'>'+esc(m.size)+'</option>').join('')+'</select></div>').join('');
  const c=document.getElementById('disp_confirm');
  c.style.display=d.pending?'block':'none';
  document.getElementById('disp_left').textContent=d.pending?'Se revierte en '+(d.revert_in_sec||0)+' s':'';
  if(d.pending&&!dispTimer){dispTimer=setInterval(loadDisp,1000);} else if(!d.pending&&dispTimer){clearInterval(dispTimer);dispTimer=null;}
}
async function setDispMode(m){let r=await api('/api/hw/display/mode',{mode:m});if(!r.ok)alert('No se pudo cambiar: '+r.error);loadDisp();}
async function setRes(o,s){let r=await api('/api/hw/display/resolution',{output:o,mode:s});if(!r.ok)alert('No se pudo cambiar: '+r.error);loadDisp();}
async function dispConfirm(keep){await api(keep?'/api/hw/display/confirm':'/api/hw/display/revert',{});loadDisp();}
async function scanWifi(){await api('/api/hw/wifi/scan',{});load();}
async function connectWifi(){await api('/api/hw/wifi/connect',{ssid:document.getElementById('ssid').value,password:document.getElementById('psk').value});load();}
async function btPower(on){await api('/api/hw/bt/power',{on});load();}
async function scanBt(){await api('/api/hw/bt/scan',{});load();}
async function connBt(mac,c){await api(c?'/api/hw/bt/connect':'/api/hw/bt/disconnect',{mac});load();}
async function selSink(id){await api('/api/hw/audio/select',{id});load();}
async function setVol(v){await api('/api/hw/audio/volume',{percent:parseInt(v,10)});}
async function autodetect(){document.getElementById('ad_msg').textContent='Escaneando PCI/USB...';let r=await api('/api/hw/autodetect',{});document.getElementById('ad_msg').textContent=(r.report||{}).summary||'Listo';load();}
load();loadDisp();
</script></body></html>`

// postOnly answers 405 to anything but POST and reports whether the handler may go on (R3 B-2: a GET must not change anything).
func postOnly(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodPost {
		return true
	}
	w.Header().Set("Allow", "POST")
	writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
	return false
}
