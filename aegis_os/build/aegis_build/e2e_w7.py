"""Casos QEMU de la Oleada 7 (ajustes por capas, energia, WOL, red/sistema/hora) y de la 7D (actualizar desde GitHub).

Modulo NUEVO, listo para enganchar. NO lo llama nadie todavia: aegisctl.py y e2e.py tienen otro dueno. Ver
docs/handover/w7_verificacion.md ("Como engancharlo"). Reusa Ctx, Vm, http y las utilidades de e2e.py / vmtest.py.

Casos (se pueden pedir con `--cases`):
  w7_prefs        aspecto solo a UN juego: el otro juego no cambia; solo se guarda lo cambiado; valores malos se rechazan.
  w7_power        power_caps en una VM sin cpufreq, power_set, cuenta atras de apagado (iniciar y cancelar), WOL segun la NIC.
  w7_sys          sys_about, sys_storage, sys_time_set + reloj, hw_net_test en la red de QEMU, sys_reset_settings
                  (y arranque con valores de fabrica si hay disco instalado).
  w7_api_contract /api/status sigue igual para la APK 1.1.0 y trae power.{wol_supported,wol_enabled,mac}.
  w7_update_net   el host imita a api.github.com por https: firma buena aplica, firma mala/sin firma/archivo cambiado se rechazan.

Los cuatro primeros comparten UNA VM (disco instalado copiado, o la ISO en vivo si no hay disco). w7_update_net usa
otra VM con una copia del disco instalado. Una sola QEMU a la vez, como el resto.

Un comando que aun no existe en aegisd (responde "unknown cmd") deja el caso en "omitido", no en "fallo".
Los comandos se mandan por el socket de aegisd DENTRO de la VM (nc -U /tmp/aegisd.sock); si la imagen no trae nc -U
el caso queda "bloqueado" con el motivo.
"""

import http.server as hs
import json
import os
import re
import shutil
import threading
import time

from . import qemu, updpack
from . import e2e
from .e2e import Ctx, parse_kv
from .vmtest import Vm, http

W7_GROUP = ("w7_prefs", "w7_power", "w7_input", "w7_install_row", "w7_sys", "w7_api_contract")
ALL_W7_CASES = W7_GROUP + ("w7_update_net",)

HOST_FROM_GUEST = "10.0.2.2"  # el host visto desde la red de usuario de QEMU

TEST_PREF_SYSTEM = "snes"
GAME_A, GAME_B = "Juego A.sfc", "Juego B.sfc"


class Skip(Exception):
    """El caso no se puede probar ahora (comando que falta, sin disco instalado...)."""


class Blocked(Exception):
    """El entorno no deja probar (sin nc -U, sin memoria...)."""


# ---------------------------------------------------------------- transporte: socket de aegisd dentro de la VM

def sock_cmd(vm, obj, timeout=60):
    """Manda un comando JSON al socket de aegisd dentro de la VM. Devuelve el dict de respuesta.
    Skip si aegisd responde 'unknown cmd'. Blocked si no hay forma de hablar con el socket."""
    data = json.dumps(obj, separators=(",", ":"))
    if "'" in data:
        raise ValueError("el JSON no puede llevar comillas simples")
    rc, out = vm.sh(f"/usr/local/bin/aegis-ui --socket /tmp/aegisd.sock --send '{data}'; echo SOCK_RC=$?", timeout=timeout + 30)
    line = next((ln for ln in out.splitlines() if ln.lstrip().startswith("{")), "")
    if not line:
        raise Blocked(f"sin respuesta del socket (aegis-ui --send no disponible?): {out[-200:]!r}")
    try:
        resp = json.loads(line)
    except ValueError as exc:
        raise Blocked(f"respuesta que no es JSON: {line[:200]!r}") from exc
    if resp.get("ok") is False and str(resp.get("error", "")).startswith(("unknown cmd", "unknown_cmd")):
        raise Skip(f"aegisd todavia no tiene el comando {obj.get('cmd')}")
    return resp


def _err(resp):
    return resp.get("error") if isinstance(resp, dict) and not resp.get("ok") else None


def _expect_error(bad, label, resp, code):
    got = _err(resp)
    if got != code:
        bad.append(f"{label}: se esperaba error {code!r} y llego {got!r} ({json.dumps(resp)[:160]})")


def _expect_ok(bad, label, resp):
    if not (isinstance(resp, dict) and resp.get("ok")):
        bad.append(f"{label}: no dio ok ({json.dumps(resp)[:200]})")
        return False
    return True


def _eff(resp, key):
    """Valor efectivo de un ajuste en la respuesta de retro_prefs_get / retro_pref_set."""
    return (((resp.get("prefs") or {}).get("effective") or {}).get(key) or {}).get("value")


# ---------------------------------------------------------------- casos

def case_prefs(ctx, vm, info):
    bad = []
    a = {"system": TEST_PREF_SYSTEM, "file": GAME_A}
    b = {"system": TEST_PREF_SYSTEM, "file": GAME_B}
    sock_cmd(vm, {"cmd": "retro_prefs_reset", "scope": "game", **a})
    sock_cmd(vm, {"cmd": "retro_prefs_reset", "scope": "game", **b})
    r = sock_cmd(vm, {"cmd": "retro_pref_set", "scope": "game", "key": "aspect", "value": "4_3", **a})
    if _expect_ok(bad, "aspect solo al juego A", r) and _eff(r, "aspect") != "4_3":
        bad.append(f"el juego A no quedo con aspect=4_3: {_eff(r, 'aspect')!r}")
    ra = sock_cmd(vm, {"cmd": "retro_prefs_get", **a})
    rb = sock_cmd(vm, {"cmd": "retro_prefs_get", **b})
    if _eff(ra, "aspect") != "4_3":
        bad.append("el juego A perdio su aspecto al leerlo de nuevo")
    if _eff(rb, "aspect") not in ("core", None):
        bad.append(f"el juego B cambio de aspecto sin que nadie lo pidiera: {_eff(rb, 'aspect')!r}")
    src = ((((rb.get("prefs") or {}).get("effective") or {}).get("aspect")) or {}).get("source")
    if src not in ("default", None):
        bad.append(f"el aspecto del juego B viene de {src!r}, deberia ser 'default'")
    info["effective_B"] = (rb.get("prefs") or {}).get("effective")
    # Solo se guarda lo que el dueno cambio.
    rc, out = vm.sh("for f in $(find / -name retro_prefs.json -not -path '/proc/*' 2>/dev/null | head -n 3); do echo \"PREFS_FILE=$f\"; cat $f; echo; done", timeout=60)
    m = re.search(r"PREFS_FILE=(\S+)\s+(\{.*\})", out, re.S)
    if not m:
        bad.append("no se encontro retro_prefs.json en la VM")
    else:
        try:
            saved = json.loads(m.group(2))
            txt = json.dumps(saved)
            if GAME_B in txt:
                bad.append("el archivo de ajustes menciona al juego B")
            if "vsync" in txt or "rewind" in txt:
                bad.append("el archivo guarda ajustes que nadie cambio")
        except ValueError:
            bad.append("retro_prefs.json no es JSON valido")
    # Lista blanca: nada raro entra.
    for label, body, code in (
        ("clave desconocida", {"key": "system_directory", "value": "/"}, "invalid_key"),
        ("valor fuera de lista", {"key": "aspect", "value": "7_1"}, "invalid_value"),
        ("capa no permitida", {"scope": "game", "key": "vsync", "value": "on"}, None),
        ("juego con ruta", {"file": "../x.sfc", "key": "rewind", "value": True}, "invalid_file"),
    ):
        req = {"cmd": "retro_pref_set", "scope": "game", "key": "rewind", "value": True, **a}
        req.update(body)
        resp = sock_cmd(vm, req)
        if code is None:
            if resp.get("ok"):
                bad.append(f"{label}: se acepto y no debia")
        else:
            _expect_error(bad, label, resp, code)
    # El .cfg armado (si un lanzamiento de prueba lo dejo): debe llevar solo lo cambiado del juego A.
    rc, out = vm.sh("f=$(find / -name aegis_players.cfg -not -path '/proc/*' 2>/dev/null | head -n 1); [ -n \"$f\" ] && { echo CFG_FILE=$f; cat $f; } || echo CFG_FILE=ninguno", timeout=60)
    info["cfg_found"] = "CFG_FILE=ninguno" not in out
    if info["cfg_found"] and "video_aspect_ratio_auto" in out and "aspect_ratio_index" not in out:
        bad.append("el .cfg tiene el aspecto a medias (falta aspect_ratio_index)")
    info["cfg_note"] = "sin lanzar un juego real el .cfg no se arma; la prueba del .cfg exacto esta en Go (internal/arcade)"
    sock_cmd(vm, {"cmd": "retro_prefs_reset", "scope": "game", **a})
    return bad


