"""Oleada 2: presupuestos, discos de prueba, captura de la TV, reintento WinError 32, hashes fijos y e2e."""

import os
import struct
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "build"))

from aegis_build import downloads, e2e, qemu, smoke, vmtest  # noqa: E402
import aegisctl  # noqa: E402


class VmSettingsTest(unittest.TestCase):
    def test_defaults_and_env(self):
        old = {k: os.environ.pop(k, None) for k in ("AEGIS_VM_MEM", "AEGIS_VM_SMP", "AEGIS_VM_CPU")}
        try:
            self.assertEqual(qemu.vm_settings()[:2], (2048, 2))
            os.environ["AEGIS_VM_MEM"] = "1536"
            os.environ["AEGIS_VM_CPU"] = "Nehalem"
            self.assertEqual(qemu.vm_settings(), (1536, 2, "Nehalem"))
            self.assertEqual(qemu.vm_settings(mem=1024)[0], 1024)
            os.environ["AEGIS_VM_MEM"] = "basura"
            self.assertEqual(qemu.vm_settings()[0], 2048)
        finally:
            for k, v in old.items():
                os.environ.pop(k, None)
                if v is not None:
                    os.environ[k] = v


class DriveArgsTest(unittest.TestCase):
    def test_refuses_real_disks_and_e_drive(self):
        for bad in (r"\\.\PhysicalDrive3", "E:\\DISTROS\\x.img", "no_existe.img"):
            with self.assertRaises(RuntimeError):
                qemu.drive_args(bad, 0)

    def test_usb_and_snapshot(self):
        with tempfile.NamedTemporaryFile(suffix=".img", delete=False) as fh:
            path = fh.name
        try:
            self.assertEqual(qemu.drive_args(path, 1), ["-drive", f"format=raw,file={path}"])
            a = qemu.drive_args(path, 2, snapshot=True, usb=True)
            self.assertIn("usb-storage,drive=usbd2,removable=on", a)
            self.assertIn("snapshot=on", a[1])
        finally:
            os.remove(path)


class ScreenStatsTest(unittest.TestCase):
    def _ppm(self, pixels, w, h):
        return b"P6\n%d %d\n255\n" % (w, h) + bytes(pixels)

    def test_black_text_screen_is_not_tv(self):
        w = h = 40
        pix = [0] * (w * h * 3)
        for i in range(0, 60, 3):
            pix[i:i + 3] = [200, 200, 200]  # unas pocas letras
        with tempfile.NamedTemporaryFile(suffix=".ppm", delete=False) as fh:
            fh.write(self._ppm(pix, w, h))
            p = fh.name
        try:
            self.assertFalse(vmtest.tv_drawn(qemu.ppm_stats(p, step=1)))
        finally:
            os.remove(p)

    def test_colorful_screen_is_tv(self):
        w = h = 64
        pix = []
        for y in range(h):
            for x in range(w):
                pix += [(x * 4) % 256, (y * 4) % 256, ((x + y) * 2) % 256]
        with tempfile.NamedTemporaryFile(suffix=".ppm", delete=False) as fh:
            fh.write(self._ppm(pix, w, h))
            p = fh.name
        try:
            self.assertTrue(vmtest.tv_drawn(qemu.ppm_stats(p, step=1)))
        finally:
            os.remove(p)


class WaitMemoryTest(unittest.TestCase):
    def test_waits_then_ok(self):
        vals = iter([1900, 2500, 3300])
        sleeps = []
        ok = qemu.wait_free_memory(3072, pause=60, max_wait=600, log=lambda m: None, sleep=sleeps.append, free_fn=lambda: next(vals))
        self.assertTrue(ok)
        self.assertEqual(sleeps, [60, 60])

    def test_gives_up(self):
        sleeps = []
        ok = qemu.wait_free_memory(3072, pause=60, max_wait=120, log=lambda m: None, sleep=sleeps.append, free_fn=lambda: 1000)
        self.assertFalse(ok)
        self.assertEqual(len(sleeps), 2)


class BudgetsTest(unittest.TestCase):
    def test_limits_are_measured_plus_10_percent(self):
        b = vmtest.make_budgets({"ram_used_mb": 500, "boot_http_s": 121.0, "boot_tv_s": 157.0, "iso_bytes": 721903616}, accel="tcg")
        self.assertEqual(b["limits"], {"ram_used_mb": 550, "boot_http_s": 134, "boot_tv_s": 173})
        self.assertEqual(b["iso_max_bytes"], 800 * 1024 * 1024)

    def test_check_fails_when_over(self):
        b = vmtest.make_budgets({"ram_used_mb": 500, "boot_http_s": 100, "boot_tv_s": 150})
        self.assertEqual(vmtest.check_budgets({"ram_used_mb": 540, "boot_http_s": 105, "boot_tv_s": 150, "iso_bytes": 700 * 1024 * 1024}, b), [])
        bad = vmtest.check_budgets({"ram_used_mb": 600, "boot_http_s": 111, "iso_bytes": 801 * 1024 * 1024}, b)
        self.assertEqual(len(bad), 3)

    def test_tcg_triples_time_limits_only(self):
        b = vmtest.make_budgets({"ram_used_mb": 500, "boot_http_s": 40, "boot_tv_s": 50}, accel="whpx")
        m = {"ram_used_mb": 500, "boot_http_s": 121, "boot_tv_s": 157, "accel": "tcg"}
        self.assertEqual(vmtest.check_budgets(m, b), [])
        m["ram_used_mb"] = 600
        self.assertEqual(len(vmtest.check_budgets(m, b)), 1)

    def test_parse_mem(self):
        m = vmtest.parse_mem("MEM_TOTAL=2000\nMEM_AVAIL=1500\nPROCS=70\n")
        self.assertEqual(m["used_mb"], 500)
        self.assertIsNone(vmtest.parse_mem("nada"))


