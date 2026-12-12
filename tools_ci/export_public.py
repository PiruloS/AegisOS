#!/usr/bin/env python3
"""Exporta a la copia de publicacion SOLO la lista blanca de docs/PUBLICAR.md.

Uso:  python tools_ci/export_public.py [--dry-run] [--src <origen>] [--dest <copia_publica>]

- Copia solo archivos que git ve (versionados o nuevos no ignorados), asi no pasan
  salidas de build, .pyc ni copias sueltas.
- No toca <dest>\\.git ni <dest>\\LICENSE (la licencia final vive en el destino).
- Borra en el destino lo que ya no existe en el origen.
- Al final prepara el indice del destino (git add -A, sin commit) y corre
  legal_check --tree dentro del destino. Falla (codigo 1) si no da OK.
- --dry-run: solo lista lo que haria. No escribe nada.
"""
import argparse
import os
import shutil
import subprocess
import sys

ROOT_FILES = {"README.md", "THIRD_PARTY.md", ".gitignore", ".gitattributes", "docs/PUBLICAR.md"}
PREFIXES = ("aegis_os/", "remote_app/", ".github/", ".githooks/", "tools_ci/")
KEEP_IN_DEST = {"LICENSE"}  # y la carpeta .git
APK = "aegis_os/assets/AegisRemote.apk"


def allowed(rel):
    segs = rel.split("/")
    if "__pycache__" in segs or rel.endswith(".pyc"):
        return False
    if rel in ROOT_FILES:
        return True
    if not rel.startswith(PREFIXES):
        return False
    if rel.startswith("aegis_os/"):
        if segs[1] == "extras":
            return False
        if any(s in ("out", "dist", "staging", "downloads", "phase0") or s.endswith("_out")
               for s in segs[1:-1]):
            return False
    if rel.startswith("remote_app/") and set(segs[1:-1]) & {"out", "build", ".gradle", ".idea"}:
        return False
    return True


def source_files(src):
    out = subprocess.run(["git", "-C", src, "ls-files", "-z", "-c", "-o", "--exclude-standard"],
                         capture_output=True, check=True).stdout
    files = set()
    for p in out.split(b"\0"):
        if not p:
            continue
        rel = p.decode("utf-8")
        if allowed(rel) and os.path.isfile(os.path.join(src, rel)):
            files.add(rel)
    return files


def dest_files(dest):
    res = set()
    for base, dirs, names in os.walk(dest):
        if os.path.abspath(base) == os.path.abspath(dest):
            dirs[:] = [d for d in dirs if d != ".git"]
        for n in names:
            rel = os.path.relpath(os.path.join(base, n), dest).replace("\\", "/")
            if rel not in KEEP_IN_DEST:
                res.add(rel)
    return res


def same(a, b):
    return os.path.getsize(a) == os.path.getsize(b) and open(a, "rb").read() == open(b, "rb").read()


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    ap = argparse.ArgumentParser()
    ap.add_argument("--dry-run", action="store_true")
    ap.add_argument("--src", default=os.path.dirname(here))
    ap.add_argument("--dest", default=os.path.join(os.path.dirname(os.path.dirname(here)), "AegisOS_pub"))
    a = ap.parse_args()
    src, dest = os.path.abspath(a.src), os.path.abspath(a.dest)
    if not os.path.isdir(os.path.join(dest, ".git")):
        print("ERROR: %s no es un clon git." % dest)
        return 1
    if src == dest:
        print("ERROR: origen y destino son iguales.")
        return 1

    want = source_files(src)
    if APK not in want:
        print("ERROR: falta %s en el origen." % APK)
        return 1
    have = dest_files(dest)
    add = sorted(f for f in want if f not in have)
    upd = sorted(f for f in want & have if not same(os.path.join(src, f), os.path.join(dest, f)))
    rm = sorted(have - want)
    print("Nuevos: %d  Cambiados: %d  Borrados: %d  Sin cambio: %d"
          % (len(add), len(upd), len(rm), len(want) - len(add) - len(upd)))
    if a.dry_run:
        for tag, lst in (("+", add), ("~", upd), ("-", rm)):
            for f in lst:
                print(tag, f)
        print("--dry-run: no se escribio nada.")
        return 0

    for f in add + upd:
        d = os.path.join(dest, f)
        os.makedirs(os.path.dirname(d), exist_ok=True)
        shutil.copy2(os.path.join(src, f), d)
    for f in rm:
        os.remove(os.path.join(dest, f))
    for base, dirs, names in os.walk(dest, topdown=False):  # carpetas vacias
        if ".git" in os.path.relpath(base, dest).split(os.sep):
            continue
        if base != dest and not os.listdir(base):
            os.rmdir(base)

    # legal_check --tree mira lo que git conoce: se prepara el indice (sin commit).
    subprocess.run(["git", "-C", dest, "add", "-A"], check=True)
    r = subprocess.run([sys.executable, os.path.join(dest, "tools_ci", "legal_check.py"), "--tree"],
                       cwd=dest)
    if r.returncode != 0:
        print("FALLA: el candado legal no dio OK. No publiques.")
        return 1
    print("Listo: exportado y candado OK. Sin commit ni push (hazlos a mano).")
    return 0


if __name__ == "__main__":
    sys.exit(main())
