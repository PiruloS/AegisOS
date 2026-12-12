"""Firma de paquetes de actualizacion (Oleada 7 D): ed25519 sobre manifest.json.

Uso (en el PC, nunca en el equipo de la TV):
  python updsign.py keygen [--keys-dir D:\\AegisOS\\keys]     crea el par de claves (no pisa uno existente)
  python updsign.py sign   <carpeta o manifest.json> [--keys-dir ...]   escribe manifest.sig junto al manifiesto
  python updsign.py verify <carpeta o manifest.json> [--keys-dir ...]   comprueba manifest.sig con la clave publica
  python updsign.py pack   <carpeta> -o <salida.tar> [--keys-dir ...]   firma (si falta) y crea el .tar del Release

La clave privada (private.key) queda en la carpeta de claves, FUERA de git (/keys/ en .gitignore).
La publica (public.key, 64 letras hex) se copia a internal/updatenet/pubkey.go (constante PublicKeyHex).
manifest.sig = base64 de la firma de 64 bytes sobre los bytes exactos de manifest.json.
"""

import argparse
import base64
import os
import sys
import tarfile

DEFAULT_KEYS = r"D:\AegisOS\keys"


def _crypto():
    try:
        from cryptography.hazmat.primitives import serialization
        from cryptography.hazmat.primitives.asymmetric import ed25519
    except ImportError:
        sys.exit("Falta el modulo 'cryptography' (pip install cryptography).")
    return serialization, ed25519


def _paths(keys_dir):
    return os.path.join(keys_dir, "private.key"), os.path.join(keys_dir, "public.key")


def keygen(keys_dir):
    ser, ed = _crypto()
    priv_p, pub_p = _paths(keys_dir)
    if os.path.exists(priv_p):
        raise RuntimeError(f"Ya existe {priv_p}; no se pisa (borrarla invalida todas las firmas).")
    os.makedirs(keys_dir, exist_ok=True)
    key = ed.Ed25519PrivateKey.generate()
    seed = key.private_bytes(ser.Encoding.Raw, ser.PrivateFormat.Raw, ser.NoEncryption())
    pub = key.public_key().public_bytes(ser.Encoding.Raw, ser.PublicFormat.Raw)
    with open(priv_p, "w", encoding="ascii") as fh:
        fh.write(base64.b64encode(seed).decode() + "\n")
    try:
        os.chmod(priv_p, 0o600)
    except OSError:
        pass
    with open(pub_p, "w", encoding="ascii") as fh:
        fh.write(pub.hex() + "\n")
    return pub.hex()


def _load_private(keys_dir):
    _, ed = _crypto()
    with open(_paths(keys_dir)[0], "r", encoding="ascii") as fh:
        return ed.Ed25519PrivateKey.from_private_bytes(base64.b64decode(fh.read().strip()))


def _manifest_path(p):
    return os.path.join(p, "manifest.json") if os.path.isdir(p) else p


def sign(target, keys_dir):
    mp = _manifest_path(target)
    with open(mp, "rb") as fh:
        data = fh.read()
    sig = _load_private(keys_dir).sign(data)
    out = os.path.join(os.path.dirname(os.path.abspath(mp)), "manifest.sig")
    with open(out, "w", encoding="ascii") as fh:
        fh.write(base64.b64encode(sig).decode() + "\n")
    return out


def verify(target, keys_dir):
    _, ed = _crypto()
    from cryptography.exceptions import InvalidSignature

    mp = _manifest_path(target)
    sp = os.path.join(os.path.dirname(os.path.abspath(mp)), "manifest.sig")
    with open(_paths(keys_dir)[1], "r", encoding="ascii") as fh:
        pub = ed.Ed25519PublicKey.from_public_bytes(bytes.fromhex(fh.read().strip()))
    with open(sp, "r", encoding="ascii") as fh:
        sig = base64.b64decode(fh.read().strip())
    with open(mp, "rb") as fh:
        data = fh.read()
    try:
        pub.verify(sig, data)
        return True
    except InvalidSignature:
        return False


def pack(folder, out, keys_dir):
    if not os.path.isfile(os.path.join(folder, "manifest.json")):
        raise RuntimeError("La carpeta no tiene manifest.json (usa updpack.py primero).")
    sign(folder, keys_dir)  # siempre firma de nuevo: la firma debe coincidir con el manifiesto actual
    with tarfile.open(out, "w") as tf:
        for name in ("manifest.json", "manifest.sig"):
            tf.add(os.path.join(folder, name), arcname=name)
        for root, _, files in os.walk(folder):
            for f in sorted(files):
                full = os.path.join(root, f)
                rel = os.path.relpath(full, folder).replace(os.sep, "/")
                if rel not in ("manifest.json", "manifest.sig"):
                    tf.add(full, arcname=rel)
    return out


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("cmd", choices=["keygen", "sign", "verify", "pack"])
    ap.add_argument("target", nargs="?")
    ap.add_argument("--keys-dir", default=DEFAULT_KEYS)
    ap.add_argument("-o", "--out")
    a = ap.parse_args(argv)
    if a.cmd == "keygen":
        print("Clave publica (PublicKeyHex):", keygen(a.keys_dir))
        return 0
    if not a.target:
        ap.error("falta la carpeta o manifest.json")
    if a.cmd == "sign":
        print("Firma escrita:", sign(a.target, a.keys_dir))
    elif a.cmd == "verify":
        ok = verify(a.target, a.keys_dir)
        print("firma valida" if ok else "FIRMA MALA")
        return 0 if ok else 1
    else:
        if not a.out:
            ap.error("pack necesita -o salida.tar")
        print("Paquete:", pack(a.target, a.out, a.keys_dir))
    return 0


if __name__ == "__main__":
    sys.exit(main())
