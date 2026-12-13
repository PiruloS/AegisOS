"""Piezas comunes de las pruebas en QEMU: una VM a la vez, esperas de HTTP/TV, presupuestos.

Todo corre en un solo proceso: la VM vive en un hilo (qemu.run_vm_thread) y se cierra con `Vm.stop()`.
Solo se usan imagenes de disco virtuales (qemu.drive_args rechaza discos reales y la unidad E:).
"""

import datetime
import json
import math
import os
import re
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

from . import qemu

API = "http://127.0.0.1:8765"
ISO_MAX_BYTES = 800 * 1024 * 1024  # regla 5 del plan: ISO <= 800 MB
MARGIN_PCT = 10  # regla 5: lo medido mas 10 %
TCG_MARGIN_PCT = 30  # L-3: TCG depende de la carga del equipo; whpx queda como puerta estricta
BUDGETS_PATH = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "budgets.json")
MIN_FREE_MB = 3072  # la VM de prueba usa 2048 MB; antes de lanzarla se pide >= 3.0 GB libres


class Log:
    """Escribe en pantalla y en un archivo, con hora, y vacia el buffer en cada linea."""

    def __init__(self, path=None):
        self.path = path
        self.t0 = time.time()

    def __call__(self, msg):
        line = f"[{time.time() - self.t0:7.0f}s] {msg}"
        print(line, flush=True)
        if not self.path:
            return
        # Windows: un antivirus o un lector puede bloquear el archivo un instante; el log nunca debe tumbar la prueba.
        for i in range(5):
            try:
                with open(self.path, "a", encoding="utf-8") as fh:
                    fh.write(line + "\n")
                return
            except PermissionError:
                time.sleep(0.5 * (i + 1))
        print(f"(aviso: no se pudo escribir {self.path})", flush=True)


def http(path, data=None, timeout=10):
    """(codigo, json|texto) de GET/POST a la API de aegisd reenviada en 127.0.0.1:8765. (0, error) si no responde."""
    body = json.dumps(data).encode("utf-8") if data is not None else None
    req = urllib.request.Request(API + path, data=body, headers={"Content-Type": "application/json"} if body else {})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw, code = resp.read(), resp.status
    except urllib.error.HTTPError as exc:
        raw, code = exc.read(), exc.code
    except (OSError, ValueError) as exc:
        return 0, str(exc)
    try:
        return code, json.loads(raw.decode("utf-8", "replace"))
    except ValueError:
        return code, raw.decode("utf-8", "replace")


def tv_drawn(stats, min_nonblack=0.04, min_colors=48):
    # El asistente inicial (Oleada 5) oscurece el fondo: medido 18 % no negro y 101 colores; la consola da 1 % y 4.
    # 0.9.0: el primer arranque abre "Ajustar a la pantalla" (fondo casi negro, marco y texto): 5,3 % y 65-70 colores
    # en 1024x768, 1366x768 y 1920x1080. El tope baja a 4 %; los colores siguen separando la consola (4) de la TV.
    """True si la captura parece la TV dibujada y no la consola de arranque (casi negra y con pocos colores)."""
    _w, _h, nonblack, colors = stats
    return nonblack >= min_nonblack and colors >= min_colors