def case_power(ctx, vm, info):
    bad = []
    caps = sock_cmd(vm, {"cmd": "power_caps"})
    if not _expect_ok(bad, "power_caps", caps):
        return bad
    c = caps.get("caps") or {}
    info["caps"] = c
    rc, out = vm.sh("ls /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>&1 | head -n 1; echo ETH=$(ls /sys/class/net | grep -v -e lo -e wlan | head -n 1)", timeout=60)
    has_cpufreq = "No such file" not in out and "scaling_governor" in out.split("ETH=")[0] and "cannot" not in out
    if not has_cpufreq:
        if c.get("governor"):
            bad.append("la VM no tiene cpufreq y power_caps dice governor=true")
        _expect_error(bad, "perfil sin cpufreq", sock_cmd(vm, {"cmd": "power_set", "key": "profile", "value": "saver"}), "no_cpufreq")
    r = sock_cmd(vm, {"cmd": "power_set", "key": "idle_off_min", "value": 45})
    _expect_error(bad, "idle_off_min fuera de lista", r, "invalid_value")
    r = sock_cmd(vm, {"cmd": "power_set", "key": "idle_off_min", "value": 30})
    if _expect_ok(bad, "idle_off_min=30", r) and (r.get("power") or {}).get("idle_off_min") != 30:
        bad.append("idle_off_min no quedo en 30")
    # Cuenta atras: 5 s es el minimo; se inicia y se cancela antes de llegar a cero (la VM NO debe apagarse).
    r = sock_cmd(vm, {"cmd": "power_pending", "action": "poweroff", "seconds": 60})
    if _expect_ok(bad, "iniciar cuenta atras", r):
        p = r.get("pending") or {}
        info["pending_start"] = p
        if not p.get("pending") or not (0 < p.get("seconds_left", 0) <= 60):
            bad.append(f"la cuenta atras no esta corriendo: {p}")
        time.sleep(6)
        p2 = (sock_cmd(vm, {"cmd": "power_pending"}).get("pending") or {})
        if p2.get("pending") and p2.get("seconds_left", 99) >= p.get("seconds_left", 0):
            bad.append("la cuenta atras no baja")
    r = sock_cmd(vm, {"cmd": "power_cancel"})
    _expect_ok(bad, "power_cancel", r)
    p3 = (sock_cmd(vm, {"cmd": "power_pending"}).get("pending") or {})
    if p3.get("pending"):
        bad.append("despues de cancelar la cuenta atras sigue corriendo")
    r = sock_cmd(vm, {"cmd": "power_pending", "action": "reboot"})
    _expect_error(bad, "accion invalida", r, "invalid_action")
    sock_cmd(vm, {"cmd": "power_set", "key": "idle_off_min", "value": 0})
    time.sleep(2)
    alive, _ = http("/api/status", timeout=10)
    if alive != 200:
        bad.append("aegisd no responde despues de la prueba de apagado")
    # WOL segun la NIC virtual: lo que dice aegisd debe coincidir con lo que dice ethtool.
    eth = (re.search(r"ETH=(\S*)", out) or [None, ""])[1]
    rc, et = vm.sh(f"command -v ethtool >/dev/null 2>&1 && ethtool {eth} 2>&1 | grep -i 'Wake-on' || echo SIN_ETHTOOL", timeout=60)
    supports_g = bool(re.search(r"Supports Wake-on:\s*\S*g", et))
    info["wol_ethtool"] = et.strip()[:200]
    if bool(c.get("wol")) != supports_g:
        bad.append(f"power_caps.wol={c.get('wol')} pero ethtool dice soporta_g={supports_g}")
    r = sock_cmd(vm, {"cmd": "power_set", "key": "wol", "value": True})
    if supports_g:
        if _expect_ok(bad, "wol on", r):
            rc, et2 = vm.sh(f"ethtool {eth} 2>&1 | grep -i '^\\s*Wake-on:'", timeout=60)
            if "g" not in et2.split(":")[-1]:
                bad.append(f"se pidio WOL y ethtool dice {et2.strip()!r}")
            sock_cmd(vm, {"cmd": "power_set", "key": "wol", "value": False})
    else:
        _expect_error(bad, "wol sin tarjeta con soporte", r, "no_wol")
    return bad


