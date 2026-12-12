"""Prueba de humo de nucleos: arma el script que corre DENTRO de la VM y resume su salida.

Por nucleo hace dos cosas:
  1. Comprobacion de carga: el .so existe y `ldd` no reporta librerias que faltan.
  2. Si hay ROMs de muestra (<out>/staging/arcade_samples/roms/<sistema>/), lanza 1 juego con timeout
     y guarda el final del registro de RetroArch. "Vivo al llegar el timeout" cuenta como OK.
Ademas lista las BIOS marcadas "required" en internal/arcade/bios_catalog.go y si estan en la VM.

El DISPLAY se lee de /tmp/.X11-unix y RetroArch corre como el usuario de la TV (no como root).
shortcut: sin servidor X la parte de ROMs sale OMITIDO; la TV debe haber arrancado en la VM.
"""

import os
import re
import urllib.parse

CORES_DIR = "/usr/local/lib/libretro"
STATUS_OK, STATUS_FAIL, STATUS_SKIP = "OK", "FALLA", "OMITIDO"

_SYSTEM_RE = re.compile(r'\{Key:\s*"([^"]+)".*?Core:\s*"?([A-Za-z0-9_.]+)"?\s*,')
_CONST_RE = re.compile(r'^\s*(Core\w+)\s*=\s*"([^"]+)"', re.M)
_BIOS_RE = re.compile(
    r'\{File:\s*"([^"]+)",\s*Label:\s*"([^"]*)",\s*Systems:\s*\[\]string\{([^}]*)\},\s*Level:\s*(Bios\w+)(?:,\s*Group:\s*"([^"]*)")?'
)


def parse_systems(systems_go):
    """{clave_de_sistema: nucleo.so} leido de internal/arcade/systems.go (solo lectura)."""
    with open(systems_go, "r", encoding="utf-8") as fh:
        text = fh.read()
    consts = dict(_CONST_RE.findall(text))
    out = {}
    for key, core in _SYSTEM_RE.findall(text):
        out[key] = consts.get(core, core)
    return out


def parse_required_bios(catalog_go):
    """Entradas del catalogo de BIOS: lista de dicts {file,label,systems,level,group}."""
    with open(catalog_go, "r", encoding="utf-8") as fh:
        text = fh.read()
    level_names = {"BiosRequired": "required", "BiosRecommended": "recommended", "BiosOptional": "optional"}
    res = []
    for f, label, systems, level, group in _BIOS_RE.findall(text):
        res.append({
            "file": f,
            "label": label,
            "systems": re.findall(r'"([^"]+)"', systems),
            "level": level_names.get(level, level),
            "group": group or "",
        })
    return res


def plan_samples(samples_dir, system_cores):
    """[(nucleo, ruta_relativa_rom)] con 1 ROM por nucleo, tomada de samples_dir/roms/<sistema>/."""
    roms_root = os.path.join(samples_dir, "roms")
    plan, seen = [], set()
    if not os.path.isdir(roms_root):
        return plan
    for system in sorted(os.listdir(roms_root)):
        core = system_cores.get(system)
        sdir = os.path.join(roms_root, system)
        if not core or core in seen or not os.path.isdir(sdir):
            continue
        files = sorted(f for f in os.listdir(sdir) if os.path.isfile(os.path.join(sdir, f)))
        if files:
            plan.append((core, f"roms/{system}/{files[0]}"))
            seen.add(core)
    return plan


def _q(s):
    return "'" + s.replace("'", "'\\''") + "'"


