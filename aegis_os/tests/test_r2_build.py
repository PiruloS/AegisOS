import os
import sys
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, "build"))

from aegis_build import cpio


class R2BuildTests(unittest.TestCase):
    def test_supervise_watches_ui_and_xorg(self):
        s = cpio.SUPERVISE_SH
        self.assertIn("/tmp/aegis_ui_ok", s)
        self.assertIn("kill -9", s)
        self.assertIn("la caida no cuenta", s)
        self.assertIn('LOG="$DIR/crash_$NAME.log"', s)

    def test_xwatch_contract(self):
        s = cpio.XWATCH_SH
        self.assertTrue(s.startswith("#!/bin/sh"))
        self.assertIn("-ge 3", s)
        self.assertIn("reboot", s)
        self.assertIn("aegis_xorg.args", s)
        self.assertIn("aegis_ui_perf.log 200", s)
        self.assertIn("$TC_ROOT/logs", s)

    def test_xwatch_is_installed_in_initrd(self):
        src = open(os.path.join(ROOT, "build", "aegis_build", "cpio.py"), encoding="utf8").read()
        self.assertIn('"usr/local/bin/aegis-xwatch", "file", XWATCH_SH, 0o755', src)

    def test_big_tcz_use_xz_with_gzip_fallback(self):
        src = open(os.path.join(ROOT, "build", "aegisctl.py"), encoding="utf8").read()
        self.assertIn("-comp xz -b 256K", src)
        self.assertEqual(src.count("\nmksq()"), 1)
        self.assertNotIn("mksquashfs /tmp/.fw_merge", src)


if __name__ == "__main__":
    unittest.main()
