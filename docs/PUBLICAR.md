# Publicar AegisOS en GitHub

> **Beta / acceso anticipado:** AegisOS está en desarrollo. Ninguna versión se declara completa.

## Veredicto: ESPERAR (antes de hacer publico el repo)

Revise todo el historial (`git log --all`: main 5521086, rama y tag oleada1-2026-12-11 con 7fa3411, tag base-2026-12-10; 7 commits).

**No hay** en el historial: claves privadas, tokens, contrasenas, claves Wi-Fi, BIOS, ROMs, caratulas, ISO ni el bundle personal. Ningun archivo grande.

**Si hay** cosas que no deben verse en publico, y ya estan subidas (repo privado hoy):

1. **Notas internas.** 52 archivos fuera de la lista blanca, ya en `main`: `docs/handover/` (informes de trabajo), `docs/bigupdate/` (incluye `mercado.md` e `interno.md`), `docs/BIG_UPDATE_PLAN.md`, `docs/ANALISIS_*.md`, `docs/CUELLOS_DE_BOTELLA.md`, `docs/COMPATIBILIDAD_EMULADORES.md`, `vm/`. No son secretos, pero son notas de trabajo y mencionan al dueno, el pendrive y rutas del PC. Si se hace publico, quedan visibles para siempre en el historial.
2. **Dato personal leve.** `remote_app/build_remote_apk.ps1` traia una ruta personal del SDK (ya corregido: usa `ANDROID_SDK_ROOT`). Autor de los commits: `Aegis Dev <aegis-dev@users.noreply.github.com>` (correo anonimo de GitHub, sin problema).
3. **Licencia en conflicto.** `aegis_os/LICENSE` dice MIT ("Aegis OS Contributors"). La raiz dice GPL-3.0 (titular PiruloS). Hay que dejar una sola.

**Camino recomendado** (el repo aun es privado, asi que es barato): antes de hacerlo publico, crear un historial nuevo y limpio con solo lo permitido (un commit inicial sobre la lista blanca) y reemplazar `main` y las ramas/tags viejos. Esto reescribe el historial y lo decide el dueno; este trabajo no lo hizo.
Si al dueno no le importa que se lean las notas internas, puede hacerlo publico tras sacar esos archivos del indice y arreglar el punto 3, pero el historial viejo seguira visible.

Estado de los archivos que hay que sacar del indice (`git rm --cached`, no se borran del disco): ver el informe del trabajo; el candado los lista con `python tools_ci/legal_check.py --tree`.

## Lista corta antes de cada subida o release

- [ ] `git config core.hooksPath .githooks` hecho en este clon (**cada clon nuevo debe hacerlo**).
- [ ] `python tools_ci/legal_check.py --tree` termina en "OK".
- [ ] La ISO solo se publica con `--publish`. Nunca el bundle con BIOS ni `entrega/`.
- [ ] El paquete de actualizacion va firmado con `updsign.py`.
- [ ] La carpeta `keys\` tiene copia **fuera del PC** (si se pierde, los equipos instalados rechazan lo firmado con otra clave). Nunca se sube.
- [ ] No hay BIOS, ROMs ni caratulas en lo que subes.
- [ ] Las licencias de `THIRD_PARTY.md` siguen al dia (si cambian los nucleos o descargas).

## Como funciona el candado

Un script, `tools_ci/legal_check.py`, revisa lo que se sube. No lee variables ni opciones para saltarse una regla.

| Cuando | Que revisa | Donde corre |
|---|---|---|
| `git commit` | lo preparado (`git add`) | `.githooks/pre-commit` |
| `git push` | los commits nuevos que salen | `.githooks/pre-push` |
| cada push/PR en GitHub | todo el arbol | job `legal` en `.github/workflows/ci.yml` |
| a mano | `--tree`, `--staged`, `--history` | `python tools_ci/legal_check.py --tree` |

Si alguien salta el hook (`--no-verify`), el job `legal` deja el push en rojo.

**Lista blanca.** Solo se puede subir: `aegis_os/` (sin `extras/` ni salidas de build), `remote_app/` (sin `out/` ni `build/`), `.github/`, `.githooks/`, `tools_ci/`, y en la raiz `README.md`, `LICENSE`, `THIRD_PARTY.md`, `.gitignore`, `.gitattributes` y `docs/PUBLICAR.md`. Todo lo demas se bloquea.

**Ademas bloquea:**
- BIOS y ROMs (extensiones de consolas y comprimidos, carpetas `bios/` `roms/` `arcade_samples/`, nombres como neogeo, scph, gba_bios, syscard). Unica excepcion: `aegis_os/assets/AegisRemote.apk`.
- Caratulas (`covers/`, `boxart/`, thumbnails de libretro) y `entrega/`.
- Secretos: claves privadas, `.jks` `.keystore` `.p12` `.pk8`, `keys/`, tokens `ghp_` `github_pat_` `AKIA`, contrasenas escritas, `psk=` de Wi-Fi, `.env`.
- Archivos de mas de 5 MB.
- Binarios de terceros sin licencia (`tools/`, ventoy) y salidas de build.

## Si el candado bloquea

1. Lee el mensaje: dice **que archivo** y **por que**.
2. Saca el archivo de lo que subes: `git rm --cached <ruta>` (queda en tu disco) o `git reset <ruta>`.
3. Si es un archivo local que nunca debe subirse, agregalo a `.gitignore`.
4. Si ya esta en un commit sin subir, haz un commit nuevo que lo saque. Si el secreto ya salio a GitHub, **cambia la clave** (revocarla), no basta borrarlo.
5. Si crees que la regla esta mal (falso positivo), cambia `tools_ci/legal_check.py` con una prueba en `tools_ci/test_legal_check.py` y revisalo con el dueno. No hay interruptor para apagarlo.

## Hooks en un clon nuevo

```
git config core.hooksPath .githooks
```

En Linux o Mac, ademas: `chmod +x .githooks/pre-commit .githooks/pre-push`. Hace falta Python 3 (`python3`, `python` o `py`); sin Python el hook bloquea.

## Licencia

La raiz tiene `LICENSE` con GPL-3.0 (texto oficial de gnu.org, titular PiruloS), elegida por el dueno por compatibilidad con RetroArch y las partes GPL. Avisos de terceros: `THIRD_PARTY.md`.

## Plantilla de notas del Release

Titulo: `AegisOS X.Y.Z (Beta)`. No marcar el Release como pre-release: la TV busca `/releases/latest` y GitHub no devuelve los pre-release. No poner "beta" en la cadena de version: el actualizador compara numeros.

```
Beta, acceso anticipado: AegisOS está en desarrollo. Puede fallar y cambiar de una versión a otra. Probado en máquina virtual y en pocos equipos reales.

- (cambios en espanol simple)
- Sin probar: (lo que no se probo)
```