def build_guest_script(cores, plan, bios, bios_files=(), http="http://10.0.2.2:18080", sample_prefix="staging/arcade_samples", timeout=20):
    """Script sh para la VM. Cada linea de resultado: SMOKE|<tipo>|<nombre>|<estado>|<detalle>."""
    rom_for = dict(plan)
    lines = [
        "# smoke-cores (generado)",
        "mkdir -p /tmp/smoke/system",
        "chmod 777 /tmp/smoke /tmp/smoke/system",
        "if timeout -t 1 true 2>/dev/null; then TO='timeout -t'; else TO=timeout; fi",
        f"CORES={_q(CORES_DIR)}",
        "RA=$(command -v retroarch || echo /usr/local/bin/retroarch)",
        # Espera al servidor X (la TV lo arranca en el segundo plano); no se fija DISPLAY: se lee del socket.
        "for i in $(seq 1 75); do ls /tmp/.X11-unix/X* >/dev/null 2>&1 && break; sleep 2; done",
        "XS=$(ls /tmp/.X11-unix 2>/dev/null | head -n 1 | sed 's/^X/:/')",
        # Usuario de la TV (el mismo que lanza RetroArch en produccion); no se corre como root.
        "U=$(ps -o user,args 2>/dev/null | awk '/aegis-ui/ && !/awk/ {print $1; exit}')",
        '[ -n "$U" ] && [ "$U" != root ] || U=tc',
        'echo "SMOKE|entorno|x_display|OK|DISPLAY=${XS:-ninguno} usuario=$U"',
        "cat >/tmp/smoke/run1.sh <<'EOS'",
        "#!/bin/sh",
        "# $1=DISPLAY $2=segundos $3=RetroArch $4=nucleo $5=ROM $6=log",
        'export DISPLAY="$1" HOME=/home/tc XDG_RUNTIME_DIR="/run/user/$(id -u)"',
        "if timeout -t 1 true 2>/dev/null; then T='timeout -t'; else T=timeout; fi",
        'exec $T "$2" "$3" --verbose --log-file "$6" -c /tmp/smoke/ra.cfg -L "$4" "$5"',
        "EOS",
        "chmod 755 /tmp/smoke/run1.sh",
        'if "$RA" --version >/tmp/smoke/ra_version.txt 2>&1; then',
        '  echo "SMOKE|retroarch|version|OK|$(head -n 1 /tmp/smoke/ra_version.txt | tr \'|\' \' \')"',
        "else",
        '  echo "SMOKE|retroarch|version|FALLA|no arranca: $(tail -n 1 /tmp/smoke/ra_version.txt | tr \'|\' \' \')"',
        "fi",
        'printf \'system_directory = "/tmp/smoke/system"\\naudio_driver = "null"\\n\' > /tmp/smoke/ra.cfg',
        "chmod 644 /tmp/smoke/ra.cfg",
    ]
    for f in bios_files:  # BIOS de muestra (por ejemplo neogeo.zip) para que la ROM pueda arrancar
        q = urllib.parse.quote(f"{sample_prefix}/bios/{f}", safe="/")
        lines.append(f"wget -T 30 -qO {_q('/tmp/smoke/system/' + f)} {_q(http + '/' + q)} 2>/dev/null || true")
    for core in cores:
        rom = rom_for.get(core)
        lines += [
            f"C={_q(core)}",
            'if [ ! -f "$CORES/$C" ]; then echo "SMOKE|core|$C|FALLA|no existe en $CORES"; else',
            "  if command -v ldd >/dev/null 2>&1; then",
            '    MISSING=$(ldd "$CORES/$C" 2>&1 | grep "not found" | awk \'{print $1}\' | tr "\\n" " ")',
            '    if [ -n "$MISSING" ]; then echo "SMOKE|core|$C|FALLA|faltan librerias: $MISSING"; else echo "SMOKE|core|$C|OK|carga (ldd limpio)"; fi',
            '  else echo "SMOKE|core|$C|OMITIDO|sin ldd en la VM"; fi',
        ]
        if rom:
            shown = re.sub(r"[^A-Za-z0-9 ._()-]", "_", os.path.basename(rom))  # solo para mostrar: nada que el sh interprete
            q = urllib.parse.quote(f"{sample_prefix}/{rom}", safe="/")
            dest = "/tmp/smoke/rom_" + re.sub(r"[^A-Za-z0-9_.-]", "_", os.path.basename(rom))
            lines += [
                f"  if wget -T 30 -qO {_q(dest)} {_q(http + '/' + q)} 2>/dev/null; then",
                '    LOG="/tmp/smoke/log_$C.txt"; : > "$LOG"; chmod 666 "$LOG"',
                f'    chmod 644 {_q(dest)}',
                '    if [ -z "$XS" ]; then echo "SMOKE|rom|$C|OMITIDO|no hay servidor X (la TV no arranco)"; else',
                f'    su "$U" -c "sh /tmp/smoke/run1.sh $XS {int(timeout)} $RA $CORES/$C {dest} $LOG" >/dev/null 2>&1',
                "    RC=$?",
                '    TAIL=$(tail -n 4 "$LOG" 2>/dev/null | tr "\\n|" "  ")',
                f'    case "$RC" in 0|124|137|143) echo "SMOKE|rom|$C|OK|{shown} rc=$RC $TAIL";;'
                f' *) echo "SMOKE|rom|$C|FALLA|{shown} rc=$RC $TAIL";; esac',
                "    fi",
                "  else",
                f'    echo "SMOKE|rom|$C|OMITIDO|no se pudo bajar la ROM de muestra"',
                "  fi",
            ]
        else:
            lines.append('  echo "SMOKE|rom|$C|OMITIDO|sin ROM de muestra"')
        lines.append("fi")
    lines.append('BIOSDIRS=$(ls -d /mnt/*/arcade/bios /home/tc/.aegis/arcade/bios /tmp/smoke/system 2>/dev/null)')
    for b in bios:
        lines.append(
            f"F={_q(b['file'])}; ST=FALTA; for d in $BIOSDIRS; do [ -e \"$d/$F\" ] && ST=OK; done; "
            f"echo \"SMOKE|bios|{b['file']}|$ST|{b['level']}\""
        )
    lines.append('echo "SMOKE|fin|fin|OK|"')
    return "\n".join(lines) + "\n"


