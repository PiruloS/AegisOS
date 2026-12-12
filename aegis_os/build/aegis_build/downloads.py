"""SHA-256 fijo para lo que se baja sin firma: RetroArch.7z, yt-dlp y los .tcz (http://tinycorelinux.net).

build/downloads.lock.json:
  {"version": 1, "files": {"RetroArch.7z": {"url", "sha256"}, "yt-dlp": {"url", "version", "sha256"}},
   "tcz": {"<paquete>.tcz": "<sha256>"}}
Regenerar (tras revisar el cambio): python build/aegisctl.py build --update-downloads-lock

shortcut: los .tcz se fijan con confianza en el primer uso (el md5 de Tiny Core viene por el mismo http);
subir a un espejo https propio si hace falta confianza real.
"""

import json
import os

from .cores import sha256_file

LOCK_PATH = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "downloads.lock.json")


class DownloadsLockError(RuntimeError):
    pass


def load(path=LOCK_PATH):
    if not os.path.isfile(path):
        return {"version": 1, "files": {}, "tcz": {}}
    with open(path, "r", encoding="utf-8") as fh:
        data = json.load(fh)
    data.setdefault("files", {})
    data.setdefault("tcz", {})
    return data


def save(lock, path=LOCK_PATH):
    tmp = path + ".part"
    with open(tmp, "w", encoding="utf-8", newline="\n") as fh:
        json.dump(lock, fh, indent=2, sort_keys=True)
        fh.write("\n")
    os.replace(tmp, path)


def verify_file(lock, name, path, url=None, version=None, update=False):
    """Compara el SHA-256 de `path` con lock['files'][name]. Con update=True lo escribe en vez de fallar."""
    got = sha256_file(path)
    entry = lock["files"].get(name)
    if update:
        lock["files"][name] = {k: v for k, v in {"url": url, "version": version, "sha256": got}.items() if v}
        return got
    if not entry or "sha256" not in entry:
        raise DownloadsLockError(f"{name}: no esta en downloads.lock.json. Revisa el archivo y corre build --update-downloads-lock")
    if entry["sha256"] != got:
        raise DownloadsLockError(
            f"{name}: SHA-256 distinto (esperado {entry['sha256']}, obtenido {got}). "
            "Si el cambio es esperado, revisalo y corre build --update-downloads-lock."
        )
    return got


def verify_tcz(lock, tcz_dir, names, update=False):
    """Verifica cada <nombre>.tcz de tcz_dir. Devuelve la lista de problemas (vacia = bien)."""
    problems = []
    for n in names:
        key = n if n.endswith(".tcz") else n + ".tcz"
        p = os.path.join(tcz_dir, key)
        if not os.path.isfile(p):
            problems.append(f"{key}: falta el archivo")
            continue
        got = sha256_file(p)
        if update:
            lock["tcz"][key] = got
        elif key not in lock["tcz"]:
            problems.append(f"{key}: no esta en downloads.lock.json")
        elif lock["tcz"][key] != got:
            problems.append(f"{key}: SHA-256 distinto (esperado {lock['tcz'][key]}, obtenido {got})")
    return problems
