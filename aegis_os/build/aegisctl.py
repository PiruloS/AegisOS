"""CLI principal para compilar, empaquetar .tcz y ejecutar Aegis Linux en QEMU."""

import argparse
import base64
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tarfile
import threading
import time
import urllib.request
import uuid
import zipfile

ROOT_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(1, os.path.join(os.path.dirname(os.path.abspath(__file__)), "aegis_build"))  # updiso importa updpack/updsign sueltos

import updiso
from aegis_build import cores, cpio, downloads, e2e, e2e_w7, qemu, smoke, tczrepo, updpack, vmtest

DEFAULT_OUT = os.path.join(qemu.VM_DIR, "aegis_build_out")
DEFAULT_EXTRA_TCZ = os.path.join(qemu.VM_DIR, "phase0", "tcz")
PHASE0_DOWNLOADS = os.path.join(qemu.VM_DIR, "phase0", "downloads")
PHASE0_STAGING = os.path.join(qemu.VM_DIR, "phase0", "staging")

RETROARCH_URL = "https://buildbot.libretro.com/stable/1.19.1/linux/x86_64/RetroArch.7z"
YTDLP_VERSION = "2026.12.06"  # fijo: el SHA-256 va en downloads.lock.json
YTDLP_URL = f"https://github.com/yt-dlp/yt-dlp/releases/download/{YTDLP_VERSION}/yt-dlp_linux"
CORES_URLS = {
    "mame2003_plus_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/mame2003_plus_libretro.so.zip",
    "fbneo_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/fbneo_libretro.so.zip",
    "snes9x_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/snes9x_libretro.so.zip",
    "fceumm_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/fceumm_libretro.so.zip",
    "genesis_plus_gx_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/genesis_plus_gx_libretro.so.zip",
    "mednafen_pce_fast_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/mednafen_pce_fast_libretro.so.zip",
    "stella_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/stella_libretro.so.zip",
    "mgba_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/mgba_libretro.so.zip",
    "gambatte_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/gambatte_libretro.so.zip",
    "pcsx_rearmed_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/pcsx_rearmed_libretro.so.zip",
    "mupen64plus_next_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/mupen64plus_next_libretro.so.zip",
    "ppsspp_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/ppsspp_libretro.so.zip",
    "flycast_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/flycast_libretro.so.zip",
    "picodrive_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/picodrive_libretro.so.zip",
    "atari800_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/atari800_libretro.so.zip",
    "prosystem_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/prosystem_libretro.so.zip",
    "handy_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/handy_libretro.so.zip",
    "mednafen_ngp_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/mednafen_ngp_libretro.so.zip",
    "mednafen_wswan_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/mednafen_wswan_libretro.so.zip",
    "mednafen_vb_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/mednafen_vb_libretro.so.zip",
    "bluemsx_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/bluemsx_libretro.so.zip",
    "freeintv_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/freeintv_libretro.so.zip",
    "vecx_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/vecx_libretro.so.zip",
    # Saturn: .so de ~2 MB (zip), pero el nucleo es pesado en CPU y pide BIOS (sega_101.bin / mpr-17933.bin).
    "mednafen_saturn_libretro.so": "https://buildbot.libretro.com/nightly/linux/x86_64/latest/mednafen_saturn_libretro.so.zip",
}


def retry_win32(fn, *a, tries=10, pause=3.0, sleep=time.sleep):
    """Reintenta fn(*a) si Windows deja el archivo bloqueado (WinError 32/5: antivirus o indexador)."""
    for n in range(1, tries + 1):
        try:
            return fn(*a)
        except PermissionError as exc:
            if n == tries or getattr(exc, "winerror", None) not in (32, 5, 33):
                raise
            print(f"Archivo en uso ({exc}); reintento {n}/{tries - 1} en {pause:.0f} s...", flush=True)
            sleep(pause)


def _copy_tree(src, dst):
    if os.path.exists(dst):
        shutil.rmtree(dst)
    shutil.copytree(src, dst)


def _download_file(url, dst):
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    tczrepo.fetch(url, dst, tries=3, timeout=180, headers={"User-Agent": "AegisOS-Builder/1.0"})


def _cores_lock_dirs(out_dir):
    """Donde buscar .so ya bajados (sin red): staging y zips de esta salida, y de phase0."""
    so_dirs = [os.path.join(out_dir, "staging", "cores"), PHASE0_STAGING]
    zip_dirs = [os.path.join(out_dir, "downloads"), PHASE0_DOWNLOADS]
    return so_dirs, zip_dirs


def _cores_marker():
    """Nombre del marcador de retroarch.tcz: cambia si cambia la lista de nucleos o algun hash, y fuerza el reempaque."""
    import hashlib
    h = hashlib.sha1()
    try:
        entries = cores.load_lock()["cores"]
    except (cores.CoresLockError, OSError, ValueError):
        entries = {}
    for name in sorted(CORES_URLS):
        h.update(f"{name}:{entries.get(name, {}).get('sha256', '')};".encode())
    return f"cores-{len(CORES_URLS)}-{h.hexdigest()[:8]}"


def write_ui_src_list(src_dir):
    """Escribe FILES.txt con los .cpp/.hpp/.h de ui/src (un nombre por linea) para que pack los baje todos."""
    names = sorted(n for n in os.listdir(src_dir) if n.endswith((".cpp", ".hpp", ".h")) and " " not in n)
    with open(os.path.join(src_dir, "FILES.txt"), "w", encoding="utf-8", newline="\n") as fh:
        fh.write("\n".join(names) + "\n")
    return names


def pack_guest_script(publish=False):
    return PACK_GUEST_SCRIPT.replace("__PUBLISH__", "1" if publish else "0").replace("__CORES__", " ".join(CORES_URLS)).replace("__CORES_MARK__", "retroarch." + _cores_marker())


def _stage_retroarch_and_cores(out_dir, stage_dir, update_lock=False, allow_drift=False, dl_lock=None, update_dl=False):
    dl_dir = os.path.join(out_dir, "downloads")
    os.makedirs(dl_dir, exist_ok=True)

    # RetroArch.7z
    ra_stage = os.path.join(stage_dir, "RetroArch.7z")
    ra_src = os.path.join(PHASE0_DOWNLOADS, "RetroArch.7z")
    if not os.path.isfile(ra_src):
        ra_src = os.path.join(dl_dir, "RetroArch.7z")
        if not os.path.isfile(ra_src):
            print("Downloading RetroArch 1.19.1 AppImage archive...")
            _download_file(RETROARCH_URL, ra_src)
    downloads.verify_file(dl_lock, "RetroArch.7z", ra_src, url=RETROARCH_URL, update=update_dl)
    if not os.path.isfile(ra_stage) or os.path.getsize(ra_stage) != os.path.getsize(ra_src):
        shutil.copy2(ra_src, ra_stage)

    # Libretro cores (.so)
    cores_stage = os.path.join(stage_dir, "cores")
    os.makedirs(cores_stage, exist_ok=True)
    for so_name, url in CORES_URLS.items():
        dst_so = os.path.join(cores_stage, so_name)
        p0_so = os.path.join(PHASE0_STAGING, so_name)
        if os.path.isfile(dst_so) and os.path.getsize(dst_so) > 100000:
            continue
        if os.path.isfile(p0_so) and os.path.getsize(p0_so) > 100000:
            shutil.copy2(p0_so, dst_so)
            continue
        zip_name = so_name + ".zip"
        zip_path = os.path.join(PHASE0_DOWNLOADS, zip_name)
        if not os.path.isfile(zip_path):
            zip_path = os.path.join(dl_dir, zip_name)
            if not os.path.isfile(zip_path):
                print(f"Downloading {zip_name}...")
                _download_file(url, zip_path)
        with zipfile.ZipFile(zip_path, "r") as zf:
            members = [m for m in zf.namelist() if m.endswith(".so")]
            if not members:
                raise RuntimeError(f"No .so found inside {zip_path}")
            with zf.open(members[0]) as src_f, open(dst_so + ".part", "wb") as out_f:
                shutil.copyfileobj(src_f, out_f)
        os.replace(dst_so + ".part", dst_so)
        print(f"Staged core {so_name}: {os.path.getsize(dst_so)} bytes")

    # Los .so deben ser los del manifiesto (cores.lock.json); con --update-cores-lock se regenera.
    if update_lock:
        lock = cores.build_lock(CORES_URLS, so_dirs=[cores_stage])
        cores.write_lock(lock)
        print(f"Actualizado {cores.LOCK_NAME} ({len(lock['cores'])} nucleos).")
    else:
        cores.verify_cores(CORES_URLS, cores_stage, allow_drift=allow_drift)
        print(f"Nucleos verificados contra {cores.LOCK_NAME} ({len(CORES_URLS)}).")

    # yt-dlp standalone Linux ELF (zero Python runtime required)
    yt_dl = os.path.join(dl_dir, "yt-dlp_linux")
    yt_stage = os.path.join(stage_dir, "yt-dlp")
    if not os.path.isfile(yt_dl):
        print("Downloading yt-dlp_linux standalone binary...")
        _download_file(YTDLP_URL, yt_dl)
    downloads.verify_file(dl_lock, "yt-dlp", yt_dl, url=YTDLP_URL, version=YTDLP_VERSION, update=update_dl)
    if not os.path.isfile(yt_stage) or os.path.getsize(yt_stage) != os.path.getsize(yt_dl):
        shutil.copy2(yt_dl, yt_stage)


def check_remote_apk(root_dir):
    """Falla claro si assets/AegisRemote.apk falta o esta vacio; devuelve su SHA-256."""
    apk = os.path.join(root_dir, "assets", "AegisRemote.apk")
    if not os.path.isfile(apk) or os.path.getsize(apk) == 0:
        raise RuntimeError(
            f"Falta {apk} o esta vacio. Compila remote_app y copia remote_app\\out\\AegisRemote.apk a aegis_os\\assets antes del build."
        )
    return cores.sha256_file(apk)