def parse_output(text):
    rows = []
    for line in text.splitlines():
        line = line.strip()
        if line.startswith("SMOKE|"):
            parts = line.split("|", 4)
            if len(parts) == 5:
                rows.append(dict(zip(("tag", "kind", "name", "status", "detail"), parts)))
    return rows


def summarize(rows, bios):
    """Texto markdown con cores, ROMs y BIOS. Una BIOS de un grupo vale si cualquiera del grupo esta."""
    by_kind = {}
    for r in rows:
        by_kind.setdefault(r["kind"], []).append(r)
    out = ["# smoke-cores", ""]
    if not any(r["kind"] == "fin" for r in rows):
        out += ["**AVISO: la salida no llego al final; el script se cortó o dio timeout.**", ""]
    for r in by_kind.get("retroarch", []):
        out.append(f"RetroArch: {r['status']} {r['detail']}")
    for title, kind in (("Carga del nucleo", "core"), ("ROM de muestra", "rom")):
        out += ["", f"## {title}", "", "| Nucleo | Estado | Detalle |", "|---|---|---|"]
        for r in by_kind.get(kind, []):
            out.append(f"| {r['name']} | {r['status']} | {r['detail'][:160]} |")
    out += ["", "## BIOS del catalogo", "", "| Archivo | Nivel | Grupo | Sistemas | Estado |", "|---|---|---|---|---|"]
    status = {r["name"]: r["status"] for r in by_kind.get("bios", [])}
    group_ok = {b["group"] for b in bios if b["group"] and status.get(b["file"]) == "OK"}
    for b in bios:
        st = status.get(b["file"], "?")
        if st != "OK" and b["group"] in group_ok:
            st = "cubierta por el grupo"
        out.append(f"| {b['file']} | {b['level']} | {b['group']} | {', '.join(b['systems'])} | {st} |")
    fails = [r for r in rows if r["status"] == STATUS_FAIL and r["kind"] in ("core", "rom", "retroarch")]
    miss = [
        b["file"] for b in bios
        if b["level"] == "required" and status.get(b["file"]) != "OK" and b["group"] not in group_ok
    ]
    out += ["", f"Fallas de nucleo/ROM: {len(fails)}. BIOS requeridas que faltan: {len(miss)}" + (f" ({', '.join(miss)})" if miss else "") + "."]
    return "\n".join(out) + "\n", len(fails)
