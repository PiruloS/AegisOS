"""Pruebas del candado legal: casos que deben bloquear y casos que deben pasar.
Cada prueba arma un repo git temporal y corre legal_check.py como lo hacen los hooks.
Los textos de secretos se arman por partes para que este archivo no se bloquee a si mismo.
"""
import atexit
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "legal_check.py")
_T = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), ".tmp_iso")
TMP_BASE = _T if os.path.isdir(_T) else None  # temporales de la prueba

PEM = "-----BEGIN " + "RSA PRIVATE KEY-----\nabc\n"
GHP = "ghp_" + "a" * 36
AWS = "AKIA" + "ABCDEFGHIJKLMNOP"


def sh(cwd, *a, inp=None):
    return subprocess.run(a, cwd=cwd, input=inp, capture_output=True, text=True)


class Repo:
    def __init__(self):
        self.dir = tempfile.mkdtemp(dir=TMP_BASE)
        atexit.register(shutil.rmtree, self.dir, True)  # en Windows .git tiene archivos de solo lectura: se ignora el error
        sh(self.dir, "git", "init", "-q")
        sh(self.dir, "git", "config", "user.email", "t@example.com")
        sh(self.dir, "git", "config", "user.name", "t")

    def add(self, path, data=b"x\n"):
        p = os.path.join(self.dir, path)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "wb") as f:
            f.write(data if isinstance(data, bytes) else data.encode())
        sh(self.dir, "git", "add", "-f", path)

    def check(self, mode):
        return sh(self.dir, sys.executable, SCRIPT, mode)

    def commit(self):
        sh(self.dir, "git", "commit", "-q", "-m", "t")
        return sh(self.dir, "git", "rev-parse", "HEAD").stdout.strip()