def prepare_arcade_samples(stage_dir, publish):
    """Crea staging/arcade_samples.tar (modo local) o lo borra (--publish). Devuelve True si queda un tar."""
    samples_dir = os.path.join(stage_dir, "arcade_samples")
    samples_tar = os.path.join(stage_dir, "arcade_samples.tar")
    if publish:
        if os.path.exists(samples_tar):
            os.remove(samples_tar)
        return False
    if not os.path.isdir(samples_dir):
        return False
    with tarfile.open(samples_tar, "w") as tf:
        for item in os.listdir(samples_dir):
            tf.add(os.path.join(samples_dir, item), arcname=item)
    print(
        "AVISO: este build incluye ROMs de muestra con derechos (arcade_samples). Sirve para pruebas locales, "
        "NO para publicar. Para una ISO publicable usa --publish.",
        file=sys.stderr,
    )
    return True


def _built_publish(out_dir):
    try:
        with open(os.path.join(out_dir, "build_info.json"), encoding="utf-8") as fh:
            return bool(json.load(fh).get("publish"))
    except (OSError, ValueError):
        return False


def _check_publish_disk(args, out_dir):
    """image/iso: con --publish el disco debe venir de un build --publish; si no, puede traer muestras."""
    if not getattr(args, "publish", False):
        if getattr(args, "with_samples", False):
            print("AVISO: --with-samples mete ROMs de muestra con derechos; esta imagen NO es publicable.", file=sys.stderr)
        return
    if not _built_publish(out_dir):
        raise RuntimeError(
            "--publish: el disco de este build no se hizo con --publish y puede traer ROMs de muestra. "
            "Repite build y pack con --publish (en un --out limpio si ya habia muestras)."
        )


def cmd_build(args):
    out_dir = os.path.abspath(args.out)
    publish = getattr(args, "publish", False)
    try:
        apk_sha = check_remote_apk(ROOT_DIR)
    except RuntimeError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 2
    if publish and os.path.exists(os.path.join(out_dir, "aegis_disk.qcow2")) and not _built_publish(out_dir):
        print(
            "ERROR: --publish: ya hay un aegis_disk.qcow2 de un build sin --publish (puede traer ROMs de muestra). "
            "Usa un --out limpio.",
            file=sys.stderr,
        )
        return 2
    tcz_dir = os.path.join(out_dir, "tcz")
    stage_dir = os.path.join(out_dir, "staging")
    os.makedirs(stage_dir, exist_ok=True)
    update_dl = getattr(args, "update_downloads_lock", False)
    dl_lock = downloads.load()

    # 0. Falla rapido: nucleos ya en disco contra cores.lock.json, antes de compilar nada.
    if not getattr(args, "update_cores_lock", False):
        try:
            cores.preflight_cores(CORES_URLS, *_cores_lock_dirs(out_dir), allow_drift=getattr(args, "allow_core_drift", False))
        except cores.CoresLockError as exc:
            print(f"ERROR: {exc}", file=sys.stderr)
            return 2

    # 1. Cross-compile aegisd (Go estatico para Linux x86_64)
    env = os.environ.copy()
    env["GOOS"] = "linux"
    env["GOARCH"] = "amd64"
    env["CGO_ENABLED"] = "0"
    aegisd_out = os.path.join(stage_dir, "aegisd")
    subprocess.run(
        ["go", "build", "-ldflags=-s -w", "-o", aegisd_out, "./cmd/aegisd"],
        cwd=ROOT_DIR,
        env=env,
        check=True,
    )
    print("Compiled aegisd:", aegisd_out, os.path.getsize(aegisd_out), "bytes")

    # 2. Stage ui/, assets/, RetroArch y cores para compilacion/empaquetado dentro de la VM
    _copy_tree(os.path.join(ROOT_DIR, "ui"), os.path.join(stage_dir, "ui"))
    write_ui_src_list(os.path.join(stage_dir, "ui", "src"))
    _copy_tree(os.path.join(ROOT_DIR, "assets"), os.path.join(stage_dir, "assets"))
    shutil.copy2(qemu.BASE_KERNEL, os.path.join(stage_dir, "vmlinuz64"))
    try:
        _stage_retroarch_and_cores(out_dir, stage_dir, update_lock=getattr(args, "update_cores_lock", False), allow_drift=getattr(args, "allow_core_drift", False), dl_lock=dl_lock, update_dl=update_dl)
    except (cores.CoresLockError, downloads.DownloadsLockError) as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 2
    prepare_arcade_samples(stage_dir, publish)

    # 3. Sincronizar TCZ runtime y builder
    rt_roots = tczrepo.load_profile(os.path.join(ROOT_DIR, "build", "profiles", "phase1_runtime.lst"))
    bd_roots = tczrepo.load_profile(os.path.join(ROOT_DIR, "build", "profiles", "phase1_builder.lst"))
    extra = args.extra_tcz if os.path.isdir(args.extra_tcz) else None

    rt_tree, c1, d1 = tczrepo.sync_packages(rt_roots, tcz_dir, extra_cache=extra)
    bd_tree, c2, d2 = tczrepo.sync_packages(bd_roots, tcz_dir, extra_cache=extra)
    with open(os.path.join(out_dir, "list_runtime.txt"), "w", encoding="utf-8", newline="\n") as fh:
        fh.write("\n".join(rt_tree) + "\n")
    with open(os.path.join(out_dir, "list_builder.txt"), "w", encoding="utf-8", newline="\n") as fh:
        fh.write("\n".join(bd_tree) + "\n")
    with open(os.path.join(out_dir, "runtime_roots.txt"), "w", encoding="utf-8", newline="\n") as fh:
        deps = [tczrepo.normalize_pkg_name(r) + ".tcz" for r in rt_roots]
        if "retroarch.tcz" not in deps:
            deps.append("retroarch.tcz")
        fh.write("\n".join(deps) + "\n")
    print(f"TCZ synced: runtime={len(rt_tree)} builder={len(bd_tree)} (copied={c1+c2}, downloaded={d1+d2})")
    bad_tcz = downloads.verify_tcz(dl_lock, tcz_dir, sorted(set(rt_tree) | set(bd_tree)), update=update_dl)
    if bad_tcz:
        print("ERROR: paquetes .tcz que no coinciden con downloads.lock.json:\n  " + "\n  ".join(bad_tcz[:20]), file=sys.stderr)
        return 2
    if update_dl:
        downloads.save(dl_lock)
        print(f"Actualizado {downloads.LOCK_PATH} ({len(dl_lock['tcz'])} .tcz).")
    else:
        print(f"SHA-256 de RetroArch.7z, yt-dlp {YTDLP_VERSION} y {len(rt_tree) + len(bd_tree)} .tcz verificados.")

    # 4. Initrd con overlay Aegis OS + disco qcow2
    initrd_out = os.path.join(out_dir, "aegis_initrd.gz")
    early_dir = os.path.join(stage_dir, "early_modules")
    cpio.build_overlay_initrd(
        qemu.BASE_INITRD,
        initrd_out,
        early_modules_dir=early_dir if os.path.isdir(early_dir) else None,
    )
    disk_out = os.path.join(out_dir, "aegis_disk.qcow2")
    qemu.ensure_disk(disk_out, size="2G")
    info = cores.write_build_info(out_dir, ROOT_DIR, {
        "aegisd_sha256": cores.sha256_file(aegisd_out),
        "retroarch_7z_sha256": cores.sha256_file(os.path.join(stage_dir, "RetroArch.7z")),
        "accel": _safe_accel(),
        "apk_sha256": apk_sha,
        "publish": bool(publish),
    })
    print("build_info.json:", os.path.join(out_dir, "build_info.json"), "commit=", info.get("commit"))
    print("Build outputs ready in:", out_dir)
    return 0


# Descargas dentro de la VM (busybox wget no tiene -t): `aget DEST URL` = wget -T 30 con hasta 3 intentos.
# Escribe en DEST.part y mueve al final, asi nunca queda un archivo cortado con el nombre bueno.
_GUEST_AGET = r"""aget() {
  _n=0
  while [ "$_n" -lt 3 ]; do
    if wget -T 30 -qO "$1.part" "$2"; then mv -f "$1.part" "$1"; return 0; fi
    rm -f "$1.part"
    _n=$((_n + 1))
    sleep 1
  done
  return 1
}
"""

# Baja la lista de paquetes ($1 = archivo con nombres), cuenta los fallidos y verifica md5 de todos.
_GUEST_FETCH_PKGS = r"""PKG_SKIPPED=0
PKG_BAD=0
PKG_NOMD5=0
for pkg in $(cat LISTFILE); do
  if ! (cd /mnt/sda1/tce/optional && [ -f "${pkg}.tcz" ] && [ -f "${pkg}.tcz.md5.txt" ] && md5sum -cs "${pkg}.tcz.md5.txt" 2>/dev/null); then
    if ! aget "/mnt/sda1/tce/optional/${pkg}.tcz" "http://10.0.2.2:18080/tcz/${pkg}.tcz"; then
      echo "PAQUETE SALTADO (descarga fallo): ${pkg}"
      PKG_SKIPPED=$((PKG_SKIPPED + 1))
      continue
    fi
    wget -T 30 -qO "/mnt/sda1/tce/optional/${pkg}.tcz.dep.part" "http://10.0.2.2:18080/tcz/${pkg}.tcz.dep" 2>/dev/null && mv -f "/mnt/sda1/tce/optional/${pkg}.tcz.dep.part" "/mnt/sda1/tce/optional/${pkg}.tcz.dep" || rm -f "/mnt/sda1/tce/optional/${pkg}.tcz.dep.part"
    aget "/mnt/sda1/tce/optional/${pkg}.tcz.md5.txt" "http://10.0.2.2:18080/tcz/${pkg}.tcz.md5.txt" 2>/dev/null || true
  fi
  if [ ! -f "/mnt/sda1/tce/optional/${pkg}.tcz.md5.txt" ]; then
    PKG_NOMD5=$((PKG_NOMD5 + 1))
  elif ! (cd /mnt/sda1/tce/optional && md5sum -cs "${pkg}.tcz.md5.txt" 2>/dev/null); then
    echo "PAQUETE CON MD5 MALO: ${pkg}"
    PKG_BAD=$((PKG_BAD + 1))
  fi
done
echo "PAQUETES: saltados=${PKG_SKIPPED} md5_malo=${PKG_BAD} sin_md5=${PKG_NOMD5}"
[ "$PKG_SKIPPED" -eq 0 ] && [ "$PKG_BAD" -eq 0 ] || { echo "Faltan paquetes o tienen md5 malo; se detiene."; exit 1; }
"""


