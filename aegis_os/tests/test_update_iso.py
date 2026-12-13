import json
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "build", "aegis_build"))
import updiso  # noqa: E402
import updsign  # noqa: E402


def _w(root, rel, data):
    p = os.path.join(root, *rel.split("/"))
    os.makedirs(os.path.dirname(p), exist_ok=True)
    with open(p, "wb") as fh:
        fh.write(data)


class UpdIsoTest(unittest.TestCase):
    def _tree(self, d):
        t = os.path.join(d, "iso")
        _w(t, "boot/vmlinuz64", b"k")
        _w(t, "boot/aegis_initrd.gz", b"i")
        _w(t, "boot/grub/grub.cfg", b"not part of an update")
        _w(t, "aegis_tce/optional/a.tcz", b"AAA")
        _w(t, "aegis_tce/onboot.lst", b"a.tcz\n")
        return t

    def test_manifest_signed_and_nothing_copied(self):
        with tempfile.TemporaryDirectory() as d:
            t = self._tree(d)
            keys = os.path.join(d, "keys")
            updsign.keygen(keys)
            m = updiso.add_update_dir(t, "0.9.1", keys)
            self.assertEqual([f["path"] for f in m["files"]],
                             ["boot/vmlinuz64", "boot/aegis_initrd.gz", "optional/a.tcz", "onboot.lst"])
            self.assertEqual(sorted(os.listdir(os.path.join(t, "aegis_update"))), ["manifest.json", "manifest.sig"])
            self.assertTrue(updsign.verify(os.path.join(t, "aegis_update"), keys))
            with open(os.path.join(t, "aegis_update", "manifest.json")) as fh:
                self.assertEqual(json.load(fh)["version"], "0.9.1")
            # a new manifest never keeps an old signature
            updiso.add_update_dir(t, "0.9.2", sign=False)
            self.assertFalse(os.path.exists(os.path.join(t, "aegis_update", "manifest.sig")))

    def test_needs_version_and_kernel(self):
        with tempfile.TemporaryDirectory() as d:
            t = self._tree(d)
            with self.assertRaises(RuntimeError):
                updiso.manifest_only(t, " ")
            os.remove(os.path.join(t, "boot", "vmlinuz64"))
            with self.assertRaises(RuntimeError):
                updiso.manifest_only(t, "1")


if __name__ == "__main__":
    unittest.main()
