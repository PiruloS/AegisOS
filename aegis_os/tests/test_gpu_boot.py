"""0.8.3: deteccion de GPU al arrancar y paquetes de drivers libres.

La logica de elegir fabricante/modulo/driver Xorg vive en Go (internal/gpu, con sysfs falso para Intel, AMD y NVIDIA).
Aqui se revisa lo que une el arranque (cpio.py) con eso y que la ISO no lleve el driver propietario de NVIDIA.
"""
import json
import os
import sys
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, "build"))

from aegis_build import cpio  # noqa: E402


def profile():
    with open(os.path.join(ROOT, "build", "profiles", "phase1_runtime.lst"), encoding="utf-8") as fh:
        return [x.strip() for x in fh if x.strip() and not x.startswith("#")]


class GpuBootTest(unittest.TestCase):
    def test_boot_uses_detection_and_keeps_fallback_when_it_fails(self):
        sh = cpio.BOOTLOCAL_SH
        self.assertIn("aegisd gpu-detect", sh)
        # Si aegisd no responde, se cargan todos los modulos como antes.
        self.assertIn('GPU_MODULES="i915 amdgpu radeon nouveau bochs virtio_gpu"', sh)
        # Un modulo que falla no corta el arranque.
        self.assertIn('modprobe "$m" 2>/dev/null || true', sh)

    def test_xorg_fallback_order_modesetting_fbdev_vesa(self):
        sh = cpio.BOOTLOCAL_SH
        pos = [sh.index(x) for x in ("xorg-amdgpu.conf", "xorg-modesetting.conf", "xorg-fbdev.conf", "xorg-vesa.conf")]
        self.assertEqual(pos, sorted(pos))
        self.assertIn("Driver \"amdgpu\"", cpio.XORG_AMDGPU_CONF)
        self.assertIn("Driver \"modesetting\"", cpio.XORG_MODESETTING_CONF)

    def test_render_choice_reads_the_real_xorg_log(self):
        """0.8.1 read /tmp/xorg.log (only what Xorg prints on screen): no AIGLX line was ever there, so SDL always
        fell back to software. The real log is /var/log/Xorg.0.log."""
        sh = cpio.BOOTLOCAL_SH
        self.assertIn("XLOG=/var/log/Xorg.0.log", sh)
        self.assertNotIn("initialized swrast' /tmp/xorg.log", sh)
        self.assertIn("grep -qw aegissoft /proc/cmdline", sh)  # owner's way out: force software
        self.assertIn('SDL_DRV=""', sh)  # a real GPU driver in the log means OpenGL

    def test_governor_for_pstate_drivers(self):
        sh = cpio.BOOTLOCAL_SH
        self.assertIn("energy_performance_preference", sh)  # intel_pstate y amd-pstate
        self.assertIn("scaling_driver", sh)
        self.assertIn("GOV=performance", sh)

    def test_profile_has_free_gpu_packages_and_no_proprietary_nvidia(self):
        p = profile()
        for need in ("graphics-KERNEL" if "graphics-KERNEL" in p else "graphics-6.6.8-tinycore64", "firmware-i915", "firmware-amdgpu",
                     "firmware-radeon", "firmware-nvidia", "nouveau-KERNEL", "Xorg-7.7-3d",
                     "xf86-video-intel", "xf86-video-amdgpu", "xf86-video-ati", "xf86-video-nouveau"):
            self.assertIn(need, p)
        for pkg in p:
            self.assertNotRegex(pkg, r"^nvidia(-\d|-kernel|-KERNEL|\.|$)", "el driver propietario de NVIDIA no va en la ISO")

    def test_every_gpu_package_is_pinned_in_lock(self):
        with open(os.path.join(ROOT, "build", "downloads.lock.json"), encoding="utf-8") as fh:
            tcz = json.load(fh)["tcz"]
        for n in ("nouveau-6.6.8-tinycore64.tcz", "firmware-nvidia.tcz", "firmware-amdgpu.tcz", "firmware-radeon.tcz", "firmware-i915.tcz"):
            self.assertRegex(tcz.get(n, ""), r"^[0-9a-f]{64}$", n)


if __name__ == "__main__":
    unittest.main()
