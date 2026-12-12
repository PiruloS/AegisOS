"""Arreglos de review_w2: tabla GPT de prueba (b2), reintentos de pack, modo seguro, margen TCG, -Werror, restos."""

import json
import os
import struct
import sys
import tempfile
import unittest
import zlib

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, "build"))

from aegis_build import cpio, e2e, vmtest  # noqa: E402
import aegisctl  # noqa: E402


class OldGptTest(unittest.TestCase):
    def test_gpt_is_valid_with_four_partitions(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "disk.img")
            with open(p, "wb") as fh:
                fh.truncate(3 * 1024 ** 3)
            e2e.make_old_gpt(p, [(1, 64), (64, 700), (700, 1400), (1400, None)])
            with open(p, "rb") as fh:
                fh.seek(512)
                hdr = bytearray(fh.read(92))
                self.assertEqual(bytes(hdr[:8]), b"EFI PART")
                crc = struct.unpack_from("<I", hdr, 16)[0]
                struct.pack_into("<I", hdr, 16, 0)
                self.assertEqual(zlib.crc32(bytes(hdr)) & 0xFFFFFFFF, crc)
                ecrc = struct.unpack_from("<I", hdr, 88)[0]
                fh.seek(1024)
                ents = fh.read(128 * 128)
                self.assertEqual(zlib.crc32(ents) & 0xFFFFFFFF, ecrc)
                used = [struct.unpack_from("<QQ", ents, i * 128 + 32) for i in range(5) if ents[i * 128:i * 128 + 16] != b"\0" * 16]
                self.assertEqual(len(used), 4)
                self.assertEqual(used[1][0], 64 * 1024 * 1024 // 512)
                # copia de respaldo al final
                fh.seek(os.path.getsize(p) - 512)
                self.assertEqual(fh.read(8), b"EFI PART")
        self.assertIn("b2", e2e.ALL_CASES)


class BuildFixesTest(unittest.TestCase):
    def test_pack_retries_every_download(self):
        s = aegisctl.PACK_GUEST_SCRIPT
        self.assertIn("aget() {", s)
        self.assertNotIn("wget -qO", s)  # L-4: todo wget -qO pasa por aget (3 intentos)

    def test_pack_builds_ui_with_werror(self):
        self.assertIn('make -j4 CXXFLAGS="-std=c++17 -O2 -Wall -Wextra -Werror"', aegisctl.PACK_GUEST_SCRIPT)

    def test_safe_mode_can_be_entered_again(self):
        sup = cpio.SUPERVISE_SH
        i = sup.index("[ -e /tmp/aegis_safe_mode ] || safe_done=0")
        self.assertLess(i, sup.index('[ "$safe_done" -eq 0 ]'))

    def test_tcg_margin_is_30_percent_and_whpx_stays_strict(self):
        b = vmtest.make_budgets({"boot_http_s": 100, "boot_tv_s": 100}, accel="tcg")
        self.assertEqual(b["by_accel"]["tcg"], {"boot_http_s": 130, "boot_tv_s": 130})
        b = vmtest.make_budgets({"boot_http_s": 100, "boot_tv_s": 100}, accel="whpx")
        self.assertEqual(b["by_accel"]["whpx"], {"boot_http_s": 110, "boot_tv_s": 110})
        with open(os.path.join(ROOT, "build", "budgets.json"), encoding="utf-8") as fh:
            real = json.load(fh)
        self.assertGreaterEqual(real["by_accel"]["tcg"]["boot_http_s"], 129.1 * 1.25)
        self.assertGreaterEqual(real["by_accel"]["tcg"]["boot_tv_s"], 147.9 * 1.25)
        self.assertEqual(real["by_accel"]["whpx"]["boot_http_s"], 41)


class TvDetectTest(unittest.TestCase):
    def test_first_run_wizard_counts_as_tv(self):
        # medidas reales de a_live.png (asistente inicial) y de una consola de arranque
        self.assertTrue(vmtest.tv_drawn((1280, 800, 0.183, 101)))
        self.assertFalse(vmtest.tv_drawn((1280, 800, 0.01, 4)))


class TreeCleanTest(unittest.TestCase):
    def test_no_leftovers(self):
        top = os.path.dirname(ROOT)
        for f in (os.path.join(top, "bluetooth.go"), os.path.join(top, "server.go"), os.path.join(ROOT, ".github", "workflows", "ci.yml")):
            self.assertFalse(os.path.exists(f), f)
        inst = os.path.join(ROOT, "internal", "installer")
        self.assertEqual([n for n in os.listdir(inst) if ".go." in n], [])

    def test_ci_push_only_main(self):
        with open(os.path.join(os.path.dirname(ROOT), ".github", "workflows", "ci.yml"), encoding="utf-8") as fh:
            txt = fh.read().replace("\r\n", "\n")
        self.assertIn("  push:\n    branches: [main]\n", txt)


if __name__ == "__main__":
    unittest.main()
