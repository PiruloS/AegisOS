"""Revisa los scripts de shell que viajan dentro de aegisctl.py, cpio.py y bench_vm.py.

Siempre comprueba la estructura (heredocs cerrados, sin CRLF, descargas con aget).
Si hay `sh` (o busybox) en el equipo, ademas corre `sh -n`; si no, avisa y lo salta.
"""

import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
import warnings

BUILD = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "build")
sys.path.insert(0, BUILD)

import aegisctl
import bench_vm
from aegis_build import cpio


def _scripts():
    return {
        "PACK_GUEST_SCRIPT": aegisctl.PACK_GUEST_SCRIPT,
        "IMAGE_GUEST_SCRIPT": aegisctl.IMAGE_GUEST_SCRIPT.replace("__AEGIS_UUID__", "00000000-0000-0000-0000-000000000000")
        .replace("__DEV_ARG__", "").replace("__WITH_SAMPLES__", "0"),
        "ISO_GUEST_SCRIPT": aegisctl.ISO_GUEST_SCRIPT.replace("__DEV_ARG__", "").replace("__WITH_SAMPLES__", "0"),
        "BOOTLOCAL_SH": cpio.BOOTLOCAL_SH,
        "SUPERVISE_SH": cpio.SUPERVISE_SH,
        "bench_vm.GUEST_SCRIPT": bench_vm.GUEST_SCRIPT,
    }


def _find_sh():
    for name in ("sh", "busybox"):
        path = shutil.which(name)
        if path:
            return [path] if name == "sh" else [path, "sh"]
    return None


class GuestScriptTests(unittest.TestCase):
    def test_structure(self):
        for name, text in _scripts().items():
            with self.subTest(script=name):
                self.assertNotIn("\r", text, "CRLF rompe sh")
                self.assertNotIn("__FETCH_PKGS__", text)
                # Cada heredoc <<'TAG' / <<TAG / <<-TAG necesita su linea de cierre.
                for tag in re.findall(r"<<-?\s*'?\"?([A-Za-z_][A-Za-z0-9_]*)'?\"?", text):
                    self.assertTrue(
                        re.search(rf"^\s*{re.escape(tag)}\s*$", text, re.M),
                        f"heredoc {tag} sin cierre",
                    )

    def test_downloads_use_aget_and_verify_md5(self):
        for name in ("PACK_GUEST_SCRIPT", "IMAGE_GUEST_SCRIPT", "ISO_GUEST_SCRIPT"):
            text = _scripts()[name]
            with self.subTest(script=name):
                self.assertNotIn("wget -qO", text.replace("wget -T 30 -qO", ""))
                self.assertIn("aget()", text)
                self.assertIn("wget -T 30 -qO", text)
                self.assertIn("PKG_BAD", text)
                self.assertIn("md5sum -cs", text)

    def test_sh_syntax_if_sh_available(self):
        sh = _find_sh()
        if not sh:
            warnings.warn("No hay sh ni busybox: se salta `sh -n` (corre esta prueba en la VM o con Git sh).")
            self.skipTest("sin sh")
        for name, text in _scripts().items():
            with self.subTest(script=name):
                with tempfile.NamedTemporaryFile("w", suffix=".sh", delete=False, newline="\n") as fh:
                    fh.write(text)
                    path = fh.name
                try:
                    res = subprocess.run(sh + ["-n", path], capture_output=True, text=True, timeout=30)
                finally:
                    os.unlink(path)
                self.assertEqual(res.returncode, 0, res.stderr)


if __name__ == "__main__":
    unittest.main()
