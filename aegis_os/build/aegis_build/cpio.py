"""Generador de archivos cpio newc y overlay de arranque para Tiny Core 15."""

import gzip
import os
import shutil

S_IFDIR = 0o040000
S_IFREG = 0o100000
S_IFLNK = 0o120000

XORG_VESA_CONF = (
    'Section "Device"\n'
    '    Identifier "Card0"\n'
    '    Driver "vesa"\n'
    'EndSection\n'
    'Section "Screen"\n'
    '    Identifier "Screen0"\n'
    '    Device "Card0"\n'
    '    DefaultDepth 24\n'
    '    SubSection "Display"\n'
    '        Depth 24\n'
    '        Modes "1280x720" "1024x768" "1280x800" "1920x1080"\n'
    '    EndSubSection\n'
    'EndSection\n'
)

XORG_FBDEV_CONF = (
    'Section "Device"\n'
    '    Identifier "Card0"\n'
    '    Driver "fbdev"\n'
    'EndSection\n'
    'Section "Screen"\n'
    '    Identifier "Screen0"\n'
    '    Device "Card0"\n'
    '    DefaultDepth 24\n'
    'EndSection\n'
)

XORG_MODESETTING_CONF = (
    'Section "Device"\n'
    '    Identifier "Card0"\n'
    '    Driver "modesetting"\n'
    '    Option "AccelMethod" "glamor"\n'
    'EndSection\n'
    'Section "Screen"\n'
    '    Identifier "Screen0"\n'
    '    Device "Card0"\n'
    '    DefaultDepth 24\n'
    'EndSection\n'
)

XORG_AMDGPU_CONF = XORG_MODESETTING_CONF.replace("modesetting", "amdgpu")

# Touchpad: libinput trae el toque-para-clic apagado; sin el, el notebook parece no tener clic.
XORG_TOUCHPAD_CONF = (
    'Section "InputClass"\n'
    '    Identifier "aegis touchpad"\n'
    '    MatchIsTouchpad "on"\n'
    '    MatchDriver "libinput"\n'
    '    Option "Tapping" "on"\n'
    '    Option "TappingDrag" "on"\n'
    'EndSection\n'
)

AEGIS_BLACKLIST_CONF = (
    "# Evita cuelgues de modprobe (180s) en webcams USB UVC durante el arranque\n"
    "blacklist uvcvideo\n"
)