def _harden_guest_script(script):
    """Aplica aget a todos los `wget -qO DEST URL` y expande __FETCH_PKGS__."""
    script = re.sub(r'wget -qO ("[^"]*"|\S+) ("[^"]*"|\S+)', r"aget \1 \2", script)
    script = re.sub(r"^__FETCH_PKGS__ (\S+)$", lambda m: _GUEST_FETCH_PKGS.replace("LISTFILE", m.group(1)).rstrip("\n"), script, flags=re.M)
    head, sep, rest = script.partition("\n")
    return head + sep + _GUEST_AGET + rest


PACK_GUEST_SCRIPT = r"""set -e
if ! blkid /dev/sda1 >/dev/null 2>&1; then
  printf "n\np\n1\n\n\nw\n" | fdisk /dev/sda >/dev/null
  mkfs.ext4 -F -L aegis /dev/sda1 >/dev/null 2>&1
  rebuildfstab
fi

mkdir -p /mnt/sda1
mount /dev/sda1 /mnt/sda1 2>/dev/null || true
rm -rf /mnt/sda1/.iso_root /mnt/sda1/.aegis_out.iso /mnt/sda1/.fw_merge /mnt/sda1/.rt_merge /mnt/sda1/.ra_build
df -h / /tmp /mnt/sda1 || true
mkdir -p /mnt/sda1/tce/optional
chown -R tc:staff /mnt/sda1/tce
rm -rf /etc/sysconfig/tcedir
ln -s /mnt/sda1/tce /etc/sysconfig/tcedir

wget -qO /tmp/list_rt.txt http://10.0.2.2:18080/list_runtime.txt
wget -qO /tmp/list_bd.txt http://10.0.2.2:18080/list_builder.txt
cat /tmp/list_rt.txt /tmp/list_bd.txt | awk '!seen[$0]++' > /tmp/list_all.txt

__FETCH_PKGS__ /tmp/list_all.txt
chown -R tc:staff /mnt/sda1/tce

su - tc -c 'tce-load -i compiletc sdl2-dev sdl2_image-dev sdl2_ttf-dev squashfs-tools glibc_add_lib 7zip' >/tmp/pack_tce.log 2>&1 || { tail -n 30 /tmp/pack_tce.log; exit 1; }

# 0.9.0 (P1-14): el kernel 6.6.8 de Tiny Core trae squashfs con xz (no zstd). Los .tcz grandes usan xz con bloques de 256K y filtro x86;
# si este mksquashfs no sabe xz, se vuelve a gzip. mksq ORIGEN DESTINO REGISTRO [xz|gz]
mksq() {
  if [ "${4:-xz}" = "xz" ] && mksquashfs "$1" "$2" -noappend -comp xz -b 256K -Xbcj x86 >"$3" 2>&1; then
    echo "mksq: $(basename "$2") xz $(stat -c %s "$2")"
  else
    mksquashfs "$1" "$2" -noappend >"$3" 2>&1
    echo "mksq: $(basename "$2") gzip $(stat -c %s "$2")"
  fi
}

# Empaquetar retroarch.tcz (AppImage 1.19.1 + wrapper + cores libretro) si falta o fallo md5
if ! (cd /mnt/sda1/tce/optional && [ -f retroarch.tcz ] && [ -f retroarch.tcz.md5.txt ] && [ -f retroarch.tcz.dep ] && [ -f __CORES_MARK__ ] && md5sum -cs retroarch.tcz.md5.txt 2>/dev/null); then
  rm -rf /tmp/.ra_build /mnt/sda1/.ra_build
  mkdir -p /tmp/.ra_build/pkg/usr/local/bin /tmp/.ra_build/pkg/usr/local/lib/retroarch/bin /tmp/.ra_build/pkg/usr/local/lib/retroarch/lib /tmp/.ra_build/pkg/usr/local/lib/libretro
  cd /tmp/.ra_build
  wget -qO RetroArch.7z http://10.0.2.2:18080/staging/RetroArch.7z
  7zz x -y RetroArch.7z >/tmp/ra_7z.log 2>&1
  RA_APP=$(find /tmp/.ra_build -name "*.AppImage" | head -n 1)
  chmod +x "$RA_APP"
  "$RA_APP" --appimage-extract >/tmp/ra_app.log 2>&1
  cp -a squashfs-root/usr/bin/retroarch /tmp/.ra_build/pkg/usr/local/lib/retroarch/bin/retroarch
  cp -a squashfs-root/usr/lib/. /tmp/.ra_build/pkg/usr/local/lib/retroarch/lib/
  cat >/tmp/.ra_build/pkg/usr/local/bin/retroarch <<'RAWRAP'
#!/bin/sh
export LD_LIBRARY_PATH="/usr/local/lib/retroarch/lib:/usr/local/lib/retroarch/lib/x86_64-linux-gnu:${LD_LIBRARY_PATH:-}"
exec /usr/local/lib/retroarch/bin/retroarch "$@"
RAWRAP
  chmod 755 /tmp/.ra_build/pkg/usr/local/bin/retroarch /tmp/.ra_build/pkg/usr/local/lib/retroarch/bin/retroarch
  CORES_SKIPPED=0
  for core in __CORES__; do
    wget -qO "/tmp/.ra_build/pkg/usr/local/lib/libretro/${core}" "http://10.0.2.2:18080/staging/cores/${core}" || { echo "CORE SALTADO: ${core}"; CORES_SKIPPED=$((CORES_SKIPPED + 1)); rm -f "/tmp/.ra_build/pkg/usr/local/lib/libretro/${core}"; continue; }
    chmod 755 "/tmp/.ra_build/pkg/usr/local/lib/libretro/${core}"
  done
  echo "CORES SALTADOS: ${CORES_SKIPPED}"
  mksq /tmp/.ra_build/pkg /mnt/sda1/tce/optional/retroarch.tcz /tmp/ra_mksq.log xz
  cat >/mnt/sda1/tce/optional/retroarch.tcz.dep <<'EOF'
Xorg-7.7.tcz
sdl2.tcz
alsa.tcz
alsa-config.tcz
jack.tcz
libgpg-error.tcz
glibc_add_lib.tcz
EOF
  cd /mnt/sda1/tce/optional
  md5sum retroarch.tcz > retroarch.tcz.md5.txt
  touch /mnt/sda1/tce/optional/__CORES_MARK__
  rm -rf /tmp/.ra_build
fi

rm -rf /tmp/aegis_src /tmp/aegis_pkg
mkdir -p /tmp/aegis_src/src /tmp/aegis_pkg/usr/local/bin /tmp/aegis_pkg/usr/local/share/aegis/assets/systems /tmp/aegis_pkg/usr/local/share/aegis/assets/app_icons /tmp/aegis_pkg/usr/local/share/aegis/assets/brave_aegis_tv
wget -qO /tmp/aegis_src/Makefile http://10.0.2.2:18080/staging/ui/Makefile
# Todos los fuentes de ui/src (la lista la escribe build: los workers de la TV agregan .hpp nuevos).
wget -qO /tmp/aegis_src/src_files.txt http://10.0.2.2:18080/staging/ui/src/FILES.txt
for f in $(cat /tmp/aegis_src/src_files.txt); do
  wget -qO "/tmp/aegis_src/src/${f}" "http://10.0.2.2:18080/staging/ui/src/${f}" || { echo "ERROR: no se pudo bajar ui/src/${f}"; exit 1; }
done
wget -qO /tmp/aegis_pkg/usr/local/bin/aegisd http://10.0.2.2:18080/staging/aegisd
wget -qO /tmp/aegis_pkg/usr/local/bin/yt-dlp http://10.0.2.2:18080/staging/yt-dlp
for f in AegisRemote.apk logo.png font.ttf font_bold.ttf bg_arcade.png bg_streaming.png gamecontrollerdb.txt gamecontrollerdb.LICENSE.txt; do
  wget -qO "/tmp/aegis_pkg/usr/local/share/aegis/assets/${f}" "http://10.0.2.2:18080/staging/assets/${f}"
done
[ -s /tmp/aegis_pkg/usr/local/share/aegis/assets/AegisRemote.apk ] || { echo "ERROR: AegisRemote.apk no se pudo bajar o esta vacio"; exit 1; }
for f in manifest.json tv.css tv.js; do
  wget -qO "/tmp/aegis_pkg/usr/local/share/aegis/assets/brave_aegis_tv/${f}" "http://10.0.2.2:18080/staging/assets/brave_aegis_tv/${f}" || true
done
for s in arcade atari2600 gb gba gbc genesis gg neogeo nes pce ps1 sms snes; do
  wget -qO "/tmp/aegis_pkg/usr/local/share/aegis/assets/systems/${s}.png" "http://10.0.2.2:18080/staging/assets/systems/${s}.png"
done
for a in browser arcade_web; do
  wget -qO "/tmp/aegis_pkg/usr/local/share/aegis/assets/app_icons/${a}.png" "http://10.0.2.2:18080/staging/assets/app_icons/${a}.png" || true
done

cd /tmp/aegis_src
df -h / /tmp /mnt/sda1 || true
# M-6: igual que ci.yml (-Werror); un aviso nuevo en main.cpp rompe el pack y no solo la CI.
make -j4 CXXFLAGS="-std=c++17 -O2 -Wall -Wextra -Werror"
cp /tmp/aegis_src/aegis-ui /tmp/aegis_pkg/usr/local/bin/aegis-ui
chmod 755 /tmp/aegis_pkg/usr/local/bin/aegisd /tmp/aegis_pkg/usr/local/bin/aegis-ui /tmp/aegis_pkg/usr/local/bin/yt-dlp

    rm -rf /tmp/.fw_merge /tmp/.rt_merge
    wget -qO /tmp/list_rt_all.txt http://10.0.2.2:18080/list_runtime.txt
    RT_STAMP="$(md5sum /tmp/list_rt_all.txt | awk '{print $1}')_udevfix2"

    if ! (cd /mnt/sda1/tce/optional && [ -f aegis-fw.tcz ] && [ -f aegis-rt.tcz ] && [ -f aegis-fw.tcz.md5.txt ] && [ -f aegis-rt.tcz.md5.txt ] && [ "$(cat aegis-rt.stamp 2>/dev/null)" = "$RT_STAMP" ] && md5sum -cs aegis-fw.tcz.md5.txt 2>/dev/null && md5sum -cs aegis-rt.tcz.md5.txt 2>/dev/null); then
      mkdir -p /tmp/.fw_merge/usr/local/tce.installed
      chmod 775 /tmp/.fw_merge/usr/local/tce.installed
      chown root:staff /tmp/.fw_merge/usr/local/tce.installed
      for pkg in $(cat /tmp/list_rt_all.txt); do
        [ -f "/mnt/sda1/tce/optional/${pkg}.tcz" ] || continue
        case "$pkg" in
          firmware-*|wireless-regdb)
            unsquashfs -f -n -d /tmp/.fw_merge "/mnt/sda1/tce/optional/${pkg}.tcz" >/dev/null 2>&1
            rm -f "/tmp/.fw_merge/usr/local/tce.installed/${pkg}" 2>/dev/null || true
            ;;
        esac
      done
      touch /tmp/.fw_merge/usr/local/tce.installed/aegis-fw
      chmod 755 /tmp/.fw_merge/usr/local/tce.installed/aegis-fw
      mksq /tmp/.fw_merge /mnt/sda1/tce/optional/aegis-fw.tcz /tmp/mksq_fw.log xz
      rm -rf /tmp/.fw_merge

      mkdir -p /tmp/.rt_merge/usr/local/tce.installed /tmp/.rt_merge/usr/local/aegis_tce_init
      chmod 775 /tmp/.rt_merge/usr/local/tce.installed
      chown root:staff /tmp/.rt_merge/usr/local/tce.installed
      idx=0
      : > /tmp/consolidated_names.txt
      for pkg in $(cat /tmp/list_rt_all.txt); do
        [ -f "/mnt/sda1/tce/optional/${pkg}.tcz" ] || continue
        if [ "$pkg" = "brave-browser" ]; then
          continue
        fi
        case "$pkg" in
          firmware-*|wireless-regdb) ;;
          *)
            unsquashfs -f -n -d /tmp/.rt_merge "/mnt/sda1/tce/optional/${pkg}.tcz" >/dev/null 2>&1
            echo "$pkg" >> /tmp/consolidated_names.txt
            if [ -e "/tmp/.rt_merge/usr/local/tce.installed/${pkg}" ]; then
              idx=$((idx + 1))
              mv "/tmp/.rt_merge/usr/local/tce.installed/${pkg}" "/tmp/.rt_merge/usr/local/aegis_tce_init/$(printf '%03d' $idx)_${pkg}"
            fi
            ;;
        esac
      done
      find /tmp/.rt_merge -type f -name "*.rules" -exec sed -i '/IMPORT{builtin}="hwdb/d' {} + 2>/dev/null || true
      for initf in /tmp/.rt_merge/usr/local/aegis_tce_init/*; do
        [ -f "$initf" ] || continue
        sed -i 's/udevadm trigger$/udevadm trigger --subsystem-match=drm --subsystem-match=input --subsystem-match=net --subsystem-match=sound/g' "$initf" 2>/dev/null || true
      done
      cp /tmp/consolidated_names.txt /tmp/.rt_merge/usr/local/aegis_tce_init/000_manifest.txt

      cat >/tmp/.rt_merge/usr/local/tce.installed/aegis-rt <<'RTINIT'
#!/bin/sh
exec </dev/null
ldconfig 2>/dev/null || true
KVER=$(uname -r)
[ -d "/usr/local/lib/modules/$KVER" ] && depmod -a "$KVER" 2>/dev/null || true
for s in /usr/local/aegis_tce_init/[0-9][0-9][0-9]_*; do
  [ -f "$s" ] || continue
  [ -x "$s" ] && "$s" >/dev/null 2>&1 || sh "$s" >/dev/null 2>&1 || true
done
if [ -f /usr/local/aegis_tce_init/000_manifest.txt ]; then
  while IFS= read -r p; do
    [ -n "$p" ] && touch "/usr/local/tce.installed/$p" 2>/dev/null || true
  done < /usr/local/aegis_tce_init/000_manifest.txt
fi
ldconfig 2>/dev/null || true
RTINIT
      chmod 755 /tmp/.rt_merge/usr/local/tce.installed/aegis-rt
      mksq /tmp/.rt_merge /mnt/sda1/tce/optional/aegis-rt.tcz /tmp/mksq_rt.log xz
      rm -rf /tmp/.rt_merge

      cd /mnt/sda1/tce/optional
      md5sum aegis-fw.tcz > aegis-fw.tcz.md5.txt
      md5sum aegis-rt.tcz > aegis-rt.tcz.md5.txt
      : > aegis-fw.tcz.dep
      : > aegis-rt.tcz.dep
      echo "$RT_STAMP" > aegis-rt.stamp
    fi

    cd /mnt/sda1/tce/optional
    : > brave-browser.tcz.dep
    echo "aegis-rt.tcz" > retroarch.tcz.dep
    md5sum brave-browser.tcz > brave-browser.tcz.md5.txt
    md5sum retroarch.tcz > retroarch.tcz.md5.txt

    mksq /tmp/aegis_pkg /mnt/sda1/tce/optional/aegis.tcz /tmp/mksq.log gz
    printf "aegis-fw.tcz\naegis-rt.tcz\nbrave-browser.tcz\nretroarch.tcz\n" > /mnt/sda1/tce/optional/aegis.tcz.dep
    cd /mnt/sda1/tce/optional
    md5sum aegis.tcz > aegis.tcz.md5.txt

mkdir -p /mnt/sda1/arcade/roms /mnt/sda1/arcade/bios /mnt/sda1/arcade/covers /mnt/sda1/arcade/meta /mnt/sda1/arcade/backdrops
if [ "__PUBLISH__" != "1" ]; then
  wget -T 30 -qO /tmp/arcade_samples.tar http://10.0.2.2:18080/staging/arcade_samples.tar 2>/dev/null && tar -xf /tmp/arcade_samples.tar -C /mnt/sda1/arcade && rm -f /tmp/arcade_samples.tar || true
fi
chown -R tc:staff /mnt/sda1/arcade

# onboot.lst minimo: solo aegis.tcz (Tiny Core carga .dep automaticamente; 0 compiletc/python)
echo "aegis.tcz" > /mnt/sda1/tce/onboot.lst
chown -R tc:staff /mnt/sda1/tce
ls -lh /mnt/sda1/tce/optional/aegis.tcz* /mnt/sda1/tce/optional/retroarch.tcz*

rm -rf /tmp/.early_mod /tmp/.early_pack
mkdir -p /tmp/.early_pack
for epkg in filesystems-6.6.8-tinycore64 raid-dm-6.6.8-tinycore64; do
  [ -f "/mnt/sda1/tce/optional/${epkg}.tcz" ] && unsquashfs -f -n -d /tmp/.early_mod "/mnt/sda1/tce/optional/${epkg}.tcz" >/dev/null 2>&1 || true
done
for pat in "exfat.ko*" "ntfs3.ko*" "dm-mod.ko*" "dm-linear.ko*" "dm-bufio.ko*" "dax.ko*" "nls_utf8.ko*" "nls_cp437.ko*"; do
  find /tmp/.early_mod -type f -name "$pat" -exec cp -f {} /tmp/.early_pack/ \; 2>/dev/null || true
done
ls -lh /tmp/.early_pack || true
tar -czf /tmp/early_mods.tgz -C /tmp/.early_pack .
echo "__EARLY_MODS_HEX_BEGIN__"
hexdump -ve '1/1 "%02x"' /tmp/early_mods.tgz || od -An -tx1 /tmp/early_mods.tgz
echo ""
echo "__EARLY_MODS_HEX_END__"
rm -rf /tmp/.early_mod /tmp/.early_pack /tmp/early_mods.tgz
sync
"""


