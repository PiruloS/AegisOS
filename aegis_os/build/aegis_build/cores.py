"""Nucleos libretro fijados por hash (cores.lock.json) y registro del build (build_info.json).

El buildbot publica los nucleos como `nightly/latest`: la URL no cambia pero el archivo si.
El manifiesto guarda nombre, URL y SHA256 del .so; el build lo verifica y falla si cambia.
Regenerar: `python build/aegisctl.py build --update-cores-lock` o `python build/aegisctl.py cores-lock`.

shortcut: se fija el hash, no la version (el buildbot no guarda versiones viejas);
si un hash cambia, hay que re-bajar y revisar a mano. Subir a un espejo propio si molesta.
"""

import datetime
import hashlib
import json
import os
import subprocess
import sys
import zipfile

LOCK_NAME = "cores.lock.json"
LOCK_PATH = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), LOCK_NAME)


class CoresLockError(RuntimeError):
    pass


def sha256_file(path, chunk=1 << 20):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for block in iter(lambda: fh.read(chunk), b""):
            h.update(block)
    return h.hexdigest()


def _sha256_zip_so(zip_path):
    """(sha256, size) del primer .so dentro de un .zip, sin extraerlo a disco."""
    with zipfile.ZipFile(zip_path) as zf:
        members = [m for m in zf.namelist() if m.endswith(".so")]
        if not members:
            raise CoresLockError(f"No hay .so dentro de {zip_path}")
        h = hashlib.sha256()
        size = 0
        with zf.open(members[0]) as fh:
            for block in iter(lambda: fh.read(1 << 20), b""):
                h.update(block)
                size += len(block)
    return h.hexdigest(), size


def find_core_hash(so_name, so_dirs=(), zip_dirs=()):
    """Busca el .so ya descargado: primero archivos .so, luego <nombre>.zip. Devuelve (sha256, size) o None."""
    for d in so_dirs:
        p = os.path.join(d, so_name)
        if os.path.isfile(p) and os.path.getsize(p) > 0:
            return sha256_file(p), os.path.getsize(p)
    for d in zip_dirs:
        p = os.path.join(d, so_name + ".zip")
        if os.path.isfile(p):
            return _sha256_zip_so(p)
    return None


def build_lock(cores_urls, so_dirs=(), zip_dirs=()):
    """Arma el manifiesto desde archivos locales. Falla si falta alguno: no baja nada."""
    cores, missing = {}, []
    for name, url in sorted(cores_urls.items()):
        found = find_core_hash(name, so_dirs, zip_dirs)
        if not found:
            missing.append(name)
            continue
        cores[name] = {"url": url, "sha256": found[0], "size": found[1]}
    if missing:
        raise CoresLockError("No hay archivo local para: " + ", ".join(missing) + ". Corre `build` una vez para bajarlos.")
    return {
        "version": 1,
        "generated": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "cores": cores,
    }


def write_lock(lock, path=LOCK_PATH):
    tmp = path + ".part"
    with open(tmp, "w", encoding="utf-8", newline="\n") as fh:
        json.dump(lock, fh, indent=2, sort_keys=True)
        fh.write("\n")
    os.replace(tmp, path)


def load_lock(path=LOCK_PATH):
    if not os.path.isfile(path):
        raise CoresLockError(
            f"Falta {path}. Crealo con: python build/aegisctl.py build --update-cores-lock "
            "(o `cores-lock` si los .so ya estan bajados)."
        )
    with open(path, "r", encoding="utf-8") as fh:
        data = json.load(fh)
    if not isinstance(data.get("cores"), dict):
        raise CoresLockError(f"{path} no tiene la clave 'cores'.")
    return data


FIX_CMD = "python build/aegisctl.py cores-lock"
FIX_CMD_BUILD = "python build/aegisctl.py build --update-cores-lock"


def _drift_message(problems):
    return (
        "Los nucleos no coinciden con " + LOCK_NAME + ":\n  " + "\n  ".join(problems)
        + "\nSi el cambio es esperado, revisalo y corre:\n  " + FIX_CMD
        + "\n(regenera el manifiesto desde los .so/.zip ya bajados) o bien:\n  " + FIX_CMD_BUILD
        + "\nPara seguir igual sin cambiar el manifiesto: agrega --allow-core-drift a `build`."
    )


