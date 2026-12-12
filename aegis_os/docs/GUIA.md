# Guía de Aegis OS

Aegis OS convierte un PC viejo o de bajo consumo en una TV para ver series y jugar juegos retro.
Se maneja con un mando, con el celular o con un teclado.

> **Estado:** los pasos de instalación (Rufus, Ventoy, disco duro) **no se han probado todavía en un equipo real**.
> Solo se probaron en una máquina virtual. Si algo no sale como dice aquí, para y no insistas: mira la sección 10.

## Antes de empezar: 3 reglas

> ## 1. Haz copia de lo que quieras conservar
> Instalar en un disco duro **borra todo lo que hay en ese disco**. No hay vuelta atrás.
>
> ## 2. Al encender, elige en el menú de arranque el PENDRIVE, no el disco duro
> Si arrancas desde el disco duro, entras al sistema viejo y el instalador falla.
>
> ## 3. Nunca instales sobre el mismo pendrive del que arrancaste
> El instalador debe escribir en el disco duro del equipo, jamás en el pendrive de Aegis OS.
> Si dudas de qué disco es cuál, no sigas.

Qué necesitas: un pendrive de 2 GB o más (se borra al prepararlo, salvo con Ventoy), el archivo `aegis_os.iso`
y un PC donde probar.

## 1. Preparar el pendrive

Elige **una** de estas dos formas.

### (a) Con Rufus (Windows). Se borra todo el pendrive

1. Conecta el pendrive. **Copia antes lo que quieras guardar de él.**
2. Abre Rufus. En **Dispositivo** revisa que sea tu pendrive (mira el tamaño). Si eliges otro disco, lo borras.
3. Pulsa **SELECCIONAR** y elige `aegis_os.iso`.
4. Pulsa **EMPEZAR**.
5. Rufus pregunta cómo escribir la imagen. Elige **Modo imagen DD** y confirma.
6. Rufus avisa que se borrará todo. Pulsa **Aceptar**.
7. Espera a que diga **LISTO**. Cierra Rufus y expulsa el pendrive.

Después de esto, Windows puede decir que el pendrive "no se puede leer" o está vacío. Es normal; no lo formatees.

### (b) Con Ventoy. Puedes seguir usando el pendrive para tus archivos