def _env_int(name):
    try:
        return int(os.environ.get(name, "") or 0) or None
    except ValueError:
        return None


def _boot_timeout(args, default=60, scale=True):
    """--boot-timeout, luego AEGIS_BOOT_TIMEOUT, luego el defecto (x3 si QEMU usa TCG)."""
    explicit = getattr(args, "boot_timeout", None) or _env_int("AEGIS_BOOT_TIMEOUT")
    return explicit or default * (qemu.timeout_factor() if scale else 1)


def _step_timeout(args, default, scale=True):
    """--step-timeout, luego AEGIS_STEP_TIMEOUT, luego el defecto del paso (x3 si TCG)."""
    explicit = getattr(args, "step_timeout", None) or _env_int("AEGIS_STEP_TIMEOUT")
    return explicit or default * (qemu.timeout_factor() if scale else 1)


def _run_guest_script(args, out_dir, initrd, disk, append, script, step_default, extra_raw_disk=None):
    """Arranca la VM en un hilo, espera el serial, corre el script y apaga QEMU (kill tras 5 s)."""
    if not qemu.wait_free_memory(vmtest.MIN_FREE_MB, pause=60, max_wait=1800):
        raise RuntimeError("Memoria libre insuficiente (< 3.0 GB durante 30 min): no se lanza la VM.")
    qemu.check_ports()
    boot_t = _boot_timeout(args)
    step_t = _step_timeout(args, step_default)
    th = threading.Thread(
        target=qemu.run_vm_thread,
        args=(initrd, disk, out_dir, append, False),
        kwargs={"extra_raw_disk": extra_raw_disk},
        daemon=True,
    )
    th.start()
    t0 = time.time()
    try:
        print(f"Esperando serial (maximo {boot_t} s, acelerador {qemu.detect_accel()})...", flush=True)
        qemu.wait_serial(timeout=boot_t)
        print(f"Serial listo tras {time.time() - t0:.0f} s. Ejecutando script (maximo {step_t} s)...", flush=True)
        t1 = time.time()
        rc, out = qemu.run_sh(out_dir, script, timeout=step_t)
        print(f"Script terminado en {time.time() - t1:.0f} s (rc={rc}).", flush=True)
        return rc, out
    finally:
        if not qemu.stop_vm():
            print("AVISO: QEMU no se pudo cerrar; termina qemu-system-x86_64.exe a mano.", file=sys.stderr)
        th.join(timeout=10)


