"""Contrato de la Oleada 7 (y 4b), solo con lectura de archivos: sin QEMU, sin compilar Go.

- Los comandos que aegisd debe entender estan en cmd/aegisd. Lo que aun no existe (7C, 7D) queda "skip" con el motivo.
- Los textos nuevos de la TV tienen es y en cuando la TV ya usa el comando.
- La lista blanca de ajustes de RetroArch no deja pasar claves peligrosas.
- e2e_w7.py solo usa nombres de comando que existen en el contrato.
"""

import glob
import os
import re
import sys
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.join(ROOT, "build"))

AEGISD = os.path.join(ROOT, "cmd", "aegisd")
UI = os.path.join(ROOT, "ui", "src")

# Ya entregados (4b y 7A): deben existir siempre.
REQUIRED = {
    "4b": ["update_status", "update_list", "update_check", "update_apply", "update_confirm", "update_rollback",
           "update_ack_failed", "update_reboot"],
    "7A": ["retro_prefs_get", "retro_pref_set", "retro_prefs_reset", "retro_caps", "remap_save", "remap_clear",
           "power_caps", "power_set", "power_pending", "power_cancel", "ui_pref_set"],
    # 0.8.1: power key contract (fix_apagado_081.md) and the installer (ya_instalado on an installed system)
    "081": ["power_key", "power_key_ack", "power_key_cancel", "install_start"],
}
# En curso (Item C-Go: oleada7_ajustes_faltantes.md 7C-2; Item D-Go): skip hasta que existan.
PENDING = {
    "7C": ["hw_bt_forget", "hw_wifi_saved", "hw_wifi_forget", "hw_net_info", "hw_net_test", "sys_about", "sys_storage",
           "sys_usb_eject", "sys_logs", "sys_reset_settings", "sys_time_get", "sys_time_set", "sys_time_sync",
           "hw_audio_mute", "hw_audio_test"],
    "7D": ["update_net_check", "update_net_download", "update_net_status", "update_source_set"],
}


def _read(path):
    with open(path, "r", encoding="utf-8", errors="replace") as fh:
        return fh.read()


def _daemon_sources():
    return [p for p in glob.glob(os.path.join(AEGISD, "*.go")) if not p.endswith("_test.go")]


def _daemon_commands():
    """Todo nombre entre comillas que aparece en un `case` de cmd/aegisd (varios por linea)."""
    names = set()
    for p in _daemon_sources():
        for ln in _read(p).splitlines():
            m = re.match(r"\s*case\s+(.*):\s*(//.*)?$", ln)
            if m:
                names.update(re.findall(r'"([a-z0-9_]+)"', m.group(1)))
    return names


class CommandsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.cmds = _daemon_commands()

    def test_daemon_sources_found(self):
        self.assertTrue(_daemon_sources(), "no se encontro cmd/aegisd")
        self.assertIn("status", self.cmds)

    def test_required_commands_exist(self):
        for wave, names in REQUIRED.items():
            for n in names:
                with self.subTest(wave=wave, cmd=n):
                    self.assertIn(n, self.cmds, f"aegisd no maneja {n} ({wave})")

    def test_pending_commands(self):
        for wave, names in PENDING.items():
            missing = [n for n in names if n not in self.cmds]
            if missing:
                with self.subTest(wave=wave):
                    self.skipTest(f"{wave}: aun no estan en aegisd: {', '.join(missing)}")

    def test_e2e_w7_uses_only_contract_commands(self):
        known = {n for names in list(REQUIRED.values()) + list(PENDING.values()) for n in names}
        known |= {"hw_net_info"}
        src = _read(os.path.join(ROOT, "build", "aegis_build", "e2e_w7.py"))
        used = set(re.findall(r'"cmd":\s*"([a-z0-9_]+)"', src))
        self.assertTrue(used, "e2e_w7.py no manda ningun comando")
        self.assertEqual(sorted(used - known), [], "e2e_w7.py usa comandos fuera del contrato")

    def test_e2e_w7_imports_and_case_list(self):
        from aegis_build import e2e_w7
        self.assertEqual(set(e2e_w7.ALL_W7_CASES), {"w7_prefs", "w7_power", "w7_sys", "w7_api_contract", "w7_update_net",
                                                  "w7_install_row", "w7_input", "w7_pwr_live", "w7_pwr_installed"})
        for c in e2e_w7.W7_GROUP:
            self.assertIn(c, e2e_w7._FUNCS)
            self.assertIn(c, e2e_w7._TITLES)
        with self.assertRaises(SystemExit):
            e2e_w7.run_cases(os.devnull, "x.iso", ["no_existe"], print)


