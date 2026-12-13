# Cambios de Aegis OS

Formato: lo nuevo arriba. "VM" es la maquina virtual QEMU de `build/aegisctl.py`; "sin probar en equipo"
quiere decir que solo pasaron las pruebas automaticas y la VM, no un equipo, mando o celular reales.

## 0.9.1 (Beta: microfono, jugadores por juego y actualizar con una ISO)

Beta, acceso anticipado: AegisOS está en desarrollo. Puede fallar y cambiar de una versión a otra. Probado en máquina virtual y en pocos equipos reales.

- **Sonido de entrada:** Ajustes > Sonido lista los microfonos, deja elegir uno, subir el volumen, silenciarlo y probarlo 3 segundos con una onda en pantalla. Elegir una salida HDMI ya no rompe la captura (`~/.asoundrc` separa salida y entrada) y el volumen de salida con solo ALSA usa la tarjeta elegida.
- **Microfono en web apps:** solo la web app que se abre puede usarlo; los sitios libres y la camara no tienen permiso.
- **Jugadores por juego:** insignia "2 J" en cada tarjeta, "Jugadores: N" en la ficha, orden "Jugadores" y filtro "Solo multijugador". Datos de libretro-database (CC BY-SA 4.0, ver `THIRD_PARTY.md`): 77 % de 9.255 ROMs de prueba tienen numero; sin dato no se muestra nada.
- **El instalador ya no borra por error:** un disco con AegisOS ofrece "Actualizar (conserva ROMs, BIOS, caratulas, web apps, ajustes y partidas)"; borrar pide elegir "Borrar todo" y el servicio rechaza el borrado sin la frase exacta.
- **Actualizar con una ISO firmada:** arrancar la ISO nueva y elegir Actualizar, o abrir un `.iso` en el explorador y elegir "Actualizar AegisOS con esta ISO". Se comprueba la firma y el SHA-256 de cada archivo antes de escribir; solo se escribe el espacio libre y los datos no se tocan. La ISO trae `aegis_update/` firmado.
- **Buscar actualizaciones al encender:** una consulta a GitHub (no descarga nada), con aviso de 12 s si hay version nueva. Se apaga en Ajustes > Actualizar.
- **Brave:** noticias de Brave desactivadas (`BraveNewsDisabled`).
- **Sin probar en equipo real:** ver `docs/handover/release_091.md`.
- Incluye 0.9.0.

## 0.9.0 (Beta: menos caidas, mas velocidad y mas opciones)

Beta, acceso anticipado: AegisOS está en desarrollo. Puede fallar y cambiar de una versión a otra. Probado en máquina virtual y en pocos equipos reales.

