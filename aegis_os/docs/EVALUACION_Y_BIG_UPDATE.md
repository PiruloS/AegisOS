# Aegis OS: evaluacion en modo critica y plan de Big Update

Fecha de la revision: sobre el codigo actual (Go ~18.300 lineas, C++ ~6.200, 25 archivos de prueba).
Regla de la nota: 0 a 10. Una nota solo sube con algo que se pueda comprobar (prueba, medida o uso real).
Lo que no se probo en un equipo real se marca con (?) y se castiga.

## 1. Rubrica y notas

| # | Area | Nota | Por que (evidencia) | Lo que mas la subiria |
|---|------|------|---------------------|-----------------------|
| 1 | Mandos fisicos | 3 | La TV solo lee botones 0, 1, 3, 6 y 7 y la cruceta (`SDL_JOYBUTTONDOWN`, `SDL_JOYHATMOTION`). No lee palancas analogicas. Abre los mandos solo al arrancar (no hay `SDL_JOYDEVICEADDED`). No usa `SDL_GameController` ni `gamecontrollerdb`. | Base de mandos + enchufar en caliente + palancas + asistente de botones |
| 2 | Giroscopio | 4 | Solo existe en el celular (`AirMouseController`). Ningun mando fisico (DualShock, DualSense, Switch Pro) da giroscopio. Sensibilidad de 1 a 5 y nada mas. | Giroscopio de mandos via evdev + calibracion + suavizado |
| 3 | Rendimiento y bajo consumo | 5 | La TV solo se redibuja cuando algo cambia (bandera `dirty`): bien. No hay governor de CPU, zram, apagado de pantalla ni temporizador de reposo en el codigo. El perfil instala `pipewire`, `pulseaudio` y `jack` juntos, mas `brave-browser`. No hay medida de arranque ni de RAM. | Medir primero; quitar duplicados de audio; zram; reposo |
| 4 | Estabilidad | 6 | Buenas bases: guardado atomico, importador seguro, deshacer, 25 archivos de prueba. Faltan: CI (no existe `.github`), vigilante que reinicie el demonio o la TV, registro de fallos facil de leer, boton de diagnostico. El ISO nunca se reconstruyo con los cambios nuevos (?). | CI + vigilante + exportar diagnostico + prueba en equipo real |
| 5 | Seguridad | 7 | PIN opcional con limite de intentos, rutas seguras, solo https en manifiestos, confirmacion antes de instalar. Riesgo: con el PIN apagado (por defecto) cualquiera en la red local controla el equipo. | Aviso claro en la TV cuando el PIN esta apagado; modo "invitado" |
| 6 | Importar datos (ROMs, BIOS, apps, ajustes) | 8 | Fases 1 a 6: reportes de error, BIOS con catalogo, confirmacion, validacion, exportar con SHA-256, deshacer. | Verlo con mas USB reales |
| 7 | Personalizacion | 6 | 4 temas fijos + tema importable + fondos + 3 tamanos (85, 100, 115). Faltan: fuente, densidad, tema por consola, editor en la web, sonidos. | Galeria de temas + editor con vista previa |
| 8 | Diseno visual | 5 (?) | Hay modales, paletas y contraste revisado en el tema nuevo. Nada se vio en una TV real. No se evaluo tamano de letra a 3 metros. | Prueba en TV real + ajustes de tamano libre |
| 9 | APK de control | 6 (?) | Mando virtual personalizable, L3/R3, palanca derecha, herramientas de emulador, modo web. Compila y esta firmado, pero nunca se probo en un celular. | Probar en celular + vibracion + teclado + enviar archivos |
| 10 | Humanizar (lenguaje, guia, calidez) | 4 | Mensajes de importacion en palabras simples: bien. Pero no hay selector de idioma (0 referencias a idioma en la UI), no hay ayuda en pantalla ni leyenda de botones, y los errores de la TV no dicen como arreglarlos. | Idioma, ayuda contextual, errores con solucion |
| 11 | Accesibilidad | 2 | Solo 3 tamanos. Sin modo daltonico, sin letra grande real, sin lector de pantalla, sin teclado alternativo para mandos. | Letra grande, alto contraste, daltonismo |
| 12 | Documentacion y comunidad | 3 | Solo `README.md`. Sin guia de usuario, sin CHANGELOG, sin lista de equipos probados, carpeta `extras/aegis-streaming` (app de referencia, de otro proyecto) dentro. | Guia corta, CHANGELOG, tabla de compatibilidad |

**Nota global: 5,2 / 10.** Es un buen motor (importar, seguridad, control remoto) con una capa de uso diario floja (mandos, idioma, ayuda) y sin pruebas en equipo real.

## 2. Lo que mas pesa en la nota

