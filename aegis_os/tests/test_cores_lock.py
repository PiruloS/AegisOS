"""Pruebas del manifiesto de nucleos, build_info.json y la prueba de humo (sin red, sin VM)."""

import json
import os
import sys
import tempfile
import unittest
import zipfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, "build"))

import aegisctl
from aegis_build import cores, smoke

URLS = {"a_libretro.so": "http://x/a.zip", "b_libretro.so": "http://x/b.zip"}


def _write(path, data):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "wb") as fh:
        fh.write(data)


class CoresLockTest(unittest.TestCase):
    def setUp(self):
        self._td = tempfile.TemporaryDirectory()
        self.addCleanup(self._td.cleanup)
        self.d = self._td.name
        self.so = os.path.join(self.d, "cores")
        _write(os.path.join(self.so, "a_libretro.so"), b"AAAA")
        _write(os.path.join(self.so, "b_libretro.so"), b"BBBB")
        self.lock_path = os.path.join(self.d, "cores.lock.json")

    def test_roundtrip_and_verify_ok(self):
        lock = cores.build_lock(URLS, so_dirs=[self.so])
        cores.write_lock(lock, self.lock_path)
        cores.verify_cores(URLS, self.so, lock_path=self.lock_path)

    def test_changed_hash_fails_with_clear_message(self):
        cores.write_lock(cores.build_lock(URLS, so_dirs=[self.so]), self.lock_path)
        _write(os.path.join(self.so, "b_libretro.so"), b"CHANGED")
        with self.assertRaises(cores.CoresLockError) as cm:
            cores.verify_cores(URLS, self.so, lock_path=self.lock_path)
        msg = str(cm.exception)
        self.assertIn("b_libretro.so: SHA256 distinto", msg)
        self.assertNotIn("a_libretro.so:", msg)
        self.assertIn("--update-cores-lock", msg)

    def test_missing_lock_and_missing_entry(self):
        with self.assertRaises(cores.CoresLockError) as cm:
            cores.verify_cores(URLS, self.so, lock_path=self.lock_path)
        self.assertIn("Falta", str(cm.exception))
        cores.write_lock(cores.build_lock({"a_libretro.so": URLS["a_libretro.so"]}, so_dirs=[self.so]), self.lock_path)
        with self.assertRaises(cores.CoresLockError) as cm:
            cores.verify_cores(URLS, self.so, lock_path=self.lock_path)
        self.assertIn("b_libretro.so: no esta en", str(cm.exception))

    def test_url_change_is_reported(self):
        cores.write_lock(cores.build_lock(URLS, so_dirs=[self.so]), self.lock_path)
        with self.assertRaises(cores.CoresLockError) as cm:
            cores.verify_cores({**URLS, "a_libretro.so": "http://other/a.zip"}, self.so, lock_path=self.lock_path)
        self.assertIn("URL", str(cm.exception))

    def test_build_lock_from_zip_matches_so_hash(self):
        zdir = os.path.join(self.d, "dl")
        os.makedirs(zdir)
        with zipfile.ZipFile(os.path.join(zdir, "a_libretro.so.zip"), "w") as zf:
            zf.writestr("a_libretro.so", b"AAAA")
        from_so = cores.build_lock({"a_libretro.so": "u"}, so_dirs=[self.so])
        from_zip = cores.build_lock({"a_libretro.so": "u"}, zip_dirs=[zdir])
        self.assertEqual(from_so["cores"]["a_libretro.so"]["sha256"], from_zip["cores"]["a_libretro.so"]["sha256"])

    def test_changed_hash_message_names_exact_commands(self):
        cores.write_lock(cores.build_lock(URLS, so_dirs=[self.so]), self.lock_path)
        _write(os.path.join(self.so, "b_libretro.so"), b"CHANGED")
        with self.assertRaises(cores.CoresLockError) as cm:
            cores.verify_cores(URLS, self.so, lock_path=self.lock_path)
        msg = str(cm.exception)
        self.assertIn("python build/aegisctl.py cores-lock", msg)
        self.assertIn("python build/aegisctl.py build --update-cores-lock", msg)
        self.assertIn("--allow-core-drift", msg)

    def test_allow_drift_warns_instead_of_failing(self):
        import contextlib
        import io
        cores.write_lock(cores.build_lock(URLS, so_dirs=[self.so]), self.lock_path)
        _write(os.path.join(self.so, "b_libretro.so"), b"CHANGED")
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            problems = cores.verify_cores(URLS, self.so, lock_path=self.lock_path, allow_drift=True)
        self.assertEqual(len(problems), 1)
        self.assertIn("AVISO", err.getvalue())

    def test_preflight_checks_cached_so_and_zip_before_build(self):
        cores.write_lock(cores.build_lock(URLS, so_dirs=[self.so]), self.lock_path)
        zdir = os.path.join(self.d, "dl")
        os.makedirs(zdir)
        with zipfile.ZipFile(os.path.join(zdir, "b_libretro.so.zip"), "w") as zf:
            zf.writestr("b_libretro.so", b"BBBB")
        empty = os.path.join(self.d, "empty")
        os.makedirs(empty)
        # un .zip igual al lock pasa; nucleos sin archivo local no se juzgan todavia
        cores.preflight_cores(URLS, [empty], [zdir], lock_path=self.lock_path)
        with zipfile.ZipFile(os.path.join(zdir, "b_libretro.so.zip"), "w") as zf:
            zf.writestr("b_libretro.so", b"NEW")
        with self.assertRaises(cores.CoresLockError) as cm:
            cores.preflight_cores(URLS, [empty], [zdir], lock_path=self.lock_path)
        self.assertIn("b_libretro.so: SHA256 distinto", str(cm.exception))
        self.assertEqual(len(cores.preflight_cores(URLS, [empty], [zdir], lock_path=self.lock_path, allow_drift=True)), 1)

    def test_repo_saturn_lock_matches_downloaded_zip_if_present(self):
        name = "mednafen_saturn_libretro.so"
        z = os.path.join(os.path.dirname(ROOT), "vm", "aegis_test_out", "downloads", name + ".zip")
        if not os.path.isfile(z):
            self.skipTest("zip de Saturn no bajado")
        self.assertEqual(cores.load_lock()["cores"][name]["sha256"], cores._sha256_zip_so(z)[0])

    def test_build_lock_missing_file_does_not_download(self):
        with self.assertRaises(cores.CoresLockError) as cm:
            cores.build_lock({"zzz_libretro.so": "u"}, so_dirs=[self.so])
        self.assertIn("zzz_libretro.so", str(cm.exception))

    def test_build_info_written_and_merged(self):
        out = os.path.join(self.d, "out")
        _write(os.path.join(out, "aegis_initrd.gz"), b"initrd")
        _write(os.path.join(out, "tcz", "foo.tcz.md5.txt"), b"abc123  foo.tcz\n")
        info = cores.write_build_info(out, self.d, {"x": 1})
        self.assertEqual(info["tcz_md5"], {"foo.tcz": "abc123"})
        self.assertEqual(len(info["initrd_sha256"]), 64)
        self.assertIn("commit", info)  # None si no hay git
        _write(os.path.join(out, "aegis_initrd.gz"), b"initrd2")
        info2 = cores.write_build_info(out, self.d)
        self.assertEqual(info2["x"], 1)
        self.assertNotEqual(info["initrd_sha256"], info2["initrd_sha256"])
        with open(os.path.join(out, "build_info.json"), encoding="utf-8") as fh:
            self.assertEqual(json.load(fh)["initrd_sha256"], info2["initrd_sha256"])