def case_sys(ctx, vm, info):
    bad = []
    r = sock_cmd(vm, {"cmd": "sys_about"})
    if _expect_ok(bad, "sys_about", r):
        about = r.get("about") or r
        info["about_keys"] = sorted(about.keys())[:20] if isinstance(about, dict) else None
        blob = json.dumps(r).lower()
        for needle in ("psk", "pin\":", "password"):
            if needle in blob:
                bad.append(f"sys_about trae algo que parece un secreto ({needle})")
        for k in ("version", "arch", "ram_mb"):
            if k not in about and k not in r:
                bad.append(f"sys_about no trae {k}")
    r = sock_cmd(vm, {"cmd": "sys_storage"})
    if _expect_ok(bad, "sys_storage", r):
        vols = (r.get("storage") or r).get("volumes")
        if not vols:
            bad.append("sys_storage no lista ningun volumen")
        else:
            for v in vols:
                if v.get("free_mb", 0) > v.get("total_mb", 0):
                    bad.append(f"volumen {v.get('mount')}: libre mayor que total")
    r = sock_cmd(vm, {"cmd": "sys_usb_eject", "mount": "/"})
    if r.get("ok") or r.get("error") not in ("invalid_mount", "not_found", "not_removable"):
        bad.append(f"sys_usb_eject sobre '/' dio {r.get('error')!r} (se esperaba invalid_mount, not_found o not_removable)")
    # Hora: zona y formato, y que el reloj del sistema siga la zona.
    t = sock_cmd(vm, {"cmd": "sys_time_get"})
    if _expect_ok(bad, "sys_time_get", t):
        td = t.get("time") or t
        zones = td.get("zones") or []
        pick = next((z for z in zones if "santiago" in json.dumps(z).lower()), zones[0] if zones else None)
        if not pick:
            bad.append("sys_time_get no trae lista de zonas")
        else:
            zid = pick.get("id") if isinstance(pick, dict) else pick
            _expect_error(bad, "zona invalida", sock_cmd(vm, {"cmd": "sys_time_set", "tz": "Marte/Olimpo"}), "invalid_tz")
            r = sock_cmd(vm, {"cmd": "sys_time_set", "tz": zid, "format": "12"})
            _expect_error(bad, "formato de hora invalido", sock_cmd(vm, {"cmd": "sys_time_set", "format": "99"}), "invalid_format")
            if _expect_ok(bad, "sys_time_set", r):
                t2 = sock_cmd(vm, {"cmd": "sys_time_get"})
                d2 = t2.get("time") or t2
                if d2.get("tz") != zid or str(d2.get("format")) != "12":
                    bad.append(f"la hora no quedo guardada: tz={d2.get('tz')!r} format={d2.get('format')!r}")
                rc, o = vm.sh("echo TZFILE=$(cat /etc/TZ 2>/dev/null); echo OFFSET=$(TZ=$(cat /etc/TZ 2>/dev/null) date +%z)", timeout=60)
                kv = parse_kv(o)
                info["clock"] = {"tz": zid, "tzfile": kv.get("TZFILE"), "offset": kv.get("OFFSET")}
                if "santiago" in json.dumps(pick).lower() and kv.get("OFFSET") not in ("-0300", "-0400"):
                    bad.append(f"el reloj de la VM no sigue la zona de Chile: {kv.get('OFFSET')}")
    # Red de QEMU: puerta 10.0.2.2, DNS 10.0.2.3.
    r = sock_cmd(vm, {"cmd": "hw_net_test"}, timeout=40)
    if _expect_ok(bad, "hw_net_test", r):
        nt = r.get("net_test") or r
        steps = {s.get("name"): s for s in nt.get("steps") or []}
        info["net_steps"] = {k: v.get("ok") for k, v in steps.items()}
        if not steps.get("gateway", {}).get("ok"):
            bad.append("la prueba de red no llega a la puerta de enlace de QEMU (10.0.2.2)")
        if "verdict" not in nt:
            bad.append("hw_net_test no trae veredicto")
    r = sock_cmd(vm, {"cmd": "hw_net_info"})
    if r.get("ok"):
        ni = r.get("net") or r
        if not str(ni.get("ip", "")).startswith("10.0.2."):
            bad.append(f"hw_net_info: la IP no es la de QEMU: {ni.get('ip')!r}")
    # Registros sin secretos.
    r = sock_cmd(vm, {"cmd": "sys_logs", "source": "aegisd", "lines": 50})
    if r.get("ok") and re.search(r"psk\s*=|pin\"?\s*[:=]\s*\"?\d{4}", json.dumps(r), re.I):
        bad.append("sys_logs deja ver una clave o un PIN")
    _expect_error(bad, "fuente de registros invalida", sock_cmd(vm, {"cmd": "sys_logs", "source": "../etc/shadow"}), "invalid_source")
    # Restablecer: sin confirmar no hace nada.
    sock_cmd(vm, {"cmd": "retro_pref_set", "scope": "global", "key": "show_fps", "value": True})
    _expect_error(bad, "reset sin confirmar", sock_cmd(vm, {"cmd": "sys_reset_settings"}), "confirm_required")
    g = sock_cmd(vm, {"cmd": "retro_prefs_get"})
    if _eff(g, "show_fps") != "true":
        bad.append("sys_reset_settings sin confirmar borro un ajuste")
    r = sock_cmd(vm, {"cmd": "sys_reset_settings", "confirm": "RESET"})
    if _expect_ok(bad, "reset confirmado", r):
        rc, o = vm.sh("ls -d /mnt/*/aegis*/backup* /mnt/*/*reset* 2>/dev/null | head -n 3; echo FIN", timeout=60)
        info["reset_copy"] = o.strip()[:200]
        g = sock_cmd(vm, {"cmd": "retro_prefs_get"})
        if _eff(g, "show_fps") not in ("false", None):
            bad.append("despues del reset show_fps sigue activo")


def case_api_contract(ctx, vm, info):
    """/api/status (lo que lee la APK 1.1.0) no pierde campos y trae power.* (lo que lee la APK 1.2.2)."""
    bad = []
    code, st = http("/api/status", timeout=15)
    if code != 200 or not isinstance(st, dict):
        return [f"/api/status dio {code}"]
    info["status_keys"] = sorted(st.keys())
    # Campos que la APK 1.1.0 ya leia: si alguno falta, la app vieja deja de funcionar.
    for k in ("protocol_version", "ip", "tcp_port", "http_port", "pin_enabled", "connected_count", "active_mode"):
        if k not in st:
            bad.append(f"/api/status ya no trae {k} (la APK 1.1.0 lo lee)")
    pw = st.get("power")
    if pw is None:
        bad.append("/api/status no trae el bloque power")
    else:
        if set(pw.keys()) != {"wol_supported", "wol_enabled", "mac"}:
            bad.append(f"power debe tener exactamente wol_supported, wol_enabled y mac: {sorted(pw.keys())}")
        if not isinstance(pw.get("wol_supported"), bool) or not isinstance(pw.get("wol_enabled"), bool):
            bad.append("power.wol_* debe ser true/false")
        mac = pw.get("mac", "")
        if mac and not re.fullmatch(r"([0-9a-f]{2}:){5}[0-9a-f]{2}", mac):
            bad.append(f"power.mac no es una MAC: {mac!r}")
        if not pw.get("wol_supported") and mac:
            bad.append("hay MAC pero WOL no es soportado (la MAC es la de la tarjeta con WOL)")
    blob = json.dumps(st).lower()
    if st.get("pin"):
        bad.append("/api/status entrega el PIN a quien no esta en la propia TV")
    for needle in ("psk", "password", "private"):
        if needle in blob:
            bad.append(f"/api/status trae algo que parece secreto: {needle}")
    return bad


# ---------------------------------------------------------------- 7D: actualizar desde GitHub (servidor falso en el host)
#
# aegisd (internal/updatenet) solo habla https con api.github.com: la fuente (update_source_set) es {owner, repo} y no se
# puede apuntar a un servidor http. Para probarlo SIN tocar aegisd, el host imita a GitHub por https:
#   1. un certificado de prueba para api.github.com (cryptography, ya instalado por updsign.py);
#   2. en la VM: /etc/hosts manda api.github.com a 10.0.2.2, y el certificado se agrega a los de confianza del sistema;
#   3. el host escucha en el puerto 443 y sirve /repos/<owner>/<repo>/releases/latest y /dl/<archivo>.
# Si aegisd ya habia hecho una consulta https antes (Go lee los certificados una sola vez), el caso queda "bloqueado"
# con ese motivo: reiniciar aegisd en la VM antes del caso, o correr este caso en una VM recien arrancada.