- **Mucho mas rapido con miles de juegos:** la lista de 9.000 ROMs se calcula una vez (antes copiaba todo en cada cuadro) y el escaneo baja de 7,4 s a 0,6 s (prueba con 9.100 ROMs falsos).
- **Menos caidas:** si un comando del sistema falla, aegisd responde un error y sigue vivo. Si la TV se congela, se reinicia sola; si Xorg se cae, se levanta de nuevo (a la tercera reinicia el equipo una vez). El apagado cierra juegos y discos con calma. Los ajustes se guardan con copia de respaldo (`.bak`).
- **Inicio con 3 filas:** heroe, "Continuar jugando" (hasta 5 juegos recientes) y apps. Boton Energia arriba a la derecha.
- **Explorador en 2 filas** y boton "Elegir consola" para discos que no se pudieron reconocer.
- **Lista de juegos:** salto por pagina y por letra, orden (A-Z, Reciente, Original) y filtro (Todos, Favoritos, Sin caratula), busqueda con `/` o Y del mando, ultimas 5 busquedas. Insignia "Falta BIOS".
- **Ajustes mas claros:** una sola fila de resolucion con la lista real, idioma una sola vez, barra de ayuda segun el dispositivo (teclado, mando o raton) y teclado en pantalla con simbolos y acentos. Un solo "Ajustar a la pantalla" reemplaza los dos margenes.
- **Web apps:** 14 plantillas (Twitch, Spotify, YouTube Music, Kick, Apple TV+, Paramount+, Stremio), Jellyfin y Plex por direccion, avisos claros si la app se cierra o falta Widevine, y teclado de la web con simbolos.
- **Compatibilidad:** opciones propias para los nucleos de Saturn, Mega Drive, 32X, Game Boy Advance y arcade (FBNeo), atajos de mando (Select + boton), perfil "ligero" para equipos lentos, deteccion de discos CHD.
- **Caratulas (0.8.8):** emparejado mucho mejor (nombres con region, MAME y FBNeo); distingue "no existe" de "fallo la red"; no guarda paginas de error como caratula.
- **Actualizaciones mas seguras:** un paquete con firma mala nunca se aplica, se limpian las descargas viejas, hace falta mas espacio libre antes de bajar, y se puede cancelar la descarga.
- **Seguridad de la web y el celular:** el PIN no viaja por UDP, se rechazan pedidos de otros sitios, cambios solo por POST, bloqueo creciente tras errores y sesion de 2 horas.
- **App AegisRemote 1.2.4 con firma nueva de AegisOS:** quien tenga la app vieja debe desinstalarla una vez, instalar la 1.2.4 y emparejar otra vez con el QR.
- **Stremio Web** funciona solo con addons de enlace directo (o Real-Debrid); no hay torrents.
- **Portapapeles de las web apps:** solo se abre para el sitio de la app que se lanza (antes, para todos). Los atajos del mando y las teclas Inicio/Fin/RePag/AvPag ya no se usan cuando hay un video o pantalla completa.
- **BIOS:** la reparacion de nombres de BIOS no se repite cada segundo, no corre dos veces a la vez y la carpeta machines se copia como Machines sin renombrar la del dueno.
- **Control remoto:** el boton OK del celular solo hace clic si la TV de verdad muestra el cursor (la TV avisa); un `launch` de una app que no existe o esta oculta ya no cierra el juego en curso; el texto largo sin xclip avisa en vez de perderse; la lista de apps se guarda 2 s; la clave del APK ya no va en la linea de comandos al firmar.
- **Sin probar en equipo real:** solo pruebas automaticas y la VM (ver `docs/handover/release_090.md`).
- Incluye 0.8.7 y 0.8.8.
## 0.8.7 (Big Update: colores y app)

- **Colores mas calmos en la TV:** una sola paleta. Fondo #12141A (no negro puro), superficie #1A1E26, borde #2A303B, texto #F2F0EB, secundario #A8ADB8, un solo acento coral #E07A5F; exito #6BBF8A, aviso #E3B341, error #D96C6C, info #6CA6D9. Los 4 temas (Aegis Classic, Esmeralda, Ambar Pro, Mono Grafito) tienen un solo acento y texto que se lee a 4,5:1 o mas. Fondos de seleccion grises en vez de azul marino.
- El aviso "PIN apagado" es ambar (aviso), no rojo de alarma. Los botones del mando en la barra de ayuda van en un solo color.
- **QR del APK:** en el Paso 5 del asistente ("Control remoto con el celular") los dos QR miden 180 px o mas y la direccion va debajo. La tarjeta "Control Remoto APK" del Inicio abre el APK directo (antes abria la pagina de inicio, que no tenia enlace al APK).
- **Paginas web:** misma paleta; la pagina de inicio empieza con el boton "Descargar app AegisRemote (APK)" (ver `docs/handover/web_colores_087.md`).
- App AegisRemote 1.2.3 (ver `docs/handover/apk_123.md`).
- Incluye 0.8.6 (lista de resoluciones por pantalla).

## 0.8.6

- **Lista de resoluciones con varias pantallas:** si solo hay una pantalla encendida (o "Solo segunda pantalla"), la lista trae los modos de ESA pantalla. Con "Ampliar", o "Solo pantalla principal" y otra conectada, primero se elige "Pantalla 1 (nombre) / Pantalla 2 (nombre)" (cada una con su resolucion actual) y luego sus modos. En "Duplicado" solo salen las resoluciones que comparten y avisa "Duplicado: misma resolucion en ambas". El titulo dice el nombre de la pantalla.
- Sin probar con dos pantallas reales: solo pruebas con texto de `xrandr` falso de 2 salidas (C++ y Go).