BOOTLOCAL_SH = """#!/bin/sh
tty_msg() {
  echo "[AEGIS OS] $*" > /dev/tty1 2>/dev/null || true
}
# Marcas de tiempo por etapa (segundos desde que arranco el kernel). Nunca rompe el arranque.
mark() {
  echo "$(cut -d' ' -f1 /proc/uptime 2>/dev/null) $*" >> /tmp/aegis_boot_times.log 2>/dev/null || true
}
# Corre un comando con tope de tiempo (si busybox no trae timeout, lo corre sin tope).
with_timeout() {
  t="$1"
  shift
  if command -v timeout >/dev/null 2>&1; then
    timeout "$t" "$@"
  else
    "$@"
  fi
}
mark "bootlocal inicio"

# CONTRATO modo seguro: /tmp/aegis_safe_mode con UNA linea de causa ("boot_option" o "crash_loop").
# Si el archivo no existe no hay modo seguro. Lo leen aegisd y la TV (otros workers).
if grep -qw aegis_safe=1 /proc/cmdline; then
  echo boot_option > /tmp/aegis_safe_mode 2>/dev/null || true
  # aegisd corre como tc y borra el archivo con "Reintentar arranque normal": el archivo es de tc (G-1).
  chown tc:staff /tmp/aegis_safe_mode 2>/dev/null || true
  chmod 0664 /tmp/aegis_safe_mode 2>/dev/null || true
fi

if grep -qw aegisdev /proc/cmdline; then
  (
    exec </dev/ttyS0 >/dev/ttyS0 2>&1
    stty 115200 raw -echo 2>/dev/null || true
    echo "__AEGIS_SERIAL_READY__"
    while IFS= read -r line; do
      eval "$line"
      echo "__AEGIS_RC=$?__"
    done
  ) &
fi

if [ -d /etc/udev/rules.d ]; then
  echo 'KERNEL=="uinput", GROUP="staff", MODE="0660"' > /etc/udev/rules.d/99-aegis-uinput.rules
  # The TV (user tc) must read game pads. Without this rule /dev/input/event* is root-only and SDL sees no pad.
  echo 'SUBSYSTEM=="input", KERNEL=="event*|js*", GROUP="staff", MODE="0660"' > /etc/udev/rules.d/99-aegis-input.rules
  udevadm control --reload 2>/dev/null || true
fi
modprobe uinput 2>/dev/null || true
udevadm settle --timeout=3 2>/dev/null || sleep 0.3
chmod 0660 /dev/uinput 2>/dev/null || true
chgrp staff /dev/uinput 2>/dev/null || true

if [ ! -e /etc/ssl/certs/ca-certificates.crt ] && [ -e /usr/local/etc/ssl/certs/ca-certificates.crt ]; then
  mkdir -p /etc/ssl/certs
  ln -sf /usr/local/etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
fi

base_disk_of() {
  b=$(basename "$1")
  # Ventoy / device-mapper: /dev/mapper/ventoy is not a disk name. Use the real disk under it.
  r=$(readlink -f "$1" 2>/dev/null)
  # Format of /tmp/aegis_live_boot_dev: "/dev/sdb" (real disk) or "?dm" = source is a device-mapper
  # device whose slaves could not be read ("unknown source"). Go (installer.UnknownSource) then refuses
  # every removable disk as install target.
  case "$r" in
    /dev/dm-*)
      s=$(ls "/sys/block/$(basename "$r")/slaves" 2>/dev/null | head -n 1)
      if [ -n "$s" ]; then
        b="$s"
      else
        echo "?dm"
        return 0
      fi
      ;;
  esac
  case "$b" in
    nvme*p[0-9]*|mmcblk*p[0-9]*) echo "/dev/${b%p[0-9]*}" ;;
    sd[a-z]*[0-9]*|vd[a-z]*[0-9]*) echo "/dev/$(echo "$b" | sed 's/[0-9]*$//')" ;;
    *) echo "/dev/$b" ;;
  esac
}

# True for partitions of an installed Aegis OS (labels AEGIS_TCE / AEGIS_EFI). They are never the live source.
is_installed_part() {
  blkid "$1" 2>/dev/null | grep -qE 'LABEL="AEGIS_(TCE|EFI)"'
}

load_early_fs_modules() {
  KVER=$(uname -r)
  if [ -d "/lib/modules/$KVER/kernel/aegis-early" ]; then
    depmod -a "$KVER" 2>/dev/null || true
  fi
  modprobe -a dm-mod dm-linear exfat ntfs3 loop squashfs nvme 2>/dev/null || true
}

if grep -qw aegis_live /proc/cmdline; then
  tty_msg "Buscando Aegis OS (Ventoy / USB)..."
  load_early_fs_modules
  udevadm trigger --subsystem-match=block --action=add 2>/dev/null || true
  udevadm settle --timeout=5 2>/dev/null || sleep 1
  mkdir -p /mnt/aegis_live /mnt/aegis_usb_host /mnt/aegis_probe
  LIVE_FOUND=0
  for try in 1 2 3 4 5 6 7 8 9 10 11 12; do
    for dev in /dev/mapper/ventoy* /dev/dm-* /dev/sr* /dev/sd[a-z]* /dev/nvme*n*p* /dev/mmcblk*p*; do
      [ -b "$dev" ] || continue
      is_installed_part "$dev" && continue
      if mount -o ro "$dev" /mnt/aegis_probe 2>/dev/null; then
        if [ -f /mnt/aegis_probe/.disk/AEGIS_LIVE ] && [ -d /mnt/aegis_probe/aegis_tce/optional ] && [ -s /mnt/aegis_probe/boot/vmlinuz64 ] && [ -s /mnt/aegis_probe/boot/aegis_initrd.gz ]; then
          umount /mnt/aegis_probe 2>/dev/null || true
          mount -o ro "$dev" /mnt/aegis_live 2>/dev/null && {
            base_disk_of "$dev" > /tmp/aegis_live_boot_dev
            LIVE_FOUND=1
            break
          }
        fi
        umount /mnt/aegis_probe 2>/dev/null || true
      fi
    done
    [ "$LIVE_FOUND" -eq 1 ] && break

    for dev in /dev/sd[a-z]*[0-9] /dev/nvme*n*p* /dev/mmcblk*p*; do
      [ -b "$dev" ] || continue
      is_installed_part "$dev" && continue
      mounted_host=0
      for fs in "" "-t exfat" "-t ntfs3" "-t vfat"; do
        if mount $fs -o ro "$dev" /mnt/aegis_usb_host 2>/dev/null; then
          mounted_host=1
          break
        fi
      done
      [ "$mounted_host" -eq 1 ] || continue
      ISO_MATCH=$(find /mnt/aegis_usb_host -maxdepth 3 -type f -iname "aegis_os*.iso" 2>/dev/null | head -n 1)
      if [ -z "$ISO_MATCH" ]; then
        for cand_iso in $(find /mnt/aegis_usb_host -maxdepth 3 -type f -iname "*.iso" 2>/dev/null); do
          if mount -o loop,ro "$cand_iso" /mnt/aegis_probe 2>/dev/null; then
            if [ -f /mnt/aegis_probe/.disk/AEGIS_LIVE ] && [ -d /mnt/aegis_probe/aegis_tce/optional ]; then
              umount /mnt/aegis_probe 2>/dev/null || true
              ISO_MATCH="$cand_iso"
              break
            fi
            umount /mnt/aegis_probe 2>/dev/null || true
          fi
        done
      fi
      if [ -n "$ISO_MATCH" ] && mount -o loop,ro "$ISO_MATCH" /mnt/aegis_live 2>/dev/null; then
        if [ -f /mnt/aegis_live/.disk/AEGIS_LIVE ] && [ -d /mnt/aegis_live/aegis_tce/optional ] && [ -s /mnt/aegis_live/boot/vmlinuz64 ] && [ -s /mnt/aegis_live/boot/aegis_initrd.gz ]; then
          base_disk_of "$dev" > /tmp/aegis_live_boot_dev
          echo "$ISO_MATCH" > /tmp/aegis_live_iso_path
          LIVE_FOUND=1
          break
        fi
        umount /mnt/aegis_live 2>/dev/null || true
      fi
      umount /mnt/aegis_usb_host 2>/dev/null || true
    done
    [ "$LIVE_FOUND" -eq 1 ] && break
    sleep 1
  done

  if [ "$LIVE_FOUND" -eq 1 ]; then
    tty_msg "Cargando sistema Aegis OS..."
    echo "/mnt/aegis_live" > /tmp/aegis_live_root_mnt
    TC_ROOT=/tmp/aegis_live_data
    TC_DIR="$TC_ROOT/tce"
    mkdir -p "$TC_DIR"
    rm -rf "$TC_DIR/optional"
    ln -s /mnt/aegis_live/aegis_tce/optional "$TC_DIR/optional"
    [ -f /mnt/aegis_live/aegis_tce/onboot.lst ] && cp /mnt/aegis_live/aegis_tce/onboot.lst "$TC_DIR/onboot.lst" 2>/dev/null || true
    chown -R tc:staff "$TC_ROOT" 2>/dev/null || true
    rm -rf /etc/sysconfig/tcedir
    ln -s "$TC_DIR" /etc/sysconfig/tcedir
    mark "live: medio encontrado"
    with_timeout 300 su - tc -c "tce-load -i aegis-fw" </dev/null >/tmp/aegis_live_load.log 2>&1 || true
    # brave-browser (la extension mas grande) se carga despues de que salga la TV: solo se usa en Web Apps.
    DEFER_BRAVE=1
    for ext in aegis-rt retroarch aegis; do
      with_timeout 300 su - tc -c "tce-load -i $ext" </dev/null >>/tmp/aegis_live_load.log 2>&1 || {
        tty_msg "Error cargando extension $ext:"
        tail -n 6 /tmp/aegis_live_load.log > /dev/tty1 2>/dev/null || true
      }
    done
    mark "live: extensiones base cargadas"
    if [ -d /mnt/aegis_live/arcade ]; then
      mkdir -p "$TC_ROOT/arcade/roms" "$TC_ROOT/arcade/bios" "$TC_ROOT/arcade/covers" "$TC_ROOT/arcade/meta" "$TC_ROOT/arcade/backdrops" "$TC_ROOT/arcade/saves" "$TC_ROOT/arcade/states"
      for sub in roms covers meta backdrops; do
        if [ -d "/mnt/aegis_live/arcade/$sub" ]; then
          for d in /mnt/aegis_live/arcade/$sub/*; do
            [ -e "$d" ] || continue
            b=$(basename "$d")
            if [ -d "$d" ]; then
              mkdir -p "$TC_ROOT/arcade/$sub/$b"
              # 0.9.0 (P2-11): find agrupa los argumentos; un glob con >20 mil archivos pasa el limite de la shell.
              find "$d" -mindepth 1 -maxdepth 1 -exec ln -sfn {} "$TC_ROOT/arcade/$sub/$b/" + 2>/dev/null || true
            else
              ln -sfn "$d" "$TC_ROOT/arcade/$sub/$b" 2>/dev/null || true
            fi
          done
        fi
      done
      [ -d /mnt/aegis_live/arcade/bios ] && cp -r /mnt/aegis_live/arcade/bios/* "$TC_ROOT/arcade/bios/" 2>/dev/null || true
    fi
    if [ ! -e /etc/ssl/certs/ca-certificates.crt ] && [ -e /usr/local/etc/ssl/certs/ca-certificates.crt ]; then
      mkdir -p /etc/ssl/certs
      ln -sf /usr/local/etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
    fi
  else
    tty_msg "ERROR: No se encontro la ISO o particion AEGIS_LIVE en Ventoy/USB."
    blkid > /dev/tty1 2>/dev/null || true
  fi
else
  TC_DIR=$(readlink -f /etc/sysconfig/tcedir 2>/dev/null || echo /mnt/sda1/tce)
  TC_ROOT=$(dirname "$TC_DIR")
  if [ ! -d "$TC_ROOT" ] && [ -d /mnt/sda1 ]; then
    TC_ROOT=/mnt/sda1
  fi
  if [ -d "$TC_ROOT" ]; then
    TCE_DEV=$(awk -v m="$TC_ROOT" '$2==m {print $1; exit}' /proc/mounts)
    if [ -n "$TCE_DEV" ]; then
      TCE_DISK=$(base_disk_of "$TCE_DEV")
      DISK_BASE=$(basename "$TCE_DISK")
      DEV_BASE=$(basename "$TCE_DEV")
      TCE_PART=${TCE_DEV##*[a-z]}
      DISK_SEC=$(cat "/sys/block/$DISK_BASE/size" 2>/dev/null || echo 0)
      PART_START=$(cat "/sys/block/$DISK_BASE/$DEV_BASE/start" 2>/dev/null || echo 0)
      PART_SEC=$(cat "/sys/block/$DISK_BASE/$DEV_BASE/size" 2>/dev/null || echo 0)
      GAP_SEC=$((DISK_SEC - PART_START - PART_SEC))
      # El crecimiento de la particion solo se hace en el primer arranque (archivo marcador .aegis_grown)
      # y en segundo plano, al final: no retrasa la pantalla.
      if [ "$GAP_SEC" -gt 131072 ] && [ -n "$TCE_PART" ] && [ ! -e "$TC_ROOT/.aegis_grown" ]; then
        GROW_PENDING=1
      fi
    fi
  fi
fi
mark "almacenamiento listo"
export AEGIS_DATA_DIR="$TC_ROOT"

if [ -d "$TC_ROOT" ]; then
  mkdir -p "$TC_ROOT/arcade/roms" "$TC_ROOT/arcade/bios" "$TC_ROOT/arcade/covers" "$TC_ROOT/arcade/meta" "$TC_ROOT/arcade/backdrops" "$TC_ROOT/arcade/saves" "$TC_ROOT/arcade/states" "$TC_ROOT/browser_profile" "$TC_ROOT/app_icons" "$TC_ROOT/local_apps" /home/tc/.config/retroarch /home/tc/.aegis
  if [ ! -L /home/tc/.aegis/browser ]; then
    rm -rf /home/tc/.aegis/browser
    ln -s "$TC_ROOT/browser_profile" /home/tc/.aegis/browser
  fi
  for sd in saves states; do
    if [ ! -L "/home/tc/.config/retroarch/$sd" ]; then
      rm -rf "/home/tc/.config/retroarch/$sd"
      ln -s "$TC_ROOT/arcade/$sd" "/home/tc/.config/retroarch/$sd"
    fi
  done
  # 0.9.0 (P1-11): con 9.100 ROMs un chown -R tarda segundos en cada arranque. Las carpetas chicas siguen con -R;
  # arcade y browser_profile solo se recorren enteras si su carpeta no es de tc (disco recien preparado o copiado).
  chown -R tc:staff "$TC_ROOT/app_icons" "$TC_ROOT/local_apps" /home/tc/.config/retroarch /home/tc/.aegis 2>/dev/null || true
  for big in "$TC_ROOT/arcade/roms" "$TC_ROOT/browser_profile"; do
    if [ "$(ls -ld "$big" 2>/dev/null | awk '{print $3}')" = "tc" ]; then
      chown tc:staff "$big" 2>/dev/null || true
    else
      chown -R tc:staff "$big" 2>/dev/null || true
    fi
  done
  chown tc:staff "$TC_ROOT/arcade" 2>/dev/null || true
  for sub in bios covers meta backdrops saves states; do
    if [ "$(ls -ld "$TC_ROOT/arcade/$sub" 2>/dev/null | awk '{print $3}')" = "tc" ]; then
      chown tc:staff "$TC_ROOT/arcade/$sub" 2>/dev/null || true
    else
      chown -R tc:staff "$TC_ROOT/arcade/$sub" 2>/dev/null || true
    fi
  done
fi

if grep -qw aegispause /proc/cmdline; then
  exit 0
fi

# Consumo: la CPU baja de frecuencia cuando no hay nada que hacer (schedutil, si no ondemand).
# Con aegisperf en la linea de arranque se fuerza performance (equipos viejos que se ahogan en juegos pesados).
GOV=""
# Enchufado (o sin bateria): performance. Con intel_pstate (Celeron/Core) el unico otro perfil es powersave, que da tirones en la TV.
AC_ON=0
HAS_BAT=0
for ps in /sys/class/power_supply/*; do
  [ -e "$ps/type" ] || continue
  case "$(cat "$ps/type" 2>/dev/null)" in
    Battery) HAS_BAT=1 ;;
    Mains|USB*) [ "$(cat "$ps/online" 2>/dev/null)" = "1" ] && AC_ON=1 ;;
  esac
done
if grep -qw aegisperf /proc/cmdline || [ "$AC_ON" = "1" ] || [ "$HAS_BAT" = "0" ]; then
  GOV=performance
else
  for c in schedutil ondemand conservative; do
    if grep -qw "$c" /sys/devices/system/cpu/cpu0/cpufreq/scaling_available_governors 2>/dev/null; then
      GOV="$c"
      break
    fi
  done
fi
if [ -n "$GOV" ]; then
  for g in /sys/devices/system/cpu/cpu*/cpufreq/scaling_governor; do
    [ -w "$g" ] && echo "$GOV" > "$g" 2>/dev/null || true
  done
fi
echo "governor=${GOV:-none}" > /tmp/aegis_power.log
# intel_pstate y amd-pstate (modo activo) solo ofrecen performance/powersave y guian la frecuencia con EPP: enchufado, EPP en performance.
if [ "$GOV" = "performance" ]; then
  for e in /sys/devices/system/cpu/cpu*/cpufreq/energy_performance_preference; do
    [ -w "$e" ] && echo performance > "$e" 2>/dev/null || true
  done
fi
echo "cpufreq_driver=$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_driver 2>/dev/null || echo none) epp=$(cat /sys/devices/system/cpu/cpu0/cpufreq/energy_performance_preference 2>/dev/null || echo none)" >> /tmp/aegis_power.log

# Memoria comprimida (zram): en equipos con poca RAM evita que el sistema se congele al llenarse.
if ! grep -q zram /proc/swaps 2>/dev/null; then
  modprobe zram 2>/dev/null || true
  if [ -w /sys/block/zram0/disksize ]; then
    MEMKB=$(awk '/MemTotal/ {print $2}' /proc/meminfo)
    ZKB=$((MEMKB / 2))
    [ "$ZKB" -gt 2097152 ] && ZKB=2097152
    echo lz4 > /sys/block/zram0/comp_algorithm 2>/dev/null || true
    if echo "${ZKB}K" > /sys/block/zram0/disksize 2>/dev/null && mkswap /dev/zram0 >/dev/null 2>&1 && swapon -p 100 /dev/zram0 2>/dev/null; then
      echo "zram=${ZKB}K" >> /tmp/aegis_power.log
      SWAPPY=40
    fi
  fi
fi
sysctl -w vm.swappiness=${SWAPPY:-10} vm.dirty_ratio=15 vm.dirty_background_ratio=5 >/dev/null 2>&1 || true

TC_UID=$(id -u tc 2>/dev/null || echo 1001)
mkdir -p "/run/user/$TC_UID"
chown tc:staff "/run/user/$TC_UID"
chmod 0700 "/run/user/$TC_UID"

# dbus, Bluetooth (solo si hay adaptador), PipeWire y WirePlumber en segundo plano: no se espera a ninguno.
# Si algo falla o tarda, la TV sale igual; el audio y el Bluetooth aparecen cuando esten listos.
(
  [ -x /usr/local/etc/init.d/dbus ] && /usr/local/etc/init.d/dbus start >/tmp/dbus.log 2>&1 || true
  if [ -d /sys/class/bluetooth ] && ls /sys/class/bluetooth/hci* >/dev/null 2>&1; then
    [ -x /usr/local/etc/init.d/bluez ] && /usr/local/etc/init.d/bluez start >/tmp/bluez.log 2>&1 || true
  fi
  if command -v pipewire >/dev/null 2>&1; then
    su - tc -c "export XDG_RUNTIME_DIR=/run/user/$TC_UID; nohup pipewire </dev/null >/tmp/pipewire.log 2>&1 & sleep 0.4; command -v wireplumber >/dev/null 2>&1 && nohup wireplumber </dev/null >/tmp/wireplumber.log 2>&1 & command -v pipewire-pulse >/dev/null 2>&1 && nohup pipewire-pulse </dev/null >/tmp/pw_pulse.log 2>&1 &" </dev/null || true
  fi
  mark "audio/bluetooth lanzados (segundo plano)"
) >/dev/null 2>&1 &
if [ -x /usr/local/bin/aegisd ] && [ -x /usr/local/bin/aegis-ui ]; then
  tty_msg "Iniciando servidor grafico Xorg y Aegis UI..."
  for r in /etc/udev/rules.d/*.rules /usr/local/etc/udev/rules.d/*.rules; do
    [ -f "$r" ] || continue
    grep -q 'IMPORT{builtin}="hwdb' "$r" 2>/dev/null && sed -i '/IMPORT{builtin}="hwdb/d' "$r" 2>/dev/null || true
  done
  udevadm control --reload-rules 2>/dev/null || true

  # GPU: se lee el fabricante PCI (Intel 8086, AMD 1002, NVIDIA 10de) y se carga solo su modulo. Si aegisd no responde,
  # se cargan todos como antes. Todo queda en /tmp/aegis_gpu.log.
  GPU_VENDOR=""; GPU_MODULES=""; GPU_XDRV=""; GPU_BOUND=""
  GPU_ENV=$(/usr/local/bin/aegisd gpu-detect 2>/dev/null) && eval "$GPU_ENV" || true
  [ -n "$GPU_MODULES" ] || GPU_MODULES="i915 amdgpu radeon nouveau bochs virtio_gpu"
  for m in $GPU_MODULES; do modprobe "$m" 2>/dev/null || true; done
  # Un modulo que falla (falta firmware, GPU muy nueva) no deja la pantalla negra: sigue modesetting/fbdev/vesa.
  GPU_ENV=$(/usr/local/bin/aegisd gpu-detect 2>/dev/null) && eval "$GPU_ENV" || true
  echo "vendor=${GPU_VENDOR:-?} pci=$GPU_PCI modulos=$GPU_MODULES enlazado=${GPU_BOUND:-ninguno} xorg=${GPU_XDRV:-auto}" > /tmp/aegis_gpu.log
  # Touchpad y teclado de notebook: i2c-hid (touchpads I2C), hid-multitouch, psmouse (PS/2) y los controladores
  # Intel LPSS/GPIO que los alimentan. Los que no existan en este kernel se ignoran.
  modprobe -a i2c-designware-pci i2c-designware-platform intel-lpss-pci intel-lpss-acpi pinctrl-geminilake pinctrl-jasperlake pinctrl-icelake pinctrl-cannonlake pinctrl-sunrisepoint pinctrl-broxton pinctrl-tigerlake pinctrl-alderlake pinctrl-cherryview pinctrl-baytrail i2c-hid-acpi i2c-hid hid-generic hid-multitouch hid-rmi psmouse atkbd usbhid 2>/dev/null || true
  udevadm trigger --subsystem-match=drm --subsystem-match=input --subsystem-match=net --subsystem-match=sound --action=add 2>/dev/null || true
  udevadm settle --timeout=3 2>/dev/null || true

  if [ -e /dev/dri/card0 ] && grep -qiE 'DRIVER=(i915|amdgpu|radeon|nouveau|xe|vmwgfx)' /sys/class/drm/card*/device/uevent 2>/dev/null; then
    SDL_DRV=""
    PRE_XR=""
  else
    SDL_DRV="SDL_RENDER_DRIVER=software"
    PRE_XR=""
  fi
  su - tc -c "export AEGIS_DATA_DIR='$TC_ROOT'; /usr/local/bin/aegisd bump --no-backup" >/tmp/aegis_bump.log 2>&1 || true
  if [ -e /tmp/aegis_safe_mode ]; then
    # Modo seguro pedido en el arranque: mismo efecto que tras 3 caidas (aspecto por defecto).
    su - tc -c "export AEGIS_DATA_DIR='$TC_ROOT'; /usr/local/bin/aegisd safe" >/tmp/aegis_safe.log 2>&1 || true
  fi

  # 0.9.0 (P2-3): >> y no >: asi aegis-xwatch puede recortar el registro sin dejar huecos en el archivo.
  su - tc -c "export AEGIS_DATA_DIR='$TC_ROOT'; export XDG_RUNTIME_DIR=/run/user/$TC_UID; export $SDL_DRV; /usr/local/bin/aegis-supervise aegisd /usr/local/bin/aegisd serve >>/tmp/aegisd.log 2>&1 &"
  i=0
  while [ $i -lt 120 ]; do
    [ -S /tmp/aegisd.sock ] && break
    sleep 0.05
    i=$((i + 1))
  done
  # 0.9.0 (P2-2): hasta 6 s (antes 2 s) y, si no aparece, queda la marca en el registro de tiempos.
  if [ -S /tmp/aegisd.sock ]; then mark "aegisd lanzado"; else mark "aegisd lanzado SIN socket tras 6 s"; fi

  try_start_xorg() {
    if pgrep -f "Xorg" >/dev/null 2>&1; then
      w=0
      while [ $w -lt 60 ]; do
        [ -S /tmp/.X11-unix/X0 ] && return 0
        sleep 0.05
        w=$((w + 1))
      done
      return 0
    fi
    rm -f /tmp/.X0-lock /tmp/.X11-unix/X0
    echo "$*" > /tmp/aegis_xorg.args
    Xorg :0 "$@" -nolisten tcp -noreset vt1 >>/tmp/xorg.log 2>&1 &
    XPID=$!
    j=0
    while [ $j -lt 70 ]; do
      if ! kill -0 "$XPID" 2>/dev/null; then
        return 1
      fi
      if [ -S /tmp/.X11-unix/X0 ]; then
        sleep 0.5
        if kill -0 "$XPID" 2>/dev/null; then
          return 0
        fi
        return 1
      fi
      sleep 0.05
      j=$((j + 1))
    done
    kill "$XPID" 2>/dev/null || true
    return 1
  }

  X_OK=0
  if pgrep -f "Xorg" >/dev/null 2>&1; then
    w=0
    while [ $w -lt 60 ]; do
      [ -S /tmp/.X11-unix/X0 ] && break
      sleep 0.05
      w=$((w + 1))
    done
    [ -S /tmp/.X11-unix/X0 ] && X_OK=1
  fi
  if [ "$X_OK" -eq 0 ]; then
    if [ -e /dev/dri/card0 ]; then
      # Primero el driver que eligio la deteccion (amdgpu solo si el modulo amdgpu esta enlazado). Intel y NVIDIA usan
      # modesetting. Si aegisd no dio respuesta, se deja a Xorg elegir solo, como antes.
      if [ "$GPU_XDRV" = "amdgpu" ]; then
        try_start_xorg -config /etc/X11/xorg-amdgpu.conf && X_OK=1 || true
      elif [ -z "$GPU_XDRV" ]; then
        try_start_xorg && X_OK=1 || true
      fi
      [ "$X_OK" -eq 0 ] && try_start_xorg -config /etc/X11/xorg-modesetting.conf && X_OK=1 || true
    fi
    if [ "$X_OK" -eq 0 ] && [ -e /dev/fb0 ]; then
      try_start_xorg -config /etc/X11/xorg-fbdev.conf && X_OK=1 || true
    fi
    if [ "$X_OK" -eq 0 ]; then
      try_start_xorg -config /etc/X11/xorg-vesa.conf && X_OK=1 || true
    fi
  fi

  mark "Xorg: X_OK=$X_OK"
  if [ "$X_OK" -eq 1 ]; then
    # Con aceleracion de verdad Xorg carga iris/i965/crocus/radeonsi. Si GL cae en swrast (llvmpipe) o X quedo en fbdev/vesa,
    # el renderizador por software de SDL es mas rapido en un Celeron. Si el log no dice nada claro, se deja la eleccion de antes.
    # 0.8.3: el registro de verdad de Xorg es /var/log/Xorg.0.log (/tmp/xorg.log solo guarda lo que Xorg imprime en pantalla).
    # Antes se leia /tmp/xorg.log, nunca habia lineas LoadModule/AIGLX y SDL caia SIEMPRE en software, tambien con GPU buena.
    XLOG=/var/log/Xorg.0.log
    [ -s "$XLOG" ] || XLOG=/tmp/xorg.log
    if grep -qw aegissoft /proc/cmdline 2>/dev/null; then
      SDL_DRV="SDL_RENDER_DRIVER=software"
    elif grep -qiE 'AIGLX: Loaded and initialized (iris|i965|crocus|radeonsi|r600|r300|nouveau|vmwgfx)' "$XLOG" 2>/dev/null; then
      SDL_DRV=""  # GPU de verdad (Mesa cargo su driver): SDL usa OpenGL
    elif grep -qi 'AIGLX: Loaded and initialized swrast' "$XLOG" 2>/dev/null || ! grep -qiE 'LoadModule: "(modesetting|intel|amdgpu|radeon|nouveau|vmware)"' "$XLOG" 2>/dev/null; then
      SDL_DRV="SDL_RENDER_DRIVER=software"
    fi
    echo "sdl=${SDL_DRV:-opengl}" >> /tmp/aegis_power.log
    { echo "sdl=${SDL_DRV:-opengl}"; grep -iE 'glamor|AIGLX|LoadModule: "(modesetting|intel|amdgpu|radeon|nouveau|fbdev|vesa)"|modeset\\(0\\)|EE' "$XLOG" 2>/dev/null | head -n 24; } >> /tmp/aegis_gpu.log 2>/dev/null || true
    DISPLAY=:0 xhost +SI:localuser:tc >/dev/null 2>&1 || DISPLAY=:0 xhost +local: >/dev/null 2>&1 || true
    # 0.8.5: solo en una maquina virtual. En un notebook real un modo fijo de 1280x720 deja la imagen en una esquina del panel.
    if [ ! -e /dev/dri/card0 ] && grep -qw hypervisor /proc/cpuinfo 2>/dev/null; then
      PRE_XR="/usr/local/bin/xrandr -s 1280x720 >/tmp/xrandr.log 2>&1 || true;"
    fi
    su - tc -c "export DISPLAY=:0; export XDG_RUNTIME_DIR=/run/user/$TC_UID; export $SDL_DRV; $PRE_XR /usr/local/bin/aegis-supervise aegis-ui /usr/local/bin/aegis-ui >>/tmp/aegis_ui.log 2>&1" &
    mark "aegis-ui lanzado"
  else
    tty_msg "ERROR CRITICO: Xorg fallo con DRM, modesetting, fbdev y vesa."
    tail -n 20 /tmp/xorg.log > /dev/tty1 2>/dev/null || true
  fi
  # 0.9.0 (P1-6, P2-3, M-1): vigila Xorg, recorta registros de /tmp y guarda copia en el disco de datos.
  if [ -x /usr/local/bin/aegis-xwatch ]; then
    /usr/local/bin/aegis-xwatch "$TC_ROOT" "$X_OK" >/dev/null 2>&1 &
  fi
fi

# Tareas lentas, ya con la TV en pantalla y cada una con tope de tiempo. Si fallan, no pasa nada.
(
  if [ "$DEFER_BRAVE" = "1" ]; then
    with_timeout 300 su - tc -c "tce-load -i brave-browser" </dev/null >>/tmp/aegis_live_load.log 2>&1 || tty_msg "Aviso: no se pudo cargar brave-browser"
    mark "brave-browser cargado"
  fi
  if [ "$GROW_PENDING" = "1" ]; then
    with_timeout 120 su - tc -c "tce-load -i parted e2fsprogs" >/tmp/aegis_grow.log 2>&1 || true
    if command -v parted >/dev/null 2>&1 && command -v resize2fs >/dev/null 2>&1; then
      # Marcador solo si parted y resize2fs tuvieron exito; si no, se reintenta en el proximo arranque.
      if with_timeout 60 parted -s "$TCE_DISK" resizepart "$TCE_PART" 100% >>/tmp/aegis_grow.log 2>&1 && with_timeout 300 resize2fs "$TCE_DEV" >>/tmp/aegis_grow.log 2>&1; then
        touch "$TC_ROOT/.aegis_grown" 2>/dev/null || true
      fi
    fi
    mark "particion revisada"
  fi
) >/dev/null 2>&1 &

(
  if [ -s /home/tc/.aegis/wpa_supplicant.conf ] && command -v wpa_supplicant >/dev/null 2>&1; then
    for WIF in /sys/class/net/*/wireless; do
      [ -e "$WIF" ] || continue
      WNIC=$(basename "$(dirname "$WIF")")
      wpa_supplicant -B -i "$WNIC" -c /home/tc/.aegis/wpa_supplicant.conf >/tmp/wpa.log 2>&1 || true
      udhcpc -i "$WNIC" -b -n -q >/tmp/udhcpc.log 2>&1 &
      break
    done
  fi
) &
mark "bootlocal fin"
"""

