#!/usr/bin/env python3
"""Candado legal y de secretos para subir AegisOS a GitHub.

Modos (uno solo):
  --staged    lo preparado en el indice (pre-commit)
  --push      commits nuevos; lee de stdin las lineas que git da al pre-push
  --tree      todo lo versionado hoy (git ls-files); lo usa la CI
  --history   todos los commits de todas las ramas (solo informa)

Sale con 1 si algo no puede subirse. No lee variables de entorno ni opciones
para saltarse una regla: la unica forma de pasar es sacar lo prohibido.
"""
import os
import re
import subprocess
import sys

# ---- Lista blanca de rutas: lo unico que puede subirse -------------------------
ALLOWED_ROOT_FILES = {
    "readme.md", "license", "third_party.md", ".gitignore", ".gitattributes",
    "docs/publicar.md",
}
ALLOWED_PREFIXES = ("aegis_os/", "remote_app/", ".github/", ".githooks/", "tools_ci/")

# Excepcion explicita: el APK del control remoto (se instala en el celular).
APK_EXCEPTION = "aegis_os/assets/aegisremote.apk"

# Archivos grandes permitidos (ruta en minusculas).
BIG_FILE_WHITELIST = {APK_EXCEPTION}

# 0.9.1: datos propios que el programa embebe (go:embed; sin ellos el repositorio no compila). Nombres, indice y jugadores (libretro-database,
# CC BY-SA 4.0, atribucion en THIRD_PARTY.md); no hay ROMs ni BIOS. Sin este archivo el repositorio no compila.
EMBED_EXCEPTIONS = {
    "aegis_os/internal/arcade/players_db.bin.gz",
    "aegis_os/internal/arcade/arcade_names.tsv.gz",
    "aegis_os/internal/arcade/covers_index.json.gz",
}
BIG_LIMIT = 5 * 1024 * 1024

# ---- BIOS / ROMs ---------------------------------------------------------------
ROM_EXT = {
    ".zip", ".7z", ".rar", ".bin", ".rom", ".iso", ".img", ".chd", ".cue", ".nes",
    ".sfc", ".smc", ".gb", ".gbc", ".gba", ".md", ".gen", ".sms", ".gg", ".pce",
    ".n64", ".z64", ".nds", ".psx", ".pbp", ".cso",
}
# .md tambien es Markdown: solo cuenta como ROM si el contenido es binario.
ROM_DIRS = {"bios", "roms", "rom", "arcade_samples"}
ART_DIRS = {"covers", "boxart", "boxarts", "named_boxarts", "named_snaps",
            "named_titles", "thumbnails", "snaps", "screenshots_juegos"}
PERSONAL_DIRS = {"entrega", "recuperacion", "keys", "backup_pendrive", "archivo"}
IMAGE_EXT = {".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", ".tga", ".ico"}
SOURCE_EXT = {".go", ".md", ".py", ".json", ".txt", ".java", ".xml", ".cpp", ".hpp",
              ".lst", ".yml", ".yaml", ".sh", ".js", ".css", ".ps1", ".bat", ".mod",
              ".png", ".ttf", ".gitignore", ".kt", ".gradle", ".h", ".c"}
BIOS_NAME = re.compile(
    r"^(neogeo|scph\d*|gba_bios|syscard\d*|cd_bios\w*|bios\w*|sega_?cd\w*|saturn_bios|"
    r"sega_101|mpr-\d+|dc_boot|dc_flash|kick\d+\w*|panafz\w*|disksys|lynxboot|"
    r"5200|7800 ?bios|pgm|neocdz?|nds_bios|nds7|nds9|firmware\d*|psxonpsp\d*|ps1_rom|"
    r"carts|stv\d*|hiscore|decrypted_bios\w*)$",
    re.I,
)

# ---- Binarios de terceros sin licencia / salidas de build -------------------------
THIRD_PARTY_DIRS = {"ventoy", "aegis-streaming", "aegis_streaming", "aegis-tv", "aegis_tv", "goplustv"}
BINARY_EXT = {".exe", ".dll", ".so", ".dylib", ".tcz", ".gz", ".qcow2", ".vmdk", ".vdi",
              ".msi", ".dmg", ".tar", ".tgz", ".xz", ".dex", ".aab", ".o", ".a"}