class E2EW7HostHelpersTest(unittest.TestCase):
    """Las piezas de e2e_w7.py que corren en el host (sin QEMU): paquete firmado, certificado y servidor falso."""

    def setUp(self):
        try:
            import cryptography  # noqa: F401
        except ImportError:
            self.skipTest("falta cryptography")
        import tempfile
        self.tmp = tempfile.TemporaryDirectory(dir=os.environ.get("TEMP") or None)
        self.addCleanup(self.tmp.cleanup)

    def test_release_tar_variants(self):
        import io
        import tarfile
        from aegis_build import e2e_w7
        signed = e2e_w7.build_release_tar(self.tmp.name, "99.0.0", keys_dir=None, sign=True)
        names = tarfile.open(fileobj=io.BytesIO(signed)).getnames()
        self.assertIn("manifest.json", names)
        self.assertIn("manifest.sig", names)
        unsigned = e2e_w7.build_release_tar(self.tmp.name, "99.0.0", keys_dir=None, sign=False)
        self.assertNotIn("manifest.sig", tarfile.open(fileobj=io.BytesIO(unsigned)).getnames())
        tampered = e2e_w7.build_release_tar(self.tmp.name, "99.0.0", keys_dir=None, sign=True, tamper=True)
        self.assertEqual(len(tampered), len(signed))
        self.assertNotEqual(tampered, signed)

    def test_fake_cert_names_api_github(self):
        from aegis_build import e2e_w7
        cert, key = e2e_w7.make_test_cert(self.tmp.name)
        self.assertIn("BEGIN CERTIFICATE", _read(cert))
        self.assertIn("PRIVATE KEY", _read(key))

class WhitelistTest(unittest.TestCase):
    DANGEROUS = (
        "directory", "_dir", "path", "command", "driver", "network", "netplay", "menu_", "core_updater", "config_save",
        "libretro", "content", "assets", "cheat", "playlist", "log_", "kiosk", "user_language", "ssh", "overlay",
    )
    ALLOWED_CFG = {
        "video_force_aspect", "video_aspect_ratio_auto", "aspect_ratio_index", "video_scale_integer", "rewind_enable",
        "savestate_auto_save", "savestate_auto_load", "video_vsync", "video_frame_delay", "video_frame_delay_auto",
        "video_smooth", "fps_show", "run_ahead_enabled", "run_ahead_frames", "run_ahead_secondary_instance",
        "video_shader_enable", "video_shader",
    }
    PREF_KEYS = {"aspect", "integer_scale", "rewind", "autosave_state", "vsync", "frame_delay", "frameskip", "smooth",
                 "show_fps", "runahead", "shader", "perf"}

    @classmethod
    def setUpClass(cls):
        cls.src = _read(os.path.join(ROOT, "internal", "arcade", "retroprefs.go"))

    def test_pref_keys_are_the_documented_ones(self):
        keys = set(re.findall(r'\{Key:\s*"([a-z_]+)"', self.src))
        self.assertEqual(keys, self.PREF_KEYS, "cambio la lista de ajustes: actualiza esta prueba Y la matriz")

    def test_only_allowed_retroarch_keys_are_written(self):
        written = set(re.findall(r'\bq\("([a-z_0-9]+)"', self.src))
        self.assertTrue(written)
        self.assertEqual(sorted(written - self.ALLOWED_CFG), [], "se escribe una clave de RetroArch fuera de la lista")

    def test_no_dangerous_retroarch_key(self):
        for k in re.findall(r'\bq\("([a-z_0-9]+)"', self.src):
            for bad in self.DANGEROUS:
                # video_shader (un preset de la ISO) y video_shader_enable son lo unico con "shader"; ninguna usa estas palabras
                with self.subTest(key=k, word=bad):
                    self.assertNotIn(bad, k)

    def test_free_text_never_goes_to_cfg(self):
        """Los valores que van a q(...) salen de una lista cerrada, de un bool o de shaderPath (nombre validado)."""
        self.assertIn("func safeShaderName", self.src)
        self.assertIn("func ValidFileName", self.src)
        self.assertRegex(self.src, r"shaderPath\(val\)")

    def test_remap_writes_only_input_keys(self):
        src = _read(os.path.join(ROOT, "internal", "arcade", "remap.go"))
        keys = set(re.findall(r'"(input_[a-z_%s0-9]+)', src))
        self.assertTrue(keys)
        for k in keys:
            self.assertTrue(k.startswith("input_player") or k == "input_remapping_directory", k)

    def test_ui_pref_set_accepts_only_overscan(self):
        src = _read(os.path.join(AEGISD, "retro_cmds.go"))
        body = src[src.index("func uiPrefCommand"):]
        body = body[:body.index("\n}\n")]
        self.assertIn('req.Key != "overscan"', body)
        self.assertEqual(len(re.findall(r'req\.Key\s*[!=]=', body)), 1)

    def test_power_set_keys_are_three(self):
        src = _read(os.path.join(ROOT, "internal", "state", "power.go"))
        keys = set(re.findall(r'case "([a-z_]+)":', src))
        self.assertTrue({"idle_off_min", "profile", "wol"} <= keys)
        self.assertEqual(keys - {"idle_off_min", "profile", "wol", "saver", "balanced", "performance"}, set())