def _extract_early_modules(out_text, early_dir):
    b_tag = "__EARLY_MODS_HEX_BEGIN__"
    e_tag = "__EARLY_MODS_HEX_END__"
    i1 = out_text.find(b_tag)
    i2 = out_text.find(e_tag)
    if i1 < 0 or i2 <= i1:
        return False
    hex_str = "".join(out_text[i1 + len(b_tag):i2].split())
    if not hex_str:
        return False
    raw_tgz = bytes.fromhex(hex_str)
    if os.path.isdir(early_dir):
        shutil.rmtree(early_dir)
    os.makedirs(early_dir, exist_ok=True)
    with tarfile.open(fileobj=io.BytesIO(raw_tgz), mode="r:gz") as tf:
        tf.extractall(early_dir)
    return True


def cmd_pack(args):
    out_dir = os.path.abspath(args.out)
    initrd = os.path.join(out_dir, "aegis_initrd.gz")
    disk = os.path.join(out_dir, "aegis_disk.qcow2")
    if not os.path.isfile(initrd) or not os.path.isfile(disk):
        rc = cmd_build(args)
        if rc:
            return rc

    append = "quiet console=tty0 loglevel=3 base norestore aegisdev aegispause"
    rc, out = _run_guest_script(args, out_dir, initrd, disk, append, pack_guest_script(getattr(args, "publish", False)), 360)
    pack_out = out
    i1 = out.find("__EARLY_MODS_HEX_BEGIN__")
    i2 = out.find("__EARLY_MODS_HEX_END__")
    print(out[:i1] + "[early_mods hex omitted]\n" + out[i2 + len("__EARLY_MODS_HEX_END__"):] if i1 >= 0 and i2 > i1 else out)
    if rc != 0:
        return rc
    early_dir = os.path.join(out_dir, "staging", "early_modules")
    if _extract_early_modules(pack_out, early_dir):
        cpio.build_overlay_initrd(qemu.BASE_INITRD, initrd, early_modules_dir=early_dir)
        print("Rebuilt aegis_initrd.gz with Ventoy early modules:", sorted(os.listdir(early_dir)))
    cores.write_build_info(out_dir, ROOT_DIR, {"packed": True})  # el initrd pudo cambiar: actualiza su hash
    print("PACK COMPLETE: aegis.tcz built and registered in onboot.lst")
    return 0


def cmd_run(args):
    out_dir = os.path.abspath(args.out)
    initrd = os.path.join(out_dir, "aegis_initrd.gz")
    disk = os.path.join(out_dir, "aegis_disk.qcow2")
    append = "quiet console=tty0 loglevel=3 tce=sda1 aegisdev"
    qemu.check_ports()
    return qemu.run_vm(initrd, disk, out_dir, append, gui=args.gui)


IMAGE_GUEST_SCRIPT = r"""set -e
[ -b /dev/sdb ] || { echo "/dev/sdb missing"; exit 1; }
mount /dev/sda1 /mnt/sda1 2>/dev/null || true
rm -rf /etc/sysconfig/tcedir
ln -s /mnt/sda1/tce /etc/sysconfig/tcedir

wget -qO /tmp/list_bd.txt http://10.0.2.2:18080/list_builder.txt
__FETCH_PKGS__ /tmp/list_bd.txt
chown -R tc:staff /mnt/sda1/tce
su - tc -c 'tce-load -i parted dosfstools e2fsprogs grub2-multi' >/tmp/img_tce.log 2>&1 || { tail -n 30 /tmp/img_tce.log; exit 1; }

umount /dev/sdb* 2>/dev/null || true
parted -s /dev/sdb mklabel gpt
parted -s /dev/sdb mkpart primary 1MiB 2MiB
parted -s /dev/sdb set 1 bios_grub on
parted -s /dev/sdb mkpart ESP fat32 2MiB 130MiB
parted -s /dev/sdb set 2 esp on
parted -s /dev/sdb mkpart AEGIS_TCE ext4 130MiB 100%
blockdev --rereadpt /dev/sdb 2>/dev/null || true
udevadm trigger /dev/sdb 2>/dev/null || true
udevadm settle --timeout=5 2>/dev/null || sleep 2
rebuildfstab 2>/dev/null || true
[ -b /dev/sdb2 ] && [ -b /dev/sdb3 ] || { ls -la /dev/sdb*; exit 1; }

mkfs.vfat -F 32 -n AEGIS_EFI /dev/sdb2 >/tmp/mkfs_efi.log 2>&1
mkfs.ext4 -F -L AEGIS_TCE -U "__AEGIS_UUID__" /dev/sdb3 >/tmp/mkfs_ext4.log 2>&1

mkdir -p /mnt/usb_efi /mnt/usb_tce
mount /dev/sdb2 /mnt/usb_efi
mount /dev/sdb3 /mnt/usb_tce

mkdir -p /mnt/usb_efi/boot/grub /mnt/usb_efi/EFI/BOOT
wget -qO /mnt/usb_efi/boot/vmlinuz64 http://10.0.2.2:18080/staging/vmlinuz64
wget -qO /mnt/usb_efi/boot/aegis_initrd.gz http://10.0.2.2:18080/aegis_initrd.gz

grub-install --target=x86_64-efi --efi-directory=/mnt/usb_efi --boot-directory=/mnt/usb_efi/boot --removable --no-nvram --modules="part_gpt fat ext2 normal linux boot configfile all_video efi_gop efi_uga gfxterm" >/tmp/grub_efi.log 2>&1
grub-install --target=i386-pc --boot-directory=/mnt/usb_efi/boot /dev/sdb >/tmp/grub_bios.log 2>&1 || true

cat >/mnt/usb_efi/boot/grub/grub.cfg <<'GRUBCFG'
set timeout=5
set default=0
insmod all_video
insmod efi_gop
insmod efi_uga
insmod gfxterm
set gfxmode=1280x720,1024x768,auto
terminal_output gfxterm
set gfxpayload=keep

menuentry "Aegis OS (Universal x86_64)" {
    linux /boot/vmlinuz64 quiet console=tty0 loglevel=3 waitusb=5:UUID=__AEGIS_UUID__ tce=UUID=__AEGIS_UUID____DEV_ARG__
    initrd /boot/aegis_initrd.gz
}

menuentry "Aegis OS (modo seguro)" {
    linux /boot/vmlinuz64 quiet console=tty0 loglevel=3 waitusb=5:UUID=__AEGIS_UUID__ tce=UUID=__AEGIS_UUID__ aegis_safe=1__DEV_ARG__
    initrd /boot/aegis_initrd.gz
}

menuentry "Aegis OS (Diagnostico / Consola)" {
    linux /boot/vmlinuz64 loglevel=7 waitusb=5:UUID=__AEGIS_UUID__ tce=UUID=__AEGIS_UUID__ aegispause
    initrd /boot/aegis_initrd.gz
}
GRUBCFG
cp /mnt/usb_efi/boot/grub/grub.cfg /mnt/usb_efi/EFI/BOOT/grub.cfg

mkdir -p /mnt/usb_tce/tce/optional /mnt/usb_tce/arcade/roms /mnt/usb_tce/arcade/bios /mnt/usb_tce/arcade/covers /mnt/usb_tce/arcade/meta /mnt/usb_tce/arcade/backdrops /mnt/usb_tce/browser_profile /mnt/usb_tce/app_icons /mnt/usb_tce/local_apps
for pkg in aegis-fw aegis-rt brave-browser retroarch aegis; do
  cp -a "/mnt/sda1/tce/optional/${pkg}.tcz" /mnt/usb_tce/tce/optional/
  [ -f "/mnt/sda1/tce/optional/${pkg}.tcz.dep" ] && cp -a "/mnt/sda1/tce/optional/${pkg}.tcz.dep" /mnt/usb_tce/tce/optional/ || true
  [ -f "/mnt/sda1/tce/optional/${pkg}.tcz.md5.txt" ] && cp -a "/mnt/sda1/tce/optional/${pkg}.tcz.md5.txt" /mnt/usb_tce/tce/optional/ || true
done
for bpkg in parted e2fsprogs; do
  if [ -f "/mnt/sda1/tce/optional/${bpkg}.tcz" ] && [ ! -f "/mnt/usb_tce/tce/optional/${bpkg}.tcz" ]; then
    cp -a "/mnt/sda1/tce/optional/${bpkg}.tcz"* /mnt/usb_tce/tce/optional/ 2>/dev/null || true
    if [ -f "/mnt/sda1/tce/optional/${bpkg}.tcz.dep" ]; then
      for d in $(cat "/mnt/sda1/tce/optional/${bpkg}.tcz.dep"); do
        cp -a "/mnt/sda1/tce/optional/${d}"* /mnt/usb_tce/tce/optional/ 2>/dev/null || true
      done
    fi
  fi
done
echo "aegis.tcz" > /mnt/usb_tce/tce/onboot.lst

mkdir -p /tmp/empty_home/home/tc/.aegis
tar -czf /mnt/usb_tce/tce/mydata.tgz -C /tmp/empty_home home
rm -rf /tmp/empty_home

if [ "__WITH_SAMPLES__" = "1" ] && [ -d /mnt/sda1/arcade ]; then
  cp -a /mnt/sda1/arcade/. /mnt/usb_tce/arcade/ 2>/dev/null || true
fi
chown -R 1001:50 /mnt/usb_tce/tce /mnt/usb_tce/arcade /mnt/usb_tce/browser_profile /mnt/usb_tce/app_icons /mnt/usb_tce/local_apps

df -h /mnt/usb_efi /mnt/usb_tce
ls -la /mnt/usb_efi/EFI/BOOT /mnt/usb_efi/boot /mnt/usb_tce/tce
umount /mnt/usb_efi /mnt/usb_tce
e2fsck -fy /dev/sdb3 >/tmp/fsck_usb.log 2>&1 || true
sync
echo "IMAGE_READY UUID=__AEGIS_UUID__"
"""


