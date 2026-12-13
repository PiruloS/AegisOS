package apps

import (
	"os"

	"aegis/internal/webui"
)

func statFile(p string) (os.FileInfo, bool) {
	fi, err := os.Stat(p)
	return fi, err == nil
}

// themeEditorHTML is the /theme page: color pickers, a live picture of the TV home screen, readability checks
// measured by the daemon (/api/theme/check, the same rules that decide if a theme can be saved), the gallery
// and the interface size. Text that comes from data is always set with textContent, never innerHTML.
const themeEditorHTML = `<!doctype html><html lang='es'><head><meta charset='utf-8'>
<meta name='viewport' content='width=device-width,initial-scale=1'>
<title>Editor de Temas - Aegis OS</title>
<style>` + webui.Root + `
body{background:var(--bg);color:var(--text);font-family:sans-serif;margin:0;padding:16px}
.wrap{max-width:980px;margin:0 auto}
.grid{display:grid;grid-template-columns:1fr 1fr;gap:14px}
@media(max-width:820px){.grid{grid-template-columns:1fr}}
.card{background:var(--surface);border:1px solid var(--border);border-radius:14px;padding:16px;margin-bottom:14px}
h2,h3{margin:0 0 10px 0}.muted{color:var(--muted);font-size:13px}
a{color:var(--accent)}
button{background:var(--accent);color:var(--on-accent);border:0;border-radius:8px;padding:9px 13px;font-weight:700;cursor:pointer;margin:4px 4px 0 0}
button.sec{background:var(--surface);color:var(--text);border:1px solid var(--border)}
button:disabled{opacity:.45;cursor:not-allowed}
.field{display:flex;align-items:center;justify-content:space-between;gap:10px;padding:6px 0;border-bottom:1px solid var(--border)}
.field:last-child{border-bottom:0}
.field label{font-size:14px}
input[type=color]{width:54px;height:34px;border:1px solid var(--border);border-radius:8px;background:var(--bg);padding:2px}
input[type=text]{width:100%;box-sizing:border-box;padding:9px;border-radius:8px;border:1px solid var(--border);background:var(--bg);color:var(--text)}
input[type=range]{width:100%}
.check{display:flex;justify-content:space-between;font-size:14px;padding:4px 0}
.ok{color:var(--ok)}.bad{color:var(--err)}
#msg{min-height:20px;margin-top:8px;font-size:14px}
.chips{display:flex;flex-wrap:wrap;gap:8px}
.chip{display:flex;align-items:center;gap:8px;background:var(--surface);border:1px solid var(--border);border-radius:10px;padding:8px 10px;cursor:pointer;color:var(--text);font-weight:600}
.sw{display:inline-block;width:14px;height:14px;border-radius:4px}
/* picture of the TV home screen */
#tv{position:relative;aspect-ratio:16/9;border-radius:12px;overflow:hidden;border:1px solid var(--border);font-size:11px}
#tv .top{position:absolute;left:4%;top:5%;right:4%;display:flex;gap:6px;align-items:center}
#tv .pill{padding:3px 10px;border-radius:99px;border:1px solid}
#tv .clock{margin-left:auto}
#tv .hero{position:absolute;left:4%;top:24%}
#tv .hero b{font-size:20px;display:block;margin:4px 0}
#tv .cta{display:inline-block;margin-top:6px;padding:4px 12px;border-radius:99px;border:1px solid}
#tv .dock{position:absolute;left:3%;right:3%;bottom:13%;height:24%;border-radius:10px;border:1px solid;display:flex;gap:6px;padding:6px;box-sizing:border-box}
#tv .tile{flex:0 0 22%;border-radius:8px;border:1px solid;padding:5px;box-sizing:border-box}
#tv .tile.focus{border-width:2px}
#tv .hint{position:absolute;left:4%;bottom:3%}
#tv .qr{position:absolute;right:4%;top:18%;width:17%;aspect-ratio:1;border-radius:8px;border:1px solid}
</style></head><body><div class='wrap'>
<div class='card'><h2>Editor de Temas</h2>
<div class='muted'>Elige colores y mira el resultado al momento. La TV solo cambia cuando pulsas "Aplicar en la TV".
<a href='/'>Volver al inicio</a> &middot; <a href='/apps'>Apps</a></div></div>
<div class='grid'>
 <div>
  <div class='card'><h3>Vista previa</h3><div id='tv'>
   <div class='top'><span class='pill' id='pS'>Streaming</span><span class='pill' id='pA'>Arcade</span><span class='clock' id='clk'>192.168.1.20 | 21:30</span></div>
   <div class='hero'><span class='pill' id='tag'>DESTACADO</span><b id='hT'>Instalar Apps</b><span id='hS'>TV en vivo, peliculas y series</span><br><span class='cta' id='cta'>Abrir</span></div>
   <div class='qr' id='qr'></div>
   <div class='dock' id='dock'><div class='tile focus' id='t1'>Navegador</div><div class='tile' id='t2'>Gestor ROMs</div><div class='tile' id='t3'>Arcade</div></div>
   <div class='hint' id='hint'>(A) Abrir &nbsp; (B) Atras &nbsp; (Y) Arcade</div>
  </div></div>
  <div class='card'><h3>Se lee bien en la TV?</h3><div id='checks' class='muted'>Midiendo...</div></div>
 </div>
 <div>
  <div class='card'><h3>Colores</h3>
   <input type='text' id='name' maxlength='32' placeholder='Nombre del tema'>
   <div id='fields'></div>
   <div class='field'><label for='op'>Transparencia de tarjetas</label><span class='muted' id='opv'></span></div>
   <input type='range' id='op' min='55' max='100' step='1'>
   <div><button id='apply'>Aplicar en la TV</button><button class='sec' id='undo'>Deshacer</button><button class='sec' id='reset'>Colores de fabrica</button></div>
   <div><a id='exp' href='/api/theme/export'>Descargar como paquete (USB)</a></div>
   <div id='msg'></div>
  </div>
  <div class='card'><h3>Galeria</h3><div class='muted'>Toca uno para cargarlo en el editor.</div><div class='chips' id='gal'></div>
   <h3 style='margin-top:14px'>Temas de la TV</h3><div class='chips' id='blt'></div></div>
  <div class='card'><h3>Fondos por consola</h3>
   <div class='field'><label for='bps'>Cada consola con su fondo</label><input type='checkbox' id='bps'></div>
   <div class='muted'>Sin imagen propia, la consola usa el fondo arcade con su color.</div>
   <select id='sys' style='width:100%;margin:8px 0;padding:9px;border-radius:8px;background:var(--bg);color:var(--text);border:1px solid var(--border)'></select>
   <div id='sysPrev' style='aspect-ratio:16/9;border-radius:10px;border:1px solid var(--border);background-size:cover;background-position:center'></div>
   <input type='file' id='sysFile' accept='image/png,image/jpeg' style='margin-top:8px'>
   <div><button class='sec' id='sysUp'>Subir imagen</button><button class='sec' id='sysDel'>Quitar imagen</button></div></div>
  <div class='card'><h3>Tamano de la interfaz</h3>
   <div class='field'><label for='sc'>Tamano</label><b id='scv'></b></div>
   <input type='range' id='sc'><div class='muted'>Mas grande si ves la TV de lejos. De 80% a 130%.</div>
   <button class='sec' id='scA'>Aplicar tamano</button></div>
 </div>
</div></div>
<script>
var KEYS=[['bg_top','Fondo (arriba)'],['bg_bottom','Fondo (abajo)'],['primary','Color principal'],['arcade','Color arcade'],
 ['card_bg','Tarjetas'],['panel_bg','Paneles'],['pill_bg','Botones'],['border','Bordes']];
var SURF=['card_bg','panel_bg','pill_bg'];
var S=null, cur={}, alpha={}, timer=null;
function $(id){return document.getElementById(id)}
function msg(t,ok){var m=$('msg');m.textContent=t;m.className=ok?'ok':'bad'}
function hex6(h){return (h||'#12141A').slice(0,7)}
function aHex(h){return h&&h.length===9?h.slice(7,9):''}
function rgba(h){var r=parseInt(h.slice(1,3),16),g=parseInt(h.slice(3,5),16),b=parseInt(h.slice(5,7),16);
 var a=h.length===9?parseInt(h.slice(7,9),16)/255:1;return 'rgba('+r+','+g+','+b+','+a.toFixed(3)+')'}
function lum(h){function f(x){x/=255;return x<=0.03928?x/12.92:Math.pow((x+0.055)/1.055,2.4)}
 return 0.2126*f(parseInt(h.slice(1,3),16))+0.7152*f(parseInt(h.slice(3,5),16))+0.0722*f(parseInt(h.slice(5,7),16))}
function cr(a,b){var x=lum(a),y=lum(b);if(x<y){var t=x;x=y;y=t}return (x+0.05)/(y+0.05)}
function textOn(h){return cr(S.text,h)>=cr('#12141A',h)?S.text:'#12141A'}
function full(){var o={name:$('name').value.trim()};KEYS.forEach(function(k){o[k[0]]=hex6($('c_'+k[0]).value)+(alpha[k[0]]||'')});return o}
function load(t){var e={};KEYS.forEach(function(k){e[k[0]]=(t&&t[k[0]])||S.defaults[k[0]]});
 $('name').value=(t&&t.name)||'';
 KEYS.forEach(function(k){$('c_'+k[0]).value=hex6(e[k[0]]);alpha[k[0]]=aHex(e[k[0]])});
 var a=alpha.card_bg?Math.round(parseInt(alpha.card_bg,16)/2.55):100;$('op').value=a;$('opv').textContent=a+'%';paint()}
function paint(){var t=full(),tv=$('tv');
 tv.style.background='linear-gradient(180deg,'+t.bg_top+','+t.bg_bottom+')';tv.style.color=S.text;
 [$('pS'),$('cta'),$('tag')].forEach(function(x){x.style.borderColor=t.primary;x.style.background=rgba(t.pill_bg)});
 $('pS').style.background=t.primary;$('pS').style.color=textOn(t.primary);
 $('cta').style.background=t.primary;$('cta').style.color=textOn(t.primary);
 $('pA').style.borderColor=t.border;$('pA').style.background=rgba(t.pill_bg);
 $('clk').style.color=S.muted;$('hS').style.color=S.muted;$('hint').style.color=S.muted;
 $('dock').style.background=rgba(t.panel_bg);$('dock').style.borderColor=rgba(t.border);
 $('qr').style.background=rgba(t.card_bg);$('qr').style.borderColor=rgba(t.border);
 ['t1','t2','t3'].forEach(function(id){var x=$(id);x.style.background=rgba(t.card_bg);x.style.borderColor=rgba(t.border)});
 $('t1').style.borderColor=t.primary;$('t3').style.color=t.arcade;
 clearTimeout(timer);timer=setTimeout(check,250)}
function check(){fetch('/api/theme/check',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(full())})
 .then(function(r){return r.json()}).then(function(j){var box=$('checks');box.textContent='';
  if(!j.ok){box.textContent=j.error||'error';$('apply').disabled=true;return}
  var all=true;j.checks.forEach(function(c){all=all&&c.ok;var d=document.createElement('div');d.className='check';
   var l=document.createElement('span');l.textContent=c.label;var v=document.createElement('b');v.className=c.ok?'ok':'bad';
   v.textContent=c.ratio.toFixed(1)+' / '+c.min.toFixed(1)+(c.ok?'  bien':'  bajo');d.appendChild(l);d.appendChild(v);box.appendChild(d)});
  var n=document.createElement('div');n.className=all?'ok':'bad';n.style.marginTop='6px';
  n.textContent=all?'Se lee bien a 3 metros.':'Sube el contraste: con estos colores la TV no guarda el tema.';box.appendChild(n);
  $('apply').disabled=!all}).catch(function(){$('checks').textContent='Sin conexion con el equipo'})}
function post(u,b){return fetch(u,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(b||{})}).then(function(r){return r.json()})}
function sysFill(){var sel=$('sys'),keep=sel.value;sel.textContent='';
 S.systems.forEach(function(s){var o=document.createElement('option');o.value=s.key;o.textContent=s.label+(s.has_image?'  (imagen propia)':'');sel.appendChild(o)});
 if(keep)sel.value=keep;$('bps').checked=!!S.bg_per_system;sysShow()}
function sysCur(){var k=$('sys').value;for(var i=0;i<S.systems.length;i++)if(S.systems[i].key===k)return S.systems[i];return S.systems[0]}
function sysShow(){var s=sysCur(),p=$('sysPrev');if(!s)return;
 if(s.has_image){p.style.backgroundImage='url(/api/theme/system_backdrop/image?system='+encodeURIComponent(s.key)+'&t='+Date.now()+')'}
 else{p.style.backgroundImage='radial-gradient(circle at 85% 18%,'+s.accent+'99,transparent 55%),linear-gradient(180deg,'+(S.current&&S.current.bg_top||S.defaults.bg_top)+','+(S.current&&S.current.bg_bottom||S.defaults.bg_bottom)+')'}
 $('sysDel').disabled=!s.has_image}
function refresh(j){S=j;if($('sys'))sysFill();$('undo').disabled=!j.can_undo;$('exp').style.display=j.current?'inline':'none';
 $('sc').min=j.scale_min;$('sc').max=j.scale_max;$('sc').step=j.scale_step;$('sc').value=j.scale_pct;$('scv').textContent=j.scale_pct+'%'}
function chip(label,colors,onclick){var c=document.createElement('button');c.className='chip';c.type='button';
 colors.forEach(function(h){var s=document.createElement('span');s.className='sw';s.style.background=h;c.appendChild(s)});
 var t=document.createElement('span');t.textContent=label;c.appendChild(t);c.onclick=onclick;return c}
function init(){fetch('/api/theme').then(function(r){return r.json()}).then(function(j){refresh(j);
 var f=$('fields');KEYS.forEach(function(k){var d=document.createElement('div');d.className='field';var l=document.createElement('label');
  l.textContent=k[1];l.htmlFor='c_'+k[0];var i=document.createElement('input');i.type='color';i.id='c_'+k[0];i.oninput=paint;
  d.appendChild(l);d.appendChild(i);f.appendChild(d)});
 j.gallery.forEach(function(p){var g=chip(p.colors.name,[p.colors.bg_top,p.colors.primary,p.colors.arcade],function(){load(p.colors);msg('Cargado: '+p.colors.name+'. Pulsa Aplicar para verlo en la TV.',true)});
  g.title=p.description;$('gal').appendChild(g)});
 j.builtin.forEach(function(b){$('blt').appendChild(chip(b.name,[],function(){post('/api/theme/builtin',{id:b.id}).then(function(r){
  if(r.ok){refresh(r);msg('La TV usa ahora: '+b.name,true)}else msg(r.error,false)})}))});
 load(j.current)})}
$('name').oninput=paint;
$('op').oninput=function(){var a=Math.round($('op').value*2.55).toString(16);if(a.length<2)a='0'+a;
 SURF.forEach(function(k){alpha[k]=a});$('opv').textContent=$('op').value+'%';paint()};
$('apply').onclick=function(){post('/api/theme/apply',full()).then(function(r){if(r.ok){refresh(r);msg('Listo: la TV ya usa este tema.',true)}else msg(r.error,false)})};
$('undo').onclick=function(){post('/api/theme/undo').then(function(r){if(r.ok){refresh(r);load(r.current);msg('Se volvio al tema anterior.',true)}else msg(r.error==='no_backup'?'No hay nada que deshacer.':r.error,false)})};
$('reset').onclick=function(){load(null);msg('Colores de fabrica cargados. Pulsa Aplicar para usarlos.',true)};
$('sys').onchange=sysShow;
$('bps').onchange=function(){post('/api/theme/system_backdrops/toggle',{enabled:$('bps').checked}).then(function(r){if(r.ok){refresh(r);msg($('bps').checked?'Cada consola tiene su fondo.':'Un solo fondo para todas las consolas.',true)}else msg(r.error,false)})};
$('sysUp').onclick=function(){var f=$('sysFile').files[0];if(!f){msg('Elige una imagen primero.',false);return}
 var fd=new FormData();fd.append('system',$('sys').value);fd.append('file',f);
 fetch('/api/theme/system_backdrop',{method:'POST',body:fd}).then(function(r){return r.json()}).then(function(r){if(r.ok){refresh(r);msg('Fondo guardado para '+sysCur().label+'.',true)}else msg(r.error,false)})};
$('sysDel').onclick=function(){var fd=new FormData();fd.append('system',$('sys').value);fd.append('reset','1');
 fetch('/api/theme/system_backdrop',{method:'POST',body:fd}).then(function(r){return r.json()}).then(function(r){if(r.ok){refresh(r);msg('Imagen quitada: vuelve el fondo con color.',true)}else msg(r.error,false)})};
$('sc').oninput=function(){$('scv').textContent=$('sc').value+'%'};
$('scA').onclick=function(){post('/api/theme/scale',{pct:parseInt($('sc').value,10)}).then(function(r){if(r.ok){refresh(r);msg('Tamano aplicado: '+r.scale_pct+'%',true)}else msg(r.error,false)})};
init();
</script></body></html>`