def verify_cores(cores_urls, so_dir, lock=None, lock_path=LOCK_PATH, allow_drift=False):
    """Compara cada .so de so_dir con el manifiesto. Lanza CoresLockError con un mensaje por problema.

    Con allow_drift avisa por stderr y devuelve la lista de problemas en vez de fallar.
    """
    lock = lock or load_lock(lock_path)
    entries = lock["cores"]
    problems = []
    for name, url in sorted(cores_urls.items()):
        p = os.path.join(so_dir, name)
        entry = entries.get(name)
        if entry is None:
            problems.append(f"{name}: no esta en {LOCK_NAME}")
            continue
        if entry.get("url") != url:
            problems.append(f"{name}: la URL de CORES_URLS ({url}) no coincide con la del manifiesto ({entry.get('url')})")
        if not os.path.isfile(p):
            problems.append(f"{name}: falta el archivo {p}")
            continue
        got = sha256_file(p)
        if got != entry.get("sha256"):
            problems.append(f"{name}: SHA256 distinto (esperado {entry.get('sha256')}, obtenido {got})")
    if problems and not allow_drift:
        raise CoresLockError(_drift_message(problems))
    if problems:
        print("AVISO (--allow-core-drift): " + _drift_message(problems), file=sys.stderr)
    return problems


def preflight_cores(cores_urls, so_dirs=(), zip_dirs=(), lock=None, lock_path=LOCK_PATH, allow_drift=False):
    """Revisa ANTES de compilar los nucleos que ya estan en disco (.so o .zip); los que faltan se
    verifican tras bajarlos. Falla rapido (CoresLockError) o, con allow_drift, avisa. Devuelve los problemas."""
    lock = lock or load_lock(lock_path)
    entries = lock["cores"]
    problems = []
    for name, url in sorted(cores_urls.items()):
        entry = entries.get(name)
        if entry is None:
            problems.append(f"{name}: no esta en {LOCK_NAME}")
            continue
        if entry.get("url") != url:
            problems.append(f"{name}: la URL de CORES_URLS ({url}) no coincide con la del manifiesto ({entry.get('url')})")
        found = find_core_hash(name, so_dirs, zip_dirs)
        if found and found[0] != entry.get("sha256"):
            problems.append(f"{name}: SHA256 distinto (esperado {entry.get('sha256')}, obtenido {found[0]})")
    if problems and not allow_drift:
        raise CoresLockError(_drift_message(problems))
    if problems:
        print("AVISO (--allow-core-drift): " + _drift_message(problems), file=sys.stderr)
    return problems

def git_commit(cwd):
    """Commit corto si cwd esta en un repo git; None si no hay git o no es repo."""
    try:
        r = subprocess.run(["git", "rev-parse", "--short", "HEAD"], cwd=cwd, capture_output=True, text=True, timeout=10)
    except (OSError, subprocess.SubprocessError):
        return None
    return r.stdout.strip() if r.returncode == 0 and r.stdout.strip() else None


def _read_md5(path):
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as fh:
            parts = fh.read().split()
        return parts[0] if parts else None
    except OSError:
        return None


def write_build_info(out_dir, repo_dir, extra=None):
    """Escribe/actualiza <out>/build_info.json: commit, fecha, hash del initrd y md5 de cada .tcz.

    Si ya existe se mezcla: `pack` reescribe el initrd y actualiza su hash sin perder lo del `build`.
    """
    path = os.path.join(out_dir, "build_info.json")
    info = {}
    if os.path.isfile(path):
        try:
            with open(path, "r", encoding="utf-8") as fh:
                info = json.load(fh)
        except (OSError, ValueError):
            info = {}
    info["date"] = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    info["commit"] = git_commit(repo_dir)  # null: sin git o sin repo
    initrd = os.path.join(out_dir, "aegis_initrd.gz")
    if os.path.isfile(initrd):
        info["initrd_sha256"] = sha256_file(initrd)
    tcz_dir = os.path.join(out_dir, "tcz")
    if os.path.isdir(tcz_dir):
        info["tcz_md5"] = {
            f[: -len(".md5.txt")]: _read_md5(os.path.join(tcz_dir, f))
            for f in sorted(os.listdir(tcz_dir))
            if f.endswith(".tcz.md5.txt")
        }
    if os.path.isfile(LOCK_PATH):
        info["cores_lock_sha256"] = sha256_file(LOCK_PATH)
    info.update(extra or {})
    tmp = path + ".part"
    with open(tmp, "w", encoding="utf-8", newline="\n") as fh:
        json.dump(info, fh, indent=2, sort_keys=True)
        fh.write("\n")
    os.replace(tmp, path)
    return info
