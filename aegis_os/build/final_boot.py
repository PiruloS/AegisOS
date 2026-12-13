"""Un arranque corto de la ISO publica (whpx). 0.8.7: arranca, la TV se dibuja, GET /AegisRemote.apk = 200 con el SHA de
assets, y capturas del Paso 5 del asistente (QR del APK), del Inicio y del explorador de ROMs.
Sin serial (la ISO publica no trae shell de pruebas): teclas por el monitor de QEMU. Uso: final_boot.py <out> <iso> [apk]"""
import hashlib
import os
import sys
import time
import urllib.request

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from aegis_build import qemu  # noqa: E402
from aegis_build.vmtest import Vm  # noqa: E402

out, iso = sys.argv[1], sys.argv[2]
apk = sys.argv[3] if len(sys.argv) > 3 else os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "assets", "AegisRemote.apk")
shots = os.path.join(out, "final_shots")
os.makedirs(shots, exist_ok=True)


def key(k, wait=1.5):
    qemu.monitor_cmd(f"sendkey {k} 150")
    time.sleep(wait)


def shot(name):
    ppm = os.path.join(shots, name + ".ppm")
    qemu.monitor_cmd("screendump " + ppm)
    time.sleep(1.2)
    qemu.ppm_to_png(ppm, os.path.join(shots, name + ".png"))
    os.remove(ppm)


with Vm(print, out, uefi_disk=iso, snapshot_boot=True) as vm:
    boot = vm.wait_boot(os.path.join(shots, "boot"), http_timeout=110, tv_timeout=115)
    print("BOOT", boot["http_s"], boot["tv_s"], flush=True)
    with urllib.request.urlopen(f"http://127.0.0.1:{qemu.HTTP_PORT if False else 8765}/AegisRemote.apk", timeout=30) as r:
        body = r.read()
        got = hashlib.sha256(body).hexdigest().upper()
        print("APK_HTTP", r.status, len(body), got, flush=True)
    with open(apk, "rb") as fh:
        want = hashlib.sha256(fh.read()).hexdigest().upper()
    print("APK_ASSETS", want, "IGUAL" if got == want else "DISTINTO", flush=True)
    time.sleep(3)
    # asistente: Paso 1 -> 5 ("Siguiente" en cada paso)
    for k in ("down", "ret", "down", "ret", "down", "ret", "down", "down", "down", "ret"):
        key(k, 2.0)
    time.sleep(2)
    shot("paso5_qr")
    key("ret", 3.0)  # Finalizar y Comenzar
    shot("inicio")
    key("s", 3.0)
    for k in ("down", "down", "down"):
        key(k, 2.0)
    key("right", 2.0)
    key("ret", 4.0)  # Arcade y ROMs > Explorador
    shot("explorador")
    print("SECS", round(vm.elapsed()), flush=True)
