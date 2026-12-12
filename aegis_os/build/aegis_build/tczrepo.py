"""Resolvedor y descargador de extensiones TCZ para Tiny Core 15 x86_64."""

import hashlib
import os
import shutil
import time
import urllib.request

TCZ_BASE_URL = "http://tinycorelinux.net/15.x/x86_64/tcz/"
DEFAULT_KERNEL = "6.6.8-tinycore64"


def normalize_pkg_name(name, kernel_ver=DEFAULT_KERNEL):
    pkg = name.strip()
    if pkg.endswith(".tcz"):
        pkg = pkg[:-4]
    return pkg.replace("-KERNEL", "-" + kernel_ver)


def load_profile(path):
    pkgs = []
    with open(path, "r", encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if line and not line.startswith("#"):
                pkgs.append(line)
    return pkgs


def md5_file(path):
    h = hashlib.md5()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            h.update(chunk)
    return h.hexdigest().lower()


def _http_get_text(url):
    with urllib.request.urlopen(url, timeout=20) as resp:
        return resp.read().decode("utf-8", "replace")


def fetch(url, dst, tries=3, timeout=60, expected_md5=None, headers=None, sleep=time.sleep):
    """Descarga url a dst con reintentos (espera 2 s, 4 s...), .part siempre limpio y md5 opcional.

    Si todos los intentos fallan lanza el ultimo error. dst solo existe si la descarga fue completa y valida.
    """
    tmp = dst + ".part"
    last = None
    for attempt in range(1, max(1, tries) + 1):
        try:
            req = urllib.request.Request(url, headers=headers or {})
            with urllib.request.urlopen(req, timeout=timeout) as resp, open(tmp, "wb") as out:
                total = resp.headers.get("Content-Length")
                got = 0
                while True:
                    chunk = resp.read(131072)
                    if not chunk:
                        break
                    out.write(chunk)
                    got += len(chunk)
            if total and total.isdigit() and got != int(total):
                raise IOError(f"descarga incompleta ({got} de {total} bytes)")
            if expected_md5 and md5_file(tmp) != expected_md5.lower():
                raise ValueError(f"MD5 invalido para {os.path.basename(dst)}")
            os.replace(tmp, dst)
            return dst
        except Exception as exc:
            last = exc
            if attempt < tries:
                sleep(2 * attempt)
        finally:
            if os.path.exists(tmp):
                try:
                    os.remove(tmp)
                except OSError:
                    pass
    raise last


def _http_download(url, dst, expected_md5=None):
    fetch(url, dst, expected_md5=expected_md5)


def resolve_tree(roots, cache_dir, kernel_ver=DEFAULT_KERNEL, fetch_fn=None, extra_cache=None):
    """Resuelve el arbol topologico de dependencias .tcz.dep."""
    fetch_fn = fetch_fn or _http_get_text
    ordered = []
    seen = set()

    def read_dep(pkg):
        dep_dst = os.path.join(cache_dir, pkg + ".tcz.dep")
        if os.path.isfile(dep_dst):
            with open(dep_dst, "r", encoding="utf-8", errors="replace") as fh:
                return fh.read()
        if extra_cache:
            alt = os.path.join(extra_cache, pkg + ".tcz.dep")
            if os.path.isfile(alt):
                os.makedirs(cache_dir, exist_ok=True)
                shutil.copy2(alt, dep_dst)
                with open(dep_dst, "r", encoding="utf-8", errors="replace") as fh:
                    return fh.read()
        try:
            txt = fetch_fn(TCZ_BASE_URL + pkg + ".tcz.dep")
        except Exception:
            txt = ""
        if txt:
            os.makedirs(cache_dir, exist_ok=True)
            with open(dep_dst, "w", encoding="utf-8", newline="\n") as fh:
                fh.write(txt)
        return txt

    def visit(raw):
        pkg = normalize_pkg_name(raw, kernel_ver=kernel_ver)
        if not pkg or pkg in seen:
            return
        seen.add(pkg)
        for line in read_dep(pkg).splitlines():
            line = line.strip()
            if line and not line.startswith("#"):
                visit(line)
        ordered.append(pkg)

    for r in roots:
        visit(r)
    return ordered


def sync_packages(roots, cache_dir, kernel_ver=DEFAULT_KERNEL, extra_cache=None):
    """Descarga o reutiliza de extra_cache los paquetes .tcz y valida sus MD5."""
    os.makedirs(cache_dir, exist_ok=True)
    ordered = resolve_tree(roots, cache_dir, kernel_ver=kernel_ver, extra_cache=extra_cache)
    copied = 0
    downloaded = 0

    for pkg in ordered:
        md5_dst = os.path.join(cache_dir, pkg + ".tcz.md5.txt")
        if not os.path.isfile(md5_dst):
            if extra_cache and os.path.isfile(os.path.join(extra_cache, pkg + ".tcz.md5.txt")):
                shutil.copy2(os.path.join(extra_cache, pkg + ".tcz.md5.txt"), md5_dst)
            else:
                txt = _http_get_text(TCZ_BASE_URL + pkg + ".tcz.md5.txt")
                with open(md5_dst, "w", encoding="utf-8", newline="\n") as fh:
                    fh.write(txt)
        with open(md5_dst, "r", encoding="utf-8") as fh:
            expected = fh.read().strip().split()[0].lower()

        tcz_dst = os.path.join(cache_dir, pkg + ".tcz")
        if os.path.isfile(tcz_dst) and md5_file(tcz_dst) == expected:
            continue
        if extra_cache:
            alt_tcz = os.path.join(extra_cache, pkg + ".tcz")
            if os.path.isfile(alt_tcz) and md5_file(alt_tcz) == expected:
                shutil.copy2(alt_tcz, tcz_dst)
                copied += 1
                continue
        _http_download(TCZ_BASE_URL + pkg + ".tcz", tcz_dst, expected_md5=expected)
        downloaded += 1

    return ordered, copied, downloaded
