"""Arranca la ISO DEV en QEMU con una tarjeta de video dada y guarda lo que eligio la deteccion de GPU (0.8.3).

Uso: python build/gpu_probe.py <iso_dev> <salida> <vga: std|virtio|vmware|cirrus>
Una VM, 2048 MB. Escribe <salida>/gpu_<vga>.txt y la captura <salida>/gpu_<vga>.png. Usa AEGIS_QEMU_VGA.
"""
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from aegis_build import qemu, vmtest  # noqa: E402

SCRIPT = """echo '== gpu.log'; cat /tmp/aegis_gpu.log 2>&1
echo '== power.log'; cat /tmp/aegis_power.log 2>&1
echo '== detect'; /usr/local/bin/aegisd gpu-detect 2>&1
echo '== report'; dmesg > /tmp/aegis_dmesg_gpu.txt 2>&1; /usr/local/bin/aegisd gpu-detect --report 2>&1
echo '== lsmod'; lsmod | grep -E 'i915|amdgpu|radeon|nouveau|bochs|virtio|vmwgfx|qxl|drm' 2>&1
echo '== dri'; ls -l /dev/dri 2>&1
echo '== ui'; grep 'renderer=' /tmp/aegis_ui.log 2>&1 | head -n 3; cat /tmp/aegis_ui_perf.log 2>&1 | tail -n 3
echo '== xorg'; wc -l /tmp/xorg.log; head -n 60 /tmp/xorg.log 2>&1; ls -l /tmp/Xorg*.log /var/log/Xorg* 2>&1; ps | grep -i xorg | head -n 3
"""


def main():
    iso, out, vga = sys.argv[1], sys.argv[2], sys.argv[3]
    os.makedirs(out, exist_ok=True)
    os.environ["AEGIS_QEMU_VGA"] = vga
    log = vmtest.Log(os.path.join(out, f"gpu_{vga}.log"))
    with vmtest.Vm(log, out, uefi_disk=iso, snapshot_boot=True) as vm:
        boot = vm.wait_boot(os.path.join(out, f"gpu_{vga}"))
        text = f"vga={vga} http_s={boot['http_s']} tv_s={boot['tv_s']} stats={boot['stats']}\n"
        if boot["tv_s"] is not None:
            vm.wait_serial(timeout=120)
            rc, o = vm.sh(SCRIPT, timeout=90)
            text += o
    with open(os.path.join(out, f"gpu_{vga}.txt"), "w", encoding="utf-8") as fh:
        fh.write(text)
    print(text)


if __name__ == "__main__":
    main()