def cmd_image(args):
    out_dir = os.path.abspath(args.out)
    initrd = os.path.join(out_dir, "aegis_initrd.gz")
    disk = os.path.join(out_dir, "aegis_disk.qcow2")
    final_img = os.path.abspath(args.img or os.path.join(out_dir, "aegis_usb.img"))
    img_path = final_img + ".part"  # M-8: la imagen buena anterior no se toca hasta que la nueva termine
    if not os.path.isfile(initrd) or not os.path.isfile(disk):
        raise RuntimeError("Falta aegis_initrd.gz o aegis_disk.qcow2; ejecuta build y pack primero.")
    if not os.path.isfile(os.path.join(out_dir, "staging", "vmlinuz64")):
        shutil.copy2(qemu.BASE_KERNEL, os.path.join(out_dir, "staging", "vmlinuz64"))
    _check_publish_disk(args, out_dir)

    if os.path.exists(img_path):
        os.remove(img_path)
    subprocess.run([qemu.QEMU_IMG, "create", "-f", "raw", img_path, f"{args.size_mb}M"], check=True)

    img_uuid = str(uuid.uuid4())
    script = (
        IMAGE_GUEST_SCRIPT
        .replace("__AEGIS_UUID__", img_uuid)
        .replace("__DEV_ARG__", " aegisdev" if args.dev else "")
        .replace("__WITH_SAMPLES__", "1" if args.with_samples else "0")
    )

    append = "quiet console=tty0 loglevel=3 base norestore aegisdev aegispause"
    ok = False
    try:
        rc, out = _run_guest_script(args, out_dir, initrd, disk, append, script, 420, extra_raw_disk=img_path)
        print(out)
        if rc != 0:
            return rc
        ok = True
    finally:
        if not ok and os.path.exists(img_path):
            os.remove(img_path)  # solo el .part nuestro; la imagen anterior queda intacta
    retry_win32(os.replace, img_path, final_img)
    print(f"USB IMAGE COMPLETE: {final_img} ({os.path.getsize(final_img)} bytes, UUID={img_uuid})")
    return 0


ISO_GUEST_SCRIPT = r"""set -e
[ -b /dev/sdb ] || { echo "/dev/sdb missing"; exit 1; }
mount /dev/sda1 /mnt/sda1 2>/dev/null || true
rm -rf /etc/sysconfig/tcedir
ln -s /mnt/sda1/tce /etc/sysconfig/tcedir

wget -qO /tmp/list_bd.txt http://10.0.2.2:18080/list_builder.txt
__FETCH_PKGS__ /tmp/list_bd.txt
chown -R tc:staff /mnt/sda1/tce
su - tc -c 'tce-load -i parted dosfstools e2fsprogs grub2-multi' >/tmp/iso_tce.log 2>&1 || { tail -n 30 /tmp/iso_tce.log; exit 1; }

rm -rf /mnt/sda1/.iso_root /mnt/sda1/.aegis_out.iso
mkdir -p /mnt/sda1/.iso_root/.disk /mnt/sda1/.iso_root/boot/grub /mnt/sda1/.iso_root/aegis_tce/optional
echo "AEGIS_OS_LIVE_V1" > /mnt/sda1/.iso_root/.disk/AEGIS_LIVE

wget -qO /mnt/sda1/.iso_root/boot/vmlinuz64 http://10.0.2.2:18080/staging/vmlinuz64
wget -qO /mnt/sda1/.iso_root/boot/aegis_initrd.gz http://10.0.2.2:18080/aegis_initrd.gz

cat >/mnt/sda1/.iso_root/boot/grub/grub.cfg <<'GRUBISO'
set timeout=5
set default=0
insmod all_video
insmod efi_gop
insmod efi_uga
insmod gfxterm
set gfxmode=1280x720,1024x768,auto
terminal_output gfxterm
set gfxpayload=keep

menuentry "Aegis OS Live / Instalador (Ventoy & USB)" {
    linux /boot/vmlinuz64 quiet console=tty0 loglevel=3 aegis_live=1 base__DEV_ARG__
    initrd /boot/aegis_initrd.gz
}

menuentry "Aegis OS (modo seguro)" {
    linux /boot/vmlinuz64 quiet console=tty0 loglevel=3 aegis_live=1 base aegis_safe=1__DEV_ARG__
    initrd /boot/aegis_initrd.gz
}

menuentry "Aegis OS Live (Diagnostico)" {
    linux /boot/vmlinuz64 loglevel=7 aegis_live=1 base aegispause__DEV_ARG__
    initrd /boot/aegis_initrd.gz
}
GRUBISO

: > /tmp/list_iso.txt
add_with_deps() {
  for raw in $1; do
    x=${raw%.tcz}
    [ -n "$x" ] || continue
    grep -qx "$x" /tmp/list_iso.txt 2>/dev/null && continue
    echo "$x" >> /tmp/list_iso.txt
    if [ -f "/mnt/sda1/tce/optional/${x}.tcz.dep" ]; then
      add_with_deps "$(tr '\n' ' ' < "/mnt/sda1/tce/optional/${x}.tcz.dep")"
    fi
  done
}
add_with_deps "parted dosfstools e2fsprogs grub2-multi"
for pkg in $(cat /tmp/list_iso.txt); do
  [ -f "/mnt/sda1/tce/optional/${pkg}.tcz" ] && ln -f "/mnt/sda1/tce/optional/${pkg}.tcz" /mnt/sda1/.iso_root/aegis_tce/optional/ 2>/dev/null || cp -a "/mnt/sda1/tce/optional/${pkg}.tcz" /mnt/sda1/.iso_root/aegis_tce/optional/ || true
  [ -f "/mnt/sda1/tce/optional/${pkg}.tcz.dep" ] && cp -a "/mnt/sda1/tce/optional/${pkg}.tcz.dep" /mnt/sda1/.iso_root/aegis_tce/optional/ || true
  [ -f "/mnt/sda1/tce/optional/${pkg}.tcz.md5.txt" ] && cp -a "/mnt/sda1/tce/optional/${pkg}.tcz.md5.txt" /mnt/sda1/.iso_root/aegis_tce/optional/ || true
done
for base in aegis-fw aegis-rt brave-browser retroarch aegis; do
  ln -f "/mnt/sda1/tce/optional/${base}.tcz" /mnt/sda1/.iso_root/aegis_tce/optional/ 2>/dev/null || cp -a "/mnt/sda1/tce/optional/${base}.tcz" /mnt/sda1/.iso_root/aegis_tce/optional/
  cp -a "/mnt/sda1/tce/optional/${base}.tcz.dep" /mnt/sda1/.iso_root/aegis_tce/optional/ 2>/dev/null || true
  cp -a "/mnt/sda1/tce/optional/${base}.tcz.md5.txt" /mnt/sda1/.iso_root/aegis_tce/optional/ 2>/dev/null || true
done
echo "aegis.tcz" > /mnt/sda1/.iso_root/aegis_tce/onboot.lst
mkdir -p /tmp/empty_home/home/tc/.aegis
tar -czf /mnt/sda1/.iso_root/aegis_tce/mydata.tgz -C /tmp/empty_home home
rm -rf /tmp/empty_home

if [ "__WITH_SAMPLES__" = "1" ] && [ -d /mnt/sda1/arcade ]; then
  mkdir -p /mnt/sda1/.iso_root/arcade
  cp -al /mnt/sda1/arcade/. /mnt/sda1/.iso_root/arcade/ 2>/dev/null || cp -a /mnt/sda1/arcade/. /mnt/sda1/.iso_root/arcade/ 2>/dev/null || true
fi

if [ "__WITH_UPDATE__" = "1" ]; then
  mkdir -p /mnt/sda1/.iso_root/aegis_update
  wget -qO /mnt/sda1/.iso_root/aegis_update/manifest.json http://10.0.2.2:18080/staging/aegis_update/manifest.json || { echo "ERROR: no se pudo bajar aegis_update/manifest.json"; exit 1; }
  wget -qO /mnt/sda1/.iso_root/aegis_update/manifest.sig http://10.0.2.2:18080/staging/aegis_update/manifest.sig || rm -f /mnt/sda1/.iso_root/aegis_update/manifest.sig
fi

grub-mkrescue -o /dev/sdb /mnt/sda1/.iso_root -V "AEGIS_LIVE" >/tmp/grub_iso.log 2>&1 || { cat /tmp/grub_iso.log; exit 1; }
cat /tmp/grub_iso.log
rm -rf /mnt/sda1/.aegis_out.iso /mnt/sda1/.iso_root
sync
echo "ISO_READY_ON_SDB=1"
"""


PACK_GUEST_SCRIPT = _harden_guest_script(PACK_GUEST_SCRIPT)
IMAGE_GUEST_SCRIPT = _harden_guest_script(IMAGE_GUEST_SCRIPT)
ISO_GUEST_SCRIPT = _harden_guest_script(ISO_GUEST_SCRIPT)


def cmd_iso(args):
    """Sin --update-version: una ISO sin aegis_update/. Con ella: dos pasadas. La 1a arma la ISO; de ahi se sacan
    boot/ y aegis_tce/, se escribe y firma aegis_update/ (updiso) y la 2a pasada lo mete en la ISO final (los archivos
    son los mismos, asi que los SHA-256 del manifiesto valen). Al final se vuelve a leer la ISO y se compara."""
    ver = (getattr(args, "update_version", "") or "").strip()
    out_dir = os.path.abspath(args.out)
    stage_upd = os.path.join(out_dir, "staging", "aegis_update")
    if getattr(args, "update_pass2", False):
        return _iso_pass(args, True)
    shutil.rmtree(stage_upd, ignore_errors=True)
    if not ver:
        return _iso_pass(args, False)
    rc = _iso_pass(args, False)
    if rc != 0:
        return rc
    final_iso = os.path.abspath(args.iso or os.path.join(out_dir, "aegis_os.iso"))
    tree = os.path.join(out_dir, "upd_iso_tree")
    shutil.rmtree(tree, ignore_errors=True)
    subprocess.run([sys.executable, os.path.join(os.path.dirname(os.path.abspath(__file__)), "iso_extract.py"), final_iso, tree], check=True)
    m = updiso.add_update_dir(tree, ver, getattr(args, "keys_dir", None) or None, sign=not getattr(args, "unsigned_update", False))
    os.makedirs(stage_upd, exist_ok=True)
    for f in ("manifest.json", "manifest.sig"):  # con --unsigned-update no hay .sig: el guest lo salta
        src = os.path.join(tree, "aegis_update", f)
        if os.path.isfile(src):
            shutil.copyfile(src, os.path.join(stage_upd, f))
    print(f"aegis_update/ {ver}: {len(m['files'])} archivos; 2a pasada de la ISO (otro proceso: el estado de QEMU no se reusa)")
    cmd = [sys.executable, os.path.abspath(__file__), "--out", out_dir]
    for opt, val in (("--boot-timeout", args.boot_timeout), ("--step-timeout", args.step_timeout)):
        if val:
            cmd += [opt, str(val)]
    cmd += ["iso", "--update-pass2", "--size-mb", str(args.size_mb), "--iso", final_iso]
    cmd += [f for f, on in (("--publish", args.publish), ("--dev", args.dev), ("--with-samples", args.with_samples)) if on]
    rc = subprocess.run(cmd).returncode
    if rc != 0:
        return rc
    shutil.rmtree(tree, ignore_errors=True)
    subprocess.run([sys.executable, os.path.join(os.path.dirname(os.path.abspath(__file__)), "iso_extract.py"), final_iso, tree], check=True)
    again = updiso.manifest_only(tree, ver)
    shutil.rmtree(tree, ignore_errors=True)
    if again != {"version": m["version"], "files": m["files"]}:
        raise RuntimeError("La ISO final no coincide con el manifiesto firmado de aegis_update/")
    print("aegis_update/ verificado contra la ISO final.")
    return 0


