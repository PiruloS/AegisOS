"""0.9.1: pone aegis_update/ (manifest.json + manifest.sig) dentro del arbol de una ISO de AegisOS.

La ISO ya trae lo que forma una version (kernel, initrd, .tcz, onboot.lst). Aqui solo se escribe el manifiesto
(SHA-256 de cada archivo, sin copiar nada) y se firma con la misma clave que los paquetes .tar. Lo usa
internal/update en el sistema (camino A: arrancar la ISO; camino B: elegir la .iso en el explorador).

Uso:  python updiso.py <arbol_iso> --version 0.9.1 [--keys-dir D:\\AegisOS\\keys] [--unsigned]
Sin --keys-dir usa la carpeta de claves por defecto. --unsigned deja la ISO sin firma (version de desarrollo).
"""

import argparse
import json
import os
import sys

import updpack


def manifest_only(tree, version):
    """Manifiesto de la version (mismas rutas y orden que un paquete). No copia archivos."""
    if not str(version).strip():
        raise RuntimeError("Falta la version")
    files = [
        {"path": rel, "sha256": updpack._sha256(path), "size": os.path.getsize(path)}
        for rel, path in updpack.collect(tree)
    ]
    return {"version": str(version).strip(), "files": files}


def add_update_dir(tree, version, keys_dir=None, sign=True):
    """Escribe <tree>/aegis_update/manifest.json y, si sign, manifest.sig. Devuelve el manifiesto."""
    m = manifest_only(tree, version)
    out = os.path.join(tree, "aegis_update")
    os.makedirs(out, exist_ok=True)
    sig = os.path.join(out, "manifest.sig")
    if os.path.exists(sig):
        os.remove(sig)  # una firma vieja no vale para el manifiesto nuevo
    with open(os.path.join(out, "manifest.json"), "w", encoding="utf-8", newline="\n") as fh:
        json.dump(m, fh, indent=2)
        fh.write("\n")
    if sign:
        import updsign

        updsign.sign(out, keys_dir or updsign.DEFAULT_KEYS)
    return m


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("tree")
    ap.add_argument("--version", required=True)
    ap.add_argument("--keys-dir")
    ap.add_argument("--unsigned", action="store_true")
    a = ap.parse_args(argv)
    m = add_update_dir(a.tree, a.version, a.keys_dir, sign=not a.unsigned)
    print(f"aegis_update/ listo: version {m['version']}, {len(m['files'])} archivos, {'sin firma' if a.unsigned else 'firmado'}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