class Vm:
    """Una VM QEMU en un hilo. Uso: `with Vm(log, out_dir, uefi_disk=..., extra_disks=[...]) as vm: ...`."""

    def __init__(self, log, out_dir, initrd=None, disk=None, append=None, wait_mem=True, **kw):
        self.log, self.out_dir, self.kw = log, out_dir, kw
        self.initrd, self.disk, self.append = initrd, disk, append
        self.wait_mem = wait_mem
        self.t0 = None
        self.th = None
        self.free_mb = None

    def __enter__(self):
        if self.wait_mem and not qemu.wait_free_memory(MIN_FREE_MB, pause=60, max_wait=1800, log=self.log):
            raise MemoryError("memoria libre insuficiente para lanzar la VM (>= 3.0 GB libres durante 30 min)")
        self.free_mb = qemu.free_memory_mb()
        qemu.check_ports()
        self.th = threading.Thread(
            target=qemu.run_vm_thread,
            args=(self.initrd, self.disk, self.out_dir, self.append),
            kwargs=self.kw,
            daemon=True,
        )
        self.t0 = time.time()
        self.th.start()
        time.sleep(1.0)
        qemu._check_vm_alive()
        return self

    def __exit__(self, *exc):
        self.stop()
        return False

    def elapsed(self):
        return time.time() - self.t0

    def stop(self):
        if not qemu.stop_vm():
            self.log("AVISO: QEMU no se pudo cerrar; termina qemu-system-x86_64.exe a mano.")
        if self.th:
            self.th.join(timeout=30)
        for _ in range(40):  # espera a que se liberen los puertos fijos
            try:
                qemu.check_ports()
                return
            except RuntimeError:
                time.sleep(0.5)

    def wait_serial(self, timeout=240):
        qemu.wait_serial(timeout=timeout)

    def sh(self, script, timeout=180):
        return qemu.run_sh(self.out_dir, script, timeout=timeout)

    def wait_boot(self, png_prefix, http_timeout=420, tv_timeout=480, poll=6.0):
        """Espera HTTP 200 en /api/status y la TV dibujada. Devuelve {"http_s", "tv_s", "stats", "png"} (None si no llego)."""
        res = {"http_s": None, "tv_s": None, "stats": None, "png": None}
        deadline = self.elapsed() + max(http_timeout, tv_timeout)
        while self.elapsed() < deadline:
            qemu._check_vm_alive()
            now = self.elapsed()
            if res["http_s"] is None and now <= http_timeout:
                code, _ = http("/api/status", timeout=5)
                if code == 200:
                    res["http_s"] = round(now, 1)
                    self.log(f"HTTP 200 a los {res['http_s']} s")
            if res["tv_s"] is None and now >= 30 and now <= tv_timeout:
                png = f"{png_prefix}.png"
                try:
                    stats = qemu.screen_check(png)
                except (OSError, RuntimeError):
                    stats = None
                if stats:
                    res["stats"], res["png"] = stats, png
                    if tv_drawn(stats):
                        res["tv_s"] = round(self.elapsed(), 1)
                        self.log(f"TV dibujada a los {res['tv_s']} s (no negro {stats[2]:.0%}, {stats[3]} colores)")
            if res["http_s"] is not None and res["tv_s"] is not None:
                break
            if res["http_s"] is None and now > http_timeout and res["tv_s"] is None and now > tv_timeout:
                break
            time.sleep(poll)
        return res


MEM_SCRIPT = """echo MEM_TOTAL=$(awk '/MemTotal/ {print int($2/1024)}' /proc/meminfo)
echo MEM_AVAIL=$(awk '/MemAvailable/ {print int($2/1024)}' /proc/meminfo)
echo PROCS=$(ps | wc -l)
echo UPTIME=$(cut -d. -f1 /proc/uptime)
"""


def parse_mem(out):
    """{'used_mb', 'total_mb', 'avail_mb', 'procs'} a partir de la salida de MEM_SCRIPT, o None."""
    vals = dict(re.findall(r"^([A-Z_]+)=(\d+)\s*$", out, re.M))
    if "MEM_TOTAL" not in vals or "MEM_AVAIL" not in vals:
        return None
    total, avail = int(vals["MEM_TOTAL"]), int(vals["MEM_AVAIL"])
    return {"used_mb": total - avail, "total_mb": total, "avail_mb": avail, "procs": int(vals.get("PROCS", 0))}


# ---------------------------------------------------------------- presupuestos (regla 5)