BRAVE_POLICY_JSON = """{
  "ExtensionInstallForcelist": [
    "cjpalhdlnbpafiamejdnhcphjbkeiagm;https://clients2.google.com/service/update2/crx",
    "mnjggcdmjocbbbhaepdhchncahnbgone;https://clients2.google.com/service/update2/crx",
    "mdjildafknihdffpkfmmpnpoiajfjnjd;https://clients2.google.com/service/update2/crx"
  ],
  "BraveP3AEnabled": false,
  "BraveStatsPingEnabled": false,
  "BraveRewardsDisabled": true,
  "BraveWalletDisabled": true,
  "BraveVPNDisabled": true,
  "BraveNewsDisabled": true,
  "BraveAIChatEnabled": false,
  "ClipboardAllowedForUrls": [],
  "MetricsReportingEnabled": false,
  "DefaultBrowserSettingEnabled": false,
  "PasswordManagerEnabled": false,
  "AutofillAddressEnabled": false,
  "AutofillCreditCardEnabled": false,
  "TranslateEnabled": false,
  "PromotionalTabsEnabled": false
}
"""

# 0.9.0 (P1-6, P2-3, M-1): vigila Xorg, recorta registros de /tmp y los copia al disco de datos.
# $1 = carpeta de datos, $2 = 1 si Xorg arranco. Si Xorg cae lo relanza con los mismos argumentos;
# a la 3a caida seguida reinicia el equipo UNA vez (marca en el disco de datos; se borra tras 10 min estable).
# shortcut: tope de 1 MB por registro y copia al disco cada 10 min; si hay mucho trafico de log, bajar el intervalo.
XWATCH_SH = r"""#!/bin/sh
TC_ROOT="${1:-/mnt/sda1/aegis_data}"
X_OK="${2:-0}"
PERSIST=0
if ! grep -qw aegis_live /proc/cmdline 2>/dev/null && [ -d "$TC_ROOT" ] && [ -w "$TC_ROOT" ]; then PERSIST=1; fi
LOGD="$TC_ROOT/logs"
MARK="$TC_ROOT/.aegis_xorg_reboot"
[ "$PERSIST" -eq 1 ] || MARK=/tmp/.aegis_xorg_reboot
CRASHD=/home/tc/.aegis
log() { echo "$(date '+%Y-%m-%d %H:%M:%S') xwatch: $*" >> /tmp/aegis_boot_times.log 2>/dev/null; }
trim_size() {
  [ -f "$1" ] || return 0
  sz=$(wc -c < "$1" 2>/dev/null || echo 0)
  if [ "$sz" -gt 1048576 ] 2>/dev/null; then
    tail -c 524288 "$1" > "$1.tmp" 2>/dev/null && cat "$1.tmp" > "$1"
    rm -f "$1.tmp"
  fi
}
trim_lines() {
  [ -f "$1" ] || return 0
  if [ "$(wc -l < "$1")" -gt "$2" ]; then
    tail -n "$2" "$1" > "$1.tmp" 2>/dev/null && cat "$1.tmp" > "$1"
    rm -f "$1.tmp"
  fi
}
rotate_tmp() {
  for f in /tmp/aegisd.log /tmp/aegis_ui.log /tmp/xorg.log /tmp/wpa.log /tmp/aegis_gpu.log /tmp/aegis_power.log /tmp/aegis_boot_times.log; do trim_size "$f"; done
  trim_lines /tmp/aegis_ui_perf.log 200
}
persist_logs() {
  [ "$PERSIST" -eq 1 ] || return 0
  mkdir -p "$LOGD" 2>/dev/null || return 0
  for f in "$CRASHD"/crash_*.log "$CRASHD"/crash.log /tmp/aegisd.log; do
    [ -f "$f" ] || continue
    tail -n 1000 "$f" > "$LOGD/$(basename "$f").tmp" 2>/dev/null && mv "$LOGD/$(basename "$f").tmp" "$LOGD/$(basename "$f")"
  done
  chown tc:staff "$LOGD" 2>/dev/null || true
}
# Rotacion entre arranques: la copia del arranque anterior pasa a .prev (una sola vez por arranque).
if [ "$PERSIST" -eq 1 ] && [ -d "$LOGD" ]; then
  for f in "$LOGD"/*.log; do [ -f "$f" ] && mv -f "$f" "$f.prev"; done
fi
start_xorg() {
  rm -f /tmp/.X0-lock /tmp/.X11-unix/X0
  args=$(cat /tmp/aegis_xorg.args 2>/dev/null)
  # shellcheck disable=SC2086
  Xorg :0 $args -nolisten tcp -noreset vt1 >>/tmp/xorg.log 2>&1 &
  w=0
  while [ "$w" -lt 100 ]; do
    [ -S /tmp/.X11-unix/X0 ] && break
    sleep 0.1
    w=$((w + 1))
  done
  sleep 1
  DISPLAY=:0 xhost +SI:localuser:tc >/dev/null 2>&1 || DISPLAY=:0 xhost +local: >/dev/null 2>&1 || true
}
drops=0
stable=0
tick=0
while true; do
  sleep 5
  tick=$((tick + 1))
  if [ "$X_OK" = "1" ]; then
    if [ -S /tmp/.X11-unix/X0 ] && pidof Xorg >/dev/null 2>&1; then
      stable=$((stable + 1))
      # 10 min seguidos con Xorg vivo: se perdona el historial y se borra la marca de reinicio.
      if [ "$stable" -ge 120 ]; then drops=0; rm -f "$MARK"; fi
    else
      stable=0
      drops=$((drops + 1))
      log "Xorg cayo (caida $drops)"
      if [ "$drops" -ge 3 ]; then
        if [ ! -e "$MARK" ]; then
          log "3 caidas de Xorg: reinicio unico"
          : > "$MARK" 2>/dev/null
          persist_logs
          sync
          reboot
          exit 0
        fi
        # Ya se reinicio una vez: no hay mas reinicios; se sigue intentando cada 30 s.
        sleep 25
      fi
      start_xorg
    fi
  fi
  if [ $((tick % 120)) -eq 1 ] || [ $((tick % 120)) -eq 0 ]; then
    rotate_tmp
    persist_logs
  fi
done
"""