class RepoLockTest(unittest.TestCase):
    def test_repo_lock_covers_cores_urls(self):
        lock = cores.load_lock()
        self.assertEqual(set(lock["cores"]), set(aegisctl.CORES_URLS))
        for name, entry in lock["cores"].items():
            self.assertEqual(entry["url"], aegisctl.CORES_URLS[name], name)
            self.assertEqual(len(entry["sha256"]), 64, name)

    def test_saturn_is_listed(self):
        self.assertIn("mednafen_saturn_libretro.so", aegisctl.CORES_URLS)

    def test_pack_script_has_core_list_and_marker(self):
        text = aegisctl.pack_guest_script()
        self.assertNotIn("__CORES", text)
        self.assertIn("mednafen_saturn_libretro.so", text)
        self.assertNotIn("retroarch.23cores", text)
        self.assertIn("retroarch.cores-", text)


class SmokeTest(unittest.TestCase):
    ARCADE = os.path.join(ROOT, "internal", "arcade")

    def test_parse_systems_resolves_constants(self):
        m = smoke.parse_systems(os.path.join(self.ARCADE, "systems.go"))
        self.assertEqual(m["arcade"], "fbneo_libretro.so")
        self.assertEqual(m["snes"], "snes9x_libretro.so")

    def test_parse_bios_catalog(self):
        bios = smoke.parse_required_bios(os.path.join(self.ARCADE, "bios_catalog.go"))
        by_file = {b["file"]: b for b in bios}
        self.assertEqual(by_file["neogeo.zip"]["level"], "required")
        self.assertEqual(by_file["bios_CD_U.bin"]["group"], "segacd")
        self.assertEqual(by_file["scph5501.bin"]["level"], "recommended")

    def test_plan_one_rom_per_core(self):
        with tempfile.TemporaryDirectory() as td:
            for system, name in (("arcade", "A.zip"), ("neogeo", "B.zip"), ("snes", "S (x).zip"), ("zzz", "Z.zip")):
                _write(os.path.join(td, "roms", system, name), b"x")
            plan = smoke.plan_samples(td, {"arcade": "fbneo.so", "neogeo": "fbneo.so", "snes": "snes9x.so"})
        self.assertEqual(plan, [("fbneo.so", "roms/arcade/A.zip"), ("snes9x.so", "roms/snes/S (x).zip")])

    def test_guest_script_shape(self):
        script = smoke.build_guest_script(
            ["snes9x_libretro.so", "stella_libretro.so"],
            [("snes9x_libretro.so", "roms/snes/Odd $(x) 'q'.zip")],
            [{"file": "neogeo.zip", "label": "Neo Geo", "systems": ["neogeo"], "level": "required", "group": ""}],
            bios_files=["neogeo.zip"],
        )
        self.assertIn("SMOKE|core|", script)
        self.assertIn("Odd%20%24%28x%29%20%27q%27.zip", script)  # URL escapada
        self.assertNotIn("$(x)", script)  # el nombre de la ROM no llega crudo al sh
        self.assertIn("sin ROM de muestra", script)  # stella no tiene ROM
        self.assertIn("[ -e \"$d/$F\" ]", script)  # Machines es carpeta: -e, no -f
        self.assertNotIn("[ -f \"$d/$F\" ]", script)

    def test_guest_script_blocks_balanced(self):
        import re
        script = smoke.build_guest_script(
            ["a_libretro.so", "b_libretro.so"], [("a_libretro.so", "roms/x/R.zip")], [], bios_files=["n.zip"]
        )
        self.assertNotIn("\r", script)

        self.assertEqual(len(re.findall(r"(?:^|; |then )\s*if ", script, re.M)), len(re.findall(r"^\s*fi$|; fi$", script, re.M)))
        self.assertEqual(script.count("case "), script.count("esac"))

    def test_parse_and_summarize(self):
        bios = [
            {"file": "a.bin", "label": "", "systems": ["s"], "level": "required", "group": "g"},
            {"file": "b.bin", "label": "", "systems": ["s"], "level": "required", "group": "g"},
            {"file": "c.zip", "label": "", "systems": ["n"], "level": "required", "group": ""},
        ]
        out = "\n".join([
            "ruido",
            "SMOKE|retroarch|version|OK|RetroArch 1.19.1",
            "SMOKE|core|x_libretro.so|OK|carga (ldd limpio)",
            "SMOKE|core|y_libretro.so|FALLA|faltan librerias: libz.so.1 ",
            "SMOKE|rom|x_libretro.so|OMITIDO|sin ROM de muestra",
            "SMOKE|bios|a.bin|OK|required",
            "SMOKE|bios|b.bin|FALTA|required",
            "SMOKE|bios|c.zip|FALTA|required",
            "SMOKE|fin|fin|OK|",
        ])
        rows = smoke.parse_output(out)
        self.assertEqual(len(rows), 8)
        text, fails = smoke.summarize(rows, bios)
        self.assertEqual(fails, 1)
        self.assertIn("cubierta por el grupo", text)
        self.assertIn("BIOS requeridas que faltan: 1 (c.zip)", text)
        self.assertNotIn("AVISO", text)
        text2, _ = smoke.summarize(rows[:-1], bios)
        self.assertIn("AVISO", text2)


if __name__ == "__main__":
    unittest.main()
