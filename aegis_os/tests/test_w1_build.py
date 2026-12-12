"""Oleada 1 (build): chequeo del APK, muestras de ROM y --publish."""

import json
import os
import sys
import tempfile
import unittest

BUILD = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "build")
sys.path.insert(0, BUILD)

import aegisctl


def _write(path, data=b"x"):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "wb") as fh:
        fh.write(data)


class ApkCheck(unittest.TestCase):
    def test_missing_and_empty_fail_then_hash(self):
        with tempfile.TemporaryDirectory() as root:
            with self.assertRaises(RuntimeError):
                aegisctl.check_remote_apk(root)
            apk = os.path.join(root, "assets", "AegisRemote.apk")
            _write(apk, b"")
            with self.assertRaises(RuntimeError):
                aegisctl.check_remote_apk(root)
            _write(apk, b"abc")
            self.assertEqual(
                aegisctl.check_remote_apk(root),
                "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
            )

    def test_pack_script_lists_apk(self):
        self.assertIn("AegisRemote.apk", aegisctl.PACK_GUEST_SCRIPT)


class Samples(unittest.TestCase):
    def _stage(self, d):
        _write(os.path.join(d, "arcade_samples", "roms", "arcade", "A.ZIP"))

    def test_local_makes_tar(self):
        with tempfile.TemporaryDirectory() as d:
            self._stage(d)
            self.assertTrue(aegisctl.prepare_arcade_samples(d, False))
            self.assertTrue(os.path.isfile(os.path.join(d, "arcade_samples.tar")))

    def test_publish_removes_tar(self):
        with tempfile.TemporaryDirectory() as d:
            self._stage(d)
            _write(os.path.join(d, "arcade_samples.tar"))
            self.assertFalse(aegisctl.prepare_arcade_samples(d, True))
            self.assertFalse(os.path.exists(os.path.join(d, "arcade_samples.tar")))

    def test_pack_script_skips_download_on_publish(self):
        self.assertIn('[ "1" != "1" ]', aegisctl.pack_guest_script(True))
        self.assertIn('[ "0" != "1" ]', aegisctl.pack_guest_script(False))


class PublishFlag(unittest.TestCase):
    def test_with_samples_excluded(self):
        with self.assertRaises(SystemExit):
            aegisctl.main(["iso", "--publish", "--with-samples"])

    def test_image_needs_publish_build(self):
        class A:
            publish = True
            with_samples = False

        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(RuntimeError):
                aegisctl._check_publish_disk(A, d)
            with open(os.path.join(d, "build_info.json"), "w") as fh:
                json.dump({"publish": True}, fh)
            aegisctl._check_publish_disk(A, d)


if __name__ == "__main__":
    unittest.main()