SHUTDOWN_SH = """#!/bin/sh
# 0.8.1: en el sistema vivo (Ventoy/USB) no hay donde guardar: no se llama a filetool (daba errores en pantalla).
if ! grep -qw aegis_live /proc/cmdline 2>/dev/null && [ -x /usr/bin/filetool.sh ]; then
  /usr/bin/filetool.sh -b >/tmp/aegis_shutdown_backup.log 2>&1 || true
fi
sync
"""

FILETOOL_LST = "home/tc/.aegis\n"

# 0.9.0 (P2-13): filetool -b ya no copia la carpeta del navegador ni caches de .aegis en cada apagado.
# shortcut: nombres de carpeta supuestos (browser, cache, tmp); revisar con du -sh /home/tc/.aegis en el equipo.
# R3 (M-5): aegisd guarda el perfil de Brave en StateDir/browser = /home/tc/.aegis/browser (apps.NewLauncher(filepath.Dir(statePath))).
# Esa carpeta lleva los inicios de sesion: NO se excluye entera; solo sus caches, que se regeneran.
XFILETOOL_LST = (
    "home/tc/.aegis/browser/*/Cache\n"
    "home/tc/.aegis/browser/*/Code Cache\n"
    "home/tc/.aegis/browser/*/GPUCache\n"
    "home/tc/.aegis/browser/*/Service Worker/CacheStorage\n"
    "home/tc/.aegis/browser/ShaderCache\n"
    "home/tc/.aegis/browser/GrShaderCache\n"
    "home/tc/.aegis/cache\nhome/tc/.aegis/tmp\nhome/tc/.aegis/*.tmp\n"
)

