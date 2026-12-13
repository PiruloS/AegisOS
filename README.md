# Aegis OS

Convierte un PC viejo o de bajo consumo en una TV para ver series y jugar juegos retro.
Se maneja con un mando, con el celular o con un teclado. Corre desde un pendrive o instalado en el disco.

> **Beta, acceso anticipado: AegisOS está en desarrollo. Puede fallar y cambiar de una versión a otra. Probado en máquina virtual y en pocos equipos reales.**

**Versión: 0.9.1 (Beta).**
Lo nuevo no se probó en un equipo real. Ver [CHANGELOG](aegis_os/CHANGELOG.md) y
[equipos probados](aegis_os/docs/COMPATIBILIDAD.md).

## Dónde está la guía

- Instalar y usar (Rufus, Ventoy, disco duro, celular): [aegis_os/docs/GUIA.md](aegis_os/docs/GUIA.md)
- Qué consolas, mandos y celulares andan: [aegis_os/docs/COMPATIBILIDAD.md](aegis_os/docs/COMPATIBILIDAD.md)
- Qué cambió: [aegis_os/CHANGELOG.md](aegis_os/CHANGELOG.md)

> Al instalar, elige en el menú de arranque el **pendrive**, nunca el disco duro, y nunca instales sobre el
> mismo pendrive de arranque. Instalar borra el disco elegido.

## Carpetas

| Carpeta | Qué hay |
|---|---|
| `aegis_os\` | Código principal: aegisd (Go), aegis-ui (C++/SDL2), build, docs, tests |
| `remote_app\` | App Android AegisRemote. Compilar con `build_remote_apk.ps1` |
| `vm\` | QEMU, imágenes de Tiny Core y `aegis_test_out` para probar en máquina virtual |
| `docs\` | Planes e informes de trabajo |
| `archivo\` | Copias viejas. No se usan |

## Cómo construir la ISO

Necesitas Windows, Python, Go y la carpeta `vm\` (QEMU). La construcción usa QEMU y mucha memoria (unos 2 GB libres).

1. Compila la app del celular: `remote_app\build_remote_apk.ps1`.
2. Copia `remote_app\out\AegisRemote.apk` a `aegis_os\assets\AegisRemote.apk`.
   (Si no, la ISO lleva una app vieja. `build` se detiene si el archivo falta.)
3. En `aegis_os`, con una carpeta de salida **limpia** (`<OUT>`):

```
python build\aegisctl.py --out <OUT> build --publish
python build\aegisctl.py --out <OUT> pack --publish
python build\aegisctl.py --out <OUT> iso --publish
```

4. La ISO queda en `<OUT>\aegis_os.iso`. Pruébala en la VM (`aegisctl.py run`) **antes** de copiarla a un pendrive.
5. Compara el SHA-256 de la ISO origen y destino al copiarla.

`--publish` arma una ISO sin juegos de muestra. Para probar con muestras, quítalo.

## Pruebas automáticas

- Go: `go test -p 1 ./...` y `go vet ./...` dentro de `aegis_os`.
- Python: `python -m unittest discover -s tests` dentro de `aegis_os` (con `PYTHONPATH=build`).
- TV (C++): `ui\tests\test_layout.cpp`, `test_pads.cpp`, `test_backup.cpp` con g++.
- La TV completa (`main.cpp`) solo compila dentro de la VM, donde está SDL2.

## Rutas

- Los scripts usan rutas relativas. Si mueves la carpeta del proyecto entera, todo sigue funcionando.
- `aegis_os` busca la VM en `..\vm`. Para usar otra, define `AEGIS_VM_DIR`.
- La firma del APK usa tu propio `keystore`: define `AEGIS_KEYSTORE` y `AEGIS_KEYSTORE_PASS` (ver `remote_app/build_remote_apk.ps1`).