class E2eParsersTest(unittest.TestCase):
    GOOD = """PARTS=3
BLKID_BEGIN
/dev/sdb1: PARTLABEL="primary"
/dev/sdb2: LABEL="AEGIS_EFI" UUID="ABCD-1234" TYPE="vfat"
/dev/sdb3: LABEL="AEGIS_TCE" UUID="1111-2222" TYPE="ext4"
BLKID_END
FILE_OK=boot/A/vmlinuz64
FILE_OK=boot/grub/grub.cfg
GRUB_UUID=1111-2222
GRUBENV=slot=A
SLOTINFO_FILES=300
TCZ_COUNT=300
MBR_GRUB=1
"""

    def test_good_layout(self):
        self.assertEqual(e2e.check_install_layout(e2e.parse_kv(self.GOOD), e2e.parse_blkid(self.GOOD), expect_uuid="1111-2222"), [])

    def test_two_installs_and_wrong_uuid_fail(self):
        out = self.GOOD.replace("/dev/sdb1: PARTLABEL=\"primary\"", '/dev/sdb1: LABEL="AEGIS_TCE" UUID="9" TYPE="ext4"').replace("GRUB_UUID=1111-2222", "GRUB_UUID=zzz\nFILE_FALTA=EFI/BOOT/BOOTX64.EFI")
        bad = e2e.check_install_layout(e2e.parse_kv(out), e2e.parse_blkid(out))
        text = " ".join(bad)
        self.assertIn("exactamente 1", text)
        self.assertIn("faltan archivos", text)
        self.assertIn("UUID", text)

    def test_fingerprint_detects_change(self):
        with tempfile.NamedTemporaryFile(delete=False) as fh:
            fh.write(b"\0" * (3 * 1024 * 1024))
            p = fh.name
        try:
            a = e2e.disk_fingerprint(p)
            with open(p, "r+b") as fh:
                fh.seek(1000)
                fh.write(b"x")
            self.assertNotEqual(a["head"], e2e.disk_fingerprint(p)["head"])
        finally:
            os.remove(p)


class RetryWin32Test(unittest.TestCase):
    def test_retries_winerror_32_then_works(self):
        calls = []

        def flaky():
            calls.append(1)
            if len(calls) < 3:
                exc = PermissionError(13, "en uso")
                exc.winerror = 32
                raise exc
            return "ok"

        self.assertEqual(aegisctl.retry_win32(flaky, tries=5, pause=0, sleep=lambda s: None), "ok")
        self.assertEqual(len(calls), 3)

    def test_other_permission_errors_are_not_retried(self):
        def denied():
            raise PermissionError(13, "denegado")

        with self.assertRaises(PermissionError):
            aegisctl.retry_win32(denied, tries=5, pause=0, sleep=lambda s: None)


class DownloadsLockTest(unittest.TestCase):
    def test_verify(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "a.bin")
            with open(p, "wb") as fh:
                fh.write(b"hola")
            lock = {"files": {}, "tcz": {}}
            with self.assertRaises(downloads.DownloadsLockError):
                downloads.verify_file(lock, "a", p)
            downloads.verify_file(lock, "a", p, url="u", version="1", update=True)
            downloads.verify_file(lock, "a", p)
            with open(p, "wb") as fh:
                fh.write(b"otro")
            with self.assertRaises(downloads.DownloadsLockError):
                downloads.verify_file(lock, "a", p)

    def test_tcz(self):
        with tempfile.TemporaryDirectory() as d:
            with open(os.path.join(d, "x.tcz"), "wb") as fh:
                fh.write(b"1")
            lock = {"files": {}, "tcz": {}}
            self.assertEqual(len(downloads.verify_tcz(lock, d, ["x"])), 1)
            self.assertEqual(downloads.verify_tcz(lock, d, ["x"], update=True), [])
            self.assertEqual(downloads.verify_tcz(lock, d, ["x"]), [])
            with open(os.path.join(d, "x.tcz"), "wb") as fh:
                fh.write(b"2")
            self.assertEqual(len(downloads.verify_tcz(lock, d, ["x"])), 1)

    def test_pinned_downloads_in_code(self):
        self.assertNotIn("/latest/", aegisctl.YTDLP_URL)
        self.assertIn(aegisctl.YTDLP_VERSION, aegisctl.YTDLP_URL)