# Vigilante: vuelve a lanzar aegisd / aegis-ui cuando se caen y deja la causa en crash.log.
# Si la interfaz se cae 3 veces seguidas en menos de 60 s, aplica el "modo seguro" (aspecto por defecto)
# una vez. Cuanto mas rapido se cae, mas espera entre intentos (1, 2, 4... hasta 30 s) para no gastar CPU.
SUPERVISE_SH = r"""#!/bin/sh
NAME="$1"
shift
child=""
# Al apagar o recibir TERM/INT se mata al hijo: asi no queda huerfano con el socket o el puerto ocupado.
trap '[ -n "$wd" ] && kill "$wd" 2>/dev/null; if [ -n "$child" ]; then kill "$child" 2>/dev/null; wait "$child" 2>/dev/null; fi; exit 0' TERM INT
# aegisd espera al menos 2 s entre reintentos (el puerto y el socket tardan en liberarse).
mindelay=1
[ "$NAME" = "aegisd" ] && mindelay=2
DIR="${HOME:-/home/tc}/.aegis"
mkdir -p "$DIR"
# 0.9.0 (P2-4): un archivo por proceso; dos vigilantes ya no se pisan al recortar el registro.
LOG="$DIR/crash_$NAME.log"
OKF=/tmp/aegis_ui_ok
now_s() { date +%s; }
# 0.9.0 (P1-5): true si algun proceso cuelga de aegisd (juego o app en curso): la TV no repinta mientras tanto.
game_running() {
  ad=$(pidof aegisd 2>/dev/null | cut -d' ' -f1)
  [ -n "$ad" ] || return 1
  # R3 (M-4): los ayudantes de aegisd (wifi, bluetooth, audio, red, sleep, ...) no son un juego. Lo que no se conoce cuenta
  # como juego o app (una app nativa con otro nombre no debe causar un kill -9 falso de la TV).
  awk -v p="$ad" '{ c = $0; sub(/^[0-9]+ \(/, "", c); sub(/\).*$/, "", c); r = $0; sub(/^.*\) /, "", r); split(r, a, " ");
    if (a[2] == p && c !~ /^(sleep|wpa_supplicant|wpa_cli|bluetoothctl|bluetoothd|amixer|aplay|pactl|xrandr|xset|xhost|ethtool|udhcpc|iw|iwconfig|ifconfig|ip|ping|mount|umount|sync|cp|mv|tar|df|du|lsblk|blkid|sh|ash|busybox|dmesg|modprobe|setxkbmap|date|hwclock|ntpd|sntp|rfkill|ps|cat|grep|awk|sed|find)$/) f = 1 } END { exit !f }' /proc/[0-9]*/stat 2>/dev/null
}
# 0.9.0 (P1-5): si /tmp/aegis_ui_ok no se renueva en 30 s y no hay juego, la TV esta congelada: kill -9 y el bucle la relanza.
# Si el archivo aun no es de esta ejecucion (la TV no llego a 10 cuadros) se esperan 90 s desde el arranque.
watch_ui() {
  pid="$1"
  t0=$(now_s)
  busy_until=0
  while kill -0 "$pid" 2>/dev/null; do
    sleep 5
    now=$(now_s)
    if game_running; then
      busy_until=$((now + 25))
      continue
    fi
    [ "$now" -lt "$busy_until" ] && continue
    m=$(date -r "$OKF" +%s 2>/dev/null || stat -c %Y "$OKF" 2>/dev/null || echo 0)
    if [ "$m" -ge "$t0" ] 2>/dev/null; then
      limit=30; ref=$m
    else
      limit=90; ref=$t0
    fi
    if [ $((now - ref)) -gt "$limit" ]; then
      echo "$(date '+%Y-%m-%d %H:%M:%S') $NAME: sin senal de vida en $((now - ref)) s, kill -9" >> "$LOG"
      kill -9 "$pid" 2>/dev/null
      return 0
    fi
  done
}
fast=0
delay=$mindelay
safe_done=0
while true; do
  start=$(date +%s)
  "$@" &
  child=$!
  wd=""
  if [ "$NAME" = "aegis-ui" ]; then
    watch_ui "$child" &
    wd=$!
  fi
  wait "$child"
  rc=$?
  child=""
  [ -n "$wd" ] && kill "$wd" 2>/dev/null
  up=$(( $(date +%s) - start ))
  echo "$(date '+%Y-%m-%d %H:%M:%S') $NAME exit=$rc up=${up}s" >> "$LOG"
  if [ "$(wc -l < "$LOG")" -gt 200 ]; then
    tail -n 100 "$LOG" > "$LOG.tmp" && mv "$LOG.tmp" "$LOG"
  fi
  # 0.9.0 (P1-6): si la TV se cayo porque Xorg no esta, no es culpa de la TV: no cuenta para el modo seguro.
  # aegis-xwatch vuelve a lanzar Xorg; se espera el socket y 2 s mas (xhost) y se relanza la TV.
  # R3 (M-3): un Xorg caido por fallo puede dejar el archivo del socket; tambien se mira el proceso.
  if [ "$NAME" = "aegis-ui" ] && { [ ! -S /tmp/.X11-unix/X0 ] || ! pidof Xorg >/dev/null 2>&1; }; then
    echo "$(date '+%Y-%m-%d %H:%M:%S') aegis-ui: Xorg no esta, la caida no cuenta" >> "$LOG"
    w=0
    while { [ ! -S /tmp/.X11-unix/X0 ] || ! pidof Xorg >/dev/null 2>&1; } && [ "$w" -lt 60 ]; do
      sleep 1
      w=$((w + 1))
    done
    sleep 2
    continue
  fi
  if [ "$up" -lt 60 ]; then
    fast=$((fast + 1))
  else
    fast=0
    delay=$mindelay
    safe_done=0
  fi
  # L-5: "Reintentar arranque normal" borra el archivo; asi una nueva racha de caidas vuelve a entrar en modo seguro.
  [ -e /tmp/aegis_safe_mode ] || safe_done=0
  if [ "$NAME" = "aegis-ui" ] && [ "$fast" -ge 3 ] && [ "$safe_done" -eq 0 ]; then
    echo "$(date '+%Y-%m-%d %H:%M:%S') aegis-ui: 3 caidas seguidas, modo seguro" >> "$LOG"
    /usr/local/bin/aegisd safe >> "$LOG" 2>&1 || true
    # CONTRATO: una linea con la causa. Si ya existe (boot_option, creado por root) se respeta.
    [ -e /tmp/aegis_safe_mode ] || { echo crash_loop > /tmp/aegis_safe_mode 2>/dev/null && chmod 0644 /tmp/aegis_safe_mode 2>/dev/null || true; }
    safe_done=1
  fi
  [ "$delay" -lt "$mindelay" ] && delay=$mindelay
  sleep "$delay"
  if [ "$fast" -ge 2 ]; then
    delay=$((delay * 2))
    [ "$delay" -gt 30 ] && delay=30
  fi
done
"""