## 0.8.5

- **La TV ya no queda en una esquina de la pantalla:** la ventana usa el modo real que muestra el panel (lo que dice `xrandr` de la salida activa), no el tamaño virtual de X. Si X es mas grande que el panel (tamano virtual, panning), se achica al panel al arrancar y cada 4 segundos. En un notebook ya no se fuerza `1280x720` al arrancar (solo en maquina virtual).
- Los menus caben siempre en pantallas chicas: la escala minima ya no empuja el pie de los menus fuera de la pantalla.
- La tecla de encendido sigue apagando el equipo aunque la TV se vea mal (aegisd la lee solo).
- **Listas desplegables:** todo ajuste con 3 o mas valores abre una lista (Arriba/Abajo elige, Aceptar confirma, Atras cancela, el valor actual lleva `*`). Resolucion sale de los modos reales de la pantalla, con "Automatico (recomendado)" arriba. Los de 2 valores (SI/NO) siguen alternando. Inventario completo en `docs/handover/pantalla_085.md`.
- Diagnostico USB: el registro de la TV trae una linea `aegis-ui display:` con el modo de X, la ventana, el renderer y la escala.

## 0.8.4

- **Escaneo USB que reconoce, no que adivina por el nombre de la carpeta:** `Reescanear ROMs y BIOS` y la importacion al enchufar recorren todo el pendrive (hasta 8 niveles; saltan carpetas ocultas, `System Volume Information` y `DISTROS`).
- BIOS: se reconocen por nombre en cualquier carpeta (sin mayusculas) y, si estan renombradas, por su MD5 del catalogo (archivos de hasta 64 MB). Se mantienen `dc/`, `fbneo/` y `Machines/`. Si hay varias copias gana la que valida el MD5; no se duplican.
- Juegos: cuenta toda carpeta de consola reconocida a cualquier nivel (`ROMs/psx`, `Juegos/MegaDrive`, `roms/PS1`; mas nombres como `Sega Genesis` o `Nintendo 64`). Un pack de BIOS o de emuladores (`fbneo/`, `saves/`, `Databases/`...) nunca crea juegos. Las BIOS de arcade (`neogeo.zip`, `pgm.zip`...) nunca son juegos.
- `Importar + Caratulas` (explorador) usa el mismo criterio con los packs.
- El aviso dice cuantas BIOS y ROMs encontro y en que carpetas.
- Herramienta `cmd/usbscan` para listar sin copiar.
- Sin probar en equipo real: solo VM y pruebas automaticas.

## 0.8.3

- **Drivers de video universales (libres):** al arrancar, AegisOS lee el fabricante de la GPU (Intel, AMD, NVIDIA) y carga solo su modulo (i915, amdgpu/radeon, nouveau). Antes cargaba todos y nouveau ni venia en la ISO.
- Se agregan `nouveau` y el firmware de NVIDIA (para nouveau). El driver propietario de NVIDIA no va en la ISO.
- Xorg usa `modesetting` (`amdgpu` si ese modulo quedo activo). Si falla, cae a modesetting, fbdev y vesa.
- CPU: con corriente, governor `performance` y EPP `performance` (intel_pstate, amd-pstate, acpi-cpufreq).
- El diagnostico USB suma `gpu_report` (fabricante, modulo, driver Xorg, driver Mesa y firmware).
- Sin probar en equipo real: solo VM y pruebas automaticas.

## 0.8.2

- **Tecla de encendido:** una pulsación siempre pregunta "¿Apagar el equipo?". En 0.8.1 la TV recibía la misma
  pulsación dos veces (de aegisd y del teclado de X) y la segunda cerraba la pregunta como "No".
