# Compatibilidad y equipos probados

Solo se anota como probado lo que se vio funcionar de verdad. Estados:

- **Funciona** = probado en ese equipo y bien.
- **Falla** = probado y mal (con el motivo).
- **Sin probar** = nadie lo probó.
- **Entregado, sin probar en equipo** = el código está y pasa sus pruebas automáticas, pero nadie lo vio en un
  equipo real (regla 0.6 del plan de la Big Update). Una prueba en la máquina virtual (QEMU) o con mandos
  virtuales **no** cuenta como probado.

Si pruebas Aegis OS en tu equipo, agrega una fila a la tabla.

## 1. Equipos probados

| Equipo | CPU / GPU | Versión | Arranque | Imagen | Sonido | Red | Notas |
|---|---|---|---|---|---|---|---|
| VM QEMU (`build/aegisctl.py run`) | 2 núcleos, 2 GB, VGA virtual | 1.1.0 | Funciona | Funciona (software) | Sin probar (sin parlantes) | Funciona (Ethernet virtual) | ~150 MB de RAM en reposo. Sin DPMS ni control de frecuencia de CPU. La ISO del 10-12 arrancó y la TV dibujó a los ~157 s (sin aceleración). |
| PC real | - | - | Sin probar | Sin probar | Sin probar | Sin probar | |
| Mini PC / TV box x86 | - | - | Sin probar | Sin probar | Sin probar | Sin probar | |

**Hoy solo hay una fila con algo probado: la máquina virtual. Ningún equipo real ha corrido Aegis OS.**
La versión 2.0.0 todavía no se probó ni siquiera en la VM como ISO completa.

### Estado de la regla 0.6 (qué falta ver en un equipo o celular real)

| Función | Se probó | Estado |
|---|---|---|
| Instalar con Rufus (modo imagen DD) | Nada | Entregado, sin probar en equipo |
| Arrancar con Ventoy | Nada | Entregado, sin probar en equipo |
| Instalar al disco duro (instalador blindado) | Solo pruebas automáticas | Entregado, sin probar en equipo |
| Mandos físicos (jugadores, mapeo, A/B, botón guía) | Mandos virtuales | Entregado, sin probar en equipo |
| Bluetooth | Un Bluetooth simulado | Entregado, sin probar en equipo |
| RetroArch real con el mapeo propio | Nada | Entregado, sin probar en equipo |
| Celular: QR, app 1.2.1, emparejar | Nada (nunca se instaló en un celular) | Entregado, sin probar en celular |
| Respaldar y restaurar con USB reales | Solo pruebas automáticas | Entregado, sin probar en equipo |
| Modo seguro tras 3 caídas | Solo pruebas automáticas | Entregado, sin probar en equipo |
| Apps de streaming (YouTube, Netflix...) | Nada | Entregado, sin probar en equipo |
| La TV en pantalla real (Oleadas 3 a 6) | Se revisó el código a mano; no compiló en el PC de desarrollo | Entregado, sin probar en equipo |
| Salir de un juego (Select+Start) con RetroArch | Mando virtual, versión 1.1.0 | Funciona (VM, Master System) |

## 2. Consolas

Un solo programa (RetroArch 1.19.1) con un núcleo por consola. Los núcleos se bajan al construir la ISO.
Ningún juego se probó en un equipo real.

**BIOS:** "Obligatoria" = el juego **no abre** si falta. "Recomendada" = abre, pero puede andar mal o con menos
compatibilidad. Aegis OS **no trae BIOS**: tienen que ser tuyas.
**GPU:** "Necesita GPU" = usa gráficos 3D (OpenGL). Sin tarjeta gráfica real puede no abrir o ir lento, y la TV avisa.

