package installer

import (
	"aegis/internal/webui"
	"encoding/json"
	"net/http"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// RegisterRoutes exposes /install HTML wizard and /api/install/* endpoints on port 8765.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/install", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(installHTML))
	})

	mux.HandleFunc("/api/install/disks", func(w http.ResponseWriter, r *http.Request) {
		st := s.RefreshDisks()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "install": st})
	})

	mux.HandleFunc("/api/install/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "install": s.Status()})
	})

	mux.HandleFunc("/api/install/start", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		var req struct {
			Device     string `json:"device"`
			CopyArcade *bool  `json:"copy_arcade"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json"})
			return
		}
		copyArc := true
		if req.CopyArcade != nil {
			copyArc = *req.CopyArcade
		}
		st, err := s.StartInstall(req.Device, copyArc)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "install": st})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "install": st})
	})
}

const installHTML = `<!doctype html><html><head><meta charset='utf-8'>
<meta name='viewport' content='width=device-width,initial-scale=1'>
<title>Aegis OS // Instalador al Disco Interno</title>
<style>` + webui.Root + `
*{box-sizing:border-box}body{background:var(--bg);color:var(--text);font-family:system-ui,sans-serif;margin:0;padding:20px}
.wrap{max-width:760px;margin:0 auto}
.top{display:flex;justify-content:space-between;align-items:center;margin-bottom:18px}
.brand{font-size:22px;font-weight:700}.brand span{color:var(--accent)}
.card{background:var(--surface);border:1px solid var(--border);border-radius:16px;padding:18px;margin-bottom:14px}
.disk{display:flex;justify-content:space-between;align-items:center;padding:12px;border:1px solid var(--border);border-radius:12px;margin-bottom:10px;background:var(--bg)}
button{background:var(--accent);color:var(--on-accent);border:none;border-radius:10px;padding:10px 16px;font-weight:700;cursor:pointer}
.warn{color:var(--warn);font-size:13px;margin:8px 0}
.bar{height:10px;background:var(--bg);border-radius:99px;overflow:hidden;margin-top:12px}
.fill{height:100%;width:0%;background:var(--accent);transition:width .25s}
</style></head><body><div class='wrap'>
<div class='top'><div class='brand'>Aegis <span>OS</span> // Instalador PC</div><a style='color:var(--muted)' href='/'>Remoto</a></div>
<div class='card'><h3>Discos disponibles (excluye el USB Ventoy / Live)</h3>
<p class='warn'>Atencion: instalar borrara el disco seleccionado para crear UEFI + Datos Aegis OS usando el 100% de su capacidad.</p>
<label style='font-size:13px;color:var(--muted)'><input type='checkbox' id='copyArc' checked> Copiar ROMs, BIOS y caratulas incluidas</label>
<div id='disks' style='margin-top:12px'>Escaneando discos...</div></div>
<div class='card'><h3>Progreso</h3><div id='step'>Listo para instalar</div>
<div class='bar'><div id='fill' class='fill'></div></div>
<div id='warning' class='warn' style='display:none'></div></div></div>
<script>
async function loadDisks(){
  const r=await fetch('/api/install/disks');const d=await r.json();const ins=d.install||{};
  const disks=ins.disks||[];
  if(!disks.length){document.getElementById('disks').innerHTML='No se encontraron discos destino.';return;}
  document.getElementById('disks').innerHTML=disks.map(x=>"<div class='disk'><div><b>"+x.device+"</b> - "+x.model+"<br><small style='color:var(--muted)'>"+x.transport+" | "+x.size_label+"</small></div><button onclick=\"startInstall('"+x.device+"')\">Instalar aqui</button></div>").join('');
}
async function startInstall(dev){
  if(!confirm('Se borrara todo en '+dev+' para instalar Aegis OS. Continuar?'))return;
  const copyArc=document.getElementById('copyArc').checked;
  await fetch('/api/install/start',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({device:dev,copy_arcade:copyArc})});
  const t=setInterval(async()=>{
    const r=await fetch('/api/install/status');const d=await r.json();const s=d.install||{};
    document.getElementById('step').textContent=s.step||'';
    document.getElementById('fill').style.width=(s.percent||0)+'%';
    const w=document.getElementById('warning');w.textContent=s.warning?('Aviso: '+s.warning):'';w.style.display=s.warning?'block':'none';
    if(!s.active){clearInterval(t);}
  },600);
}
loadDisks();
</script></body></html>`
