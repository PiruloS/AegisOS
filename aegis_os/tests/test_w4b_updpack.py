import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "build"))
from aegis_build import updpack  # noqa: E402


def _w(root, rel, data):
    p = os.path.join(root, *rel.split("/"))
    os.makedirs(os.path.dirname(p), exist_ok=True)
    with open(p, "wb") as fh:
        fh.write(data)


class UpdatePackTest(unittest.TestCase):
    def _src(self, d):
        src = os.path.join(d, "iso")
        _w(src, "boot/vmlinuz64", b"k")
        _w(src, "boot/aegis_initrd.gz", b"i")
        _w(src, "aegis_tce/optional/a.tcz", b"aaa")
        _w(src, "aegis_tce/optional/b.tcz", b"bbb")
        _w(src, "aegis_tce/onboot.lst", b"aegis.tcz\n")
        return src

    def test_full_and_delta(self):
        with tempfile.TemporaryDirectory() as d:
            src = self._src(d)
            m = updpack.make_package(src, os.path.join(d, "full"), "1.0")
            self.assertEqual([f["path"] for f in m["files"]],
                             ["boot/vmlinuz64", "boot/aegis_initrd.gz", "optional/a.tcz", "optional/b.tcz", "onboot.lst"])
            self.assertEqual(m["_copied"], 5)
            self.assertEqual(len(m["files"][0]["sha256"]), 64)
            _w(src, "aegis_tce/optional/b.tcz", b"BBB")  # b cambia, a no
            m2 = updpack.make_package(src, os.path.join(d, "delta"), "1.1", base=os.path.join(d, "full", "manifest.json"))
            self.assertEqual(len(m2["files"]), 5)
            self.assertEqual(m2["_copied"], 4)
            self.assertFalse(os.path.exists(os.path.join(d, "delta", "optional", "a.tcz")))
            self.assertTrue(os.path.exists(os.path.join(d, "delta", "optional", "b.tcz")))
            with open(os.path.join(d, "delta", "manifest.json"), encoding="utf-8") as fh:
                self.assertEqual(json.load(fh)["version"], "1.1")

    def test_missing_kernel_and_nonempty_out(self):
        with tempfile.TemporaryDirectory() as d:
            src = self._src(d)
            os.remove(os.path.join(src, "boot", "vmlinuz64"))
            with self.assertRaises(RuntimeError):
                updpack.make_package(src, os.path.join(d, "o"), "1")
            _w(src, "boot/vmlinuz64", b"k")
            _w(d, "o2/x", b"1")
            with self.assertRaises(RuntimeError):
                updpack.make_package(src, os.path.join(d, "o2"), "1")


if __name__ == "__main__":
    unittest.main()