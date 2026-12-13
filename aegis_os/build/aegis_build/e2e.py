"""Prueba de punta a punta del instalador de Aegis OS en QEMU (`aegisctl e2e-install`).

Casos (matriz_verificacion.md, seccion 2):
  a      Instalar en un disco virtual vacio (UEFI), reiniciar desde ese disco: TV y aegisd arriba.
  b      Instalar otra vez encima de la instalacion anterior y volver a arrancar.
  b2     Igual, pero la instalacion vieja tiene OTRA forma (4 particiones con otros inicios y tamanos).
  c      Arrancar desde el disco instalado y pedir "instalar": debe dar `fuente_incompleta` y no tocar ningun disco.
  d      ISO dentro de un USB (exFAT, o FAT32 si falta mkfs.exfat): arranca y el USB no se ofrece como destino.
  e      Rufus modo ISO simulado (FAT32 con los archivos extraidos) y modo imagen/dd (la ISO escrita en un USB).
  f      Lo mismo que (a) en BIOS legado.

Solo discos virtuales dentro de <out>/e2e/ (qemu.drive_args rechaza discos fisicos y la unidad E:).
Se necesita una ISO con `aegisdev` (aegisctl iso --dev) para tener shell por el serial.
"""

import hashlib
import json
import struct
import uuid
import zlib
import os
import re
import shutil
import subprocess
import time

from . import qemu, vmtest
from .vmtest import Vm, http

MiB = 1024 * 1024
HEAD_BYTES = 130 * MiB  # tabla GPT + bios_grub + ESP (p1 y p2 del instalador); p3 lo escribe el sistema vivo
TAIL_BYTES = 1 * MiB  # copia de seguridad de la tabla GPT

VERIFY_SCRIPT = r"""DEV=__DEV__
B=$(basename ${DEV})
echo "PARTS=$(grep -c " ${B}[0-9][0-9]*$" /proc/partitions)"
echo "BLKID_BEGIN"; blkid ${DEV}[0-9]* 2>&1; echo "BLKID_END"
mkdir -p /tmp/v2 /tmp/v3
mount -o ro ${DEV}2 /tmp/v2 && echo "MOUNT2=ok" || echo "MOUNT2=fallo"
mount -o ro ${DEV}3 /tmp/v3 && echo "MOUNT3=ok" || echo "MOUNT3=fallo"
for f in boot/A/vmlinuz64 boot/A/aegis_initrd.gz boot/A/slot.info boot/grub/grubenv EFI/BOOT/BOOTX64.EFI boot/grub/grub.cfg; do
  [ -s "/tmp/v2/$f" ] && echo "FILE_OK=$f" || echo "FILE_FALTA=$f"
done
[ -d /tmp/v2/boot/B ] && echo "FILE_OK=boot/B/" || echo "FILE_FALTA=boot/B/"
[ -d /tmp/v3/tceB ] && echo "FILE_OK=tceB/" || echo "FILE_FALTA=tceB/"
# Wave 4b: two spaces. grub.cfg says tce=UUID=<uuid>/tce$boot_slot; grubenv says slot=A.
echo "GRUB_UUID=$(grep -o 'tce=UUID=[^ ]*' /tmp/v2/boot/grub/grub.cfg 2>/dev/null | head -n 1 | cut -d= -f3 | cut -d/ -f1)"
echo "GRUBENV=$(grep -a '^slot=' /tmp/v2/boot/grub/grubenv 2>/dev/null | head -n 1)"
[ -s /tmp/v3/tceA/optional/aegis.tcz ] && echo "FILE_OK=tceA/optional/aegis.tcz" || echo "FILE_FALTA=tceA/optional/aegis.tcz"
echo "TCZ_COUNT=$(ls /tmp/v3/tceA/optional/*.tcz 2>/dev/null | wc -l)"
echo "ONBOOT=$(cat /tmp/v3/tceA/onboot.lst 2>/dev/null | tr '\n' ' ')"
echo "SLOTINFO_FILES=$(grep -c '"sha256"' /tmp/v2/boot/A/slot.info 2>/dev/null)"
echo "MBR_GRUB=$(dd if=${DEV} bs=512 count=1 2>/dev/null | grep -ac GRUB)"
umount /tmp/v2 /tmp/v3 2>/dev/null
echo "VERIFY_FIN=1"
"""

PROBE_SCRIPT = r"""echo "LIVE_ROOT=$(cat /tmp/aegis_live_root_mnt 2>/dev/null)"
echo "LIVE_BOOT_DEV=$(cat /tmp/aegis_live_boot_dev 2>/dev/null)"
echo "LIVE_ISO=$(cat /tmp/aegis_live_iso_path 2>/dev/null)"
echo "CMDLINE_LIVE=$(grep -cw aegis_live /proc/cmdline)"
echo "SDB_MOUNTS=$(grep -c '^/dev/sdb' /proc/mounts)"
echo "AEGIS_UI=$(pidof aegis-ui | wc -w)"
echo "AEGISD=$(pidof aegisd | wc -w)"
echo "DISKS_BEGIN"; for d in /sys/block/sd*; do echo "$(basename $d) removable=$(cat $d/removable) size=$(cat $d/size)"; done; echo "DISKS_END"
echo "PROBE_FIN=1"
"""

# Disco preparado en una VM de apoyo (la imagen de build con las herramientas de disco): el USB con la ISO
# adentro (caso d) y la simulacion de Rufus modo ISO (caso e). /dev/sdb, /dev/sdc y /dev/sdd = usb, rufus, ISO.
PREP_SCRIPT = r"""set -e
mount /dev/sda1 /mnt/sda1 2>/dev/null || true
rm -rf /etc/sysconfig/tcedir
ln -s /mnt/sda1/tce /etc/sysconfig/tcedir
wget -qO /tmp/list_bd.txt http://10.0.2.2:18080/list_builder.txt
__FETCH_PKGS__ /tmp/list_bd.txt
chown -R tc:staff /mnt/sda1/tce
su - tc -c 'tce-load -i parted dosfstools e2fsprogs grub2-multi' >/tmp/prep_tce.log 2>&1 || { tail -n 30 /tmp/prep_tce.log; exit 1; }
[ -b /dev/sdb ] && [ -b /dev/sdc ] && [ -b /dev/sdd ] || { ls /dev/sd*; exit 1; }
set +e
(
wget -qO /tmp/list_ex.txt http://10.0.2.2:18080/list_exfat.txt
__FETCH_PKGS__ /tmp/list_ex.txt
chown -R tc:staff /mnt/sda1/tce
su - tc -c 'tce-load -i exfat-utils' >/tmp/prep_exfat.log 2>&1
) || echo "EXFAT_TOOLS=no_se_pudo_cargar"
set -e
KVER=$(uname -r)
depmod -a "$KVER" 2>/dev/null || true
FS=vfat
if modprobe exfat 2>/dev/null && { command -v mkfs.exfat || command -v mkexfatfs; } >/dev/null 2>&1; then FS=exfat; fi
echo "USB_FS=$FS"

mkdir -p /mnt/iso
mount -o ro /dev/sdd /mnt/iso
echo "ISO_TOP=$(ls -A /mnt/iso | tr '\n' ' ')"
[ -s /mnt/iso/EFI/BOOT/BOOTX64.EFI ] && echo "ISO_EFI_BOOT=si" || echo "ISO_EFI_BOOT=no"
[ -s /mnt/iso/EFI/boot/bootx64.efi ] && echo "ISO_EFI_BOOT=si_minusculas" || true

# --- d: USB con la ISO adentro (carpeta ISOs/)
parted -s /dev/sdb mklabel msdos
parted -s /dev/sdb mkpart primary 1MiB 100%
sleep 2; [ -b /dev/sdb1 ] || { mdev -s 2>/dev/null; sleep 1; }
[ -b /dev/sdb1 ] || { echo "ERROR: no aparece /dev/sdb1"; exit 1; }
if [ "$FS" = exfat ]; then
  { mkfs.exfat -n AEGISUSB /dev/sdb1 || mkexfatfs -n AEGISUSB /dev/sdb1; } >/tmp/mkfs_usb.log 2>&1 || { echo "USB_FS=vfat_por_fallo_de_mkfs_exfat"; FS=vfat; }
fi
[ "$FS" = exfat ] || mkfs.vfat -F 32 -n AEGISUSB /dev/sdb1 >/tmp/mkfs_usb.log 2>&1
mkdir -p /mnt/usbx
if [ "$FS" = exfat ]; then mount -t exfat /dev/sdb1 /mnt/usbx || { echo "ERROR: no monta exfat"; exit 1; }; else mount /dev/sdb1 /mnt/usbx; fi
mkdir -p /mnt/usbx/ISOs
dd if=/dev/sdd of=/mnt/usbx/ISOs/aegis_os.iso bs=1M 2>&1 | tail -n 1
sync
ls -l /mnt/usbx/ISOs
umount /mnt/usbx
echo "USB_FS_FINAL=$FS"

# --- e: Rufus modo ISO (GPT, una particion FAT32 con el contenido de la ISO extraido)
parted -s /dev/sdc mklabel gpt
parted -s /dev/sdc mkpart RUFUS fat32 1MiB 100%
parted -s /dev/sdc set 1 esp on
sleep 2; [ -b /dev/sdc1 ] || { mdev -s 2>/dev/null; sleep 1; }
[ -b /dev/sdc1 ] || { echo "ERROR: no aparece /dev/sdc1"; exit 1; }
mkfs.vfat -F 32 -n RUFUS /dev/sdc1 >/tmp/mkfs_rufus.log 2>&1
mkdir -p /mnt/rufus
mount /dev/sdc1 /mnt/rufus
cp -r /mnt/iso/. /mnt/rufus/ || { echo "ERROR: copia a la particion Rufus"; exit 1; }
if [ ! -s /mnt/rufus/EFI/BOOT/BOOTX64.EFI ] && [ ! -s /mnt/rufus/EFI/boot/bootx64.efi ]; then
  echo "RUFUS_CARGADOR=grub-install_por_falta_de_EFI_BOOT_en_la_ISO"
  grub-install --target=x86_64-efi --efi-directory=/mnt/rufus --boot-directory=/mnt/rufus/boot --removable --no-nvram --modules="part_gpt fat ext2 normal linux boot configfile all_video efi_gop efi_uga gfxterm iso9660" >/tmp/grub_rufus.log 2>&1 || { tail -n 20 /tmp/grub_rufus.log; exit 1; }
else
  echo "RUFUS_CARGADOR=el_de_la_ISO"
fi
find /mnt/rufus/EFI -maxdepth 2 2>/dev/null | head -n 10
sync
umount /mnt/rufus
umount /mnt/iso
echo "PREP_FIN=1"
"""