| Consola | Núcleo | BIOS | GPU | Notas |
|---|---|---|---|---|
| NES | fceumm | No | No | |
| Famicom Disk | fceumm | **Obligatoria** (`disksys.rom`) | No | |
| SNES | snes9x | Opcional (`sgb_bios.bin`) | No | |
| Game Boy / Color | gambatte | Opcional | No | |
| Game Boy Advance | mgba | Opcional | No | Funciona sin BIOS. |
| Virtual Boy | mednafen_vb | No | No | Pantalla en rojo y negro. |
| Mega Drive / Genesis | genesis_plus_gx | No | No | |
| Master System, Game Gear, SG-1000 | genesis_plus_gx | No | No | |
| Sega CD / Mega CD | genesis_plus_gx | **Obligatoria** (`bios_CD_U/E/J.bin`; sirve una) | No | Usa `.cue`/`.chd`. Un `.bin` suelto no sirve. |
| 32X | picodrive | No | No | |
| **Sega Saturn (nueva)** | mednafen_saturn | **Obligatoria** (`sega_101.bin` o `mpr-17933.bin`) | No | Pesada para equipos de bajo consumo. Sin probar. |
| PC Engine / SuperGrafx | mednafen_pce_fast | Obligatoria **solo para discos** (`syscard3.pce`) | No | Los cartuchos `.pce` no la piden. |
| PlayStation | pcsx_rearmed | Recomendada (`scph5501`, `scph1001`...) | No | Sin BIOS corre con menos compatibilidad. |
| PSP | ppsspp | No | **Necesita GPU** | Lenta o inestable sin GPU real. |
| Nintendo 64 | mupen64plus_next | No | **Necesita GPU** | Pesada. |
| Dreamcast | flycast | Opcional (`dc_boot.bin`) | **Necesita GPU** | Usa `.cue`/`.gdi`/`.chd`. |
| NAOMI | flycast | **Obligatoria** (`naomi.zip`) | **Necesita GPU** | Además hacen falta los juegos correctos. |
| Atomiswave | flycast | **Obligatoria** (`awbios.zip`) | **Necesita GPU** | Igual que NAOMI. |
| Arcade (CPS, etc.) | fbneo y mame2003_plus | Según el juego | No | Si el juego no coincide con la versión del núcleo, falla. |
| Neo Geo | fbneo y mame2003_plus | **Obligatoria** (`neogeo.zip`) | No | Reconoce UNI-BIOS. |
| Neo Geo Pocket / Color | mednafen_ngp | No | No | |
| WonderSwan / Color | mednafen_wswan | No | No | |
| Atari 2600 | stella | No | No | |
| Atari 5200 | atari800 | **Obligatoria** (`5200.rom`) | No | |
| Atari 7800 | prosystem | Opcional | No | |
| Atari Lynx | handy | **Obligatoria** (`lynxboot.img`) | No | |
| MSX / MSX2, ColecoVision | bluemsx | Recomendada (carpeta `Machines`) | No | Sin esa carpeta puede no arrancar. |
| Intellivision | freeintv | Recomendada (`exec.bin`, `grom.bin`) | No | |
| Vectrex | vecx | No | No | |

**No incluidas:** DOS, Amiga, Commodore 64, 3DO, PC-FX, MAME moderno, ScummVM, Neo Geo CD.

**Si un juego no abre**, la TV muestra el motivo y qué hacer: falta la BIOS, falta el núcleo, la consola necesita
tarjeta gráfica, o el juego se cayó. En la VM, N64, PSP y Dreamcast usan un modo de software que **no se ha
probado**: puede que no abran.

**Partidas guardadas:** ahora se guardan en `saves/<Núcleo>/`. Las partidas viejas sueltas en `saves/` no se
encuentran solas; hay que moverlas a mano.

## 3. Mandos

Hay una base de 754 mandos Linux. Puedes agregar mandos propios en `~/.aegis/gamecontrollerdb.txt`, o usar
**Ajustes > Conectividad y Audio > Mandos y jugadores > Mapear mandos**.
Atajos en todo mando: **Select + Start** o **mantener Start 2 s** sale del juego. Un mando sin botón Select
(algunos 8BitDo o mandos de PC) puede salir manteniendo Start.

| Mando | Conexión | En la TV | En los juegos | Notas |
|---|---|---|---|---|
| AegisRemote (mando del celular) | Wi-Fi | Funciona (VM, app 1.1.0) | Funciona (VM, Master System) | App 1.2.1: sin probar en celular. |
| Xbox 360 / One / Series | USB / Bluetooth | Sin probar | Sin probar | Está en la base de mandos. |
| PlayStation 4 / 5 | USB / Bluetooth | Sin probar | Sin probar | Está en la base de mandos. |
| Switch Pro | USB / Bluetooth | Sin probar | Sin probar | Está en la base de mandos. |
| 8BitDo | USB / Bluetooth | Sin probar | Sin probar | Varios modelos en la base de mandos. |
| Mando genérico USB | USB | Sin probar | Sin probar | Si no está en la base, usa el asistente de mapeo. |

Cada fila sigue **sin probar con un mando físico**. Lo nuevo de la versión 2.0.0 (orden de jugadores, A/B,
mapeo propio, Bluetooth, botón guía) está **entregado, sin probar en equipo**.
Un mando enchufado puede tardar hasta 2 s en aparecer en la pantalla de jugadores. El orden de jugadores
vale desde el próximo juego que abras, no para el que está en marcha.

## 4. Celulares (AegisRemote 1.2.1)

- **Android mínimo: 6.0 (API 23).** Está construida para Android 14 (API 34). Se instala encima de la 1.1.0.
- La app 1.1.0 sigue sirviendo con la TV nueva (se conecta escribiendo la dirección y el PIN).
- El QR de emparejar solo funciona con una IP de red local (10.x, 172.16-31.x, 192.168.x). Con un nombre como
  `tv.local` la app lo rechaza a propósito.

| Celular | Android | Instala | Conecta | Reconecta | Enviar a la TV | Notas |
|---|---|---|---|---|---|---|
| - | 6 o más | Sin probar | Sin probar | Sin probar | Sin probar | Nunca se instaló en un celular. Solo hay 120 comprobaciones automáticas del código. |

Agrega una fila cuando pruebes uno (marca, modelo, versión de Android y qué anduvo).
