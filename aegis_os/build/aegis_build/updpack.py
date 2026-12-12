"""Paquete de actualizacion (Oleada 4b): carpeta AEGIS_UPDATE con manifest.json que lee internal/update.

Entrada: una carpeta con la forma de la ISO (boot/vmlinuz64, boot/aegis_initrd.gz, aegis_tce/optional/*.tcz*,
aegis_tce/onboot.lst). Salida: <out>/manifest.json + los archivos. El manifiesto lista TODOS los archivos de la
version; con --base (el manifest.json o slot.info de la version instalada) los .tcz que no cambian no se copian
(paquete delta): el sistema los enlaza desde la version activa.
"""

import hashlib
import json
import os
import shutil


def _sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        while True:
            blk = fh.read(1 << 20)
            if not blk:
                break
            h.update(blk)
    return h.hexdigest()


def collect(src):
    """[(ruta del manifiesto, ruta en disco)] de lo que forma una version."""
    items = []
    for rel in ("boot/vmlinuz64", "boot/aegis_initrd.gz"):
        p = os.path.join(src, *rel.split("/"))
        if not os.path.isfile(p) or os.path.getsize(p) == 0:
            raise RuntimeError(f"Falta {rel} en {src}")
        items.append((rel, p))
    tce = os.path.join(src, "aegis_tce")
    if not os.path.isdir(tce):
        tce = os.path.join(src, "tce")
    opt = os.path.join(tce, "optional")
    names = sorted(os.listdir(opt)) if os.path.isdir(opt) else []
    if not any(n.endswith(".tcz") for n in names):
        raise RuntimeError(f"No hay .tcz en {opt}")
    for n in names:
        if os.path.isfile(os.path.join(opt, n)):
            items.append((f"optional/{n}", os.path.join(opt, n)))
    onboot = os.path.join(tce, "onboot.lst")
    if os.path.isfile(onboot):
        items.append(("onboot.lst", onboot))
    return items


def make_package(src, out, version, base=None):
    """Crea el paquete en `out` (carpeta nueva o vacia). Devuelve el manifiesto (dict)."""
    if not str(version).strip():
        raise RuntimeError("Falta la version")
    if os.path.isdir(out) and os.listdir(out):
        raise RuntimeError(f"{out} no esta vacia")
    same = {}
    if base:
        with open(base, "r", encoding="utf-8") as fh:
            same = {f["path"]: f["sha256"].lower() for f in json.load(fh).get("files", [])}
    os.makedirs(out, exist_ok=True)
    files, copied = [], 0
    for rel, path in collect(src):
        sha = _sha256(path)
        files.append({"path": rel, "sha256": sha, "size": os.path.getsize(path)})
        if rel.startswith("optional/") and same.get(rel) == sha:
            continue  # delta: el sistema lo enlaza desde la version activa
        dst = os.path.join(out, *rel.split("/"))
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        shutil.copyfile(path, dst)
        copied += 1
    manifest = {"version": str(version).strip(), "files": files}
    with open(os.path.join(out, "manifest.json"), "w", encoding="utf-8", newline="\n") as fh:
        json.dump(manifest, fh, indent=2)
        fh.write("\n")
    manifest["_copied"] = copied
    return manifest