- Si nadie responde, el equipo se apaga solo: a los 4 s si la TV no muestra la pregunta, a los 20 s si la muestra.
- "Sí" apaga; "No" cancela. Si el apagado normal no detiene el equipo, aegisd usa el apagado directo del kernel.

## 0.8.1

- **Ajustes > Sistema:** la fila "Instalar en Disco Interno" ya no aparece cuando Aegis está instalado en el
  disco. Solo se ve al correr desde el medio vivo (ISO, USB, Ventoy). Si la TV no recibe el dato (aegisd viejo),
  la fila se ve como antes. El comando `install_start` responde `ya_instalado` en un sistema instalado.
- **Teclado:** mapa completo (Windows = Inicio, Esc/Retroceso, Enter/Espacio, Tab, Re Pág/Av Pág, Inicio/Fin,
  F1, volumen, silencio, encendido, Alt+F4 / Ctrl+Q). Lista en `docs/GUIA.md`.
- **Botón de encendido:** la TV pregunta "¿Apagar el equipo?" (Sí / No con mando, teclado o mouse).
- **Apagar y reiniciar:** pantalla fija "Apagando..." / "Reiniciando..." para que no parezca congelado.
- **Cursor:** en modo auto se ve 30 s tras mover el mouse (antes 5 s). En modo oculto, un mouse real lo muestra.
  En preguntas y al apagar siempre se ve.
- **Rendimiento:** con dibujo por software se omiten el fondo por juego y la sombra de la barra de arriba.
- **Textos de Ajustes:** "Energía" pasa a "Apagar el equipo sin uso", "Sensibilidad Giroscopio" a
  "Velocidad del cursor", y "Guardar Configuración Persistente" muestra "Guardar ahora".

## 0.8.0 (primera versión pública)

Primera versión publicada. Reúne el trabajo de las oleadas 1 a 7 (la numeración interna anterior,
1.x y 2.x, queda abajo solo como historial).