# ---- Secretos -------------------------------------------------------------------
SECRET_EXT = {".jks", ".keystore", ".p12", ".pfx", ".pk8", ".pem", ".key", ".kdbx", ".ppk"}
SECRET_NAMES = {"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519", ".netrc", "credentials"}
SECRET_RES = [
    ("clave privada (BEGIN ... PRIVATE KEY)",
     re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY")),
    ("token de GitHub (ghp_/gho_/ghs_/github_pat_)",
     re.compile(r"\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}|\bgithub_pat_[A-Za-z0-9_]{20,}")),
    ("clave de AWS (AKIA/ASIA)", re.compile(r"\b(AKIA|ASIA)[0-9A-Z]{16}\b")),
    ("token de Slack (xox)", re.compile(r"\bxox[abprs]-[A-Za-z0-9-]{10,}")),
    ("contrasena escrita en texto",
     re.compile(r"(?i)\b(password|passwd|passphrase|secret|api_?key|token)\b[\"']?\s*:?=\s*[\"'][^\"'\s$%{}<>]{6,}[\"']")),
    ("clave de Wi-Fi (psk=)",
     re.compile(r"(?im)\bpsk\s*=\s*(\"[^\"\s$%{]{8,}\"|[A-Za-z0-9!@#^&*_.\-]{8,}\s*$)")),
]
TEXT_SCAN_MAX = 4 * 1024 * 1024


def git(*args, inp=None):
    r = subprocess.run(["git", *args], input=inp, capture_output=True)
    if r.returncode != 0:
        raise RuntimeError("git %s: %s" % (" ".join(args), r.stderr.decode("utf-8", "replace").strip()))
    return r.stdout


def parse_raw(out):
    """Salida -z de 'git diff-tree/diff --raw': devuelve [(ruta, blob)]."""
    parts = out.split(b"\0")
    res, i = [], 0
    while i + 1 < len(parts):
        meta = parts[i]
        if not meta.startswith(b":"):
            i += 1
            continue
        f = meta[1:].split(b" ")
        status = f[4][:1]
        path = parts[i + 1].decode("utf-8", "replace")
        i += 2
        if status in (b"R", b"C"):  # trae dos rutas; vale la nueva
            path = parts[i].decode("utf-8", "replace")
            i += 1
        if status == b"D" or f[1] == b"160000":
            continue
        res.append((path, f[3].decode()))
    return res


def entries_staged():
    return parse_raw(git("diff", "--cached", "--raw", "-z", "--no-renames", "--diff-filter=ACMRT"))


def entries_commit(commit):
    return parse_raw(git("diff-tree", "--root", "-r", "--raw", "-z", "--no-renames",
                         "--no-commit-id", "--diff-filter=ACMRT", commit))


def entries_tree():
    out = git("ls-files", "-s", "-z")
    res = []
    for rec in out.split(b"\0"):
        if not rec:
            continue
        meta, path = rec.split(b"\t", 1)
        mode, sha, _ = meta.split(b" ")
        if mode != b"160000":
            res.append((path.decode("utf-8", "replace"), sha.decode()))
    return res


def commits_for_push(stdin_text):
    zero = "0" * 40
    commits = []
    for line in stdin_text.splitlines():
        f = line.split()
        if len(f) < 4 or f[1] == zero:
            continue
        local, remote = f[1], f[3]
        try:
            tip = git("rev-parse", local + "^{commit}").decode().strip()
        except RuntimeError:
            continue
        if remote == zero:
            rng = [tip, "--not", "--remotes"]
        else:
            rng = [remote + ".." + tip]
        try:
            out = git("rev-list", *rng)
        except RuntimeError:
            out = git("rev-list", tip, "--not", "--remotes")
        commits += out.decode().split()
    return list(dict.fromkeys(commits))


_blob_cache = {}


def blob_info(sha):
    if sha not in _blob_cache:
        size = int(git("cat-file", "-s", sha).decode())
        data = git("cat-file", "blob", sha) if size <= TEXT_SCAN_MAX else b""
        _blob_cache[sha] = (size, data)
    return _blob_cache[sha]


def whitelisted(low):
    if low in ALLOWED_ROOT_FILES:
        return True
    return low.startswith(ALLOWED_PREFIXES)


def check_path(path, sha):
    """Devuelve la lista de motivos (texto en espanol) por los que el archivo no puede subirse."""
    low = path.replace("\\", "/").lower()
    while low.startswith("./"):
        low = low[2:]
    segs = low.split("/")
    name = segs[-1]
    stem, ext = os.path.splitext(name)
    dirs = set(segs[:-1])
    size, data = blob_info(sha)
    is_binary = b"\0" in data[:8192]
    why = []

    if ".." in segs:
        why.append("ruta con '..'")
    if low == APK_EXCEPTION:
        return why  # el APK (pasa BIOS/ROM/tamano/lista blanca)
    if low in EMBED_EXCEPTIONS:
        return why + ([] if size <= BIG_LIMIT else ["archivo grande (limite 5 MB)"])

    if not whitelisted(low):
        why.append("ruta fuera de la lista blanca (solo se sube aegis_os/, remote_app/, .github/, "
                   ".githooks/, tools_ci/, README.md, LICENSE, THIRD_PARTY.md, .gitignore, "
                   ".gitattributes y docs/PUBLICAR.md)")
    if low.startswith("remote_app/") and (dirs & {"out", "build", ".gradle", ".idea"}):
        why.append("salida de build de remote_app (out/, build/)")
    if low.startswith("aegis_os/"):
        if segs[1:2] == ["extras"]:
            why.append("aegis_os/extras/ no se sube (terceros / personal)")
        if any(s in ("out", "dist", "staging", "downloads", "phase0") or s.endswith("_out") for s in segs[1:-1]):
            why.append("salida de build dentro de aegis_os")

    if ext in ROM_EXT and (ext != ".md" or is_binary):
        why.append("BIOS o ROM (extension %s): no se puede redistribuir" % ext)
    if dirs & ROM_DIRS:
        why.append("carpeta de BIOS/ROMs (bios/, roms/, arcade_samples/)")
    if "arcade_samples" in name:
        why.append("muestras de arcade (arcade_samples)")
    if ext not in SOURCE_EXT and BIOS_NAME.match(stem):
        why.append("nombre conocido de BIOS (%s)" % name)
    if dirs & ART_DIRS or (ext in IMAGE_EXT and re.search(r"(boxart|named_snaps|named_titles)", low)):
        why.append("caratulas/imagenes de juegos (covers/, boxart/, thumbnails): son de terceros")
    if dirs & PERSONAL_DIRS:
        why.append("carpeta personal (entrega/, recuperacion/, keys/, backup_pendrive/, archivo/)")
    if dirs & THIRD_PARTY_DIRS or low.startswith("tools/"):
        why.append("binarios de terceros sin licencia (tools/, ventoy y similares)")
    if ext in BINARY_EXT:
        why.append("binario o salida de build (%s)" % ext)

    if ext in SECRET_EXT or name in SECRET_NAMES or name == ".env" or name.startswith(".env.") or ext == ".env":
        why.append("archivo de claves o secretos (%s)" % name)
    if "keys" in dirs or low.startswith("keys/"):
        why.append("carpeta keys/ (claves de firma)")

    if size > BIG_LIMIT and low not in BIG_FILE_WHITELIST:
        why.append("archivo grande (%.1f MB, limite 5 MB)" % (size / 1048576))

    if data and not is_binary:
        text = data.decode("utf-8", "replace")
        for label, rx in SECRET_RES:
            # shortcut: los *_test.go pueden traer claves de mentira; solo se perdonan las
            # asignaciones de texto (nunca claves privadas ni tokens). Revisar a mano si crece.
            if name.endswith("_test.go") and label.startswith(("contrasena", "clave de Wi-Fi")):
                continue
            m = rx.search(text)
            if m:
                line = text.count("\n", 0, m.start()) + 1
                why.append("secreto: %s (linea %d)" % (label, line))
    return why


def run(entries_by_source):
    """entries_by_source: [(origen, [(ruta, blob)])]. Devuelve lista de (origen, ruta, motivos)."""
    bad, seen = [], set()
    for origin, entries in entries_by_source:
        for path, sha in entries:
            if (path, sha) in seen:
                continue
            seen.add((path, sha))
            why = check_path(path, sha)
            if why:
                bad.append((origin, path, why))
    return bad


def report(bad, title):
    out = sys.stderr
    out.write("\n=== CANDADO LEGAL: BLOQUEADO (%s) ===\n" % title)
    for origin, path, why in bad:
        out.write("\n  Archivo: %s%s\n" % (path, "  [%s]" % origin if origin else ""))
        for w in why:
            out.write("    - %s\n" % w)
    out.write("\nQue hacer: saca esos archivos de lo que subes (git rm --cached <ruta> o git reset <ruta>)\n"
              "y, si es un archivo local, agregalo a .gitignore. Guia: docs/PUBLICAR.md\n")
    out.flush()


def main(argv):
    modes = [a for a in argv if a in ("--staged", "--push", "--tree", "--history")]
    if len(modes) != 1 or len(argv) != 1:
        sys.stderr.write("Uso: legal_check.py --staged | --push | --tree | --history\n")
        return 2
    mode = modes[0]
    try:
        if mode == "--staged":
            bad = run([("", entries_staged())])
        elif mode == "--tree":
            bad = run([("", entries_tree())])
        elif mode == "--push":
            commits = commits_for_push(sys.stdin.read())
            bad = run([(c[:8], entries_commit(c)) for c in commits])
        else:
            commits = git("log", "--all", "--format=%H").decode().split()
            bad = run([(c[:8], entries_commit(c)) for c in commits])
    except RuntimeError as e:
        sys.stderr.write("CANDADO LEGAL: no pude revisar (%s). Se bloquea por seguridad.\n" % e)
        return 1
    if bad:
        report(bad, {"--staged": "pre-commit", "--push": "pre-push",
                     "--tree": "todo el arbol", "--history": "historial"}[mode])
        return 1
    sys.stderr.write("Candado legal: OK (%s)\n" % mode.lstrip("-"))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