# ---------------------------------------------------------------- utilidades

def sha256_range(path, start=0, length=None):
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        fh.seek(start)
        left = length if length is not None else os.path.getsize(path) - start
        while left > 0:
            blk = fh.read(min(1 << 20, left))
            if not blk:
                break
            h.update(blk)
            left -= len(blk)
    return h.hexdigest()


def disk_fingerprint(path):
    """Huellas de lo que debe quedar intacto: cabecera (GPT+bios_grub+ESP), cola (GPT de respaldo) y tamano."""
    size = os.path.getsize(path)
    return {
        "size": size,
        "head": sha256_range(path, 0, min(HEAD_BYTES, size)),
        "tail": sha256_range(path, max(0, size - TAIL_BYTES), TAIL_BYTES),
    }


def disk_regions(path):
    """Huellas por zona (solo para el informe): GPT, bios_grub, ESP y GPT de respaldo."""
    size = os.path.getsize(path)
    return {
        "gpt": sha256_range(path, 0, 1 * MiB)[:16],
        "bios_grub": sha256_range(path, 1 * MiB, 1 * MiB)[:16],
        "esp": sha256_range(path, 2 * MiB, 128 * MiB)[:16],
        "tail": sha256_range(path, max(0, size - TAIL_BYTES), TAIL_BYTES)[:16],
    }


# Dentro de la VM, justo antes y despues del pedido de instalar: tabla GPT (primer MiB), p1, p2 y el GPT de respaldo.
# p3 queda fuera: es la particion de datos del sistema que esta corriendo y se escribe sola.
GUEST_HASH_SCRIPT = r"""D=__DEV__
echo "H_GPT=$(head -c 1048576 $D | md5sum | cut -c1-16)"
echo "H_P1=$(md5sum ${D}1 | cut -c1-16)"
echo "H_P2=$(md5sum ${D}2 | cut -c1-16)"
echo "H_TAIL=$(tail -c 1048576 $D | md5sum | cut -c1-16)"
echo "HASH_FIN=1"
"""


def parse_kv(out):
    """Pares CLAVE=valor de una salida de shell; FILE_OK/FILE_FALTA se juntan en listas."""
    kv = {"FILE_OK": [], "FILE_FALTA": []}
    for ln in out.splitlines():
        m = re.match(r"^([A-Z0-9_]+)=(.*)$", ln.strip())
        if not m:
            continue
        k, v = m.group(1), m.group(2)
        if k in ("FILE_OK", "FILE_FALTA"):
            kv[k].append(v)
        else:
            kv[k] = v
    return kv


def parse_blkid(out):
    """{dispositivo: {LABEL, UUID, TYPE}} desde las lineas de blkid."""
    res = {}
    for ln in out.splitlines():
        m = re.match(r"^(/dev/\S+?):\s*(.*)$", ln.strip())
        if m:
            res[m.group(1)] = dict(re.findall(r'(\w+)="([^"]*)"', m.group(2)))
    return res


def check_install_layout(kv, blk, expect_uuid=None):
    """Lista de fallas del disco recien instalado (vacia = bien). kv viene de VERIFY_SCRIPT."""
    bad = []
    if kv.get("PARTS") != "3":
        bad.append(f"particiones={kv.get('PARTS')} (se esperaban 3)")
    labels = [v.get("LABEL") for v in blk.values()]
    if labels.count("AEGIS_EFI") != 1 or labels.count("AEGIS_TCE") != 1:
        bad.append(f"etiquetas {labels}: debe haber exactamente 1 AEGIS_EFI y 1 AEGIS_TCE")
    p3 = next((v for v in blk.values() if v.get("LABEL") == "AEGIS_TCE"), {})
    if p3.get("TYPE") != "ext4":
        bad.append(f"p3 TYPE={p3.get('TYPE')} (se esperaba ext4)")
    p2 = next((v for v in blk.values() if v.get("LABEL") == "AEGIS_EFI"), {})
    if p2.get("TYPE") != "vfat":
        bad.append(f"p2 TYPE={p2.get('TYPE')} (se esperaba vfat)")
    if kv.get("FILE_FALTA"):
        bad.append("faltan archivos: " + ", ".join(kv["FILE_FALTA"]))
    if not p3.get("UUID") or kv.get("GRUB_UUID") != p3.get("UUID"):
        bad.append(f"el UUID de grub.cfg ({kv.get('GRUB_UUID')}) no es el de p3 ({p3.get('UUID')})")
    if expect_uuid and p3.get("UUID") != expect_uuid:
        bad.append(f"el UUID de p3 ({p3.get('UUID')}) no es el NewUUID del instalador ({expect_uuid})")
    if kv.get("GRUBENV") != "slot=A":
        bad.append(f"grubenv dice {kv.get('GRUBENV')!r} (se esperaba slot=A)")
    if int(kv.get("SLOTINFO_FILES", "0") or 0) < 10:
        bad.append(f"slot.info lista solo {kv.get('SLOTINFO_FILES')} archivos")
    if int(kv.get("TCZ_COUNT", "0") or 0) < 10:
        bad.append(f"solo {kv.get('TCZ_COUNT')} .tcz copiados")
    return bad


