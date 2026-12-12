package update

import "strings"

// BuildABGrubCfg devuelve el grub.cfg fijo del disco A/B. Lo usara internal/installer
// (en vez de BuildInstalledGrubCfg) y build/ para la imagen. tceUUID es el UUID de AEGIS_TCE.
//
// Reglas del bloque de arranque:
//   - trial vacio: arranca `slot`.
//   - trial y tries=0: arranca `trial` UNA vez y guarda tries=1 antes de saltar.
//   - trial y tries=1: la prueba no se confirmo (fallo). Se anota failed=<trial>, se borra
//     trial y se arranca `slot`.
//
// Cada entrada lleva aegis_slot=<espacio> para que aegisd sepa en que espacio corre.
// [NO CONFIRMADO] que Tiny Core acepte tce=UUID=<uuid>/tceA (prueba T0 del prototipo).
func BuildABGrubCfg(tceUUID string, devSerial bool) string {
	dev := ""
	if devSerial {
		dev = " aegisdev"
	}
	return strings.NewReplacer("@UUID@", tceUUID, "@DEV@", dev).Replace(`set timeout=1
set default=0
insmod all_video
insmod efi_gop
insmod efi_uga
insmod gfxterm
set gfxmode=1280x720,1024x768,auto
terminal_output gfxterm
set gfxpayload=keep

load_env -f /boot/grub/grubenv
# grubenv lost in a power cut: its renamed copy may be the only good one.
if [ -z "$slot" ]; then load_env -f /boot/grub/grubenv.new; fi
if [ -z "$slot" ]; then set slot=A; fi
if [ "$slot" = "A" ]; then set other=B; else set other=A; fi
# The chosen space has no kernel (empty or being rewritten): use the other one.
if [ ! -f /boot/$slot/vmlinuz64 ]; then
    set slot=$other
    if [ "$slot" = "A" ]; then set other=B; else set other=A; fi
fi
set boot_slot=$slot
if [ -n "$trial" ]; then
    if [ "$tries" = "0" -a -f /boot/$trial/vmlinuz64 ]; then
        set boot_slot=$trial
        set tries=1
        save_env -f /boot/grub/grubenv tries
    else
        set failed=$trial
        set trial=
        set tries=0
        save_env -f /boot/grub/grubenv failed trial tries
    fi
fi

menuentry "Aegis OS (Universal x86_64)" {
    linux /boot/$boot_slot/vmlinuz64 quiet console=tty0 loglevel=3 waitusb=4:UUID=@UUID@ tce=UUID=@UUID@/tce$boot_slot aegis_slot=$boot_slot panic=5@DEV@
    initrd /boot/$boot_slot/aegis_initrd.gz
}

if [ -f /boot/$other/vmlinuz64 ]; then
menuentry "Aegis OS (version anterior)" {
    linux /boot/$other/vmlinuz64 quiet console=tty0 loglevel=3 waitusb=4:UUID=@UUID@ tce=UUID=@UUID@/tce$other aegis_slot=$other@DEV@
    initrd /boot/$other/aegis_initrd.gz
}
fi

menuentry "Aegis OS (modo seguro)" {
    linux /boot/$slot/vmlinuz64 quiet console=tty0 loglevel=3 waitusb=4:UUID=@UUID@ tce=UUID=@UUID@/tce$slot aegis_slot=$slot aegis_safe=1@DEV@
    initrd /boot/$slot/aegis_initrd.gz
}

menuentry "Aegis OS (Diagnostico / Consola)" {
    linux /boot/$slot/vmlinuz64 loglevel=7 waitusb=8:UUID=@UUID@ tce=UUID=@UUID@/tce$slot aegis_slot=$slot aegispause@DEV@
    initrd /boot/$slot/aegis_initrd.gz
}
`)
}