1. Nada probado en hardware real: ISO sin reconstruir, TV, APK y mandos sin ver. Mientras sea asi, ninguna area pasa de 7.
2. Mandos fisicos: es el area mas debil y la que mas importa en un OS de arcade.
3. Sin CI ni vigilante: un fallo de la TV deja la pantalla muerta hasta reiniciar.

## 3. Big Update propuesto (por oleadas, de mayor a menor retorno)

### Oleada 0: Verificar (antes de agregar nada)
- Reconstruir el ISO con los cambios nuevos y arrancarlo en QEMU.
- Probar en 1 PC viejo y 1 TV real: tomar capturas y medir RAM libre y tiempo de arranque.
- Probar el APK en 1 celular. Guardar los resultados en una tabla de compatibilidad.
- Subida esperada: +1 a casi todas las areas.

### Oleada 1: Mandos y giroscopio (sube areas 1 y 2 de 3-4 a 7-8)
- Usar `SDL_GameController` con un `gamecontrollerdb.txt` incluido, para que los botones tengan nombre (A, B, X, Y) en vez de numero.
- Detectar mandos al enchufarlos o apagarlos (`SDL_CONTROLLERDEVICEADDED/REMOVED`) y mostrar un aviso "Mando 2 conectado".
- Navegar con la palanca izquierda y los gatillos, con repeticion al mantener.
- Asistente "Configura tu mando" para los que no esten en la base, y opcion de intercambiar A/B para mandos estilo Nintendo.
- Pantalla "Jugadores": quien es el jugador 1 a 4, bateria y vibracion de prueba.
- Atajos de salida (Select + Start) y menu rapido con un solo boton.
- Giroscopio de mandos: DualShock, DualSense y Switch Pro exponen sensores como dispositivo evdev aparte; leerlos en `aegisd` para el cursor virtual, con calibracion, zona muerta y suavizado.
- APK: calibrar, boton "centrar", curva de sensibilidad, perfiles por juego o aplicacion.
- Bluetooth en la TV: emparejar mandos 8BitDo, DS4, DualSense y Switch Pro sin celular.

### Oleada 2: Estabilidad y bajo consumo (sube areas 3 y 4 a 7-8)
- CI en GitHub Actions: `go test`, `go vet` para Linux y revision de sintaxis de C++.
- Vigilante: si `aegis-ui` o `aegisd` se cae, reiniciarlo y guardar la causa.
- Boton "Exportar diagnostico" (registros, version, equipo, RAM) a USB.
- Arranque en modo seguro (tema basico, sin importar nada) si fallo 3 veces seguidas.
- Dejar una sola pila de audio (PipeWire o ALSA) y quitar JACK y PulseAudio si no se usan.
- zram, governor de CPU y apagado de pantalla por inactividad (configurable).
- Medidor de RAM y de arranque dentro de la prueba de QEMU, con un limite que falle si se pasa.

### Oleada 3: Humanizar (sube areas 10 y 11)
- Idioma: tabla de textos (es y en primero) y selector en el asistente inicial.
- Leyenda de botones al pie de cada pantalla ("A elegir, B volver").
- Cada error de la TV con una frase de solucion ("No hay BIOS de PS1: ponla en bios/").
- Tour corto la primera vez y pantalla "Que hay de nuevo" tras actualizar.
- Nombre del equipo y saludo ("Buenas noches, sala"), perfiles por persona, modo ninos.
- Modo "todo bien": una pantalla con luces verdes (red, mandos, audio, espacio).
- Letra grande real, alto contraste, modo daltonico.

### Oleada 4: Personalizacion y diseno (sube areas 7 y 8)
- Galeria de temas (Synthwave, Nord, Dracula, Ambar) con vista previa en la web.
- Editor de colores en la web con vista previa en vivo; exportar a un paquete.
- Tamano libre (80% a 130%), densidad de tarjetas, fuente a elegir.
- Tema por consola (por ejemplo, fondo rojo para NES) y sonidos opcionales al navegar.

### Oleada 5: APK (sube area 9)
- Vibracion en botones, teclado para escribir en la TV, enviar ROMs y fotos desde el celular.
- Perfiles de mando por emulador, auto-reconexion, aviso cuando se pierde la red.
- Diseno para tableta.

### Oleada 6: Documentacion y orden (sube area 12)
- Guia de usuario de 1 pagina con capturas, `CHANGELOG.md`, tabla "equipos probados".
- Mover `extras/aegis-streaming` a su propio repositorio.

## 4. Orden recomendado

0 -> 1 -> 2 -> 3 -> 4 -> 5 -> 6. La oleada 0 va primero porque sin ella las notas siguientes no se pueden comprobar.