def make_budgets(measured, margin_pct=MARGIN_PCT, iso_max_bytes=ISO_MAX_BYTES, accel=None, by_accel=None):
    """Arma el contenido de budgets.json: topes = valor medido + margen, redondeado hacia arriba."""
    limits = {}
    for key in ("ram_used_mb", "boot_http_s", "boot_tv_s"):
        if measured.get(key) is not None:
            limits[key] = math.ceil(measured[key] * (100 + margin_pct) / 100)
    by_accel = dict(by_accel or {})
    if accel:
        m = max(margin_pct, TCG_MARGIN_PCT) if accel == "tcg" else margin_pct
        by_accel[accel] = {k: math.ceil(measured[k] * (100 + m) / 100) for k in ("boot_http_s", "boot_tv_s") if measured.get(k) is not None}
    return {
        "version": 1,
        "margin_pct": margin_pct,
        "by_accel": by_accel,
        "iso_max_bytes": iso_max_bytes,
        "limits": limits,
        "measured": dict(measured, accel=accel, date=datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")),
    }


def load_budgets(path=BUDGETS_PATH):
    with open(path, "r", encoding="utf-8") as fh:
        return json.load(fh)


def save_budgets(budgets, path=BUDGETS_PATH):
    tmp = path + ".part"
    with open(tmp, "w", encoding="utf-8", newline="\n") as fh:
        json.dump(budgets, fh, indent=2, sort_keys=True)
        fh.write("\n")
    os.replace(tmp, path)


def check_budgets(measured, budgets):
    """Lista de fallas (texto). Cada tope se aplica solo si hay un valor medido para comparar.
    Los topes de tiempo se midieron con budgets["measured"]["accel"]; con TCG (3 veces mas lento) se triplican."""
    slow = 3 if (measured.get("accel") == "tcg" and budgets.get("measured", {}).get("accel") not in (None, "tcg")) else 1
    bad = []
    iso = measured.get("iso_bytes")
    if iso is not None and iso > budgets.get("iso_max_bytes", ISO_MAX_BYTES):
        bad.append(f"ISO {iso} bytes > tope {budgets.get('iso_max_bytes', ISO_MAX_BYTES)} bytes")
    labels = {"ram_used_mb": "RAM en reposo (MB)", "boot_http_s": "arranque hasta HTTP 200 (s)", "boot_tv_s": "arranque hasta TV dibujada (s)"}
    for key, label in labels.items():
        lim, got = budgets.get("limits", {}).get(key), measured.get(key)
        if key.endswith("_s"):
            per = budgets.get("by_accel", {}).get(measured.get("accel"), {}).get(key)
            lim = per if per is not None else (lim * slow if lim is not None else None)
        if lim is not None and got is not None and got > lim:
            bad.append(f"{label}: {got} > tope {lim}")
    return bad


def boot_and_measure(log, out_dir, iso, shots_dir, serial=True, settle=60, **vm_kw):
    """Arranca `iso` (copia temporal, no se modifica), mide HTTP, TV y RAM en reposo. Devuelve dict de medidas."""
    m = {"iso_bytes": os.path.getsize(iso)}
    with Vm(log, out_dir, uefi_disk=iso, snapshot_boot=True, **vm_kw) as vm:
        m["free_mb_before_vm"] = vm.free_mb
        boot = vm.wait_boot(os.path.join(shots_dir, "boot"))
        m["boot_http_s"], m["boot_tv_s"] = boot["http_s"], boot["tv_s"]
        m["screenshot"] = boot["png"]
        if serial and boot["tv_s"] is not None:
            log(f"Reposo {settle} s antes de medir la RAM...")
            time.sleep(settle)
            vm.wait_serial(timeout=120)
            rc, out = vm.sh(MEM_SCRIPT, timeout=90)
            mem = parse_mem(out)
            if mem:
                m["ram_used_mb"] = mem["used_mb"]
                m["ram_total_mb"] = mem["total_mb"]
                m["procs"] = mem["procs"]
            else:
                log("No se pudo leer la RAM: " + out[-300:])
    return m
