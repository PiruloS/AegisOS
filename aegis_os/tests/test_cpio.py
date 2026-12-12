import gzip
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "build"))

from aegis_build import cpio


def _parse_newc_names(raw):
    pos = 0
    items = []
    while pos + 110 <= len(raw):
        assert raw[pos:pos + 6] == b"070701"
        mode = int(raw[pos + 14:pos + 22], 16)
        filesize = int(raw[pos + 54:pos + 62], 16)
        namesize = int(raw[pos + 94:pos + 102], 16)
        name_start = pos + 110
        name = raw[name_start:name_start + namesize - 1].decode("utf-8")
        data_start = (name_start + namesize + 3) & ~3
        data = raw[data_start:data_start + filesize]
        items.append((name, mode, data))
        pos = (data_start + filesize + 3) & ~3
        if name == "TRAILER!!!":
            break
    return items


class CpioTests(unittest.TestCase):
    def test_cpio_emits_parents_symlinks_and_trailer(self):
        raw = cpio.build_newc_cpio([
            ("lib64", "symlink", "lib", 0o777),
            ("opt/bootlocal.sh", "file", "#!/bin/sh\necho ok\n", 0o755),
        ])
        items = _parse_newc_names(raw)
        names = [n for n, _, _ in items]
        self.assertEqual(names, ["lib64", "opt", "opt/bootlocal.sh", "TRAILER!!!"])
        self.assertEqual(items[0][1] & 0o170000, 0o120000)
        self.assertEqual(items[0][2], b"lib")
        self.assertEqual(items[1][1] & 0o170000, 0o040000)
        self.assertEqual(items[2][1], 0o100755)

    def test_overlay_initrd_includes_ventoy_blacklist_modesetting_and_early_modules(self):
        with tempfile.TemporaryDirectory() as tmp:
            base_gz = os.path.join(tmp, "base.gz")
            out_gz = os.path.join(tmp, "out.gz")
            early = os.path.join(tmp, "early")
            os.makedirs(early, exist_ok=True)
            with gzip.open(base_gz, "wb") as fh:
                fh.write(cpio.build_newc_cpio([("etc/issue", "file", "tc\n", 0o644)]))
            with open(os.path.join(early, "exfat.ko.gz"), "wb") as fh:
                fh.write(b"fake-exfat")

            cpio.build_overlay_initrd(base_gz, out_gz, early_modules_dir=early)
            with gzip.open(out_gz, "rb") as fh:
                raw = fh.read()
            # Concatenated gzip streams: gzip.open reads stream 1, zlib/gzip stream 2 sits right after; verify text/markers
            self.assertIn(b"tc\n", raw)

            with open(out_gz, "rb") as fh:
                blob = fh.read()
            # Decompress all concatenated gzip members
            import zlib
            dec = b""
            off = 0
            while off < len(blob):
                d = zlib.decompressobj(16 + zlib.MAX_WBITS)
                dec += d.decompress(blob[off:])
                off = len(blob) - len(d.unused_data)
            self.assertIn(b"etc/modprobe.d/aegis-blacklist.conf", dec)
            self.assertIn(b"blacklist uvcvideo", dec)
            self.assertIn(b"etc/X11/xorg-modesetting.conf", dec)
            self.assertIn(b"lib/modules/6.6.8-tinycore64/kernel/aegis-early/exfat.ko.gz", dec)
            self.assertIn(b"/dev/mapper/ventoy*", dec)
            self.assertIn(b"try_start_xorg", dec)

    def test_runtime_profile_and_grub_timeout(self):
        root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
        with open(os.path.join(root, "build", "profiles", "phase1_runtime.lst"), "r", encoding="utf-8") as fh:
            rt = fh.read()
        self.assertIn("filesystems-6.6.8-tinycore64", rt)
        self.assertIn("raid-dm-6.6.8-tinycore64", rt)
        with open(os.path.join(root, "build", "aegisctl.py"), "r", encoding="utf-8") as fh:
            ctl = fh.read()
        self.assertNotIn("set timeout=1\n", ctl)
        self.assertIn("set timeout=5\n", ctl)


if __name__ == "__main__":
    unittest.main()
