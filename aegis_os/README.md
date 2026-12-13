# Aegis OS (Open Source Edition)

> **Beta, acceso anticipado: AegisOS está en desarrollo. Puede fallar y cambiar de una versión a otra. Probado en máquina virtual y en pocos equipos reales.**

Sistema operativo ligero para HTPC, Mini-PCs, notebooks y consolas retro basado en **Tiny Core Linux 15 (x86_64, Kernel 6.6.8)**, **Go (`aegisd`)** y **C++ / SDL2 (`aegis-ui`)**.

Esta edición es **100% libre y apta para GitHub**: no incluye marcas registradas, logos de terceros, ROMs, archivos BIOS, claves API ni clientes de servicios propietarios.

- **Para usarlo:** [Guía rápida](docs/GUIA.md)
- **Qué cambió:** [CHANGELOG](CHANGELOG.md) (versión actual: 0.9.0)
- **Dónde se probó:** [Equipos probados](docs/COMPATIBILIDAD.md)

## Novedades de la 0.8.0

- **Cualquier mando en cualquier consola:** base de 754 mandos, mismos botones en la TV y en los juegos, asistente de botones, hasta 4 jugadores.
- **Celular (AegisRemote 1.1.0):** reconexión sola, "Enviar a la TV" (juegos, BIOS, fotos de fondo).
- **Aspecto:** temas importables y editor web con control de legibilidad, tamaño de 80 % a 130 %, fondo por consola, español / inglés.
- **Fácil de usar:** "Estado del Sistema", "Ayuda", errores en palabras simples, confirmación antes de instalar paquetes.
- **Estabilidad y consumo:** vigilante con modo seguro, diagnóstico a USB, CPU que baja de frecuencia, apagado de pantalla.

## Características principales

- **Instalador Universal de Apps (`/apps` y Launcher):**
  - **Web Apps / PWAs por URL:** agrega cualquier sitio web al Launcher con extracción automática de favicon y modo pantalla completa sin bordes.
  - **Apps nativas / `.tcz` / `.AppImage`:** instala paquetes de Tiny Core (`tce-load`) o registra binarios/`.AppImage` locales directamente en el Launcher.
  - **Importación por catálogo JSON:** carga lotes de aplicaciones desde un archivo/URL JSON propio o comunitario.
- **Detección e Instalador Universal de Drivers (`internal/hardware/autodetect.go`):**
  - Escaneo automático de `modalias` en buses PCI, USB y SDIO para cargar módulos de kernel faltantes (`modprobe -q <modalias>`), desbloqueo `rfkill unblock all` e instalación de firmware/TCZ (`iwlwifi`, `rtlwifi`, `mediatek`, `atheros`, `qca`, `broadcom`, `ralink`, `i915`, `amdgpu`, `nouveau`, `alsa`/`pipewire`).
- **Centro Arcade & Explorador de ROMs:**
  - Soporte para múltiples discos/USB, importación desde carpetas, `.zip`, `.7z`, `.rar`, e imágenes de disco `.img` y `.img.gz` (MBR/GPT en solo lectura), además de selector de núcleo Libretro por juego.
- **Control Remoto Web & QR (`:8765`):**
  - Interfaz web local para controlar el equipo, gestionar apps, subir ROMs/BIOS y configurar Wi-Fi, Bluetooth y audio HDMI.
- **Instalador Dual UEFI + BIOS Legacy** con tabla GPT híbrida compatible con Ventoy.

## Requisitos de compilación

- **Go 1.22+**
- **g++** (C++17) + `SDL2`, `SDL2_image`, `SDL2_ttf` (para `ui/Makefile`)
- **Python 3.10+** (para `build/aegisctl.py` y tests de empaquetado)

## Pruebas rápidas

```bash
go test -count=1 ./...
python -m unittest discover -s tests -v
g++ -std=c++17 -O2 -Wall -Iui/src ui/tests/test_layout.cpp -o ui/tests/test_layout && ./ui/tests/test_layout
```

## Licencia

Distribuido bajo licencia [MIT](LICENSE).