Nota esperada tras 0, 1 y 2: **6,8 / 10**. Tras todo: **7,8 / 10**. Pasar de ahi exige probar en muchos equipos distintos.

## 5. Avance (oleadas 0, 1 y 2, probado en QEMU con mandos virtuales)

| Oleada | Hecho | Probado en VM |
|---|---|---|
| 0 | ISO/paquete reconstruido en `aegis_test_out`, TV compilada con g++ de Linux sin avisos | Si: arranca, se ve bien, 332 MB de 2 GB usados |
| 1 | Permiso de `/dev/input` (sin esto la TV no veia ningun mando), palanca izquierda, mandos en caliente, asistente de botones, API `SDL_GameController` + base `gamecontrollerdb` (754 mandos Linux), nombres de botones por marca (Xbox, PlayStation, Nintendo) | Palanca, asistente, guardado y barra de botones: si. Mando fisico real y enchufado en caliente: no |
| 2 | Vigilante (`aegis-supervise`) para `aegisd` y la TV, `crash.log`, modo seguro tras 3 caidas rapidas, diagnostico a USB (TV y `aegisd diag`), CPU sin `performance` fijo (schedutil/ondemand), zram de respaldo, apagado de pantalla por inactividad, medidor `build/bench_vm.py`, CI en `.github/workflows/ci.yml` | Vigilante, modo seguro y diagnostico: si. Apagado de pantalla y governor: no (la VM no tiene DPMS ni cpufreq) |

Notas medidas: `aegis-ui` 123 MB, `aegisd` 17 MB, 89 procesos, zram ya activo en Tiny Core.
Pendiente de la oleada 1: giroscopio de mandos fisicos. Pendiente de la 2: quitar audio duplicado (PipeWire + PulseAudio + JACK) tras medirlo en un equipo real.

## 6. Audio medido (VM, reposo)

| Proceso | RAM | Uso |
|---|---|---|
| Xorg | 56 MB | pantalla |
| aegis-ui | 111 MB | TV |
| aegisd | 18 MB | demonio |
| wireplumber | 17 MB | control de audio |
| pipewire | 8 MB | audio |
| pipewire-pulse | 8 MB | puente para apps Pulse (Brave, RetroArch) |

Paquetes en disco: pipewire 3,6 MB, pulseaudio 1,1 MB, libpulseaudio 0,6 MB, jack 0,7 MB.
Decision: no se quita nada. El demonio PulseAudio nunca corre (solo su libreria, que usan Brave y RetroArch).
JACK no corre como servicio, pero el binario de RetroArch enlaza `libjack.so.0` y `libpulse.so.0`:
quitarlos rompe los juegos. Ahorro posible real: ~1 MB de disco, 0 MB de RAM. No vale el riesgo.

## 7. Oleada 3 (hecha) y comienzo de la 4

- Idioma espanol / ingles: un solo punto de traduccion (`ui/src/i18n.hpp`), selector en Ajustes > Personalizacion,
  comando `set_lang`, prueba `tests/test_i18n.py` que falla si una clave no existe en el codigo. Probado en VM.
- "Estado del Sistema" (semaforo con consejo) y "Ayuda: Como se usa" (con los botones del mando real) en el Menu Rapido. Probado en VM.
- Errores en palabras simples (`explain_error`): disco lleno, solo lectura, sin permiso, USB quitado, red lenta, PIN.
- Oleada 4: galeria de temas `themes/` (Synthwave Noche, Nord Polar, Dracula, Ambar Retro), todos pasan la prueba de contraste.

## 8. Oleada 4: editor de temas y tamano libre (hecho, probado en VM)

- Tamano de interfaz libre: 80% a 130% de 5 en 5 (antes 85/100/115; los valores viejos siguen validos).
  En la TV: Izq/Der ajusta, Enter vuelve a 100%.
- Editor web `/theme` (enlace en la pagina de inicio de la web): selectores de color, vista previa de la TV,
  medidas de legibilidad hechas por el demonio, galeria (4 temas + 4 de fabrica), tamano, deshacer y descarga
  como paquete USB. Detras del PIN como todas las paginas; los cambios solo con POST; textos de datos sin innerHTML.
- Reglas de legibilidad (`state.CheckThemeContrast`): texto 7:1, texto gris 4.5:1, acentos 3:1, texto en botones
  4.5:1, midiendo las tarjetas transparentes sobre el fondo. Un tema que no cumple no se guarda.
- Fallo encontrado en la VM y arreglado: con colores claros (Nord) el texto blanco de los botones no se leia.
  Ahora la TV elige texto blanco u oscuro segun el boton (`aegis::text_on`), igual que la vista previa web.

## 9. Fondos por consola (hecho, visto en VM)