class LegalCheck(unittest.TestCase):
    def blocked(self, path, data=b"x\n", mode="--staged"):
        r = Repo()
        r.add(path, data)
        res = r.check(mode)
        self.assertEqual(res.returncode, 1, (path, res.stderr))
        self.assertIn(path, res.stderr)
        return res.stderr

    def ok(self, path, data=b"x\n"):
        r = Repo()
        r.add(path, data)
        res = r.check("--staged")
        self.assertEqual(res.returncode, 0, (path, res.stderr))

    def test_pasan(self):
        self.ok("aegis_os/cmd/aegisd/main.go", "package main\n")
        self.ok("remote_app/src/Main.java", "class A {}\n")
        self.ok("README.md", "# hola\n")
        self.ok("docs/PUBLICAR.md", "# x\n")
        self.ok("tools_ci/legal_check.py", "print(1)\n")
        self.ok("aegis_os/assets/AegisRemote.apk", b"PK\0\0" + b"a" * (6 * 1024 * 1024))
        self.ok("aegis_os/internal/arcade/neogeo.go", "package arcade\n")
        self.ok("aegis_os/internal/arcade/players_db.bin.gz", b"\x1f\x8b\0\0" + b"a" * 1024)
        self.blocked("aegis_os/internal/arcade/otro.bin.gz", b"\x1f\x8b\0\0" + b"a" * 1024)
        self.blocked("aegis_os/internal/arcade/players_db.bin.gz", b"\x1f\x8b\0\0" + b"a" * (6 * 1024 * 1024))

    def test_lista_blanca(self):
        for p in ("docs/handover/x.md", "docs/BIG_UPDATE_PLAN.md", "entrega/a.txt", "vm/a.bat",
                  "suelto.txt", "tools/a.txt", "recuperacion/a.txt", "archivo/a.txt",
                  "aegis_os/extras/a.txt", "remote_app/out/a.txt", "remote_app/build/a.txt"):
            self.blocked(p)

    def test_roms_y_bios(self):
        for p in ("aegis_os/a.zip", "aegis_os/a.7z", "aegis_os/a.bin", "aegis_os/a.iso", "aegis_os/a.nes",
                  "aegis_os/a.gba", "aegis_os/a.chd", "aegis_os/a.cso", "aegis_os/bios/a.txt",
                  "aegis_os/roms/a.txt", "aegis_os/arcade_samples/a.txt", "aegis_os/neogeo.zip",
                  "aegis_os/scph5501.bin", "aegis_os/gba_bios.bin", "aegis_os/syscard3.pce",
                  "aegis_os/assets/AegisRemote.apk.zip"):
            self.blocked(p)

    def test_md_binario_es_rom_y_md_texto_no(self):
        self.blocked("aegis_os/juego.md", b"SEGA\0\0\0\0")
        self.ok("aegis_os/nota.md", "texto\n")

    def test_caratulas(self):
        self.assertIn("caratulas", self.blocked("aegis_os/covers/a.png", b"\x89PNG\0"))
        self.blocked("aegis_os/boxart/a.png", b"\x89PNG\0")
        self.blocked("aegis_os/Named_Boxarts/a.png", b"\x89PNG\0")

    def test_secretos(self):
        self.assertIn("clave privada", self.blocked("aegis_os/a.txt", PEM))
        self.assertIn("GitHub", self.blocked("aegis_os/a.txt", "t=" + GHP + "\n"))
        self.assertIn("AWS", self.blocked("aegis_os/a.txt", AWS + "\n"))
        self.assertIn("contrasena", self.blocked("aegis_os/a.txt", "pass" + 'word = "hunter2hunter"\n'))
        self.assertIn("Wi-Fi", self.blocked("aegis_os/a.conf", 'ssid="x"\npsk="clavewifi123"\n'))
        for p in ("aegis_os/a.jks", "aegis_os/a.keystore", "aegis_os/a.p12", "aegis_os/a.pk8",
                  "aegis_os/.env", "aegis_os/prod.env", "keys/a.txt", "aegis_os/keys/a.txt"):
            self.blocked(p)

    def test_codigo_normal_no_es_secreto(self):
        self.ok("aegis_os/a.go", 'if cur.PSK != "" { }\ncur.PSK = strings.Trim(v, `"`)\npassword := read()\n')

    def test_archivo_grande(self):
        self.assertIn("grande", self.blocked("aegis_os/big.dat", b"a" * (6 * 1024 * 1024)))

    def test_terceros(self):
        self.blocked("tools/ventoy/Ventoy2Disk.exe", b"MZ\0")
        self.blocked("aegis_os/a.exe", b"MZ\0")

    def test_aegis_streaming_carpeta_de_terceros(self):
        # La carpeta renombrada (antes nuvio-tcl) trae codigo sin licencia clara: debe seguir bloqueada.
        nombres = ("aegis-streaming", "aegis_streaming", "aegis-tv", "aegis_tv")
        for n in nombres:
            self.blocked("aegis_os/extras/%s/app.py" % n, "print(1)\n")
        # Y por la lista de terceros, aunque la carpeta se mueva fuera de extras/.
        for n in nombres:
            self.assertIn("terceros", self.blocked("aegis_os/otro/%s/app.py" % n, "print(1)\n"))

    def test_borrar_no_bloquea(self):
        r = Repo()
        r.add("README.md")
        r.add("vm/a.bat")
        r.commit()
        sh(r.dir, "git", "rm", "-q", "--cached", "vm/a.bat")
        self.assertEqual(r.check("--staged").returncode, 0)

    def test_tree_e_historial(self):
        r = Repo()
        r.add("vm/a.bat")
        r.commit()
        self.assertEqual(r.check("--tree").returncode, 1)
        self.assertEqual(r.check("--history").returncode, 1)

    def test_push(self):
        r = Repo()
        r.add("README.md")
        base = r.commit()
        r.add("entrega/a.txt")
        head = r.commit()
        zero = "0" * 40
        line = "refs/heads/main %s refs/heads/main %s\n" % (head, base)
        res = sh(r.dir, sys.executable, SCRIPT, "--push", inp=line)
        self.assertEqual(res.returncode, 1, res.stderr)
        self.assertIn("entrega/a.txt", res.stderr)
        # el commit viejo, limpio, pasa
        line = "refs/heads/main %s refs/heads/main %s\n" % (base, zero)
        self.assertEqual(sh(r.dir, sys.executable, SCRIPT, "--push", inp=line).returncode, 0)

    def test_sin_opcion_de_salto(self):
        r = Repo()
        r.add("vm/a.bat")
        env = dict(os.environ, SKIP_LEGAL="1", NO_VERIFY="1", LEGAL_BYPASS="1")
        res = subprocess.run([sys.executable, SCRIPT, "--staged"], cwd=r.dir, env=env,
                             capture_output=True, text=True)
        self.assertEqual(res.returncode, 1)
        self.assertEqual(subprocess.run([sys.executable, SCRIPT, "--staged", "--force"], cwd=r.dir,
                                        capture_output=True, text=True).returncode, 2)


if __name__ == "__main__":
    unittest.main()