def _pad4(buf):
    while len(buf) % 4 != 0:
        buf.append(0)


def _header(ino, mode, nlink, filesize, namesize):
    return (
        b"070701"
        + f"{ino:08x}".encode("ascii")
        + f"{mode:08x}".encode("ascii")
        + b"00000000" * 2
        + f"{nlink:08x}".encode("ascii")
        + b"00000000"
        + f"{filesize:08x}".encode("ascii")
        + b"00000000" * 4
        + f"{namesize:08x}".encode("ascii")
        + b"00000000"
    )


def build_newc_cpio(entries):
    """Construye un archivo cpio formato newc a partir de una lista de (ruta, tipo, contenido_o_destino, perm)."""
    emitted_dirs = set()
    normalized = []

    def ensure_parent_dirs(rel_path):
        parts = rel_path.strip("/").split("/")[:-1]
        cur = ""
        for part in parts:
            cur = f"{cur}/{part}" if cur else part
            if cur not in emitted_dirs:
                emitted_dirs.add(cur)
                normalized.append((cur, "dir", b"", 0o755))

    for path, kind, payload, perm in entries:
        clean = path.strip("/")
        if not clean:
            continue
        ensure_parent_dirs(clean)
        if kind == "dir":
            if clean not in emitted_dirs:
                emitted_dirs.add(clean)
                normalized.append((clean, "dir", b"", perm))
        elif kind == "symlink":
            data = payload.encode("utf-8") if isinstance(payload, str) else payload
            normalized.append((clean, "symlink", data, perm))
        else:
            data = payload.encode("utf-8") if isinstance(payload, str) else payload
            normalized.append((clean, "file", data, perm))

    buf = bytearray()
    ino = 95001
    for path, kind, data, perm in normalized:
        name_bytes = path.encode("utf-8") + b"\x00"
        if kind == "dir":
            mode = S_IFDIR | perm
            nlink = 2
        elif kind == "symlink":
            mode = S_IFLNK | 0o777
            nlink = 1
        else:
            mode = S_IFREG | perm
            nlink = 1
        buf.extend(_header(ino, mode, nlink, len(data), len(name_bytes)))
        buf.extend(name_bytes)
        _pad4(buf)
        buf.extend(data)
        _pad4(buf)
        ino += 1

    trailer = b"TRAILER!!!\x00"
    buf.extend(_header(ino, 0, 1, 0, len(trailer)))
    buf.extend(trailer)
    _pad4(buf)
    return bytes(buf)