- Cada consola tiene su fondo en el arcade: imagen propia (subida en `/theme` o en un paquete, `wallpapers.systems`)
  o, sin imagen, el fondo arcade tenido con el color de la consola (`arcade.SystemSpec.AccentColor`).
- Ahorro: el fondo cambia cuando la rueda se queda 300 ms en una consola; maximo 3 fondos en memoria; se liberan al
  abrir un juego. Interruptor en Ajustes > Arcade y ROMs y en la web. Se exportan e importan en paquetes.

## 10. Cualquier mando con cualquier emulador (hecho; NO probado dentro de un juego)

- RetroArch 1.19.1 de la imagen trae el driver SDL2 (SDL 2.24). Ahora usa `input_joypad_driver = "sdl2"`: todo mando
  que SDL conoce (base propia, `gamecontrollerdb.txt` con 754 mandos Linux, archivo del usuario y el mapeo automatico
  de Linux) da los mismos numeros, y un solo mapeo RetroPad sirve para los 4 jugadores y todos los nucleos.
- Atajos iguales en todo mando: Select+Start salir (RetroArch pide pulsarlo 2 veces), Select+R guardar,
  Select+L cargar, Select+boton de arriba menu.
- Jugadores por partida (`AssignPlayers`): un celular conserva su numero; los mandos fisicos toman los libres, en el
  orden que da `aegis-ui --list-pads` (un SDL nuevo, igual que RetroArch).
- Celular: 307/308 se intercambian (`uinput.PhoneToPadCode`) porque SDL lee 307 como "X" (izquierda): medido en VM.
- Visto en VM: RetroArch usa sdl2, ve los 4 mandos, aplica estos mapeos, la lista de jugadores y la base de mandos.
- NO verificado: en la VM RetroArch no responde a ninguna entrada (mando ni teclado), con sdl2, udev o linuxraw, ni
  con una configuracion minima ajena a Aegis; los eventos si salen del mando virtual y los comandos de red si
  funcionan. Probable causa: foco de ventana sin gestor de ventanas (Xorg sin WM). Puede pasar tambien en equipo real:
  probar un juego y Select+Start dos veces es la prueba pendiente mas importante.

## 11. Oleada 5: APK 1.1.0 (compilado y firmado; NO probado en un celular)

- Reconexion sola: el celular manda "ping" cada 4 s; 12 s sin respuesta = corte. Reintenta 1, 2, 4 y luego cada
  8 s (unos 80 s) pidiendo el mismo numero de jugador. Aviso amarillo arriba ("Reconectando..." o "Sin Wi-Fi").
  Al cortarse suelta todos los botones apretados. Con un PIN nuevo en la TV deja de intentar y lo dice.
- "Enviar a la TV" (fila de accesos rapidos): juego, BIOS, foto de fondo de Inicio, del Arcade o de la consola en
  pantalla. El juego va sin consola (`system=auto`): Aegis la detecta con las reglas del importador USB; si no
  puede (un .zip) pregunta la consola. Con el PIN activado entra en la web con el mismo PIN. Barra de avance.
- Tableta en vertical: columna centrada de 600 dp.
- Ya existian: vibracion en botones, teclado en vivo, perfiles de mando por consola y orientacion.
- Probado en Go: subida con deteccion, 401 -> login -> subida con cookie (mismo camino que el APK), ping/pong y
  recuperar el numero de jugador al reconectar.

## 12. Por que los juegos no recibian entrada (resuelto y probado en VM)

Tres fallos encadenados, medidos uno por uno con una senal clara (boton de "salir" que cierra RetroArch):

1. RetroArch trae su propia libSDL2 vieja (`/usr/local/lib/retroarch/lib`). Con ella los mandos se numeran por
   ruta sysfs como texto (indice 0 = Pad 3) y se leen como joystick crudo (Select = boton 10, no 4). Arreglo: el
   lanzador precarga la SDL 2.24 del sistema (`LD_PRELOAD`, `arcade.DefaultSystemSDL`), la misma de la TV:
   orden 1-2-3-4 y Select = 4. La lista de jugadores vuelve a pedirse a `aegis-ui --list-pads`.
2. La cruceta del celular enviaba solo el hat; SDL 2.24 lee la cruceta del mando virtual desde BTN_DPAD_* (544-547).
   Arreglo: `pad_hat` tambien aprieta y suelta esos botones (`syncDpadButtons`). Arregla tambien la TV.
3. `quit_press_twice`: la segunda pulsacion de Select+Start no cerraba. Arreglo: apagado (dos botones a la vez ya
   son intencionales).

Prueba final por el camino real (juego lanzado desde la web de la TV, celular jugador 1): el boton inicia la
partida de Alex Kidd, la cruceta lo mueve y Select+Start cierra el juego al primer intento.
