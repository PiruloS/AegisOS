"""Inventario de drivers (modulos, firmware, Mesa, Xorg, ucode) dentro de los .tcz de una carpeta.

Uso: python build/tools_inventory_drivers.py <carpeta_tcz> [salida.json]
Necesita: pip install PySquashfsImage (solo lectura; no toca nada).
"""
import json
import os
import re
import sys

PATTERNS = {
    "modulos_gpu": re.compile(r"/(i915|amdgpu|radeon|nouveau|drm|ttm|drm_kms_helper|virtio-gpu|bochs|vmwgfx|qxl|cirrus)[^/]*\.ko"),
    "modulos_cpufreq": re.compile(r"/(intel_pstate|amd-pstate|amd_pstate|acpi-cpufreq|cpufreq_[a-z]+|intel_powerclamp)[^/]*\.ko"),
    "firmware": re.compile(r"/firmware/(i915|amdgpu|radeon|nvidia|amd-ucode|intel-ucode|intel)/"),
    "ucode": re.compile(r"(amd-ucode|intel-ucode|microcode)", re.I),
    "mesa": re.compile(r"/dri/([a-z0-9_]+)_dri\.so|/libgallium|/libGL|/libEGL|/libgbm|/libvulkan_"),
    "xorg": re.compile(r"/xorg/modules/drivers/([a-z0-9_]+)_drv\.so"),
}


def scan(path):
    from PySquashfsImage import SquashFsImage
    out = {k: [] for k in PATTERNS}
    im = SquashFsImage.from_file(path)
    for f in im:
        p = "/" + f.path.lstrip("/")
        for k, rx in PATTERNS.items():
            if rx.search(p):
                out[k].append(p)
    return {k: v for k, v in out.items() if v}


def main(argv):
    d = argv[1]
    res = {}
    for n in sorted(os.listdir(d)):
        if n.endswith(".tcz"):
            try:
                r = scan(os.path.join(d, n))
            except Exception as e:  # tcz vacio o formato raro
                r = {"error": [str(e)]}
            if r:
                res[n] = r
    txt = json.dumps(res, indent=1, sort_keys=True)
    if len(argv) > 2:
        with open(argv[2], "w", encoding="utf-8") as fh:
            fh.write(txt)
    for n, r in res.items():
        print(n, {k: len(v) for k, v in r.items()})


if __name__ == "__main__":
    main(sys.argv)