class Ctx:
    def __init__(self, out_dir, iso, log, harden=lambda s: s):
        self.out_dir, self.iso, self.log, self.harden = out_dir, iso, log, harden
        self.dir = os.path.join(out_dir, "e2e")
        os.makedirs(self.dir, exist_ok=True)
        self.results = []
        self.state = {}  # lo que un caso deja para el siguiente (UUID, ruta del disco instalado...)
        self.state_path = os.path.join(self.dir, "e2e_state.json")
        if os.path.isfile(self.state_path):
            with open(self.state_path, "r", encoding="utf-8") as fh:
                self.state = json.load(fh)

    def path(self, name):
        return os.path.join(self.dir, name)

    def new_disk(self, name, size):
        p = self.path(name)
        if os.path.exists(p):
            os.remove(p)
        subprocess.run([qemu.QEMU_IMG, "create", "-f", "raw", p, size], check=True, stdout=subprocess.DEVNULL)
        return p

    def save_state(self):
        with open(self.state_path, "w", encoding="utf-8") as fh:
            json.dump(self.state, fh, indent=2)

    def record(self, case, title, status, detail, secs, extra=None):
        row = {"case": case, "title": title, "status": status, "detail": detail, "secs": round(secs), "extra": extra or {}}
        self.results.append(row)
        self.log(f"=== {case}: {status} ({round(secs)} s) {detail}")
        path = self.path("e2e_results.json")
        old = []
        if os.path.isfile(path):
            with open(path, "r", encoding="utf-8") as fh:
                old = [r for r in json.load(fh) if r["case"] != case]
        with open(path, "w", encoding="utf-8") as fh:
            json.dump(old + [row], fh, indent=2, ensure_ascii=False)
        return row


def _tail_logs(vm):
    try:
        rc, out = vm.sh("tail -n 30 /tmp/aegisd.log 2>/dev/null; dmesg | tail -n 15; echo MOUNTS; grep -E '/dev/(sd|loop)' /proc/mounts | head -n 40; echo LOOPS; losetup -a 2>/dev/null | head -n 40", timeout=60)
        return out[-4000:]
    except Exception as exc:  # noqa: BLE001 - solo diagnostico
        return f"(sin diagnostico: {exc})"


def _wait_install(ctx, timeout):
    """Sondea /api/install/status. Devuelve (ok, estado)."""
    t0 = time.time()
    last_pct = -1
    st = {}
    while time.time() - t0 < timeout:
        qemu._check_vm_alive()
        code, obj = http("/api/install/status", timeout=10)
        st = (obj.get("install") if isinstance(obj, dict) else None) or {}
        if st.get("percent", 0) != last_pct:
            last_pct = st.get("percent", 0)
            ctx.log(f"instalacion: {last_pct}% {st.get('step', '')}")
        if st.get("error"):
            return False, st
        if st.get("done"):
            return True, st
        time.sleep(10)
    st["error"] = f"tiempo agotado ({timeout} s) esperando la instalacion"
    return False, st


def _install_on(ctx, vm, dev, label, shots):
    """Con la VM en vivo (ISO): comprueba la lista de discos, instala en `dev` y verifica el disco. -> (fallas, info)."""
    bad, info = [], {}
    vm.wait_serial(timeout=180)
    rc, out = vm.sh(PROBE_SCRIPT, timeout=90)
    probe = parse_kv(out)
    info["probe"] = {k: probe.get(k) for k in ("LIVE_ROOT", "LIVE_BOOT_DEV", "LIVE_ISO", "CMDLINE_LIVE")}
    if probe.get("CMDLINE_LIVE") != "1":
        bad.append("la VM no arranco en modo live (aegis_live)")
    code, obj = http("/api/install/disks")
    disks = ((obj.get("install") or {}).get("disks") if isinstance(obj, dict) else None) or []
    devs = [d["device"] for d in disks]
    info["disks_offered"] = devs
    info["boot_dev"] = ((obj.get("install") or {}).get("boot_dev") if isinstance(obj, dict) else None)
    if dev == "auto":
        # 0.9.0: con whpx QEMU puede numerar al reves (ISO = sdb, destino = sda). El destino es el unico disco que no es
        # el de arranque; el instalador no debe ofrecer el de arranque (se comprueba abajo).
        others = [d for d in devs if d != info["boot_dev"]]
        dev = others[0] if len(others) == 1 else "/dev/sdb"
        info["target_dev"] = dev
    if dev not in devs:
        bad.append(f"el instalador no ofrece {dev}: {devs}")
        return bad, info
    if info["boot_dev"] and info["boot_dev"] in devs:
        bad.append(f"el instalador ofrece el disco de arranque {info['boot_dev']}")
    t0 = time.time()
    code, obj = http("/api/install/start", {"device": dev, "copy_arcade": True}, timeout=60)
    if code != 200:
        bad.append(f"POST /api/install/start dio {code}: {obj}")
        return bad, info
    ok, st = _wait_install(ctx, 1800)
    info["install_secs"] = round(time.time() - t0)
    info["new_uuid"] = st.get("new_uuid")
    if not ok:
        bad.append(f"la instalacion fallo: {st.get('error')}")
        info["aegisd_log"] = _tail_logs(vm)
        return bad, info
    rc, out = vm.sh(VERIFY_SCRIPT.replace("__DEV__", dev), timeout=120)
    kv = parse_kv(out)
    blk = parse_blkid(out)
    info["layout"] = {k: kv.get(k) for k in ("PARTS", "TCZ_COUNT", "ONBOOT", "MBR_GRUB", "GRUB_UUID")}
    info["blkid"] = blk
    bad += check_install_layout(kv, blk, expect_uuid=st.get("new_uuid"))
    if kv.get("MBR_GRUB") in (None, "0"):
        bad.append("el MBR no tiene GRUB (grub-install i386-pc no dejo el cargador de BIOS)")
    return bad, info


def _boot_from_disk(ctx, label, disk, bios, shots, extra_disks=()):
    """Arranca SOLO desde el disco instalado (no se toca con snapshot: es el disco real de la prueba)."""
    with Vm(ctx.log, ctx.out_dir, uefi_disk=disk, bios=bios, extra_disks=list(extra_disks)) as vm:
        boot = vm.wait_boot(os.path.join(shots, label))
        info = {"http_s": boot["http_s"], "tv_s": boot["tv_s"], "screenshot": boot["png"]}
        bad = []
        if boot["http_s"] is None:
            bad.append("aegisd no respondio HTTP 200 desde el disco instalado")
        if boot["tv_s"] is None:
            bad.append("la TV no se dibujo desde el disco instalado")
        try:
            vm.wait_serial(timeout=120)
            rc, out = vm.sh(PROBE_SCRIPT, timeout=90)
            p = parse_kv(out)
            info["probe"] = {k: p.get(k) for k in ("CMDLINE_LIVE", "AEGIS_UI", "AEGISD")}
            if p.get("CMDLINE_LIVE") != "0":
                bad.append("el sistema arranco en modo live en vez de desde el disco")
            if p.get("AEGISD") in (None, "0"):
                bad.append("no hay proceso aegisd")
            if p.get("AEGIS_UI") in (None, "0"):
                bad.append("no hay proceso aegis-ui")
        except Exception as exc:  # noqa: BLE001
            bad.append(f"sin shell por el serial en el sistema instalado: {exc}")
        return bad, info


# ---------------------------------------------------------------- casos