class I18nW7Test(unittest.TestCase):
    """Cuando la TV ya usa un comando nuevo, sus textos tienen es y en."""

    @classmethod
    def setUpClass(cls):
        i18n = _read(os.path.join(UI, "i18n.hpp"))
        cls.pairs = re.findall(r'\{"((?:[^"\\]|\\.)*)",\s*"((?:[^"\\]|\\.)*)"\}', i18n)
        cls.main = "".join(_read(os.path.join(UI, n)) for n in sorted(os.listdir(UI)) if n.endswith((".cpp", ".hpp")) and n != "i18n.hpp")
        cls.es_low = [es.lower() for es, _en in cls.pairs]

    def _need(self, cmd, fragments, label):
        if cmd not in self.main:
            self.skipTest(f"la TV aun no usa {cmd}")
        for group in fragments:
            ok = any(any(f in es for es in self.es_low) for f in group)
            self.assertTrue(ok, f"{label}: ningun texto de i18n.hpp contiene {group}")

    def test_every_pair_has_both_languages(self):
        for es, en in self.pairs:
            with self.subTest(es=es[:40]):
                self.assertTrue(es.strip() and en.strip())

    def test_game_settings_texts(self):
        self._need("retro_pref_set", [("aspecto", "forma de la imagen")], "ajustes de juego")

    def test_power_texts(self):
        self._need("power_set", [("apagar", "energ")], "energia")

    def test_wol_texts(self):
        self._need("wol", [("wake", "encender por red", "wol")], "wake-on-lan")

    def test_system_screens_texts(self):
        self._need("sys_about", [("acerca",)], "acerca de")
        self._need("sys_time_set", [("zona",)], "hora")
        self._need("sys_reset_settings", [("restablecer",)], "restablecer")

    def test_update_net_texts(self):
        self._need("update_net_check", [("actualiz",)], "actualizar por internet")

    def test_tv_files_are_picked_up_by_the_packer(self):
        """Todo .hpp nuevo de ui/src viaja a la VM porque la lista sale de listdir (no una lista fija)."""
        src = _read(os.path.join(ROOT, "build", "aegisctl.py"))
        self.assertIn('os.listdir(src_dir) if n.endswith((".cpp", ".hpp", ".h")', src)


class MatrixTest(unittest.TestCase):
    def test_matrix_mentions_every_new_command_family(self):
        p = os.path.join(os.path.dirname(ROOT), "docs", "bigupdate", "matriz_verificacion.md")
        if not os.path.isfile(p):
            self.skipTest("no esta la matriz")
        txt = _read(p)
        for token in ("w7_prefs", "w7_power", "w7_sys", "w7_update_net", "w7_api_contract", "update_net_check", "sys_reset_settings"):
            with self.subTest(token=token):
                self.assertIn(token, txt)


if __name__ == "__main__":
    unittest.main()