class CliTest(unittest.TestCase):
    def test_new_commands_parse(self):
        for cmd in ("e2e-install", "smoke-boot", "smoke-cores"):
            with self.assertRaises(SystemExit) as cm:
                aegisctl.main([cmd, "--help"])
            self.assertEqual(cm.exception.code, 0)


class SafeModeContractTest(unittest.TestCase):
    def test_boot_option_and_crash_loop_write_the_file(self):
        from aegis_build import cpio
        self.assertIn("grep -qw aegis_safe=1 /proc/cmdline", cpio.BOOTLOCAL_SH)
        self.assertIn("echo boot_option > /tmp/aegis_safe_mode", cpio.BOOTLOCAL_SH)
        self.assertIn("echo crash_loop > /tmp/aegis_safe_mode", cpio.SUPERVISE_SH)

    def test_boot_option_file_belongs_to_tc(self):
        """G-1: bootlocal (root) crea el archivo; aegisd (tc) debe poder borrarlo. Se corre el bloque con sh si hay."""
        import shutil
        import subprocess
        from aegis_build import cpio
        s = cpio.BOOTLOCAL_SH
        start = s.index("if grep -qw aegis_safe=1 /proc/cmdline; then")
        block = s[start:s.index("\nfi\n", start) + 4]
        i_echo = block.index("echo boot_option > /tmp/aegis_safe_mode")
        i_chown = block.index("chown tc:staff /tmp/aegis_safe_mode")
        i_chmod = block.index("chmod 0664 /tmp/aegis_safe_mode")
        self.assertLess(i_echo, i_chown)
        self.assertLess(i_echo, i_chmod)
        self.assertNotIn("0644 /tmp/aegis_safe_mode", block)
        sh = shutil.which("sh") or shutil.which("busybox")
        if not sh:
            self.skipTest("sin sh en este equipo: solo se comprobo el texto del bloque")
        with tempfile.TemporaryDirectory() as d:
            calls = os.path.join(d, "calls")
            for name in ("grep", "chown", "chmod"):
                with open(os.path.join(d, name), "w", newline="\n") as fh:
                    fh.write(f'#!/bin/sh\necho "{name} $*" >> "{calls}"\nexit 0\n')
                os.chmod(os.path.join(d, name), 0o755)
            run = block.replace("/tmp/aegis_safe_mode", os.path.join(d, "safe").replace("\\", "/"))
            cmd = [sh] if not sh.endswith("busybox") else [sh, "sh"]
            subprocess.run(cmd + ["-c", run], env={"PATH": d + os.pathsep + os.environ.get("PATH", "")}, check=True)
            with open(os.path.join(d, "safe")) as fh:
                self.assertEqual(fh.read().strip(), "boot_option")
            with open(calls) as fh:
                self.assertIn("chown tc:staff", fh.read())

    def test_grub_entries_in_iso_and_image(self):
        for script in (aegisctl.ISO_GUEST_SCRIPT, aegisctl.IMAGE_GUEST_SCRIPT):
            self.assertIn('menuentry "Aegis OS (modo seguro)"', script)
            self.assertIn("aegis_safe=1", script)

    def test_pack_downloads_every_ui_source(self):
        with tempfile.TemporaryDirectory() as d:
            for n in ("main.cpp", "status.hpp", "backupscreens.hpp", "notes.md"):
                open(os.path.join(d, n), "w").close()
            self.assertEqual(aegisctl.write_ui_src_list(d), ["backupscreens.hpp", "main.cpp", "status.hpp"])
        self.assertIn("staging/ui/src/FILES.txt", aegisctl.PACK_GUEST_SCRIPT)
        self.assertNotIn("staging/ui/src/status.hpp", aegisctl.PACK_GUEST_SCRIPT)

    def test_live_iso_skips_tce_autoscan(self):
        """Sin tce=, Tiny Core monta la carpeta tce de una instalacion vieja en el disco destino (e2e caso b)."""
        lines = [ln for ln in aegisctl.ISO_GUEST_SCRIPT.splitlines() if "aegis_live=1" in ln and "linux " in ln]
        self.assertEqual(len(lines), 3)
        for ln in lines:
            self.assertIn(" base", ln)


class SmokeScriptTest(unittest.TestCase):
    def test_no_fixed_display_and_not_root(self):
        s = smoke.build_guest_script(["fceumm_libretro.so"], [("fceumm_libretro.so", "roms/nes/a.nes")], [])
        self.assertNotIn("DISPLAY:-:0", s)
        self.assertNotIn("DISPLAY=:0", s)
        self.assertIn("/tmp/.X11-unix", s)
        self.assertIn('su "$U" -c', s)


if __name__ == "__main__":
    unittest.main()