FAKE_HOST = "api.github.com"
FAKE_PORT = 443
KEYS_ENV = "AEGIS_W7_KEYS_DIR"  # carpeta con private.key/public.key del release REAL (la que aegisd confia). Opcional.
FAKE_VERSION = "99.0.0"          # mayor que cualquier version instalada
OTHER_VERSION = "0.0.1"


def make_test_cert(workdir):
    """Certificado autofirmado para api.github.com. Devuelve (cert_pem_path, key_pem_path). Requiere `cryptography`."""
    import datetime
    from cryptography import x509
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import ec
    from cryptography.x509.oid import NameOID
    key = ec.generate_private_key(ec.SECP256R1())
    name = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, FAKE_HOST)])
    now = datetime.datetime.now(datetime.timezone.utc)
    cert = (x509.CertificateBuilder().subject_name(name).issuer_name(name).public_key(key.public_key())
            .serial_number(x509.random_serial_number()).not_valid_before(now - datetime.timedelta(days=1))
            .not_valid_after(now + datetime.timedelta(days=7))
            .add_extension(x509.SubjectAlternativeName([x509.DNSName(FAKE_HOST)]), critical=False)
            .add_extension(x509.BasicConstraints(ca=True, path_length=None), critical=True)
            .sign(key, hashes.SHA256()))
    cp, kp = os.path.join(workdir, "fake_github.crt"), os.path.join(workdir, "fake_github.key")
    with open(cp, "wb") as fh:
        fh.write(cert.public_bytes(serialization.Encoding.PEM))
    with open(kp, "wb") as fh:
        fh.write(key.private_bytes(serialization.Encoding.PEM, serialization.PrivateFormat.PKCS8, serialization.NoEncryption()))
    return cp, kp


def build_release_tar(workdir, version, keys_dir=None, sign=True, tamper=False):
    """Paquete chico (updpack) -> .tar con manifest.sig (updsign.pack). Devuelve los bytes del .tar.
    keys_dir None + sign=True: se firma con una clave de usar y tirar (firma de OTRA clave: aegisd debe rechazarla).
    sign=False: sin manifest.sig. tamper=True: se cambia un byte de un archivo DESPUES de firmar."""
    import tarfile
    import io
    from . import updsign
    src = os.path.join(workdir, f"src_{version}")
    for rel, data in (("boot/vmlinuz64", b"K" * 4096), ("boot/aegis_initrd.gz", b"I" * 4096),
                      ("aegis_tce/optional/aegis.tcz", b"T" * 2048), ("aegis_tce/onboot.lst", b"aegis.tcz\n")):
        p = os.path.join(src, *rel.split("/"))
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "wb") as fh:
            fh.write(data)
    out = os.path.join(workdir, f"pkg_{version}_{'s' if sign else 'u'}{'t' if tamper else ''}")
    shutil.rmtree(out, ignore_errors=True)
    updpack.make_package(src, out, version)
    kd = keys_dir
    if sign and not kd:
        kd = os.path.join(workdir, "throwaway_keys")
        if not os.path.isdir(kd):
            updsign.keygen(kd)
    tar_path = os.path.join(workdir, f"aegis-update-{version}{'-s' if sign else '-u'}{'-t' if tamper else ''}.tar")
    if sign:
        updsign.pack(out, tar_path, kd)
    else:
        with tarfile.open(tar_path, "w") as tf:
            for root, _d, names in os.walk(out):
                for n in sorted(names):
                    full = os.path.join(root, n)
                    tf.add(full, arcname=os.path.relpath(full, out).replace(os.sep, "/"))
    with open(tar_path, "rb") as fh:
        data = fh.read()
    if tamper:
        # cambia un byte del contenido de aegis_initrd.gz dentro del tar (el manifiesto y la firma quedan intactos)
        i = data.find(b"I" * 64)
        data = data[:i] + b"X" + data[i + 1:]
    return data


class FakeGitHub:
    """Imita https://api.github.com: /repos/<o>/<r>/releases/latest y /dl/<archivo>. Un hilo, puerto 443, TLS de prueba."""

    def __init__(self, cert, key, port=FAKE_PORT):
        import ssl
        self.port, self.assets, self.tag, self.hits = port, {}, "v" + FAKE_VERSION, []
        outer = self

        class H(hs.BaseHTTPRequestHandler):
            def log_message(self, *a):  # silencio
                pass

            def do_GET(self):  # noqa: N802
                outer.hits.append(self.path)
                if re.fullmatch(r"/repos/[^/]+/[^/]+/releases/latest", self.path):
                    base = f"https://{FAKE_HOST}/dl/"
                    body = json.dumps({"tag_name": outer.tag, "name": outer.tag, "body": "Version de prueba (e2e)", "prerelease": False,
                                       "draft": False, "assets": [{"name": n, "size": len(d), "browser_download_url": base + n}
                                                                  for n, d in outer.assets.items()]}).encode()
                elif self.path.startswith("/dl/") and self.path[4:] in outer.assets:
                    body = outer.assets[self.path[4:]]
                else:
                    self.send_error(404)
                    return
                self.send_response(200)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

        self.srv = hs.ThreadingHTTPServer(("0.0.0.0", port), H)
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(cert, key)
        self.srv.socket = ctx.wrap_socket(self.srv.socket, server_side=True)
        self.th = threading.Thread(target=self.srv.serve_forever, daemon=True)

    def set_release(self, name, data, tag=None):
        self.assets = {name: data}
        self.tag = tag or ("v" + FAKE_VERSION)

    def __enter__(self):
        self.th.start()
        return self

    def __exit__(self, *exc):
        self.srv.shutdown()
        self.srv.server_close()


TRUST_SCRIPT = r"""grep -q " __HOST__" /etc/hosts 2>/dev/null || echo "__IP__ __HOST__" >> /etc/hosts
for f in /etc/ssl/certs/ca-certificates.crt /usr/local/etc/ssl/certs/ca-certificates.crt; do
  mkdir -p "$(dirname $f)"; [ -f "$f" ] || : > "$f"
  cat >> "$f" <<'AEGIS_CERT_EOF'
__CERT__
AEGIS_CERT_EOF
done
echo "TRUST_FIN=1"
"""


def _net_job(vm, timeout=420):
    """Espera a que el trabajo de update_net_download termine. Devuelve (respuesta, job)."""
    t0, last = time.time(), {}
    while time.time() - t0 < timeout:
        last = sock_cmd(vm, {"cmd": "update_net_status"})
        job = last.get("job") or {}
        if job.get("done"):
            return last, job
        time.sleep(3)
    return last, last.get("job") or {}


def _no_package_left(vm):
    rc, o = vm.sh("D=$(dirname \"$(readlink -f /etc/sysconfig/tcedir)\"); ls -d $D/AEGIS_UPDATE/net-* 2>/dev/null | head -n 3; echo FIN", timeout=60)
    return "net-" not in o, o.strip()[-200:]