def case_install(ctx, case, title, bios):
    """(a) y (f): instalar en disco vacio y arrancar desde el. Deja el disco para (b) y (c)."""
    t0 = time.time()
    shots = ctx.dir
    tag = "bios" if bios else "uefi"
    disk = ctx.new_disk(f"destino_{tag}.img", "3G")
    iso_before = vmtest_hash(ctx.iso)
    bad, info = [], {}
    try:
        with Vm(ctx.log, ctx.out_dir, uefi_disk=ctx.iso, bios=bios, snapshot_boot=True, extra_disks=[disk]) as vm:
            boot = vm.wait_boot(os.path.join(shots, f"{case}_live"))
            info["live_boot"] = {"http_s": boot["http_s"], "tv_s": boot["tv_s"], "screenshot": boot["png"]}
            if boot["http_s"] is None or boot["tv_s"] is None:
                bad.append(f"la ISO en {tag.upper()} no llego a HTTP 200 y TV (http={boot['http_s']}, tv={boot['tv_s']})")
                info["aegisd_log"] = "(sin shell)"
            else:
                b, i = _install_on(ctx, vm, "auto", case, shots)
                bad += b
                info.update(i)
        if not bad:
            ctx.state[f"installed_{tag}"] = disk
            ctx.state[f"uuid_{tag}"] = info.get("new_uuid")
            ctx.save_state()
            b, i = _boot_from_disk(ctx, f"{case}_disk", disk, bios, shots)
            bad += b
            info["disk_boot"] = i
        if vmtest_hash(ctx.iso) != iso_before:
            bad.append("la ISO original cambio durante la prueba")
    except MemoryError as exc:
        return ctx.record(case, title, "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


def case_reinstall(ctx):
    """(b) Instalar encima de una instalacion anterior (el mismo disco) y arrancar de nuevo."""
    case, title = "b", "Reinstalar encima de una instalacion vieja (UEFI)"
    t0 = time.time()
    disk = ctx.state.get("installed_uefi")
    if not disk or not os.path.isfile(disk):
        return ctx.record(case, title, "omitido", "falta el disco instalado del caso (a)", 0)
    old_uuid = ctx.state.get("uuid_uefi")
    bad, info = [], {}
    try:
        with Vm(ctx.log, ctx.out_dir, uefi_disk=ctx.iso, snapshot_boot=True, extra_disks=[disk]) as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, "b_live"))
            if boot["http_s"] is None or boot["tv_s"] is None:
                bad.append("la ISO no arranco con el disco viejo conectado")
            else:
                vm.wait_serial(timeout=180)
                rc, out = vm.sh(PROBE_SCRIPT, timeout=90)
                probe = parse_kv(out)
                info["probe"] = {k: probe.get(k) for k in ("LIVE_ROOT", "LIVE_BOOT_DEV", "SDB_MOUNTS")}
                if probe.get("SDB_MOUNTS") not in ("0", None):
                    bad.append(f"el sistema vivo monto la instalacion vieja ({probe.get('SDB_MOUNTS')} montajes de /dev/sdb)")
                if probe.get("LIVE_BOOT_DEV") != "/dev/sda":
                    bad.append(f"con una instalacion vieja en sdb la sonda eligio {probe.get('LIVE_BOOT_DEV')} y no /dev/sda (la ISO)")
                b, i = _install_on(ctx, vm, "/dev/sdb", case, ctx.dir)
                bad += b
                info.update(i)
                if old_uuid and info.get("new_uuid") == old_uuid:
                    bad.append("el UUID no cambio al reinstalar")
        if not bad:
            ctx.state["uuid_uefi"] = info.get("new_uuid")
            ctx.save_state()
            b, i = _boot_from_disk(ctx, "b_disk", disk, False, ctx.dir)
            bad += b
            info["disk_boot"] = i
    except MemoryError as exc:
        return ctx.record(case, title, "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


def make_old_gpt(path, parts):
    """M-1: escribe en el disco raw `path` una tabla GPT valida con `parts` = [(inicio_MiB, fin_MiB o None)].
    Solo la tabla (sin sistemas de archivos): basta para que el kernel vea una instalacion vieja de otra forma."""
    total = os.path.getsize(path) // 512
    entries = bytearray(128 * 128)
    linux_fs = uuid.UUID("0FC63DAF-8483-4772-8E79-3D69D8477DE4").bytes_le
    for i, (a, b) in enumerate(parts):
        first = a * MiB // 512
        last = (total - 34) if b is None else (b * MiB // 512 - 1)
        entries[i * 128:(i + 1) * 128] = linux_fs + uuid.uuid4().bytes_le + struct.pack("<QQQ", first, last, 0) + f"viejo{i + 1}".encode("utf-16-le").ljust(72, b"\0")
    ecrc = zlib.crc32(bytes(entries)) & 0xFFFFFFFF

    def header(cur, other, ent_lba):
        h = bytearray(92)
        h[0:8] = b"EFI PART"
        struct.pack_into("<IIIIQQQQ", h, 8, 0x00010000, 92, 0, 0, cur, other, 34, total - 34)
        h[56:72] = uuid.UUID(int=0x5A5A5A5A).bytes_le
        struct.pack_into("<QIII", h, 72, ent_lba, 128, 128, ecrc)
        struct.pack_into("<I", h, 16, zlib.crc32(bytes(h)) & 0xFFFFFFFF)
        return bytes(h).ljust(512, b"\0")

    mbr = bytearray(512)
    mbr[446:462] = struct.pack("<BBBBBBBBII", 0, 0, 2, 0, 0xEE, 0xFF, 0xFF, 0xFF, 1, min(total - 1, 0xFFFFFFFF))
    mbr[510:512] = b"\x55\xAA"
    with open(path, "r+b") as fh:
        fh.write(bytes(mbr))
        fh.write(header(1, total - 1, 2))
        fh.write(bytes(entries))
        fh.seek((total - 33) * 512)
        fh.write(bytes(entries))
        fh.write(header(total - 1, 1, total - 33))


def case_reinstall_other_shape(ctx):
    """(b2) M-1: la instalacion vieja tiene 4 particiones con otros inicios y tamanos. El kernel las ve al arrancar:
    el instalador debe esperar a que vea la tabla nueva (o fallar claro) y no formatear en el lugar viejo."""
    case, title = "b2", "Reinstalar encima de una instalacion vieja de OTRA forma (4 particiones)"
    t0 = time.time()
    disk = ctx.new_disk("destino_viejo.img", "3G")
    make_old_gpt(disk, [(1, 64), (64, 700), (700, 1400), (1400, None)])
    bad, info = [], {}
    try:
        with Vm(ctx.log, ctx.out_dir, uefi_disk=ctx.iso, snapshot_boot=True, extra_disks=[disk]) as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, "b2_live"))
            if boot["http_s"] is None or boot["tv_s"] is None:
                bad.append("la ISO no arranco con el disco viejo conectado")
            else:
                vm.wait_serial(timeout=180)
                rc, out = vm.sh('echo "OLD_PARTS=$(grep -c " sdb[0-9][0-9]*$" /proc/partitions)"', timeout=60)
                info["old_parts_seen"] = parse_kv(out).get("OLD_PARTS")
                if info["old_parts_seen"] != "4":
                    bad.append(f"el sistema vivo no ve las 4 particiones viejas ({info['old_parts_seen']})")
                b, i = _install_on(ctx, vm, "/dev/sdb", case, ctx.dir)
                bad += b
                info.update(i)
        if not bad:
            b, i = _boot_from_disk(ctx, "b2_disk", disk, False, ctx.dir)
            bad += b
            info["disk_boot"] = i
    except MemoryError as exc:
        return ctx.record(case, title, "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)

def case_boot_installed_then_install(ctx):
    """(c) Arrancar desde el disco instalado y pedir instalar: fuente_incompleta y ningun disco tocado."""
    case, title = "c", "Arrancar el disco instalado y pedir 'instalar'"
    t0 = time.time()
    disk = ctx.state.get("installed_uefi")
    if not disk or not os.path.isfile(disk):
        return ctx.record(case, title, "omitido", "falta el disco instalado del caso (a)", 0)
    other = ctx.new_disk("otro.img", "2G")
    bad, info = [], {}
    before_boot, before_other = disk_fingerprint(disk), sha256_range(other)
    regions_before = disk_regions(disk)
    try:
        with Vm(ctx.log, ctx.out_dir, uefi_disk=disk, extra_disks=[other]) as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, "c_disk"))
            info["boot"] = {"http_s": boot["http_s"], "tv_s": boot["tv_s"]}
            if boot["http_s"] is None:
                bad.append("el sistema instalado no respondio HTTP 200")
            else:
                vm.wait_serial(timeout=180)
                rc, out = vm.sh(PROBE_SCRIPT, timeout=90)
                p = parse_kv(out)
                info["probe"] = {k: p.get(k) for k in ("CMDLINE_LIVE", "LIVE_ROOT")}
                code, obj = http("/api/install/disks")
                disks = ((obj.get("install") or {}).get("disks") if isinstance(obj, dict) else None) or []
                info["disks_offered"] = [d["device"] for d in disks]
                rc, out = vm.sh(GUEST_HASH_SCRIPT.replace("__DEV__", "/dev/sda"), timeout=180)
                h_before = {k: v for k, v in parse_kv(out).items() if k.startswith("H_")}
                for dev in ("/dev/sdb", "/dev/sda"):
                    code, obj = http("/api/install/start", {"device": dev}, timeout=60)
                    err = (obj.get("error") if isinstance(obj, dict) else str(obj)) or ""
                    active = bool(((obj.get("install") or {}).get("active")) if isinstance(obj, dict) else False)
                    info[f"start_{dev}"] = {"http": code, "error": err[:300], "active": active}
                    if code == 200 or active:
                        bad.append(f"POST install {dev} se acepto (HTTP {code}): el instalador arranco sin fuente")
                    elif dev == "/dev/sdb" and not err.startswith("fuente_incompleta"):
                        bad.append(f"POST install /dev/sdb dio '{err[:120]}' y no fuente_incompleta")
                    elif dev == "/dev/sda" and not re.match(r"^(ineligible_target_disk|destino_es_el_medio_live|fuente_incompleta)", err):
                        bad.append(f"POST install /dev/sda dio '{err[:120]}'")
                time.sleep(5)
                code, obj = http("/api/install/status")
                st = (obj.get("install") if isinstance(obj, dict) else None) or {}
                if st.get("active"):
                    bad.append("el instalador quedo activo")
                rc, out = vm.sh(GUEST_HASH_SCRIPT.replace("__DEV__", "/dev/sda"), timeout=180)
                h_after = {k: v for k, v in parse_kv(out).items() if k.startswith("H_")}
                info["guest_hash_before"], info["guest_hash_after"] = h_before, h_after
                if len(h_before) != 4 or not all(h_before.values()) or h_before != h_after:
                    bad.append(f"el disco instalado cambio con el pedido de instalar: {h_before} -> {h_after}")
        after_boot, after_other = disk_fingerprint(disk), sha256_range(other)
        info["other_disk_unchanged"] = after_other == before_other
        info["boot_disk_head_tail_unchanged"] = (after_boot["head"], after_boot["tail"]) == (before_boot["head"], before_boot["tail"])
        if after_other != before_other:
            bad.append("el segundo disco (vacio) cambio")
        # Solo informativo: un arranque normal del disco instalado escribe en el (OVMF/GRUB o el bit "sucio" de la FAT).
        # Lo que cuenta es la huella dentro de la VM, justo antes y despues del pedido de instalar.
        info["host_regions_before"], info["host_regions_after"] = regions_before, disk_regions(disk)
    except MemoryError as exc:
        return ctx.record(case, title, "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


def _install_list(out_dir):
    """Baja exfat-utils y sus dependencias al cache http de la VM (best effort). Escribe <out>/list_exfat.txt."""
    from . import tczrepo
    try:
        tree, _c, _d = tczrepo.sync_packages(["exfat-utils"], os.path.join(out_dir, "tcz"))
    except Exception as exc:  # noqa: BLE001
        return f"sin exfat-utils ({exc})"
    with open(os.path.join(out_dir, "list_exfat.txt"), "w", encoding="utf-8", newline="\n") as fh:
        fh.write("\n".join(tree) + "\n")
    return None


def prepare_usb_images(ctx):
    """VM de apoyo: arma usb_iso.img (ISO adentro de un USB) y rufus.img (modo ISO). Devuelve (ok, salida)."""
    exfat_err = _install_list(ctx.out_dir)
    if exfat_err:
        ctx.log(f"AVISO: {exfat_err}; el USB sera FAT32.")
        with open(os.path.join(ctx.out_dir, "list_exfat.txt"), "w", encoding="utf-8", newline="\n") as fh:
            fh.write("")
    usb = ctx.new_disk("usb_iso.img", "1536M")
    rufus = ctx.new_disk("rufus.img", "1536M")
    script = ctx.harden(PREP_SCRIPT)
    init = os.path.join(ctx.out_dir, "aegis_initrd.gz")
    disk = os.path.join(ctx.out_dir, "aegis_disk.qcow2")
    append = "quiet console=tty0 loglevel=3 base norestore aegisdev aegispause"
    with Vm(ctx.log, ctx.out_dir, initrd=init, disk=disk, append=append, extra_disks=[usb, rufus, (ctx.iso, False, True)]) as vm:
        vm.wait_serial(timeout=240)
        rc, out = vm.sh(script, timeout=1500)
    return rc == 0 and "PREP_FIN=1" in out, out


def case_usb_iso(ctx):
    """(d) ISO dentro de un USB. Arranque directo del kernel con aegis_live=1: solo el USB tiene la ISO."""
    case, title = "d", "ISO dentro de un USB (exFAT)"
    t0 = time.time()
    usb = ctx.path("usb_iso.img")
    if not os.path.isfile(usb):
        return ctx.record(case, title, "omitido", "falta usb_iso.img (corre la preparacion)", 0)
    target = ctx.new_disk("destino_d.img", "2G")
    bad, info = [], {}
    fp = disk_fingerprint(usb)
    init = os.path.join(ctx.out_dir, "aegis_initrd.gz")
    append = "quiet console=tty0 loglevel=3 aegis_live=1 base aegisdev"
    try:
        with Vm(ctx.log, ctx.out_dir, initrd=init, append=append, extra_disks=[(usb, False, True), target], vga="std") as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, "d_live"))
            info["boot"] = {"http_s": boot["http_s"], "tv_s": boot["tv_s"], "screenshot": boot["png"]}
            if boot["http_s"] is None:
                bad.append("la ISO dentro del USB no llego a HTTP 200")
            if boot["tv_s"] is None:
                bad.append("la TV no se dibujo")
            if boot["http_s"] is not None:
                vm.wait_serial(timeout=180)
                rc, out = vm.sh(PROBE_SCRIPT, timeout=90)
                p = parse_kv(out)
                info["probe"] = {k: p.get(k) for k in ("LIVE_ROOT", "LIVE_BOOT_DEV", "LIVE_ISO", "AEGIS_UI", "AEGISD")}
                info["disks_probe"] = out[out.find("DISKS_BEGIN"):out.find("DISKS_END")]
                if not p.get("LIVE_ISO"):
                    bad.append("la sonda no uso la rama 'ISO dentro de un USB' (no hay /tmp/aegis_live_iso_path)")
                if p.get("LIVE_BOOT_DEV") != "/dev/sda":
                    bad.append(f"disco de arranque detectado {p.get('LIVE_BOOT_DEV')} (se esperaba /dev/sda, el USB)")
                code, obj = http("/api/install/disks")
                disks = ((obj.get("install") or {}).get("disks") if isinstance(obj, dict) else None) or []
                devs = [d["device"] for d in disks]
                info["disks_offered"] = devs
                if "/dev/sda" in devs:
                    bad.append("el instalador ofrece el USB (/dev/sda) como destino")
                if "/dev/sdb" not in devs:
                    bad.append("el instalador no ofrece el disco destino /dev/sdb")
                code, obj = http("/api/install/start", {"device": "/dev/sda"}, timeout=60)
                info["start_usb"] = {"http": code, "error": ((obj.get("error") if isinstance(obj, dict) else "") or "")[:200]}
                if code == 200:
                    bad.append("POST install sobre el USB de origen fue aceptado")
        if disk_fingerprint(usb) != fp:
            info["usb_changed_note"] = "el USB cambio (se monta de solo lectura; revisar)"
            bad.append("el USB con la ISO cambio durante la prueba")
    except MemoryError as exc:
        return ctx.record(case, title, "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


def case_rufus_iso(ctx):
    """(e1) Rufus modo ISO simulado: FAT32 con los archivos extraidos."""
    case, title = "e1", "Rufus modo ISO simulado (FAT32 con archivos extraidos)"
    t0 = time.time()
    rufus = ctx.path("rufus.img")
    if not os.path.isfile(rufus):
        return ctx.record(case, title, "omitido", "falta rufus.img (corre la preparacion)", 0)
    target = ctx.new_disk("destino_e.img", "2G")
    bad, info = [], {}
    try:
        with Vm(ctx.log, ctx.out_dir, uefi_disk=rufus, snapshot_boot=True, extra_disks=[target]) as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, "e1_live"))
            info["boot"] = {"http_s": boot["http_s"], "tv_s": boot["tv_s"], "screenshot": boot["png"]}
            if boot["http_s"] is None or boot["tv_s"] is None:
                bad.append(f"el pendrive Rufus-ISO no arranco (http={boot['http_s']}, tv={boot['tv_s']})")
            if boot["http_s"] is not None:
                vm.wait_serial(timeout=180)
                rc, out = vm.sh(PROBE_SCRIPT, timeout=90)
                p = parse_kv(out)
                info["probe"] = {k: p.get(k) for k in ("LIVE_ROOT", "LIVE_BOOT_DEV", "LIVE_ISO")}
                if p.get("LIVE_BOOT_DEV") != "/dev/sda":
                    bad.append(f"disco de arranque detectado {p.get('LIVE_BOOT_DEV')} (se esperaba /dev/sda)")
                code, obj = http("/api/install/disks")
                disks = ((obj.get("install") or {}).get("disks") if isinstance(obj, dict) else None) or []
                devs = [d["device"] for d in disks]
                info["disks_offered"] = devs
                if "/dev/sda" in devs:
                    bad.append("el instalador ofrece el pendrive Rufus como destino")
    except MemoryError as exc:
        return ctx.record(case, title, "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


def case_dd_usb(ctx):
    """(e2) Rufus/dd modo imagen: la ISO escrita tal cual en un pendrive (aqui: usb-storage extraible)."""
    case, title = "e2", "Rufus/dd modo imagen: la ISO en un pendrive (usb-storage)"
    t0 = time.time()
    target = ctx.new_disk("destino_e2.img", "2G")
    bad, info = [], {}
    try:
        with Vm(ctx.log, ctx.out_dir, uefi_disk=ctx.iso, snapshot_boot=True, boot_usb=True, extra_disks=[target]) as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, "e2_live"))
            info["boot"] = {"http_s": boot["http_s"], "tv_s": boot["tv_s"], "screenshot": boot["png"]}
            if boot["http_s"] is None or boot["tv_s"] is None:
                bad.append(f"la ISO en un pendrive no arranco (http={boot['http_s']}, tv={boot['tv_s']})")
            if boot["http_s"] is not None:
                vm.wait_serial(timeout=180)
                rc, out = vm.sh(PROBE_SCRIPT, timeout=90)
                p = parse_kv(out)
                info["probe"] = {k: p.get(k) for k in ("LIVE_ROOT", "LIVE_BOOT_DEV", "CMDLINE_LIVE")}
                code, obj = http("/api/install/disks")
                inst = (obj.get("install") or {}) if isinstance(obj, dict) else {}
                devs = [d["device"] for d in inst.get("disks") or []]
                info["disks_offered"], info["boot_dev"] = devs, inst.get("boot_dev")
                if inst.get("boot_dev") and inst["boot_dev"] in devs:
                    bad.append("el instalador ofrece el pendrive de arranque como destino")
                if not devs:
                    bad.append("el instalador no ofrece ningun disco destino")
    except MemoryError as exc:
        return ctx.record(case, title, "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        bad.append(f"excepcion: {exc!r}")
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


# ---------------------------------------------------------------- 4b: actualizar y volver atras

# Dentro del sistema instalado (espacio A): arma un paquete delta en <datos>/AEGIS_UPDATE con el kernel y el initrd del
# espacio A (mismos bytes, otra version). Los .tcz no se copian: el manifiesto los lista y el sistema los enlaza.
# __BAD__=1: el initrd es basura (4 KB) y el manifiesto lleva su SHA-256, asi que el paquete es valido pero no arranca.
UPDATE_PKG_SCRIPT = r"""D=$(dirname "$(readlink -f /etc/sysconfig/tcedir)")
echo "DATA_ROOT=$D"
EFI=$(awk '$2=="'$D'" {print $1; exit}' /proc/mounts | sed 's/3$/2/')
echo "EFI_DEV=$EFI"
mkdir -p /tmp/efiro && mount -o ro "$EFI" /tmp/efiro || { echo "PKG_FALLO=mount"; exit 1; }
PK="$D/AEGIS_UPDATE"; rm -rf "$PK"; mkdir -p "$PK/boot"
cp /tmp/efiro/boot/A/vmlinuz64 "$PK/boot/vmlinuz64"
cp /tmp/efiro/boot/A/aegis_initrd.gz "$PK/boot/aegis_initrd.gz"
cp "$D/tceA/onboot.lst" "$PK/onboot.lst"
sed -e 's/"version": "[^"]*"/"version": "9.9.9-e2e"/' /tmp/efiro/boot/A/slot.info > "$PK/manifest.json"
if [ "__BAD__" = "1" ]; then
  head -c 4096 /dev/zero > "$PK/boot/aegis_initrd.gz"
  SHA=__ZERO_SHA__; SZ=$(wc -c < "$PK/boot/aegis_initrd.gz" | tr -d ' ')
  N=$(grep -n '"path": "boot/aegis_initrd.gz"' "$PK/manifest.json" | cut -d: -f1)
  sed -e "$((N+1))s/\"sha256\": \"[^\"]*\"/\"sha256\": \"$SHA\"/" -e "$((N+2))s/\"size\": [0-9]*/\"size\": $SZ/" "$PK/manifest.json" > "$PK/manifest.new" && mv "$PK/manifest.new" "$PK/manifest.json"
fi
echo "PKG_ENTRY=$(grep -A3 'aegis_initrd' "$PK/manifest.json" | tr -d '\n ')"
echo "PKG_FILES=$(grep -c '"sha256"' "$PK/manifest.json")"
echo "PKG_VERSION=$(grep -m1 '"version"' "$PK/manifest.json" | tr -d ' ,"')"
umount /tmp/efiro
echo "PKG_FIN=1"
"""

# Huella de lo que hay en el espacio indicado (EFI y datos): cambia si alguien toca un byte.
SLOT_SUM_SCRIPT = r"""D=$(dirname "$(readlink -f /etc/sysconfig/tcedir)")
EFI=$(awk '$2=="'$D'" {print $1; exit}' /proc/mounts | sed 's/3$/2/')
mkdir -p /tmp/efiro && mount -o ro "$EFI" /tmp/efiro || { echo "SUM_FALLO=mount"; exit 1; }
echo "SUM___S__=$( (cd /tmp/efiro/boot/__S__ && md5sum vmlinuz64 aegis_initrd.gz slot.info) 2>/dev/null | md5sum | cut -c1-24)"
echo "SUM_TCZ___S__=$( (cd $D/tce__S__/optional && ls -l | sed 's/^[^ ]* *[0-9]* [^ ]* *[^ ]* *//' | sort) 2>/dev/null | md5sum | cut -c1-24)"
echo "TCZ_N___S__=$(ls $D/tce__S__/optional/*.tcz 2>/dev/null | wc -l)"
echo "GRUBENV=$(grep -a -E '^(slot|trial|tries|failed)=' /tmp/efiro/boot/grub/grubenv 2>/dev/null | tr '\n' ' ')"
umount /tmp/efiro
echo "SUM_FIN=1"
"""

CMDLINE_SCRIPT = r"""echo "CMDLINE_SLOT=$(grep -o 'aegis_slot=[AB]' /proc/cmdline)"
echo "CMDLINE_TCE=$(grep -o 'tce=[^ ]*' /proc/cmdline)"
echo "TCEDIR=$(readlink -f /etc/sysconfig/tcedir)"
echo "CMD_FIN=1"
"""


def _gpost(vm, path, body):
    """POST desde DENTRO de la VM (127.0.0.1): apply, rollback y reboot solo aceptan loopback o PIN. -> (codigo, objeto)."""
    data = json.dumps(body).replace("'", "")
    rc, out = vm.sh(f"wget -qO- --header 'Content-Type: application/json' --post-data '{data}' http://127.0.0.1:8765{path}; echo WGET_RC=$?", timeout=90)
    m = re.search(r"(\{.*\})", out, re.S)
    try:
        obj = json.loads(m.group(1)) if m else out[-200:]
    except ValueError:
        obj = out[-200:]
    return (200 if isinstance(obj, dict) else 0), obj


def _safe_mode_on():
    """True si /api/status dice safe_mode.active (la TV en modo seguro no cuenta como TV sana)."""
    code, obj = http("/api/status", timeout=10)
    return bool(isinstance(obj, dict) and (obj.get("safe_mode") or {}).get("active"))


def _tv_ok(ctx, png, timeout=180):
    """Espera la TV dibujada (no solo el proceso) y comprueba que no este en modo seguro."""
    t0 = time.time()
    while time.time() - t0 < timeout:
        try:
            stats = qemu.screen_check(png)
        except (OSError, RuntimeError):
            stats = None
        if stats and vmtest.tv_drawn(stats):
            return not _safe_mode_on()
        time.sleep(8)
    return False


EFI_RW_SCRIPT = r"""D=$(dirname "$(readlink -f /etc/sysconfig/tcedir)")
EFI=$(awk '$2=="'$D'" {print $1; exit}' /proc/mounts | sed 's/3$/2/')
mkdir -p /tmp/efirw && mount "$EFI" /tmp/efirw || { echo "EFI_FALLO=mount"; exit 1; }
__CMDS__
sync
umount /tmp/efirw
echo "EFI_FIN=1"
(sleep 2; reboot) >/dev/null 2>&1 &
"""


def _upd():
    """El objeto "update" de GET /api/update/status, o {} si no contesta."""
    code, obj = http("/api/update/status", timeout=15)
    return (obj.get("update") if isinstance(obj, dict) else None) or {}


def _wait_update(pred, timeout, log, label, poll=8):
    """Espera hasta que pred(update) sea cierto. Devuelve (ok, ultimo update)."""
    t0, up = time.time(), {}
    while time.time() - t0 < timeout:
        qemu._check_vm_alive()
        up = _upd() or up
        if up and pred(up):
            return True, up
        time.sleep(poll)
    log(f"{label}: tiempo agotado; ultimo estado {json.dumps(up)[:300]}")
    return False, up


def _slot_sum(vm, slot):
    rc, out = vm.sh(SLOT_SUM_SCRIPT.replace("__S__", slot), timeout=120)
    return parse_kv(out)


def _boot_wait(vm, ctx, label, serial_timeout=300):
    """Despues de un reinicio dentro de la misma VM: espera HTTP 200 y el serial. Devuelve los segundos hasta HTTP."""
    t0 = time.time()
    while time.time() - t0 < 600:
        qemu._check_vm_alive()
        code, _ = http("/api/status", timeout=5)
        if code == 200:
            break
        time.sleep(6)
    else:
        return None
    secs = round(time.time() - t0)
    ctx.log(f"{label}: HTTP 200 a los {secs} s tras el reinicio")
    vm.wait_serial(timeout=serial_timeout)
    return secs


def _wait_slot(vm, ctx, label, want):
    """Espera el reinicio y comprueba en que espacio corre. want: lista de espacios aceptados. -> (ok, slot)."""
    secs = _boot_wait(vm, ctx, label)
    if secs is None:
        return False, None
    rc, out = vm.sh(CMDLINE_SCRIPT, timeout=60)
    slot = (parse_kv(out).get("CMDLINE_SLOT") or "")[-1:]
    return slot in want, slot


def _grubenv_loss(vm, ctx, case, info):
    """G-1 (despues de g, con A activo y B valido): (1) grubenv renombrado a grubenv.new por un corte de luz: arranca y
    aegisd lo recupera; (2) sin grubenv y con A sin kernel: GRUB arranca B, que si tiene kernel."""
    bad = []
    vm.sh(EFI_RW_SCRIPT.replace("__CMDS__", "mv /tmp/efirw/boot/grub/grubenv /tmp/efirw/boot/grub/grubenv.new"), timeout=90)
    time.sleep(10)
    ok, slot = _wait_slot(vm, ctx, "sin grubenv (.new)", ("A",))
    info["g1_new_slot"] = slot
    if not ok:
        bad.append(f"con grubenv.new GRUB no arranco A (arranco {slot})")
        return bad
    ok, up = _wait_update(lambda u: u.get("supported") is True and u.get("active") == "A", 240, ctx.log, "grubenv recuperado")
    if not ok:
        bad.append(f"aegisd no recupero grubenv.new: {up.get('reason')} {up.get('state')}")
    vm.sh(EFI_RW_SCRIPT.replace("__CMDS__", "rm -f /tmp/efirw/boot/grub/grubenv /tmp/efirw/boot/grub/grubenv.new /tmp/efirw/boot/A/vmlinuz64"), timeout=90)
    time.sleep(10)
    ok, slot = _wait_slot(vm, ctx, "sin grubenv y A sin kernel", ("B",))
    info["g1_nokernel_slot"] = slot
    if not ok:
        bad.append(f"sin grubenv y con A vacio GRUB no arranco B (arranco {slot})")
    elif not _tv_ok(ctx, os.path.join(ctx.dir, f"{case}_g1.png")):
        bad.append("en el caso G-1 la TV no se dibujo")
    return bad


def case_update(ctx, case, title, fail_mode):
    """(g) disco instalado -> aplicar un paquete -> arrancar la ranura nueva -> confirmar sola -> volver atras.
    (h) lo mismo con un initrd roto: GRUB prueba la ranura nueva una vez y vuelve a la anterior."""
    t0 = time.time()
    src = ctx.state.get("installed_uefi")
    if not src or not os.path.isfile(src):
        return ctx.record(case, title, "omitido", "falta el disco instalado del caso (a)", 0)
    disk = ctx.path(f"{case}_update.img")
    shutil.copyfile(src, disk)  # el disco del caso (a) no se toca
    bad, info = [], {}
    try:
        with Vm(ctx.log, ctx.out_dir, uefi_disk=disk) as vm:
            boot = vm.wait_boot(os.path.join(ctx.dir, f"{case}_boot"))
            info["boot"] = {"http_s": boot["http_s"], "tv_s": boot["tv_s"]}
            if boot["http_s"] is None:
                bad.append("el sistema instalado no respondio HTTP 200")
                raise RuntimeError("sin HTTP")
            vm.wait_serial(timeout=180)
            ok, up = _wait_update(lambda u: u.get("supported") is True, 180, ctx.log, "estado inicial")
            info["status0"] = {k: up.get(k) for k in ("supported", "reason", "running", "active", "state")}
            if not ok or up.get("running") != "A" or up.get("active") != "A" or up.get("state") != "idle":
                bad.append(f"estado inicial malo: {info['status0']}")
                raise RuntimeError("estado inicial")
            sum_a0 = _slot_sum(vm, "A")
            rc, out = vm.sh(CMDLINE_SCRIPT, timeout=60)
            cl = parse_kv(out)
            info["cmdline_A"] = {k: cl.get(k) for k in ("CMDLINE_SLOT", "CMDLINE_TCE", "TCEDIR")}
            if cl.get("CMDLINE_SLOT") != "aegis_slot=A" or not (cl.get("TCEDIR") or "").endswith("/tceA"):
                bad.append(f"el sistema no corre del espacio A: {info['cmdline_A']}")
            # 1) el paquete
            rc, out = vm.sh(UPDATE_PKG_SCRIPT.replace("__BAD__", "1" if fail_mode else "0").replace("__ZERO_SHA__", hashlib.sha256(bytes(4096)).hexdigest()), timeout=180)
            pk = parse_kv(out)
            info["package"] = {k: pk.get(k) for k in ("DATA_ROOT", "PKG_FILES", "PKG_VERSION", "PKG_ENTRY")}
            if pk.get("PKG_FIN") != "1" or not pk.get("DATA_ROOT"):
                bad.append("no se pudo armar el paquete en la VM: " + out[-300:])
                raise RuntimeError("paquete")
            pkg = pk["DATA_ROOT"] + "/AEGIS_UPDATE"
            # 2) una ruta fuera de AEGIS_UPDATE se rechaza
            code, obj = _gpost(vm, "/api/update/apply", {"path": "/tmp"})
            err = obj.get("error") if isinstance(obj, dict) else None
            info["apply_bad_path"] = err
            if err != "not_allowed":
                bad.append(f"apply de /tmp dio {err!r} (se esperaba not_allowed)")
            # 3) aplicar
            code, obj = _gpost(vm, "/api/update/apply", {"path": pkg})
            if not (isinstance(obj, dict) and obj.get("ok")):
                bad.append(f"apply no arranco: {str(obj)[:300]}")
                raise RuntimeError("apply")
            ok, up = _wait_update(lambda u: (u.get("job") or {}).get("done") is True, 900, ctx.log, "apply")
            job = up.get("job") or {}
            info["apply_job"] = {k: job.get(k) for k in ("ok", "code", "detail", "target", "version")}
            if not ok or not job.get("ok") or job.get("target") != "B":
                bad.append(f"apply fallo: {info['apply_job']}")
                raise RuntimeError("apply job")
            ok, up = _wait_update(lambda u: u.get("state") == "pending_reboot", 90, ctx.log, "pending_reboot")
            if not ok:
                bad.append(f"tras apply el estado no es pending_reboot: {up.get('state')}")
            sum_a1, sum_b1 = _slot_sum(vm, "A"), _slot_sum(vm, "B")
            info["sums"] = {"A_antes": sum_a0.get("SUM_A"), "A_despues": sum_a1.get("SUM_A"), "tcz_B": sum_b1.get("TCZ_N_B"), "grubenv": sum_b1.get("GRUBENV")}
            if sum_a0.get("SUM_A") != sum_a1.get("SUM_A") or sum_a0.get("SUM_TCZ_A") != sum_a1.get("SUM_TCZ_A"):
                bad.append("el espacio A cambio durante la actualizacion")
            if (sum_b1.get("TCZ_N_B") or "0") != (sum_a0.get("TCZ_N_A") or "x"):
                bad.append(f"B tiene {sum_b1.get('TCZ_N_B')} .tcz y A {sum_a0.get('TCZ_N_A')}")
            if "trial=B" not in (sum_b1.get("GRUBENV") or ""):
                bad.append(f"grubenv sin trial=B: {sum_b1.get('GRUBENV')}")
            # 4) reiniciar para probar B
            _gpost(vm, "/api/update/reboot", {})
            time.sleep(20)
            secs = _boot_wait(vm, ctx, "reinicio 1")
            info["reboot1_http_s"] = secs
            if fail_mode:
                # GRUB probo B (initrd roto), el kernel entra en panico, panic=5 reinicia y GRUB vuelve a A.
                ok, up = _wait_update(lambda u: u.get("state") == "failed", 900, ctx.log, "failed", poll=10)
                info["status_failed"] = {k: up.get(k) for k in ("running", "active", "state", "failed", "trial")}
                if not ok or up.get("running") != "A" or up.get("active") != "A" or up.get("failed") != "B":
                    bad.append(f"no volvio a A con aviso de fallo: {info['status_failed']}")
                else:
                    info["grubenv_after_fail"] = _slot_sum(vm, "A").get("GRUBENV")  # did GRUB write failed= itself?
                    http("/api/update/ack", {}, timeout=60)
                    ok2, up2 = _wait_update(lambda u: u.get("state") == "idle" and not u.get("failed"), 90, ctx.log, "ack")
                    if not ok2:
                        bad.append(f"el aviso de fallo no se borro: {up2.get('state')}")
                    sum_a2 = _slot_sum(vm, "A")
                    if sum_a2.get("SUM_A") != sum_a0.get("SUM_A"):
                        bad.append("el espacio A cambio tras la vuelta atras")
                    boot2 = {"tv_s": 1 if _tv_ok(ctx, os.path.join(ctx.dir, f"{case}_after_fail.png"), timeout=240) else None}  # wait_boot counts from VM start
                    info["tv_after_fail"] = boot2["tv_s"]
                    if boot2["tv_s"] is None:
                        bad.append("tras volver a la version anterior la TV no se dibujo")
            else:
                if secs is None:
                    bad.append("la ranura B no llego a HTTP 200")
                    raise RuntimeError("B no arranca")
                rc, out = vm.sh(CMDLINE_SCRIPT, timeout=60)
                cl = parse_kv(out)
                info["cmdline_B"] = {k: cl.get(k) for k in ("CMDLINE_SLOT", "CMDLINE_TCE", "TCEDIR")}
                if cl.get("CMDLINE_SLOT") != "aegis_slot=B" or not (cl.get("TCEDIR") or "").endswith("/tceB"):
                    bad.append(f"no corre del espacio B: {info['cmdline_B']}")
                up = _upd()
                info["status_testing"] = {k: up.get(k) for k in ("running", "active", "trial", "state")}
                info["tv_B"] = _tv_ok(ctx, os.path.join(ctx.dir, f"{case}_B.png"))
                if not info["tv_B"]:
                    bad.append("la TV no se dibujo en el espacio B (o esta en modo seguro)")
                # 5) aegisd confirma solo tras ~60 s sanos
                ok, up = _wait_update(lambda u: u.get("active") == "B" and u.get("state") == "idle", 480, ctx.log, "confirmacion", poll=10)
                info["status_confirmed"] = {k: up.get(k) for k in ("running", "active", "trial", "state", "can_rollback")}
                if not ok:
                    bad.append(f"no se confirmo sola: {info['status_confirmed']}")
                elif not up.get("can_rollback"):
                    bad.append("tras confirmar no hay version anterior para volver")
                else:
                    # 6) volver atras
                    code, obj = _gpost(vm, "/api/update/rollback", {})
                    if not (isinstance(obj, dict) and obj.get("ok")):
                        bad.append(f"rollback fallo: {str(obj)[:200]}")
                    else:
                        _gpost(vm, "/api/update/reboot", {})
                        time.sleep(20)
                        info["reboot2_http_s"] = _boot_wait(vm, ctx, "reinicio 2")
                        ok, up = _wait_update(lambda u: u.get("active") == "A" and u.get("running") == "A" and u.get("state") == "idle", 480, ctx.log, "vuelta a A", poll=10)
                        info["status_back"] = {k: up.get(k) for k in ("running", "active", "trial", "state")}
                        if not ok:
                            bad.append(f"no volvio a A y confirmo: {info['status_back']}")
                        elif _slot_sum(vm, "A").get("SUM_A") != sum_a0.get("SUM_A"):
                            bad.append("el espacio A cambio")
                        else:
                            bad += _grubenv_loss(vm, ctx, case, info)
    except MemoryError as exc:
        return ctx.record(case, title, "bloqueado", str(exc), time.time() - t0, info)
    except Exception as exc:  # noqa: BLE001
        if not bad:
            bad.append(f"excepcion: {exc!r}")
    finally:
        try:
            os.remove(disk)
        except OSError:
            pass
    return ctx.record(case, title, "aprobado" if not bad else "fallo", "; ".join(bad) or "ok", time.time() - t0, info)


def vmtest_hash(path):
    return sha256_range(path)


ALL_CASES = ("a", "b", "b2", "c", "prep", "d", "e1", "e2", "f", "g", "h")


def run_cases(out_dir, iso, cases, log, harden=lambda s: s):
    ctx = Ctx(out_dir, iso, log, harden)
    for c in cases:
        log(f"##### caso {c}")
        if c == "a":
            case_install(ctx, "a", "Instalar en disco vacio (UEFI) y arrancar desde el disco", False)
        elif c == "b":
            case_reinstall(ctx)
        elif c == "b2":
            case_reinstall_other_shape(ctx)
        elif c == "c":
            case_boot_installed_then_install(ctx)
        elif c == "prep":
            t0 = time.time()
            try:
                ok, out = prepare_usb_images(ctx)
            except MemoryError as exc:
                ok, out = False, str(exc)
            log(("preparacion OK" if ok else "preparacion FALLO") + "\n" + out[-2500:])
            with open(ctx.path("prep_output.txt"), "w", encoding="utf-8") as fh:
                fh.write(out)
            ctx.state["prep_ok"] = ok
            ctx.save_state()
            ctx.record("prep", "Preparar USB con ISO y Rufus-ISO (VM de apoyo)", "aprobado" if ok else "fallo", out[-300:].replace("\n", " | "), time.time() - t0)
        elif c == "d":
            case_usb_iso(ctx)
        elif c == "e1":
            case_rufus_iso(ctx)
        elif c == "e2":
            case_dd_usb(ctx)
        elif c == "f":
            case_install(ctx, "f", "Instalar en disco vacio (BIOS legado) y arrancar desde el disco", True)
        elif c == "g":
            case_update(ctx, "g", "Aplicar una actualizacion, arrancar la ranura nueva, confirmar y volver atras", False)
        elif c == "h":
            case_update(ctx, "h", "Actualizacion que no arranca: GRUB vuelve a la version anterior", True)
        else:
            raise SystemExit(f"caso desconocido: {c} (validos: {', '.join(ALL_CASES)})")
    return ctx.results


def markdown_table(results):
    lines = ["| Caso | Resultado | Tiempo | Detalle |", "|---|---|---|---|"]
    for r in results:
        d = r["detail"].replace("|", "/")[:220]
        lines.append(f"| {r['case']} {r['title']} | {r['status']} | {r['secs']} s | {d} |")
    return "\n".join(lines) + "\n"
