"""0.8.5: una corrida compuesta por resolucion sobre el disco ya instalado (caso a).

Por cada resolucion se reinicia la VM con `AEGIS_QEMU_VGADEV=WxH` (VGA con EDID de ese tamano) y en el mismo arranque:
pantalla completa (captura, ventana = modo), lista desplegable de Ajustes (abrir, elegir, guardar), fila de apagar a la
vista, tecla Power y cursor. Uso: python build/res_test.py <out_dir> [resolucion ...]
"""
import json
import os
import shutil
import struct
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from aegis_build import qemu  # noqa: E402
from aegis_build.e2e import Ctx  # noqa: E402
from aegis_build import e2e_w7  # noqa: E402
from aegis_build.e2e_w7 import _ui_wait  # noqa: E402

_ui_status_once = e2e_w7._ui_status


def _ui_status(vm):
    """Lee el estado de la TV; el serial puede devolver vacio justo tras el arranque: 5 intentos."""
    last = None
    for _ in range(5):
        try:
            return _ui_status_once(vm)
        except Exception as exc:  # noqa: BLE001
            last = exc
            time.sleep(4)
    raise last


e2e_w7._ui_status = _ui_status  # _ui_wait usa el mismo con reintentos


def _key(k):
    """Una tecla, sostenida 150 ms, y 1,5 s para que la TV (con tcg, lenta) la procese."""
    qemu.monitor_cmd(f"sendkey {k} 150")
    time.sleep(1.5)

from aegis_build.e2e_w7 import sock_cmd as _sock_cmd  # noqa: E402


def sock_cmd(vm, obj, timeout=60):
    """sock_cmd con 6 intentos: justo tras el arranque el socket de aegisd puede tardar unos segundos."""
    last = None
    for _ in range(6):
        try:
            return _sock_cmd(vm, obj, timeout=timeout)
        except Exception as exc:  # noqa: BLE001
            last = exc
            time.sleep(5)
    raise last

from aegis_build.vmtest import Vm  # noqa: E402

RES = ["1366x768", "1280x720", "1024x768", "1920x1080", "1280x800"]


def log(msg):
    print(msg, flush=True)


def png_size(path):
    with open(path, "rb") as fh:
        head = fh.read(24)
    return struct.unpack(">II", head[16:24])