def build_overlay_initrd(base_initrd_gz, out_initrd_gz, early_modules_dir=None):
    """Concatena el overlay Aegis OS sobre corepure64.gz original de Tiny Core."""
    entries = [
        ("lib64", "symlink", "lib", 0o777),
        ("etc/X11/xorg-vesa.conf", "file", XORG_VESA_CONF, 0o644),
        ("etc/X11/xorg-fbdev.conf", "file", XORG_FBDEV_CONF, 0o644),
        ("etc/X11/xorg-amdgpu.conf", "file", XORG_AMDGPU_CONF, 0o644),
        ("etc/X11/xorg-modesetting.conf", "file", XORG_MODESETTING_CONF, 0o644),
        ("etc/X11/xorg.conf.d/90-aegis-touchpad.conf", "file", XORG_TOUCHPAD_CONF, 0o644),
        ("etc/modprobe.d/aegis-blacklist.conf", "file", AEGIS_BLACKLIST_CONF, 0o644),
        ("etc/brave/policies/managed/aegis_extensions.json", "file", BRAVE_POLICY_JSON, 0o644),
        ("opt/.filetool.lst", "file", FILETOOL_LST, 0o644),
        ("opt/.xfiletool.lst", "file", XFILETOOL_LST, 0o644),
        ("usr/local/bin/aegis-xwatch", "file", XWATCH_SH, 0o755),
        ("opt/bootlocal.sh", "file", BOOTLOCAL_SH, 0o755),
        ("opt/shutdown.sh", "file", SHUTDOWN_SH, 0o755),
        ("usr/local/bin/aegis-supervise", "file", SUPERVISE_SH, 0o755),
    ]
    if early_modules_dir and os.path.isdir(early_modules_dir):
        for root, _, files in sorted(os.walk(early_modules_dir)):
            for fname in sorted(files):
                if not fname.endswith(".ko.gz") and not fname.endswith(".ko"):
                    continue
                full = os.path.join(root, fname)
                rel = os.path.relpath(full, early_modules_dir).replace("\\", "/")
                with open(full, "rb") as mf:
                    entries.append((f"lib/modules/6.6.8-tinycore64/kernel/aegis-early/{rel}", "file", mf.read(), 0o644))
    cpio_bytes = build_newc_cpio(entries)
    overlay_gz = out_initrd_gz + ".overlay.gz"
    os.makedirs(os.path.dirname(out_initrd_gz), exist_ok=True)
    with gzip.open(overlay_gz, "wb") as gz:
        gz.write(cpio_bytes)
    with open(base_initrd_gz, "rb") as f_base, open(overlay_gz, "rb") as f_ov, open(out_initrd_gz, "wb") as out:
        shutil.copyfileobj(f_base, out)
        shutil.copyfileobj(f_ov, out)
    os.remove(overlay_gz)
    return out_initrd_gz