- **Emuladores:** más consolas (Sega Saturn), aviso claro cuando un juego no abre ("falta la BIOS", "necesita
  tarjeta gráfica"), partidas guardadas cada 10 s y opciones livianas por consola.
- **Oleada 1, celular y seguridad:** la app del celular se baja por QR desde la TV (`/AegisRemote.apk`), aviso de
  PIN apagado y archivo del PIN solo para su dueño. Instalador blindado: no toca un disco si el pendrive de
  arranque está incompleto y no instala sobre el disco del que arrancó.
- **Oleada 3, mandos:** pantalla "Mandos y jugadores" (jugador 1 a 4, asistente para mandos desconocidos, cambiar
  A/B), Bluetooth con mensajes claros y botón guía para abrir el Menú Rápido.
- **Oleada 4, respaldo y actualizaciones:** respaldo y restauración de ajustes, mensajes claros, modo seguro, y
  actualizar el sistema instalado con vuelta atrás. Los paquetes de actualización van firmados.
- **Oleada 5, primer uso:** asistente de primer arranque, idioma español / inglés, QR doble, errores en palabras
  simples y mejor accesibilidad.
- **Oleada 6, celular y streaming:** app del celular 1.2.x, apps de streaming y avisos.
- **Oleada 7, energía y hora:** encendido por red (Wake-on-LAN), apagado tras un tiempo sin uso y zona horaria.
- **Lo que sigue sin probar en equipo:** mandos reales, celular real, Bluetooth, Ventoy, Rufus, instalación en
  disco, USB reales y TV real. Ver `docs/COMPATIBILIDAD.md`.

## Historial anterior (numeración interna, antes de la 0.8.0)
## 1.1.0 (2026-12-10)

### Mandos: cualquier mando en cualquier consola
- RetroArch usa la SDL 2.24 del sistema (la misma de la TV) en vez de su copia vieja: los mandos tienen el mismo
  orden y los mismos botones en la TV y en los juegos. Un solo mapeo sirve para todas las consolas y 4 jugadores. (VM)
- Arreglo: en Ajustes, izquierda/derecha no funcionaba en las filas nuevas (pantallas, resolucion, botones del
  mando, apagar pantalla, idioma, fondo por consola, PIN): izquierda salia a la lista. (VM)
- Base de mandos de la comunidad (`assets/gamecontrollerdb.txt`, 754 mandos Linux). Mandos propios en
  `~/.aegis/gamecontrollerdb.txt`. (VM, solo mandos virtuales)
- Atajos iguales en todo mando: Select+Start sale del juego, Select+R guarda, Select+L carga, Select+boton de
  arriba abre el menu de RetroArch. (VM: salir)
- Un celular conserva su numero de jugador; los mandos fisicos toman los numeros libres. (pruebas automaticas)
- La cruceta del celular ahora funciona en los juegos y en la TV. (VM)
- La TV lee mandos enchufados despues de encender, la palanca izquierda y muestra los nombres de botones de cada
  marca (Xbox, PlayStation, Nintendo). (VM, salvo enchufar en caliente)
- Asistente "Configurar Botones del Mando" en Ajustes > Pantalla y Cursor. (VM)
- Arreglo: la TV no podia leer ningun mando (permisos de `/dev/input`). (VM)

### Celular (AegisRemote 1.1.0)
- Reconecta solo si se corta la red (unos 80 s) y conserva el jugador. Aviso "Reconectando..." o "Sin Wi-Fi". (sin probar en celular)
- "Enviar a la TV": juegos (la consola se detecta sola), BIOS y fotos de fondo. Funciona con el PIN activado. (sin probar en celular)
- Tableta en vertical: columna centrada. (sin probar en celular)

### Aspecto
- Temas importables (`custom_theme` en un paquete) y galeria: Synthwave Noche, Nord Polar, Dracula, Ambar Retro.
- Editor de temas en la web (`/theme`) con vista previa; no guarda temas que se lean mal a 3 metros. (VM)
- Tamano de interfaz libre de 80 % a 130 %. (VM)
- Fondo propio para cada consola en el arcade. (VM)
- Los botones claros llevan texto oscuro. (VM)

### Facil de usar
- Idioma espanol / ingles (Ajustes > Personalizacion). (VM)
- "Estado del Sistema" (semaforo con consejos) y "Ayuda: Como se usa" en el Menu Rapido. (VM)
- Errores en palabras simples ("el disco esta lleno", "usa otro USB"...).
- Paquetes de USB o enlaces piden confirmacion en la TV antes de instalar nada. (VM)
- Pantallas: duplicar / ampliar / solo una, resolucion, y "Mantener?" con vuelta atras en 15 s.
- PIN opcional y apagado por defecto (Ajustes > Sistema y Energia).

### Estabilidad y consumo
- Vigilante: `aegisd` y la TV se reinician solos; `crash.log`; modo seguro tras 3 caidas seguidas. (VM)
- "Guardar Diagnostico (USB)" o `aegisd diag`: zip con registros, PIN y claves tapados. (VM)
- CPU con `schedutil`/`ondemand` (antes siempre `performance`; `aegisperf` al arrancar lo vuelve a poner).
- Pantalla se apaga sola sin actividad (15 min por defecto, configurable). (sin probar: la VM no tiene DPMS)
- zram en equipos con poca RAM. Medidor `build/bench_vm.py`: en la VM usa ~150 MB de RAM en reposo.

### Importar datos
- ROMs: rutas seguras, zip/7z, imagenes de disco, reintentos y reportes de errores.
- BIOS con catalogo y verificacion MD5; ROMs de arcade en minusculas y copiadas a FBNeo y MAME2003-Plus.
- Paquetes: ajustes validados con "deshacer", Wi-Fi, exportar con sumas SHA-256.

### Para desarrollo
- CI en `.github/workflows/ci.yml` (Go, compilacion de la TV, scripts de arranque).
- Pruebas nuevas en Go, C++ y Python (idioma: falla si una traduccion apunta a un texto que no existe).

## 1.0.0
- Primera version publica: TV en C++/SDL2, demonio `aegisd` en Go, control remoto por celular, arcade con
  RetroArch, instalador de apps y de disco interno.