1. Instala Ventoy en el pendrive (una sola vez; **esto borra el pendrive**). Mira las instrucciones en
   [ventoy.net](https://www.ventoy.net).
2. Copia `aegis_os.iso` al pendrive, sin cambiarle el nombre (por ejemplo a la carpeta `DISTROS`).
3. Expulsa el pendrive.

## 2. Arrancar desde el pendrive

1. Apaga el equipo y conecta el pendrive.
2. Enciéndelo y pulsa enseguida la tecla del menú de arranque: **F12, F11, F10, F9, Esc** (depende de la marca).
3. En la lista, **elige el pendrive** (suele decir "USB" o el nombre del pendrive). **No elijas el disco duro.**
4. Con Ventoy: elige `aegis_os.iso`, y luego **Aegis OS Live / Instalador**.
5. Espera unos 3 minutos. Aparece la TV de Aegis OS.

Puedes usar Aegis OS así, "en vivo", sin instalar nada. Lo que cambies puede perderse al apagar si no instalas.

## 3. Instalar en el disco duro (opcional)

> **Aviso:** esto borra el disco que elijas. Revisa dos veces el nombre y el tamaño.
> **Nunca elijas el pendrive del que arrancaste.**

1. Arranca desde el pendrive como en la sección 2.
2. Abre el **Instalador** de Aegis OS.
3. Elige el **disco duro** del equipo (el interno).
4. Confirma y espera. No apagues ni saques el pendrive.
5. Al terminar, **saca el pendrive** y reinicia.

### Si el instalador dice un error

| Mensaje | Qué pasó | Qué hacer |
|---|---|---|
| `fuente_incompleta` | Estás en el sistema viejo del disco duro, o el pendrive no se montó. **No se tocó ningún disco.** | Apaga. Vuelve a la sección 2 y elige el pendrive en el menú de arranque. |
| `destino_es_el_medio_live` | Elegiste el mismo disco del que arrancaste (el pendrive). | Elige otro disco: el disco duro interno. Si es el único que aparece, no sigas. |
| `origen_desconocido` | No pudo saber de qué disco arrancó y por eso no deja elegir discos USB. | Elige un disco interno. |
| `sin_espacio_temporal` | No hay memoria libre para copiar los archivos antes de borrar. | Reinicia el equipo e inténtalo otra vez. Si se repite, el equipo tiene muy poca memoria. |

En todos estos casos el disco **no se borra**. Si el instalador falla a medias, el disco puede quedar sin sistema:
repite la instalación desde el paso 1 de esta sección.

## 4. Primer arranque

La primera vez sale el **Asistente Inicial** con 5 pasos. Todos se pueden saltar:

1. **Idioma:** español o English.
2. **Mandos:** cuenta tus mandos. Si alguno es desconocido, puedes configurarlo ahí.
3. **Red:** Wi-Fi, Bluetooth y audio.
4. **Pantalla:** tamaño, tema y teclado.
5. **Listo:** los QR para el celular y el PIN. Pulsa **Finalizar**.

Al terminar llegas al **Inicio**.

![Inicio](img/inicio.png)

## 5. Botones

| Botón (mando Xbox) | Qué hace |
|---|---|
| Palanca izquierda o cruceta | Moverse |
| A | Abrir / aceptar |
| B | Atrás |
| Y | Cambiar entre Streaming y Arcade |
| Start o botón guía | Menú rápido |

En un mando de PlayStation, A es la Cruz y B el Círculo. En uno de Nintendo, A y B están cambiados de lugar.
La barra de abajo de la pantalla siempre muestra los botones de tu mando.

- Cambiar jugador 1 a 4, mapear un mando raro o intercambiar A/B: **Ajustes > Conectividad y Audio > Mandos y jugadores**.
- Si el **botón guía** del mando no tiene efecto, usa Start. Dentro de un juego el botón guía no hace nada.

### Teclado (desde 0.8.1)

| Tecla | Qué hace |
|---|---|
| Windows (Super) | Volver a Inicio (cierra menús y ventanas de la TV) |
| Esc o Retroceso | Atrás |
| Enter o Espacio | Aceptar |
| Flechas | Moverse |
| Tab / Mayús+Tab | Siguiente / anterior |
| Re Pág / Av Pág | Saltar 5 filas arriba / abajo |
| Inicio / Fin | Primera / última fila (en Ajustes) |
| F1 o M | Menú rápido |
| S | Ajustes |
| Subir / bajar volumen | Volumen del sistema (de 5 en 5) |
| Silencio | Silenciar o activar el sonido |
| Botón de encendido | Pregunta "¿Apagar el equipo?" |
| Alt+F4 o Ctrl+Q | Cerrar la app o el juego abierto (pregunta antes) |
| F2 | Mostrar u ocultar el teclado en pantalla al escribir |

Mientras escribes, Espacio, Retroceso, Tab, Inicio, Fin y F1 van al texto.
En la pregunta "¿Apagar el equipo?": Enter, A o clic izquierdo = Sí. Esc, B, otro botón o clic derecho = No.
Pulsar otra vez el botón de encendido también apaga. Si nadie responde en 20 s, el equipo se apaga solo.
Al apagar o reiniciar sale una pantalla fija "Apagando..." o "Reiniciando...". El equipo no está congelado.

## 6. Control con el celular (emparejar por QR)

Necesitas Android 6 o más nuevo y estar en el mismo Wi-Fi que la TV.

1. En el último paso del asistente (o en el Inicio) la TV muestra **dos QR**.
2. **QR 1:** escanéalo con el celular. Baja la app **AegisRemote**. Instálala (el celular puede pedir permiso
   para instalar apps de fuera de la tienda). Si no puedes escanear, escribe en el navegador del celular la
   dirección que sale bajo el QR.
3. **QR 2:** con la app instalada, escanéalo. La app se abre y pregunta **"¿Conectar a la TV…?"**.
   Mira que la dirección sea la de tu TV y pulsa **Conectar**.
4. Si la TV no muestra QR, la app puede buscar la TV sola. Escribe la dirección y el PIN que salen en pantalla.

El celular sirve de control remoto, ratón (moviendo el celular) y mando de juego. Hasta 4 celulares a la vez.
Si se corta el Wi-Fi, la app vuelve a conectar sola.

Para que los celulares ya emparejados dejen de funcionar: **Ajustes > Sistema y Energía > Olvidar celulares (PIN nuevo)**
(pulsa dos veces).

## 7. Agregar apps de streaming

1. Ve a **Todas las aplicaciones**.
2. Elige el último recuadro: **Agregar apps de streaming**.
3. Se agregan YouTube, Netflix, Disney+, Max, Prime Video, Crunchyroll y Pluto TV. Solo se agrega lo que falta.
4. Las apps abren la página del servicio. Entra con tu propia cuenta.

Si una app se cierra sola, la TV dice por qué y qué hacer. Netflix, Disney+, Max y Prime Video pueden verse en
calidad limitada (720p) según tu equipo.

## 8. Jugar

1. Pulsa **Y** para ir al **Arcade**.
2. Elige una consola y pulsa **Ver Juegos**.
3. Elige un juego y pulsa **Jugar Ahora**.

![Arcade](img/arcade.png)

### Salir de un juego

- **Select + Start** a la vez, o
- **Mantén Start pulsado 2 segundos.**

Otros atajos dentro de un juego:

| Atajo | Qué hace |
|---|---|
| Select + R | Guardar la partida |
| Select + L | Cargar la partida |
| Select + botón de arriba | Menú del emulador |

Cualquier mando sirve para cualquier consola. No hace falta el mando original.

### Poner juegos y BIOS

- **USB:** pon los juegos en un USB y entra en **Ajustes > Arcade y ROMs > Importar ROMs**.
- **Web:** abre en el navegador del PC o celular la dirección que sale en Inicio (por ejemplo
  `http://192.168.1.20:8765`) y entra en **Gestor Web de ROMs**.
- **Celular:** en AegisRemote toca **Enviar a la TV** y elige el archivo.

Estas consolas **no abren sin su BIOS**: Neo Geo, Famicom Disk, Sega CD, Saturn, Atari Lynx, Atari 5200,
PC Engine CD, NAOMI y Atomiswave. Las BIOS **no vienen** con Aegis OS: deben ser tuyas y se ponen igual que los juegos.
Nintendo 64, PSP y Dreamcast necesitan tarjeta gráfica real. Detalle en [COMPATIBILIDAD](COMPATIBILIDAD.md).

## 9. Respaldar a USB, modo seguro y aspecto

### Respaldar y restaurar

1. Conecta un USB con espacio libre.
2. Entra en **Ajustes** y elige **Respaldar a USB**. Se guarda en la carpeta `AegisBackup` del USB.
3. Para volver atrás: **Restaurar desde USB**. La TV revisa el respaldo, te muestra qué cambiará y te pide confirmar.
   Se guarda una copia de lo que tenías, por si te arrepientes.

El respaldo **no** incluye el PIN del control ni las claves Wi-Fi. Si el respaldo está dañado, la TV se niega a
restaurarlo y no cambia nada.

### Actualizar el sistema y volver atras (solo disco instalado)

1. Pon en un USB una carpeta llamada AEGIS_UPDATE con el paquete (manifest.json y sus archivos). Lo crea egisctl.py update-pack.
2. En la TV: Ajustes > Arcade y ROMs > **Actualizar el sistema** > Buscar actualizacion en el USB.
3. Elige la version. Se copia al espacio libre; lo que usas ahora no se toca. Al terminar, **Reiniciar para probar**.
4. La version nueva se prueba una sola vez. Si todo va bien, se confirma sola en un minuto. Si no arranca bien, el equipo vuelve solo a la anterior y la TV te avisa.
5. Para volver a la anterior a mano: **Volver a la version anterior**.

Cosas que debes saber:
- No funciona desde el USB, la ISO ni Ventoy. Solo en un disco donde instalaste Aegis (con este instalador o uno mas nuevo).
- Los paquetes **no llevan firma**. Instala solo paquetes que hiciste tu o que vienen de alguien en quien confias: quien pueda escribir en el USB puede cambiar el sistema.
- Mientras se copia (unos minutos) no hay version anterior. No apagues el equipo.
- Tus juegos, partidas y ajustes no se tocan. El archivo de configuracion guardado de Tiny Core (mydata.tgz) es de cada version.

### Modo seguro

Si Aegis OS se cae 3 veces seguidas, la TV abre sola una pantalla de **modo seguro** con 4 opciones:
**Reintentar normal**, **Exportar diagnóstico a USB**, **Restaurar respaldo** y **Apagar**.
Si vuelve a pasar, exporta el diagnóstico y envíalo (los PIN y claves van tapados).

### Aspecto y accesibilidad

- **Ajustes > Personalización:** tema de color, fondos, tamaño de letra e idioma.
- **Ajustes > Accesibilidad:** margen seguro (para TV que cortan los bordes), borde grueso en la selección y alto contraste.
- **Editor de Temas en la web** (`/theme`): elige colores y mira el resultado.

![Ajustes](img/ajustes.png)

![Editor de temas](img/editor_temas.png)

### Menú rápido, estado y ayuda

Pulsa **Start** o el **botón guía** en cualquier momento (fuera de un juego).

![Menú rápido](img/menu_rapido.png)

- **Estado del Sistema:** un semáforo de red, mandos, audio, memoria, juegos y PIN, con un consejo si algo falla.
- **Ayuda: Cómo se usa:** los botones de tu mando y dónde está cada cosa.

![Estado del sistema](img/estado.png)

## 10. Seguridad

El PIN viene **apagado**: cualquiera en tu Wi-Fi puede usar el control y la web. La TV lo avisa con una franja
arriba del Inicio. Para pedir PIN: **Ajustes > Sistema y Energía > Pedir PIN en Web y Control**.

Los paquetes que llegan por USB o enlace no se instalan solos: la TV pregunta antes.

## 11. Si algo falla

| Problema | Qué hacer |
|---|---|
| El mando no responde | Mira **Estado del Sistema**. Desconecta y vuelve a conectar el mando. |
| Mando desconocido | **Ajustes > Conectividad y Audio > Mandos y jugadores > Mapear mandos**. |
| La imagen se ve mal tras cambiar la resolución | No toques nada: vuelve sola a la anterior en 15 s. |
| La TV se cerró sola | Vuelve sola. Tras 3 caídas seguidas sale el modo seguro. |
| Un juego no abre | La TV muestra el motivo y qué hacer. Lo común: falta la BIOS. |
| El QR no abre la app | Escribe la dirección que está bajo el QR en el navegador del celular. |
| El pendrive no arranca | Repite la sección 2 y elige el pendrive en el menú. Con Rufus, usa **Modo imagen DD**. |
| Otra cosa | **Ajustes > Sistema y Energía > Guardar Diagnóstico (USB)** y envía ese archivo. Los PIN y claves van tapados. |

Más detalles: [CHANGELOG](../CHANGELOG.md) y [compatibilidad y equipos probados](COMPATIBILIDAD.md).
