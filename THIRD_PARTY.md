# Software de terceros

AegisOS es GPL-3.0 (ver `LICENSE`). Este repositorio **no incluye** el codigo, los binarios, las BIOS ni las ROMs de lo que sigue.
El constructor (`aegis_os/build`) lo **descarga** al armar la ISO, con SHA-256 fijo en `aegis_os/build/*.lock.json`.
Cada proyecto conserva su propia licencia. Quien arme y reparta una ISO debe cumplirlas
(dar el codigo fuente de las partes GPL, conservar los avisos, respetar los usos no comerciales).

## Dentro de la ISO

| Componente | Licencia | Fuente |
|---|---|---|
| Tiny Core Linux (nucleo Linux, BusyBox y extensiones .tcz) | GPL-2.0 (Linux); BusyBox GPL-2.0; cada extension trae la suya | http://tinycorelinux.net |
| RetroArch | GPL-3.0 | https://github.com/libretro/RetroArch |
| Brave Browser (extension `brave-browser` de Tiny Core, se usa para Web Apps) | MPL-2.0 (codigo de Brave); incluye componentes de Chromium (BSD-3-Clause y otros) | https://github.com/brave/brave-browser |
| yt-dlp | Unlicense (dominio publico) | https://github.com/yt-dlp/yt-dlp |
| Mesa 22.3 (`Xorg-7.7-3d`: iris, crocus, radeonsi, r600, r300, nouveau, swrast) y libdrm | MIT | https://www.mesa3d.org |
| Modulos de video del kernel Tiny Core 6.6.8 (`graphics-6.6.8-tinycore64`, `nouveau-6.6.8-tinycore64`: i915, amdgpu, radeon, nouveau) | GPL-2.0 | http://tinycorelinux.net |
| Drivers Xorg (`xf86-video-amdgpu`, `-ati`, `-nouveau`, `-intel`, modesetting) | MIT | https://www.x.org |
| Firmware de video (`firmware-i915`, `firmware-amdgpu`, `firmware-radeon`, `firmware-nvidia`, del repositorio linux-firmware) | Redistribuible (licencia "Distributable" de linux-firmware: se puede repartir sin cambios; no es software libre de codigo abierto). Solo se usa para que los drivers libres arranquen la GPU. | https://git.kernel.org/pub/scm/linux/kernel/git/firmware/linux-firmware.git |

**NVIDIA propietario no va en la ISO.** Para NVIDIA se usa `nouveau` (libre). Con tarjetas muy nuevas (RTX 40) nouveau puede ir lento o sin aceleracion.
El microcodigo de CPU (`intel-ucode`, `amd-ucode`) no esta en el repositorio de Tiny Core y no se incluye.
| SDL2, SDL2_image, SDL2_ttf (la interfaz de TV se enlaza con ellas) | zlib | https://libsdl.org |

## Nucleos libretro (lista en `aegis_os/build/cores.lock.json`)

Licencias segun el proyecto de cada nucleo. **Verifica la licencia en el repositorio del nucleo antes de repartir una ISO**:
varios son de uso no comercial.

| Nucleo | Licencia |
|---|---|
| atari800, bluemsx, fceumm, flycast, gambatte, mednafen_ngp, mednafen_pce_fast, mednafen_saturn, mednafen_vb, mednafen_wswan, pcsx_rearmed, prosystem, stella | GPL-2.0 (o posterior) |
| freeintv, mupen64plus_next, vecx | GPL-3.0 |
| ppsspp | GPL-2.0 o posterior |
| mgba | MPL-2.0 |
| handy | zlib |
| fbneo, mame2003_plus, picodrive, genesis_plus_gx, snes9x | Licencias propias **no comerciales** (no se puede vender ni cobrar por la ISO) |

Los nucleos viven en https://github.com/libretro (cada uno en su repositorio).

## Dentro de este repositorio

| Archivo | Que es | Licencia |
|---|---|---|
| `aegis_os/assets/font.ttf` | Montserrat Regular | SIL Open Font License 1.1 |
| `aegis_os/assets/font_bold.ttf` | Baloo 2 Bold | SIL Open Font License 1.1 |
| `aegis_os/assets/gamecontrollerdb.txt` | SDL_GameControllerDB (base de mandos). Aviso en `aegis_os/assets/gamecontrollerdb.LICENSE.txt` | zlib |
| `aegis_os/internal/arcade/players_db.bin.gz` | Indice de jugadores por juego (solo numeros y huellas de nombres, sin ROMs). Datos adaptados de libretro-database `metadat/maxusers` (c) los colaboradores de libretro, y del listado MAME 2003-Plus alojado en `metadat/mame`. Se generan con `cmd/mkplayersdb`. Cambios: los nombres se reducen a una huella de 24 bits. | CC BY-SA 4.0 ([texto](https://creativecommons.org/licenses/by-sa/4.0/), origen https://github.com/libretro/libretro-database). Los datos adaptados siguen bajo CC BY-SA 4.0; es compatible en un solo sentido con GPL-3.0. |
| `aegis_os/assets/AegisRemote.apk` | App del celular, compilada desde `remote_app/` | la de AegisOS (GPL-3.0) |

## Lo que NO se reparte

BIOS y ROMs de consolas, caratulas de juegos y el paquete personal (`entrega/`). No son nuestros y el candado
(`tools_ci/legal_check.py`) impide subirlos. El usuario pone sus propios juegos y BIOS.

## Pendiente de confirmar

- `aegis_os/LICENSE` (MIT, "Aegis OS Contributors") no coincide con la `LICENSE` de la raiz (GPL-3.0). Hay que quitar o reemplazar la de `aegis_os/`.
- Las dependencias de `remote_app/` (Android) no se revisaron una por una.