def ppm_edges(ppm):
    """Fraccion de pixeles no oscuros en las 4 franjas del borde (8 %) y en la franja de abajo (la barra de ayuda)."""
    with open(ppm, "rb") as fh:
        data = fh.read()
    parts = data.split(b"\n", 3)
    w, h = map(int, parts[1].split())
    px = parts[3]

    def frac(x0, y0, x1, y1):
        n = on = 0
        for y in range(y0, y1, 3):
            row = y * w * 3
            for x in range(x0, x1, 3):
                i = row + x * 3
                n += 1
                if px[i] + px[i + 1] + px[i + 2] > 60:
                    on += 1
        return round(on / max(1, n), 3)

    bw, bh = max(1, w // 12), max(1, h // 12)
    return {"w": w, "h": h, "top": frac(0, 0, w, bh), "bottom": frac(0, h - bh, w, h), "left": frac(0, 0, bw, h), "right": frac(w - bw, 0, w, h)}


def shot(tag):
    png = os.path.join(OUT, "shots", tag + ".png")
    ppm = os.path.join(OUT, "shots", tag + ".ppm")
    qemu.monitor_cmd("screendump " + ppm)
    time.sleep(1.2)
    qemu.ppm_to_png(ppm, png)
    edges = ppm_edges(ppm)
    os.remove(ppm)
    return png, edges


def one(ctx, disk, res, state):
    t0 = time.time()
    vga_w = int(res.split("x")[0])
    os.environ["AEGIS_QEMU_VGADEV"] = res if vga_w % 8 == 0 else ("virtio:" + res)
    w, h = map(int, res.split("x"))
    info, bad = {"res": res}, []
    with Vm(ctx.log, OUT, uefi_disk=disk) as vm:
        boot = vm.wait_boot(os.path.join(OUT, "shots", f"{res}_boot"))
        info["http_s"], info["tv_s"] = boot["http_s"], boot["tv_s"]
        if boot["tv_s"] is None:
            bad.append("la TV no se dibujo")
            return bad, info
        vm.wait_serial(timeout=180)
        time.sleep(8)
        rc, out = vm.sh("DISPLAY=:0 /usr/local/bin/xrandr --query 2>&1 | head -n 8; echo ---; grep -aE 'aegis-ui (req|display|layout|window|screen|X screen)' /tmp/aegis_ui.log | tail -n 8; echo ---; cat /tmp/xrandr_fit.log 2>/dev/null", timeout=60)
        info["xrandr_and_log"] = out.strip()[-1800:]
        st = _ui_status(vm)
        info["ui_size"] = [st.get("width"), st.get("height")]
        if [st.get("width"), st.get("height")] != [w, h]:
            bad.append(f"la TV dibuja {st.get('width')}x{st.get('height')} y el modo es {w}x{h}")
        if f"window={w}x{h}" not in out:
            bad.append("el registro de la TV no dice window=%dx%d" % (w, h))
        # La primera vez el asistente inicial tapa el Inicio: se completa (como lo haria el dueno) antes de seguir.
        if _ui_status(vm).get("modal") != 0:
            shot(f"{res}_asistente")
            _key("down")
            _key("down")
            _key("ret")  # "Omitir Asistente e ir al Inicio"
            _ui_wait(vm, lambda x: x.get("modal") == 0, timeout=15)
        time.sleep(3)
        png, edges = shot(f"{res}_inicio")
        info["inicio"], info["bordes_inicio"] = png, edges
        if abs(png_size(png)[0] - w) > 7 or png_size(png)[1] != h:
            bad.append(f"la captura mide {png_size(png)} y no {w}x{h}")
        if edges["bottom"] < 0.01:
            bad.append("la franja de abajo (barra de ayuda) esta vacia")

        # Ajustes: Pantalla y Cursor. Lista del cursor: abrir, elegir, guardar.
        _key("s")
        s = _ui_wait(vm, lambda x: x.get("modal") == 1, timeout=12)
        if s.get("modal") != 1:
            bad.append("no abrieron los Ajustes")
            return bad, info
        _key("down")
        _key("right")
        before = sock_cmd(vm, {"cmd": "status"}).get("state", {}).get("cursor_mode")
        info["cursor_antes"] = before
        _key("ret")
        s = _ui_wait(vm, lambda x: x.get("choice_open") is True, timeout=10)
        info["lista_cursor"] = {"abierta": s.get("choice_open"), "valores": s.get("choice_count")}
        png, edges = shot(f"{res}_lista_cursor")
        info["lista_cursor_png"] = png
        if s.get("choice_open") is not True or s.get("choice_count") != 3:
            bad.append(f"la lista del cursor no abrio con 3 valores ({info['lista_cursor']})")
        else:
            _key("down")
            time.sleep(2)  # 0.8.6: la TV reescribe su estado cada ~1 s; leer antes daba un falso "Abajo no movio" (1280x720)
            s2 = _ui_wait(vm, lambda x: x.get("choice_idx") != s.get("choice_idx"), timeout=10)
            if s2.get("choice_idx") == s.get("choice_idx"):
                bad.append("Abajo no movio la lista")
            _key("esc")
            s3 = _ui_wait(vm, lambda x: x.get("choice_open") is False, timeout=8)
            if s3.get("choice_open") is not False or s3.get("modal") != 1:
                bad.append("Esc no cerro la lista (o cerro los Ajustes)")
            mid = sock_cmd(vm, {"cmd": "status"}).get("state", {}).get("cursor_mode")
            if mid != before:
                bad.append("Esc cancelo pero el cursor cambio: %s -> %s" % (before, mid))
            _key("ret")
            s4 = _ui_wait(vm, lambda x: x.get("choice_open") is True, timeout=8)
            _key("down")
            _ui_wait(vm, lambda x: x.get("choice_idx") != s4.get("choice_idx"), timeout=8)
            _key("ret")
            time.sleep(2)
            after = sock_cmd(vm, {"cmd": "status"}).get("state", {}).get("cursor_mode")
            info["cursor_despues"] = after
            if after == before or not after:
                bad.append(f"elegir en la lista no guardo el cursor ({before} -> {after})")
            if state.get("cursor_mode") and state["cursor_mode"] != before:
                bad.append(f"el cursor no se guardo entre reinicios (esperaba {state['cursor_mode']}, hay {before})")
            state["cursor_mode"] = after
        # Lista de resolucion (fila 2): abrir y cancelar.
        _key("down")
        _key("down")
        _key("ret")
        s = _ui_wait(vm, lambda x: x.get("choice_open") is True, timeout=10)
        info["lista_resolucion"] = {"abierta": s.get("choice_open"), "valores": s.get("choice_count")}
        png, edges = shot(f"{res}_lista_resolucion")
        info["lista_resolucion_png"] = png
        if s.get("choice_open") is not True or (s.get("choice_count") or 0) < 2:
            bad.append(f"la lista de resolucion no abrio ({info['lista_resolucion']})")
        else:
            _key("esc")
            _ui_wait(vm, lambda x: x.get("choice_open") is False, timeout=8)
        # Fila Apagar Equipo (Sistema y Energia, fila 6) a la vista.
        _key("esc")  # vuelve a las categorias (Izquierda en una fila de lista abriria la lista)
        s = _ui_status(vm)
        for _ in range(8):
            if s.get("set_cat") == 4:
                break
            _key("down" if (s.get("set_cat") or 0) < 4 else "up")
            s = _ui_wait(vm, lambda x, c=s.get("set_cat"): x.get("set_cat") != c, timeout=6)
        _key("right")
        time.sleep(2.5)
        s = _ui_status(vm)
        for _ in range(8):
            if s.get("settings_idx") == 6:
                break
            _key("down" if (s.get("settings_idx") or 0) < 6 else "up")
            time.sleep(1.8)
            s = _ui_status(vm)
        info["apagar_fila"] = {"cat": s.get("set_cat"), "idx": s.get("settings_idx")}
        png, edges = shot(f"{res}_apagar_equipo")
        info["apagar_png"] = png
        if s.get("set_cat") != 4 or s.get("settings_idx") != 6:
            bad.append(f"no llegue a la fila Apagar Equipo ({info['apagar_fila']})")
        _key("esc")
        _key("esc")
        _key("esc")
        _ui_wait(vm, lambda x: x.get("modal") == 0, timeout=10)
        # Cursor con el mouse y tecla Power.
        for _ in range(4):
            qemu.monitor_cmd("mouse_move 40 30")
            time.sleep(0.3)
        s = _ui_wait(vm, lambda x: x.get("cursor_visible") is True, timeout=10)
        info["cursor_visible"] = s.get("cursor_visible")
        if s.get("cursor_visible") is not True and state.get("cursor_mode") != "hidden":
            bad.append("el cursor no aparecio al mover el mouse")
        pk = sock_cmd(vm, {"cmd": "power_key"})
        devices = (pk.get("power_key") or {}).get("devices")
        info["power_devices"] = devices
        if devices:
            qemu.monitor_cmd("system_powerdown")
            s = _ui_wait(vm, lambda x: x.get("power_ask") is True, timeout=15)
            png, edges = shot(f"{res}_tecla_power")
            info["power_png"] = png
            if s.get("power_ask") is not True:
                bad.append("la tecla Power no mostro la pregunta")
            else:
                _key("esc")
                _ui_wait(vm, lambda x: x.get("power_ask") is False, timeout=8)
        else:
            info["power_nota"] = "aegisd no ve boton de encendido en la VM (devices=0)"
    info["secs"] = round(time.time() - t0)
    return bad, info


def main():
    global OUT
    OUT = sys.argv[1]
    only = sys.argv[2:] or RES
    os.makedirs(os.path.join(OUT, "shots"), exist_ok=True)
    ctx = Ctx(OUT, os.path.join(OUT, "aegis_os_dev.iso"), log)
    src = ctx.state.get("installed_uefi")
    if not src or not os.path.isfile(src):
        raise SystemExit("no hay disco instalado (corre el caso a antes)")
    disk = os.path.join(ctx.dir, "res_disk.img")
    if not os.path.isfile(disk):
        shutil.copyfile(src, disk)
    rpath = os.path.join(OUT, "res_results.json")
    results = json.load(open(rpath, encoding="utf-8")) if os.path.isfile(rpath) else {}
    state = {}
    for res in only:
        try:
            bad, info = one(ctx, disk, res, state)
        except Exception as exc:  # noqa: BLE001
            bad, info = ["excepcion: %r" % exc], {"res": res}
        info["status"] = "aprobado" if not bad else "fallo"
        info["detail"] = "; ".join(bad) or "ok"
        results[res] = info
        with open(rpath, "w", encoding="utf-8") as fh:
            json.dump(results, fh, indent=2, ensure_ascii=False)
        log(f"=== {res}: {info['status']} {info['detail']}")
    os.environ.pop("AEGIS_QEMU_VGADEV", None)


if __name__ == "__main__":
    main()
