"""Saca de una ISO de AegisOS la carpeta para `aegisctl update-pack` (boot/ y aegis_tce/), leyendo Rock Ridge.

Uso: python build/iso_extract.py <iso> <carpeta_destino>      (necesita: pip install pycdlib)
"""
import os
import sys

import pycdlib


def walk(iso, rr, dest):
    os.makedirs(dest, exist_ok=True)
    for c in iso.list_children(rr_path=rr):
        name = c.file_identifier().decode()
        if name in (".", ".."):
            continue
        rr_name = c.rock_ridge.name().decode() if c.rock_ridge else name
        child_rr = rr.rstrip("/") + "/" + rr_name
        if c.is_dir():
            walk(iso, child_rr, os.path.join(dest, rr_name))
        else:
            with open(os.path.join(dest, rr_name), "wb") as fh:
                iso.get_file_from_iso_fp(fh, rr_path=child_rr)


def main():
    iso_path, dest = sys.argv[1], sys.argv[2]
    iso = pycdlib.PyCdlib()
    iso.open(iso_path)
    top = {}
    for c in iso.list_children(rr_path="/"):
        name = c.file_identifier().decode()
        if name in (".", ".."):
            continue
        top[c.rock_ridge.name().decode() if c.rock_ridge else name] = c.is_dir()
    for want in ("boot", "aegis_tce"):
        if want not in top:
            raise SystemExit(f"la ISO no tiene /{want} (tiene: {sorted(top)})")
        walk(iso, "/" + want, os.path.join(dest, want))
    iso.close()


if __name__ == "__main__":
    main()
