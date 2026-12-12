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
| `aegis_os/assets/AegisRemote.apk` | App del celular, compilada desde `remote_app/` | la de AegisOS (GPL-3.0) |

## Lo que NO se reparte

BIOS y ROMs de consolas, caratulas de juegos y el paquete personal (`entrega/`). No son nuestros y el candado
(`tools_ci/legal_check.py`) impide subirlos. El usuario pone sus propios juegos y BIOS.

## Pendiente de confirmar

- `aegis_os/LICENSE` (MIT, "Aegis OS Contributors") no coincide con la `LICENSE` de la raiz (GPL-3.0). Hay que quitar o reemplazar la de `aegis_os/`.
- Las dependencias de `remote_app/` (Android) no se revisaron una por una.