def case_update_net(ctx):
    case, title = "w7_update_net", "Actualizar desde GitHub (servidor falso): firma buena aplica, firma mala se rechaza"
    t0 = time.time()
    src = ctx.state.get("installed_uefi")
    if not src or not os.path.isfile(src):
        return ctx.record(case, title, "omitido", "falta el disco instalado del caso (a)", 0)
    work = os.path.join(ctx.out_dir, "w7_update_net")
    os.makedirs(work, exist_ok=True)
    disk = ctx.path("w7_update_net.img")
    shutil.copyfile(src, disk)
    keys_dir = os.environ.get(KEYS_ENV) or None
    if keys_dir and not os.path.isfile(os.path.join(keys_dir, "private.key")):
        keys_dir = None
    bad, info = [], {}
    try:
        try:
            cert, key = make_test_cert(work)
        except ImportError as exc:
            raise Skip(f"falta el modulo cryptography: {exc}")
        with FakeGitHub(cert, key) as gh, Vm(ctx.log, ctx.out_dir, uefi_disk=disk) as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, f"{case}_boot"))
            if boot["http_s"] is None:
                raise Blocked("el sistema instalado no respondio HTTP 200")
            vm.wait_serial(timeout=180)
            with open(cert, "r", encoding="ascii") as fh:
                pem = fh.read().strip()
            rc, o = vm.sh(TRUST_SCRIPT.replace("__HOST__", FAKE_HOST).replace("__IP__", HOST_FROM_GUEST).replace("__CERT__", pem), timeout=60)
            if "TRUST_FIN=1" not in o:
                raise Blocked("no se pudo preparar /etc/hosts y los certificados en la VM")
            # fuente: nombres raros se rechazan; la normal se acepta
            _expect_error(bad, "fuente con nombre raro", sock_cmd(vm, {"cmd": "update_source_set", "owner": "../x", "repo": "y"}), "bad_source")
            if _expect_ok(bad, "update_source_set", sock_cmd(vm, {"cmd": "update_source_set", "owner": "PiruloS", "repo": "AegisOS"})):
                st = sock_cmd(vm, {"cmd": "update_net_status"})
                if (st.get("source") or {}).get("repo") != "AegisOS":
                    bad.append(f"update_net_status no muestra la fuente: {st.get('source')}")
            # consulta: ve la version nueva
            gh.set_release(f"aegis-update-{FAKE_VERSION}.tar", build_release_tar(work, FAKE_VERSION, keys_dir=None, sign=True))
            chk = sock_cmd(vm, {"cmd": "update_net_check"}, timeout=60)
            if _err(chk) in ("no_network", "bad_response"):
                raise Blocked(f"aegisd no confia en el certificado de prueba o no llega al host ({_err(chk)}); reiniciar aegisd en la VM y repetir")
            info["check"] = chk.get("check") or _err(chk)
            if _expect_ok(bad, "update_net_check", chk) and not (chk.get("check") or {}).get("newer"):
                bad.append(f"el check no ve la version {FAKE_VERSION} como nueva: {chk.get('check')}")
            # 1) firma de OTRA clave, 2) sin firma, 3) archivo cambiado despues de firmar: los tres se rechazan.
            variants = [("firma de otra clave", dict(keys_dir=None, sign=True)),
                        ("sin firma", dict(keys_dir=None, sign=False))]
            if keys_dir:
                variants.append(("archivo cambiado", dict(keys_dir=keys_dir, sign=True, tamper=True)))
            else:
                info["archivo_cambiado"] = f"omitido: falta {KEYS_ENV} (clave real del release)"
            for label, kw in variants:
                gh.set_release(f"aegis-update-{FAKE_VERSION}.tar", build_release_tar(work, FAKE_VERSION, **kw))
                dl = sock_cmd(vm, {"cmd": "update_net_download", "apply": True}, timeout=60)
                _resp, job = _net_job(vm)
                info[label] = {"start": _err(dl) or "ok", "job": {k: job.get(k) for k in ("done", "ok", "step", "code")}}
                if job.get("ok"):
                    bad.append(f"{label}: el paquete se acepto y no debia")
                elif job.get("code") not in ("bad_signature", "bad_package"):
                    bad.append(f"{label}: codigo {job.get('code')!r} (se esperaba bad_signature o bad_package)")
                if job.get("applying"):
                    bad.append(f"{label}: se llego a aplicar")
                clean, left = _no_package_left(vm)
                if not clean:
                    bad.append(f"{label}: quedo un paquete en AEGIS_UPDATE: {left}")
                st = e2e._upd().get("state")
                if st not in ("idle", None):
                    bad.append(f"{label}: el estado de actualizacion es {st!r}")
            # 4) firma buena (clave real): descarga, verifica y aplica en la ranura libre. Solo con KEYS_ENV.
            if not keys_dir:
                info["firma_buena"] = f"omitido: falta {KEYS_ENV} (carpeta con private.key del release; no la subas a ningun lado)"
            else:
                gh.set_release(f"aegis-update-{FAKE_VERSION}.tar", build_release_tar(work, FAKE_VERSION, keys_dir=keys_dir, sign=True))
                _expect_ok(bad, "download (firma buena)", sock_cmd(vm, {"cmd": "update_net_download", "apply": True}, timeout=60))
                _resp, job = _net_job(vm)
                info["firma_buena"] = {k: job.get(k) for k in ("done", "ok", "step", "code", "applying", "apply_error", "version")}
                if not job.get("ok") or not job.get("applying"):
                    bad.append(f"firma buena rechazada o sin aplicar: {info['firma_buena']}")
                else:
                    ok, up = e2e._wait_update(lambda u: (u.get("job") or {}).get("done") is True, 600, ctx.log, "apply w7 net")
                    if not ok or not (up.get("job") or {}).get("ok"):
                        bad.append(f"el apply del paquete bajado no termino bien: {(up.get('job') or {})}")
                    elif up.get("state") != "pending_reboot":
                        bad.append(f"tras aplicar el estado es {up.get('state')!r} (se esperaba pending_reboot)")
                # una version que no es mayor se rechaza aunque este bien firmada
                gh.set_release(f"aegis-update-{OTHER_VERSION}.tar", build_release_tar(work, OTHER_VERSION, keys_dir=keys_dir, sign=True), tag="v" + OTHER_VERSION)
                sock_cmd(vm, {"cmd": "update_net_download", "apply": False}, timeout=60)
                _resp, job = _net_job(vm)
                info["version_vieja"] = {k: job.get(k) for k in ("ok", "code")}
                if job.get("ok"):
                    bad.append("se acepto una version que no es mayor que la instalada")
            # 5) servidor caido: un codigo claro, sin colgarse
            gh.srv.shutdown()
            r = sock_cmd(vm, {"cmd": "update_net_check"}, timeout=60)
            info["servidor_caido"] = _err(r)
            if r.get("ok"):
                bad.append("con el servidor caido update_net_check dijo que todo estaba bien")
            code, _ = http("/api/status", timeout=10)
            if code != 200:
                bad.append("aegisd dejo de responder con el servidor caido")
    except Skip as exc:
        return ctx.record(case, title, "omitido", str(exc), time.time() - t0, info)
    except (Blocked, MemoryError, PermissionError, OSError) as exc:
        return ctx.record(case, title, "bloqueado", f"{type(exc).__name__}: {exc}", time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    finally:
        try:
            os.remove(disk)
        except OSError:
            pass
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


# ---------------------------------------------------------------- 0.8.1: fila de instalar, teclado, cursor, botón Power

def _ui_status(vm):
    """Lee /tmp/aegis_ui_status.json de la TV (la TV lo reescribe cada ~1 s)."""
    rc, out = vm.sh("cat /tmp/aegis_ui_status.json 2>/dev/null; echo", timeout=30)
    m = re.search(r"\{.*\}", out, re.S)
    if not m:
        raise Blocked(f"la TV no escribio aegis_ui_status.json: {out[-200:]!r}")
    return json.loads(m.group(0))


def _ui_wait(vm, pred, timeout=15):
    """Espera hasta que pred(estado de la TV) sea verdad. Devuelve el ultimo estado."""
    t0, st = time.time(), {}
    while time.time() - t0 < timeout:
        st = _ui_status(vm)
        if pred(st):
            return st
        time.sleep(1.5)
    return st


def _key(k):
    qemu.monitor_cmd(f"sendkey {k}")
    time.sleep(0.6)


def _cpu_ui(vm, secs=10):
    """CPU de aegis-ui en reposo, en % de un nucleo: tiempo de CPU (utime+stime de /proc/PID/stat) en `secs` s.
    None si no se pudo leer. (top de busybox no deja leer una sola linea de forma fiable.)"""
    script = (
        "p=$(pidof aegis-ui | awk '{print $1}'); [ -n \"$p\" ] || { echo CPU_NONE; exit 0; }; "
        "a=$(awk '{print $14+$15}' /proc/$p/stat); sleep %d; b=$(awk '{print $14+$15}' /proc/$p/stat); "
        "echo CPU_TICKS=$((b-a)) HZ=$(getconf CLK_TCK 2>/dev/null || echo 100)" % secs
    )
    rc, out = vm.sh(script, timeout=secs + 60)
    m = re.search(r"CPU_TICKS=(-?\d+) HZ=(\d+)", out)
    if not m:
        return None
    ticks, hz = int(m.group(1)), int(m.group(2)) or 100
    return round(100.0 * ticks / hz / secs, 1)


def case_install_row(ctx, vm, info):
    """En vivo la TV muestra 'Instalar en Disco Interno'; en el disco instalado la oculta e install_start dice ya_instalado."""
    bad = []
    installed = bool(ctx.state.get("w7_installed_vm"))
    info["installed_vm"] = installed
    about = sock_cmd(vm, {"cmd": "sys_about"})
    info["live_media"] = about.get("live_media")
    if about.get("live_media") is installed:
        bad.append(f"sys_about live_media={about.get('live_media')!r} en una VM {'instalada' if installed else 'en vivo'}")
    st = _ui_wait(vm, lambda s: "install_row_hidden" in s and s.get("install_row_hidden") == installed, timeout=45)
    info["install_row_hidden"] = st.get("install_row_hidden")
    if "install_row_hidden" not in st:
        raise Skip("la TV de esta ISO no informa install_row_hidden (TV vieja)")
    if st.get("install_row_hidden") != installed:
        bad.append(f"fila de instalar: oculta={st.get('install_row_hidden')!r}, se esperaba {installed!r}")
    r = sock_cmd(vm, {"cmd": "install_start", "device": "/dev/aegis_no_existe"})
    info["install_start_error"] = r.get("error")
    if installed and r.get("error") != "ya_instalado":
        bad.append(f"install_start en disco instalado: error {r.get('error')!r}, se esperaba 'ya_instalado'")
    if not installed and r.get("error") == "ya_instalado":
        bad.append("install_start en vivo respondio ya_instalado")
    # Ajustes > Sistema: con la fila oculta, el foco nunca queda en la fila 0.
    _key("s")
    _ui_wait(vm, lambda s: s.get("modal") == 1, timeout=10)
    for _ in range(4):
        _key("down")  # categorias: 0 -> 4 (Sistema)
    _key("right")
    st = _ui_wait(vm, lambda s: s.get("modal") == 1, timeout=10)
    _key("up")
    _key("up")
    st = _ui_wait(vm, lambda s: True, timeout=3)
    time.sleep(1.5)
    st = _ui_status(vm)
    info["sistema_idx_tras_subir"] = st.get("settings_idx")
    if installed and st.get("settings_idx") == 0:
        bad.append("en disco instalado el foco llego a la fila oculta 0 de Sistema")
    qemu.screendump(os.path.join(ctx.dir, f"w7_install_row_{'instalado' if installed else 'vivo'}.png"))
    _key("esc")
    _key("esc")
    for _ in range(3):  # deja la TV en Inicio para el caso siguiente
        if _ui_wait(vm, lambda s: s.get("modal") == 0, timeout=6).get("modal") == 0:
            break
        _key("esc")
    return bad


def case_input(ctx, vm, info):
    """Teclado (Win, Esc, S, flechas), mouse (cursor visible) y botón Power (system_powerdown) con la TV."""
    bad = []
    info["cpu_ui_reposo_pct"] = _cpu_ui(vm)
    st = _ui_status(vm)
    if "cursor_visible" not in st:
        raise Skip("la TV de esta ISO no informa cursor_visible (TV vieja)")
    # S abre Ajustes, Windows vuelve a Inicio.
    _key("s")
    st = _ui_wait(vm, lambda s: s.get("modal") == 1, timeout=10)
    if st.get("modal") != 1:
        bad.append(f"tecla S: no se abrieron los Ajustes (modal={st.get('modal')!r})")
    _key("meta_l")
    st = _ui_wait(vm, lambda s: s.get("modal") == 0 and s.get("mode") == "streaming", timeout=10)
    if st.get("modal") != 0 or st.get("mode") != "streaming":
        bad.append(f"tecla Windows: no volvio a Inicio (modal={st.get('modal')!r}, mode={st.get('mode')!r})")
    # Esc cierra Ajustes.
    _key("s")
    _ui_wait(vm, lambda s: s.get("modal") == 1, timeout=10)
    _key("esc")
    _key("esc")
    st = _ui_wait(vm, lambda s: s.get("modal") == 0, timeout=10)
    if st.get("modal") != 0:
        bad.append(f"Esc no cerro los Ajustes (modal={st.get('modal')!r})")
    # Mouse: mover muestra el cursor de la TV.
    shot_a = os.path.join(ctx.dir, "w7_input_antes_mouse.png")
    shot_b = os.path.join(ctx.dir, "w7_input_tras_mouse.png")
    qemu.screendump(shot_a)
    for _ in range(4):
        qemu.monitor_cmd("mouse_move 40 30")
        time.sleep(0.3)
    st = _ui_wait(vm, lambda s: s.get("cursor_visible") is True, timeout=10)
    qemu.screendump(shot_b)
    info["cursor_tras_mover"] = st.get("cursor_visible")
    if st.get("cursor_visible") is not True:
        bad.append("el cursor no aparecio al mover el mouse")
    # Botón Power: QEMU manda el botón ACPI. Si aegisd lo lee, la TV pregunta; Esc dice No.
    pk = sock_cmd(vm, {"cmd": "power_key"})
    devices = ((pk.get("power_key") or {}).get("devices"))
    info["power_key_devices"] = devices
    if not pk.get("ok"):
        bad.append(f"power_key no dio ok: {json.dumps(pk)[:160]}")
    elif devices:
        qemu.monitor_cmd("system_powerdown")
        trace = []  # lo que dice aegisd en los primeros segundos (asking, acked): muestra si la TV hizo ack a tiempo
        for _ in range(4):
            v = sock_cmd(vm, {"cmd": "power_key"}).get("power_key") or {}
            trace.append((v.get("seq"), v.get("asking"), v.get("acked"), v.get("seconds_left")))
        info["power_key_trace"] = trace
        st = _ui_wait(vm, lambda s: s.get("power_ask") is True, timeout=12)
        info["power_presses"] = 1
        if st.get("power_ask") is not True:
            # Con tcg el invitado puede perder el evento ACPI. Solo se pulsa otra vez si aegisd NO esta preguntando
            # (una segunda pulsacion durante la pregunta apagaria el equipo).
            again = sock_cmd(vm, {"cmd": "power_key"})
            info["power_key_tras_1"] = again.get("power_key")
            if not (again.get("power_key") or {}).get("asking"):
                qemu.monitor_cmd("system_powerdown")
                info["power_presses"] = 2
                st = _ui_wait(vm, lambda s: s.get("power_ask") is True, timeout=12)
        info["power_ask"] = st.get("power_ask")
        qemu.screendump(os.path.join(ctx.dir, "w7_input_pregunta_apagar.png"))
        if st.get("power_ask") is not True:
            bad.append("el botón Power no mostro la pregunta en la TV")
        else:
            if st.get("cursor_visible") is not True:
                bad.append("el cursor no se ve en la pregunta de apagar")
            _key("esc")
            st = _ui_wait(vm, lambda s: s.get("power_ask") is False, timeout=8)
            if st.get("power_ask") is not False:
                bad.append("Esc no cerro la pregunta de apagar")
            time.sleep(6)  # sin ack pendiente: aegisd no debe apagar
            alive = sock_cmd(vm, {"cmd": "power_key"})
            if not alive.get("ok") or (alive.get("power_key") or {}).get("asking"):
                bad.append(f"tras decir No, power_key sigue preguntando: {json.dumps(alive)[:160]}")
    else:
        info["power_key_nota"] = "aegisd no ve ningun boton de encendido en esta VM (devices=0): no se probo el boton"
    info["cpu_ui_reposo_final_pct"] = _cpu_ui(vm)
    return bad


# ---------------------------------------------------------------- ejecutor

_TITLES = {
    "w7_prefs": "Ajustes de juego por capas: aspecto solo a un juego",
    "w7_power": "Energia: capacidades, cuenta atras (iniciar y cancelar) y WOL segun la tarjeta",
    "w7_sys": "Sistema: acerca de, almacenamiento, hora, prueba de red y restablecer",
    "w7_api_contract": "/api/status compatible con la APK 1.1.0 y con power.*",
    "w7_install_row": "0.8.1: fila Instalar en Disco Interno visible en vivo y oculta en disco instalado",
    "w7_input": "0.8.1: teclado (S, Windows, Esc), cursor con el mouse, botón Power y CPU de la TV en reposo",
}
_FUNCS = {"w7_prefs": case_prefs, "w7_power": case_power, "w7_sys": case_sys, "w7_api_contract": case_api_contract,
          "w7_install_row": case_install_row, "w7_input": case_input}


def _run_one(ctx, vm, case):
    t0, info = time.time(), {}
    try:
        bad = _FUNCS[case](ctx, vm, info) or []
    except Skip as exc:
        return ctx.record(case, _TITLES[case], "omitido", str(exc), time.time() - t0, info)
    except Blocked as exc:
        return ctx.record(case, _TITLES[case], "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad = [f"excepcion: {exc!r}"]
    return ctx.record(case, _TITLES[case], "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


def run_group(ctx, cases):
    """Una sola VM para varios casos. Disco instalado (copia) si existe; si no, la ISO en vivo."""
    installed = ctx.state.get("installed_uefi")
    disk = None
    kw = {"uefi_disk": ctx.iso, "snapshot_boot": True}
    if installed and os.path.isfile(installed):
        disk = ctx.path("w7_group.img")
        shutil.copyfile(installed, disk)  # el disco del caso (a) no se toca
        kw = {"uefi_disk": disk}
    ctx.state["w7_installed_vm"] = bool(disk)
    try:
        with Vm(ctx.log, ctx.out_dir, **kw) as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, "w7_group"))
            if boot["http_s"] is None:
                for c in cases:
                    ctx.record(c, _TITLES[c], "fallo", "aegisd no respondio HTTP 200", 0)
                return
            vm.wait_serial(timeout=180)
            for c in cases:
                _run_one(ctx, vm, c)
            if disk and "w7_sys" in cases:
                _reset_boot_check(ctx, vm)
    except MemoryError as exc:
        for c in cases:
            ctx.record(c, _TITLES[c], "bloqueado", str(exc), 0)
    finally:
        if disk:
            try:
                os.remove(disk)
            except OSError:
                pass


def _reset_boot_check(ctx, vm):
    """Despues de sys_reset_settings (hecho en w7_sys): reinicia y comprueba el arranque con valores de fabrica."""
    case, title = "w7_sys_reset_boot", "Arranque despues de restablecer ajustes: TV arriba y valores de fabrica"
    t0, bad, info = time.time(), [], {}
    try:
        vm.sh("(sleep 2; reboot) >/dev/null 2>&1 &", timeout=30)
        time.sleep(20)
        secs = e2e._boot_wait(vm, ctx, "reinicio tras reset")
        info["http_s"] = secs
        if secs is None:
            bad.append("no volvio a HTTP 200 tras restablecer")
        else:
            if not e2e._tv_ok(ctx, os.path.join(ctx.dir, f"{case}.png")):
                bad.append("la TV no se dibujo tras restablecer (o esta en modo seguro)")
            t = sock_cmd(vm, {"cmd": "sys_time_get"})
            d = t.get("time") or t
            if str(d.get("format")) != "24":
                bad.append(f"el formato de hora no volvio a 24: {d.get('format')!r}")
            if str(d.get("tz", "UTC")).upper() not in ("UTC", "ETC/UTC", ""):
                bad.append(f"la zona no volvio a UTC: {d.get('tz')!r}")
    except Skip as exc:
        return ctx.record(case, title, "omitido", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


# ---------------------------------------------------------------- 0.8.2: la tecla Power apaga de verdad

PWR_CASES = ("w7_pwr_live", "w7_pwr_installed")
PWR_DIAG = ("grep -iE 'power|poweroff|sudo|button' /tmp/aegisd.log 2>/dev/null | tail -n 25; "
            "ls -l /sbin/poweroff /bin/busybox 2>&1 | head -n 3; sudo -n true && echo SUDO_OK || echo SUDO_NO")


def _pwr_trace(vm, secs=4):
    """Desde DENTRO de la VM, pide power_key cada 0,3 s durante `secs` s. Lista de (seq, asking, acked)."""
    n = int(secs / 0.3)
    rc, out = vm.sh(f"i=0; while [ $i -lt {n} ]; do /usr/local/bin/aegis-ui --socket /tmp/aegisd.sock --send "
                    "'{\"cmd\":\"power_key\"}'; echo; sleep 0.3; i=$((i+1)); done", timeout=secs + 60)
    tr = []
    for ln in out.splitlines():
        ln = ln.strip()
        if ln.startswith("{"):
            try:
                v = json.loads(ln).get("power_key") or {}
            except ValueError:
                continue
            tr.append((v.get("seq"), v.get("asking"), v.get("acked")))
    return tr


def _wait_qemu_end(timeout):
    """True si el proceso de QEMU termina (la VM se apago) antes de `timeout` s."""
    t0 = time.time()
    while time.time() - t0 < timeout:
        if not qemu.vm_alive():
            return True
        time.sleep(1)
    return False


def _pwr_boot(ctx, label, disk):
    kw = {"uefi_disk": disk} if disk else {"uefi_disk": ctx.iso, "snapshot_boot": True}
    vm = Vm(ctx.log, ctx.out_dir, **kw)
    vm.__enter__()
    boot = vm.wait_boot(os.path.join(ctx.dir, label))
    if boot["http_s"] is None:
        vm.stop()
        raise RuntimeError("aegisd no respondio HTTP 200")
    vm.wait_serial(timeout=180)
    _ui_wait(vm, lambda s: s.get("daemon_connected") is True and "power_ask" in s, timeout=60)
    return vm


def _pwr_press_and_see(vm, info, key, bad):
    """Una pulsacion: la TV debe preguntar y aegisd debe ver el ack (no se pulsa dos veces)."""
    qemu.monitor_cmd("system_powerdown")
    tr = _pwr_trace(vm, 4)
    info[key + "_trace"] = tr[:14]
    st = _ui_wait(vm, lambda s: s.get("power_ask") is True, timeout=10)
    info[key + "_tv_pregunta"] = st.get("power_ask")
    if st.get("power_ask") is not True:
        bad.append(f"{key}: una pulsacion no mostro la pregunta en la TV")
        try:
            info[key + "_diag"] = vm.sh(PWR_DIAG + "; tail -n 15 /tmp/aegis_ui.log", timeout=60)[1][-2500:]
        except Exception as exc:  # noqa: BLE001
            info[key + "_diag"] = repr(exc)
        return False
    if not any(a and k for _, a, k in tr) and not ((sock_cmd(vm, {"cmd": "power_key"}).get("power_key") or {}).get("acked")):
        bad.append(f"{key}: aegisd no recibio el ack de la TV")
    return True


def case_power_key(ctx, case):
    """Tecla Power en una VM (vivo o disco instalado): No cancela, Si apaga, y sin respuesta se apaga sola."""
    t0, bad, info = time.time(), [], {"accel": qemu.detect_accel()}
    installed = case == "w7_pwr_installed"
    src = ctx.state.get("installed_uefi") if installed else None
    if installed and not (src and os.path.isfile(src)):
        return ctx.record(case, _TITLES[case], "omitido", "no hay disco instalado (corre antes el caso a)", 0, info)
    disks = []
    try:
        # VM 1: "No" (sigue encendida) y despues "Si" (se apaga).
        disk = None
        if installed:
            disk = ctx.path(f"{case}_1.img")
            shutil.copyfile(src, disk)
            disks.append(disk)
        vm = _pwr_boot(ctx, f"{case}_1", disk)
        try:
            pk = sock_cmd(vm, {"cmd": "power_key"}).get("power_key") or {}
            info["devices"] = pk.get("devices")
            if not pk.get("devices"):
                bad.append("aegisd no ve ningun boton de encendido (devices=0)")
            if _pwr_press_and_see(vm, info, "no", bad):
                qemu.screendump(os.path.join(ctx.dir, f"{case}_pregunta.png"))
                _key("esc")
                st = _ui_wait(vm, lambda s: s.get("power_ask") is False, timeout=10)
                if st.get("power_ask") is not False:
                    bad.append("No (Esc): la pregunta no se cerro")
                time.sleep(25)  # mas que la espera del ack (4 s) y de la pregunta (20 s)
                if not qemu.vm_alive():
                    bad.append("No (Esc): la VM se apago igual")
                else:
                    v = sock_cmd(vm, {"cmd": "power_key"}).get("power_key") or {}
                    info["no_despues"] = v
                    if v.get("asking"):
                        bad.append("No (Esc): aegisd sigue preguntando")
            if qemu.vm_alive():
                time.sleep(2)
                if _pwr_press_and_see(vm, info, "si", bad):
                    qemu.monitor_cmd("sendkey ret")
                    off = _wait_qemu_end(120 if installed else 60)
                    info["si_apago"] = off
                    if not off:
                        bad.append("Si (Enter): la VM no se apago")
                        try:
                            info["diag_si"] = vm.sh(PWR_DIAG, timeout=60)[1][-1500:]
                        except Exception as exc:  # noqa: BLE001
                            info["diag_si"] = repr(exc)
        finally:
            vm.stop()
        # VM 2: sin respuesta, se apaga sola.
        disk = None
        if installed:
            disk = ctx.path(f"{case}_2.img")
            shutil.copyfile(src, disk)
            disks.append(disk)
        vm = _pwr_boot(ctx, f"{case}_2", disk)
        try:
            if _pwr_press_and_see(vm, info, "sola", bad):
                off = _wait_qemu_end(20 + (120 if installed else 60))
                info["sola_apago"] = off
                if not off:
                    bad.append("sin respuesta: la VM no se apago sola")
                    try:
                        info["diag_sola"] = vm.sh(PWR_DIAG, timeout=60)[1][-1500:]
                    except Exception as exc:  # noqa: BLE001
                        info["diag_sola"] = repr(exc)
        finally:
            vm.stop()
    except Blocked as exc:
        return ctx.record(case, _TITLES[case], "bloqueado", str(exc), time.time() - t0, info)
    except MemoryError as exc:
        return ctx.record(case, _TITLES[case], "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    finally:
        for d in disks:
            try:
                os.remove(d)
            except OSError:
                pass
    return ctx.record(case, _TITLES[case], "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


_TITLES["w7_pwr_live"] = "0.8.2: tecla Power en vivo: 1 pulsacion pregunta, No cancela, Si apaga, sin respuesta apaga"
_TITLES["w7_pwr_installed"] = "0.8.2: tecla Power en disco instalado: 1 pulsacion pregunta, No cancela, Si apaga, sin respuesta apaga"
ALL_W7_CASES = ALL_W7_CASES + PWR_CASES


def run_cases(out_dir, iso, cases, log, harden=lambda s: s):
    """Igual que e2e.run_cases, para los casos w7_*. Devuelve la lista de resultados."""
    wanted = list(cases)
    for c in wanted:
        if c not in ALL_W7_CASES:
            raise SystemExit(f"caso desconocido: {c} (validos: {', '.join(ALL_W7_CASES)})")
    ctx = Ctx(out_dir, iso, log, harden)
    group = [c for c in W7_GROUP if c in wanted]
    if group:
        log(f"##### casos {', '.join(group)} (una VM)")
        run_group(ctx, group)
    if "w7_update_net" in wanted:
        log("##### caso w7_update_net")
        case_update_net(ctx)
    for c in PWR_CASES:
        if c in wanted:
            log(f"##### caso {c}")
            case_power_key(ctx, c)
    return ctx.results
