"""0.8.5: un arranque corto de la ISO publica (whpx): arranca, la TV se dibuja y la lista de resoluciones abre.
Sin serial (la ISO publica no trae shell de pruebas): teclas por el monitor de QEMU y capturas. Uso: final_boot.py <out> <iso>"""
import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from aegis_build import qemu  # noqa: E402
from aegis_build.vmtest import Vm  # noqa: E402

out, iso = sys.argv[1], sys.argv[2]
shots = os.path.join(out, "final_shots")
os.makedirs(shots, exist_ok=True)


def key(k):
    qemu.monitor_cmd(f"sendkey {k} 150")
    time.sleep(1.5)


def shot(name):
    ppm = os.path.join(shots, name + ".ppm")
    qemu.monitor_cmd("screendump " + ppm)
    time.sleep(1.2)
    qemu.ppm_to_png(ppm, os.path.join(shots, name + ".png"))
    os.remove(ppm)


with Vm(print, out, uefi_disk=iso, snapshot_boot=True) as vm:
    boot = vm.wait_boot(os.path.join(shots, "boot"), http_timeout=110, tv_timeout=115)
    print("BOOT", boot["http_s"], boot["tv_s"], flush=True)
    time.sleep(4)
    for k in ("down", "down", "ret"):  # asistente inicial: Omitir
        key(k)
    time.sleep(2)
    shot("inicio")
    key("s")
    time.sleep(3)  # 0.8.6: la TV tarda en abrir Ajustes; sin esta espera se perdia el "Abajo"
    for k in ("down", "right", "down", "down", "ret"):  # Pantalla y Cursor > Resolucion
        key(k)
    time.sleep(3)
    shot("lista_resolucion")
    print("SECS", round(vm.elapsed()), flush=True)
