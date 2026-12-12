import os
import sys
import tarfile
import tempfile
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "build", "aegis_build"))
import updsign  # noqa: E402


class UpdSignTest(unittest.TestCase):
    def test_keygen_sign_verify_pack(self):
        with tempfile.TemporaryDirectory() as d:
            keys = os.path.join(d, "keys")
            pub = updsign.keygen(keys)
            self.assertEqual(len(pub), 64)
            with self.assertRaises(RuntimeError):  # never overwrite a key
                updsign.keygen(keys)
            pkg = os.path.join(d, "pkg")
            os.makedirs(os.path.join(pkg, "boot"))
            with open(os.path.join(pkg, "manifest.json"), "w") as fh:
                fh.write('{"version":"1.3.0","files":[]}')
            with open(os.path.join(pkg, "boot", "vmlinuz64"), "wb") as fh:
                fh.write(b"k")
            updsign.sign(pkg, keys)
            self.assertTrue(updsign.verify(pkg, keys))
            with open(os.path.join(pkg, "manifest.json"), "w") as fh:
                fh.write('{"version":"9.9.9","files":[]}')
            self.assertFalse(updsign.verify(pkg, keys))
            out = os.path.join(d, "u.tar")
            updsign.pack(pkg, out, keys)
            self.assertTrue(updsign.verify(pkg, keys))
            with tarfile.open(out) as tf:
                self.assertEqual(sorted(tf.getnames()), ["boot/vmlinuz64", "manifest.json", "manifest.sig"])


if __name__ == "__main__":
    unittest.main()