def _iso_pass(args, with_update):
    out_dir = os.path.abspath(args.out)
    initrd = os.path.join(out_dir, "aegis_initrd.gz")
    disk = os.path.join(out_dir, "aegis_disk.qcow2")
    final_iso = os.path.abspath(args.iso or os.path.join(out_dir, "aegis_os.iso"))
    iso_path = final_iso + ".part"  # M-8: la ISO buena anterior no se toca hasta que la nueva termine
    if not os.path.isfile(initrd) or not os.path.isfile(disk):
        raise RuntimeError("Falta aegis_initrd.gz o aegis_disk.qcow2; ejecuta build y pack primero.")
    if not os.path.isfile(os.path.join(out_dir, "staging", "vmlinuz64")):
        shutil.copy2(qemu.BASE_KERNEL, os.path.join(out_dir, "staging", "vmlinuz64"))
    _check_publish_disk(args, out_dir)

    if os.path.exists(iso_path):
        os.remove(iso_path)
    subprocess.run([qemu.QEMU_IMG, "create", "-f", "raw", iso_path, f"{args.size_mb}M"], check=True)

    script = (
        ISO_GUEST_SCRIPT
        .replace("__DEV_ARG__", " aegisdev" if args.dev else "")
        .replace("__WITH_SAMPLES__", "1" if args.with_samples else "0")
        .replace("__WITH_UPDATE__", "1" if with_update else "0")
    )

    append = "quiet console=tty0 loglevel=3 base norestore aegisdev aegispause"
    iso_bytes = 0
    ok = False
    try:
        rc, out = _run_guest_script(args, out_dir, initrd, disk, append, script, 480, extra_raw_disk=iso_path)
        print(out)
        if rc != 0:
            return rc
        ok = True
        for ln in out.splitlines():
            if ln.startswith("ISO_READY_BYTES="):
                iso_bytes = int(ln.split("=", 1)[1].strip())
    finally:
        if not ok and os.path.exists(iso_path):
            os.remove(iso_path)  # solo el .part nuestro; la ISO anterior queda intacta
    if os.path.isfile(iso_path):
        with retry_win32(open, iso_path, "r+b") as fh:
            fh.seek(32768)
            pvd = fh.read(96)
            if pvd[:6] == b"\x01CD001":
                pvd_bytes = int.from_bytes(pvd[80:84], "little") * 2048
                if iso_bytes <= 0 and pvd_bytes > 1024 * 1024:
                    scan_end = min(os.path.getsize(iso_path), pvd_bytes + 4 * 1024 * 1024)
                    last_nz = pvd_bytes
                    pos = pvd_bytes
                    fh.seek(pvd_bytes)
                    while pos < scan_end:
                        blk = fh.read(min(65536, scan_end - pos))
                        if not blk:
                            break
                        idx = len(blk) - 1
                        while idx >= 0 and blk[idx] == 0:
                            idx -= 1
                        if idx >= 0:
                            last_nz = pos + ((idx + 2048) // 2048) * 2048
                        pos += len(blk)
                    iso_bytes = last_nz
            if iso_bytes > 0:
                fh.truncate(iso_bytes)
    retry_win32(os.replace, iso_path, final_iso)
    print(f"HYBRID ISO COMPLETE: {final_iso} ({os.path.getsize(final_iso)} bytes)")
    return 0


def cmd_run_uefi(args):
    out_dir = os.path.abspath(args.out)
    img_path = os.path.abspath(args.img or os.path.join(out_dir, "aegis_usb.img"))
    if not os.path.isfile(img_path):
        raise RuntimeError(f"Imagen no encontrada: {img_path}")
    targets = [os.path.abspath(t) for t in (getattr(args, "target_img", None) or [])]
    for t in targets:
        if not os.path.isfile(t):
            raise RuntimeError(f"Disco destino no encontrado: {t}")
    qemu.check_ports()
    return qemu.run_vm(
        None, None, out_dir, None, gui=args.gui, uefi_disk=img_path,
        bios=getattr(args, "bios", False),
        extra_disks=[(t, getattr(args, "usb", False)) for t in targets],
        snapshot_boot=getattr(args, "snapshot", False),
    )


def cmd_wait(args):
    qemu.wait_serial(timeout=args.timeout or _boot_timeout(args, scale=False))
    print("SERIAL READY")
    return 0


def cmd_sh(args):
    out_dir = os.path.abspath(args.out)
    script = open(args.file, "r", encoding="utf-8").read() if args.file else (args.script or "")
    rc, out = qemu.run_sh(out_dir, script, timeout=args.timeout or _step_timeout(args, 180, scale=False))
    print(out)
    return rc


def cmd_shot(args):
    w, h = qemu.screendump(args.out)
    print(f"Saved {args.out} ({w}x{h})")
    return 0


def cmd_stop(args):
    qemu.stop_vm()
    return 0


def _safe_accel():
    try:
        return qemu.detect_accel()
    except Exception:  # solo informativo para build_info.json
        return None


def cmd_cores_lock(args):
    """Regenera cores.lock.json desde los .so/.zip ya bajados (sin red)."""
    so_dirs, zip_dirs = _cores_lock_dirs(os.path.abspath(args.out))
    try:
        lock = cores.build_lock(CORES_URLS, so_dirs=so_dirs, zip_dirs=zip_dirs)
    except cores.CoresLockError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 2
    cores.write_lock(lock)
    print(f"Escrito {cores.LOCK_PATH} ({len(lock['cores'])} nucleos).")
    return 0


def cmd_smoke_cores(args):
    """Prueba de humo de nucleos. Lanza su propia VM (como `run`, con serial) y espera el serial (como `wait`);
    con --attach usa la VM que ya corre. Termina en menos de --deadline s (defecto 600) y escribe <out>/smoke_cores.md."""
    out_dir = os.path.abspath(args.out)
    arcade = os.path.join(ROOT_DIR, "internal", "arcade")
    system_cores = smoke.parse_systems(os.path.join(arcade, "systems.go"))
    bios = smoke.parse_required_bios(os.path.join(arcade, "bios_catalog.go"))
    samples = os.path.join(out_dir, "staging", "arcade_samples")  # el servidor HTTP de la VM solo sirve <out>
    plan = smoke.plan_samples(samples, system_cores)
    bios_dir = os.path.join(samples, "bios")
    bios_files = sorted(os.listdir(bios_dir)) if os.path.isdir(bios_dir) else []
    script = smoke.build_guest_script(sorted(CORES_URLS), plan, bios, bios_files=bios_files, timeout=args.rom_timeout)
    print(f"smoke-cores: {len(CORES_URLS)} nucleos, {len(plan)} con ROM de muestra, {len(bios)} BIOS del catalogo.", flush=True)
    t0 = time.time()
    log = vmtest.Log()

    def _run(vm_run_sh, left):
        return vm_run_sh(script, timeout=max(60, int(left)))

    if args.attach:
        rc, out = _run(lambda s, timeout: qemu.run_sh(out_dir, s, timeout=timeout), args.timeout or args.deadline)
    else:
        initrd = os.path.join(out_dir, "aegis_initrd.gz")
        disk = os.path.join(out_dir, "aegis_disk.qcow2")
        append = "quiet console=tty0 loglevel=3 tce=sda1 aegisdev"
        with vmtest.Vm(log, out_dir, initrd=initrd, disk=disk, append=append) as vm:
            vm.wait_serial(timeout=args.boot_wait)
            log(f"serial listo a los {time.time() - t0:.0f} s")
            rc, out = _run(vm.sh, args.deadline - (time.time() - t0))
    report, fails = smoke.summarize(smoke.parse_output(out), bios)
    report += f"\nDuracion total: {time.time() - t0:.0f} s (tope {args.deadline} s).\n"
    with open(os.path.join(out_dir, "smoke_cores.md"), "w", encoding="utf-8", newline="\n") as fh:
        fh.write(report)
    print(report)
    return 1 if (rc != 0 or fails) else 0


def cmd_smoke_boot(args):
    """Arranca la ISO (copia temporal), mide ISO, HTTP, TV y RAM y falla si se pasa de build/budgets.json."""
    out_dir = os.path.abspath(args.out)
    iso = os.path.abspath(args.iso or os.path.join(out_dir, "aegis_os.iso"))
    shots = os.path.join(out_dir, "e2e")
    os.makedirs(shots, exist_ok=True)
    log = vmtest.Log(os.path.join(shots, "smoke_boot.log"))
    m = vmtest.boot_and_measure(log, out_dir, iso, shots, serial=not args.no_serial, settle=args.settle)
    m["accel"] = qemu.detect_accel()
    print(json.dumps(m, indent=2))
    if args.update_budgets:
        prev, prev_acc = {}, {}
        if os.path.isfile(vmtest.BUDGETS_PATH):
            old_b = vmtest.load_budgets()
            prev, prev_acc = old_b.get("measured", {}), old_b.get("by_accel", {})
        keep = {k: m[k] for k in ("iso_bytes", "ram_used_mb", "boot_http_s", "boot_tv_s") if m.get(k) is not None}
        b = vmtest.make_budgets({**prev, **keep}, accel=m["accel"], by_accel=prev_acc)
        vmtest.save_budgets(b)
        print("Escrito", vmtest.BUDGETS_PATH)
        bad = vmtest.check_budgets(m, {"iso_max_bytes": b["iso_max_bytes"]})
    else:
        bad = vmtest.check_budgets(m, vmtest.load_budgets())
        for k in ("boot_http_s", "boot_tv_s"):
            if m.get(k) is None:
                bad.append(f"{k}: no se alcanzo (HTTP 200 / TV dibujada)")
    for b_ in bad:
        print("FALLA:", b_)
    return 1 if bad else 0


def cmd_e2e_install(args):
    """Prueba de punta a punta del instalador en QEMU (ver aegis_build/e2e.py). Escribe <out>/e2e/e2e_install.md."""
    out_dir = os.path.abspath(args.out)
    iso = os.path.abspath(args.iso or os.path.join(out_dir, "aegis_os_dev.iso"))
    if not os.path.isfile(iso):
        raise RuntimeError(f"Falta la ISO {iso}. Crea una con shell por serial: aegisctl iso --dev --iso {iso}")
    cases = [c.strip() for c in args.cases.split(",") if c.strip()]
    log = vmtest.Log(os.path.join(out_dir, "e2e", "e2e.log"))
    os.makedirs(os.path.join(out_dir, "e2e"), exist_ok=True)
    w7 = [c for c in cases if c in e2e_w7.ALL_W7_CASES]
    rest = [c for c in cases if c not in w7]
    results = e2e.run_cases(out_dir, iso, rest, log, harden=_harden_guest_script) if rest else []
    if w7:
        results += e2e_w7.run_cases(out_dir, iso, w7, log, harden=_harden_guest_script)
    table = e2e.markdown_table(results)
    with open(os.path.join(out_dir, "e2e", "e2e_install.md"), "w", encoding="utf-8", newline="\n") as fh:
        fh.write(table)
    print(table)
    if args.clean:
        for name in os.listdir(os.path.join(out_dir, "e2e")):
            if name.endswith(".img"):
                os.remove(os.path.join(out_dir, "e2e", name))
        print("Discos virtuales borrados.")
    return 1 if any(r["status"] == "fallo" for r in results) else (3 if any(r["status"] == "bloqueado" for r in results) else 0)

def cmd_update_pack(args):
    """Crea un paquete de actualizacion (carpeta AEGIS_UPDATE) desde una carpeta con la forma de la ISO."""
    m = updpack.make_package(os.path.abspath(args.src), os.path.abspath(args.dest), args.version, base=args.base or None)
    print(f"Paquete {m['version']}: {len(m['files'])} archivos en el manifiesto, {m['_copied']} copiados -> {os.path.abspath(args.dest)}")
    return 0


def main(argv=None):
    p = argparse.ArgumentParser(description="Aegis Linux Phase 1 build and VM tool")
    p.add_argument("--out", default=DEFAULT_OUT, help="Directorio de salida/cache de build")
    p.add_argument("--extra-tcz", default=DEFAULT_EXTRA_TCZ, help="Cache TCZ previo para reutilizar")
    p.add_argument("--boot-timeout", type=int, default=None, help="Segundos hasta que la VM abre el serial (env AEGIS_BOOT_TIMEOUT; defecto 60, x3 con TCG)")
    p.add_argument("--step-timeout", type=int, default=None, help="Segundos maximos del script en la VM (env AEGIS_STEP_TIMEOUT; defecto segun el paso, x3 con TCG)")
    sub = p.add_subparsers(dest="cmd", required=True)

    p_build = sub.add_parser("build")
    p_build.add_argument("--allow-core-drift", action="store_true", help="Si un nucleo no coincide con cores.lock.json, avisa y sigue en vez de fallar")
    p_build.add_argument("--update-cores-lock", action="store_true", help="Regenera build/cores.lock.json con los .so de este build en vez de verificarlo")
    p_build.add_argument("--update-downloads-lock", action="store_true", help="Regenera build/downloads.lock.json (RetroArch.7z, yt-dlp, .tcz) en vez de verificarlo")
    p_pack = sub.add_parser("pack")
    sub.add_parser("cores-lock", help="Regenera build/cores.lock.json desde los .so/.zip ya bajados (sin red)")
    p_smoke = sub.add_parser("smoke-cores", help="Prueba de humo de nucleos dentro de la VM en marcha")
    p_smoke.add_argument("--rom-timeout", type=int, default=20, help="Segundos por juego de prueba")
    p_smoke.add_argument("--timeout", type=int, default=None, help="Segundos totales del script (solo con --attach)")
    p_smoke.add_argument("--deadline", type=int, default=600, help="Tope total en segundos, VM incluida")
    p_smoke.add_argument("--boot-wait", type=int, default=240, help="Segundos hasta el serial")
    p_smoke.add_argument("--attach", action="store_true", help="Usar la VM que ya corre (aegisctl run) en vez de lanzar una")
    p_sb = sub.add_parser("smoke-boot", help="Arranca la ISO y mide tamano, HTTP, TV y RAM contra build/budgets.json")
    p_sb.add_argument("--iso", default="")
    p_sb.add_argument("--no-serial", action="store_true", help="ISO publicable (sin shell): no mide la RAM")
    p_sb.add_argument("--settle", type=int, default=60, help="Segundos de reposo antes de medir la RAM")
    p_sb.add_argument("--update-budgets", action="store_true", help="Escribe budgets.json con lo medido mas 10 por ciento")
    p_e2e = sub.add_parser("e2e-install", help="Instalador de punta a punta en QEMU con discos virtuales")
    p_e2e.add_argument("--iso", default="", help="ISO con aegisdev (defecto <out>/aegis_os_dev.iso)")
    p_e2e.add_argument("--cases", default=",".join(e2e.ALL_CASES), help="Casos separados por coma: " + ",".join(tuple(e2e.ALL_CASES) + tuple(e2e_w7.ALL_W7_CASES)))
    p_e2e.add_argument("--clean", action="store_true", help="Borra los discos virtuales de <out>/e2e al terminar")
    p_up = sub.add_parser("update-pack", help="Crea un paquete de actualizacion (AEGIS_UPDATE) desde una carpeta con boot/ y aegis_tce/")
    p_up.add_argument("src", help="Carpeta con la forma de la ISO (boot/vmlinuz64, boot/aegis_initrd.gz, aegis_tce/optional)")
    p_up.add_argument("dest", help="Carpeta de salida (nueva o vacia)")
    p_up.add_argument("--version", required=True)
    p_up.add_argument("--base", default="", help="manifest.json o slot.info de la version instalada: los .tcz iguales no se copian (delta)")
    p_run = sub.add_parser("run")
    p_run.add_argument("--gui", action="store_true")
    p_img = sub.add_parser("image")
    p_img.add_argument("--img", default="")
    p_img.add_argument("--size-mb", type=int, default=1536)
    p_img.add_argument("--dev", action="store_true")
    p_img.add_argument("--with-samples", action="store_true")
    p_iso = sub.add_parser("iso")
    p_iso.add_argument("--iso", default="")
    p_iso.add_argument("--size-mb", type=int, default=1536)
    p_iso.add_argument("--dev", action="store_true")
    p_iso.add_argument("--with-samples", action="store_true")
    p_iso.add_argument("--update-version", default="", help="Mete aegis_update/ (manifest.json + manifest.sig) en la ISO: la hace actualizable (2 pasadas)")
    p_iso.add_argument("--update-pass2", action="store_true", help=argparse.SUPPRESS)  # interno: 2a pasada de --update-version
    p_iso.add_argument("--keys-dir", default="", help="Carpeta de claves para firmar aegis_update/ (defecto D:\\AegisOS\\keys)")
    p_iso.add_argument("--unsigned-update", action="store_true", help="aegis_update/ sin firma (solo version de desarrollo)")
    p_uefi = sub.add_parser("run-uefi")
    p_uefi.add_argument("--img", default="")
    p_uefi.add_argument("--gui", action="store_true")
    p_uefi.add_argument("--target-img", action="append", default=[], help="Disco virtual extra (repetible): sdb, sdc... NUNCA un disco real")
    p_uefi.add_argument("--bios", action="store_true", help="BIOS legado (SeaBIOS) en vez de UEFI")
    p_uefi.add_argument("--usb", action="store_true", help="Los discos --target-img se presentan como pendrive (extraible)")
    p_uefi.add_argument("--snapshot", action="store_true", help="El disco de arranque no se modifica (escrituras temporales)")
    p_wait = sub.add_parser("wait")
    p_wait.add_argument("--timeout", type=int, default=None, help="Segundos; por defecto --boot-timeout")
    p_sh = sub.add_parser("sh")
    p_sh.add_argument("script", nargs="?")
    p_sh.add_argument("--file")
    p_sh.add_argument("--timeout", type=int, default=None, help="Segundos; por defecto --step-timeout (180)")
    p_shot = sub.add_parser("shot")
    p_shot.add_argument("out")
    sub.add_parser("stop")

    for sp in (p_build, p_pack, p_img, p_iso):
        sp.add_argument("--publish", action="store_true", help="Build publicable: sin ROMs de muestra con derechos (arcade_samples)")

    args = p.parse_args(argv)
    if getattr(args, "publish", False) and getattr(args, "with_samples", False):
        p.error("--publish y --with-samples se excluyen: las ROMs de muestra no se publican")
    handlers = {
        "build": cmd_build,
        "pack": cmd_pack,
        "run": cmd_run,
        "image": cmd_image,
        "iso": cmd_iso,
        "run-uefi": cmd_run_uefi,
        "wait": cmd_wait,
        "sh": cmd_sh,
        "shot": cmd_shot,
        "stop": cmd_stop,
        "cores-lock": cmd_cores_lock,
        "smoke-cores": cmd_smoke_cores,
        "smoke-boot": cmd_smoke_boot,
        "e2e-install": cmd_e2e_install,
        "update-pack": cmd_update_pack,
    }
    return handlers[args.cmd](args)


if __name__ == "__main__":
    sys.exit(main())
