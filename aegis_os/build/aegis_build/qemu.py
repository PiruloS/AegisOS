"""Controlador QEMU, servidor HTTP de staging, agente serie y screendump."""

import collections
import functools
import http.server
import os
import re
import socket
import socketserver
import struct
import subprocess
import threading
import time
import uuid
import zlib

# The VM folder sits next to the source: aegis_os (this repo) and vm.
# AEGIS_VM_DIR overrides it.
_REPO_DIR = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
VM_DIR = os.environ.get("AEGIS_VM_DIR") or os.path.join(os.path.dirname(_REPO_DIR), "vm")

QEMU_EXE = os.path.join(VM_DIR, "qemu", "qemu-system-x86_64.exe")
QEMU_IMG = os.path.join(VM_DIR, "qemu", "qemu-img.exe")
BASE_KERNEL = os.path.join(VM_DIR, "boot", "boot", "vmlinuz64")
BASE_INITRD = os.path.join(VM_DIR, "boot", "boot", "corepure64.gz")
OVMF_CODE = os.path.join(VM_DIR, "qemu", "share", "edk2-x86_64-code.fd")

SERIAL_PORT = 5556
MON_PORT = 4445
HTTP_PORT = 18080
# Puertos del host que QEMU reenvia hacia la VM (tcp).
FWD_PORTS = (8765, 8766)
# Puerto UDP que QEMU reenvia (AGMV del mando remoto).
UDP_FWD_PORTS = (8767,)

READY_MARK = "__AEGIS_SERIAL_READY__"
PROBE_MARK = "__AEGIS_PROBE_OK__"
PROBE_AFTER = 3.0  # s sin ver READY antes de mandar la primera sonda
PROBE_EVERY = 3.0

# Estado del QEMU lanzado por este proceso (None si lo lanzo otro proceso).
_proc = None
_vm_error = None
_stderr_tail = collections.deque(maxlen=40)
_accel_cache = None


def write_png(path, width, height, rgb):
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)

    rows = bytearray()
    stride = width * 3
    for y in range(height):
        rows.append(0)
        rows.extend(rgb[y * stride:(y + 1) * stride])
    ihdr = struct.pack(">IIBBBBB", width, height, 8, 2, 0, 0, 0)
    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", zlib.compress(bytes(rows), 6)) + chunk(b"IEND", b"")
    with open(path, "wb") as fh:
        fh.write(png)


def ppm_to_png(ppm_path, png_path):
    with open(ppm_path, "rb") as fh:
        data = fh.read()
    pos = 0
    tokens = []
    while len(tokens) < 4:
        while pos < len(data) and data[pos:pos + 1] in b" \t\r\n":
            pos += 1
        if data[pos:pos + 1] == b"#":
            while pos < len(data) and data[pos:pos + 1] != b"\n":
                pos += 1
            continue
        start = pos
        while pos < len(data) and data[pos:pos + 1] not in b" \t\r\n":
            pos += 1
        tokens.append(data[start:pos].decode("ascii"))
    pos += 1
    if tokens[0] != "P6":
        raise RuntimeError(f"PPM no soportado: {tokens[0]}")
    w, h = int(tokens[1]), int(tokens[2])
    write_png(png_path, w, h, data[pos:pos + w * h * 3])
    return w, h


class _QuietHandler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, format, *args):
        pass


class _ThreadedHTTP(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True


def ensure_disk(disk_path, size="2G"):
    os.makedirs(os.path.dirname(disk_path), exist_ok=True)
    if not os.path.isfile(disk_path):
        subprocess.run([QEMU_IMG, "create", "-f", "qcow2", disk_path, size], check=True)


# ---------------------------------------------------------------- aceleracion (M-3)

def _probe_whpx():
    """True si QEMU arranca con -accel whpx. Lanza un QEMU vacio (sin VM) 10 s como maximo.
    0.8.5: con -machine none QEMU 11.1 se cae en el acto con whpx ("not an instance of type x86-machine") y la prueba
    daba siempre tcg. Se prueba con q35 y 64 MB."""
    if not os.path.isfile(QEMU_EXE):
        return False
    try:
        p = subprocess.Popen(
            [QEMU_EXE, "-machine", "q35", "-m", "64", "-accel", "whpx,kernel-irqchip=off", "-display", "none",
             "-S", "-monitor", "none", "-serial", "none"],
            stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
        )
    except OSError:
        return False
    try:
        p.wait(timeout=10)
        return False  # salio solo: whpx no se pudo iniciar
    except subprocess.TimeoutExpired:
        p.kill()
        p.wait()
        return True


def detect_accel():
    """'whpx' o 'tcg'. AEGIS_ACCEL=whpx|tcg lo fuerza. El resultado se guarda."""
    global _accel_cache
    if _accel_cache is None:
        forced = os.environ.get("AEGIS_ACCEL", "").strip().lower()
        _accel_cache = forced if forced in ("whpx", "tcg") else ("whpx" if _probe_whpx() else "tcg")
    return _accel_cache


def timeout_factor():
    """TCG es varias veces mas lento: los tiempos por defecto se multiplican."""
    return 1 if detect_accel() == "whpx" else 3


# ---------------------------------------------------------------- puertos y vida de QEMU (A-2)

def check_ports():
    """Falla con un mensaje claro si algun puerto fijo ya esta ocupado (p. ej. un QEMU viejo)."""
    names = {SERIAL_PORT: "serial", MON_PORT: "monitor", HTTP_PORT: "http de staging"}
    names.update({p: "reenvio a la VM" for p in FWD_PORTS})
    busy = []
    for port, name in names.items():
        s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        try:
            s.bind(("127.0.0.1", port))
        except OSError:
            busy.append(f"{port} ({name})")
        finally:
            s.close()
    for port in UDP_FWD_PORTS:
        u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        try:
            u.bind(("127.0.0.1", port))
        except OSError:
            busy.append(f"{port} (reenvio UDP a la VM)")
        finally:
            u.close()
    if busy:
        raise RuntimeError(
            "Puertos ocupados: " + ", ".join(busy) + ". Probablemente queda un QEMU anterior abierto. "
            "Cierralo (aegisctl stop, o termina qemu-system-x86_64.exe) y vuelve a intentar."
        )


def vm_alive():
    """False si el QEMU lanzado aqui ya termino o su hilo fallo."""
    return _vm_error is None and (_proc is None or _proc.poll() is None)


def _check_vm_alive():
    if _vm_error is not None:
        raise RuntimeError(f"La VM no arranco: {_vm_error}")
    if _proc is not None:
        rc = _proc.poll()
        if rc is not None:
            tail = "\n".join(_stderr_tail)
            raise RuntimeError(f"QEMU termino (codigo {rc}) antes de tiempo." + (f"\n{tail}" if tail else ""))


def _drain_stderr(pipe):
    try:
        for raw in iter(pipe.readline, b""):
            line = raw.decode("utf-8", "replace").rstrip()
            if line:
                _stderr_tail.append(line)
    except (OSError, ValueError):
        pass


def drive_args(path, index, snapshot=False, usb=False):
    """Argumentos -drive para un disco raw. usb=True lo presenta como pendrive (usb-storage, extraible).
    snapshot=True: las escrituras van a un archivo temporal y el original no cambia."""
    # Guarda: solo archivos de imagen. Nunca un disco fisico (\\.\PhysicalDriveN) ni la unidad E: del dueno.
    norm = os.path.abspath(path)
    if path.startswith("\\\\.\\") or path.startswith("//./") or norm[:2].upper() == "E:" or not os.path.isfile(norm):
        raise RuntimeError(f"Disco rechazado (solo archivos de imagen, nunca discos reales ni E:): {path}")
    opts = f"format=raw,file={path}" + (",snapshot=on" if snapshot else "")
    if usb:
        return ["-drive", f"if=none,id=usbd{index},{opts}", "-device", f"usb-storage,drive=usbd{index},removable=on"]
    return ["-drive", opts]


def vm_settings(mem=None, smp=None, cpu=None):
    """Memoria, nucleos y CPU de la VM. Argumento > variable de entorno (AEGIS_VM_MEM/SMP/CPU) > defecto."""
    def _int(v, env, default):
        try:
            return int(v or os.environ.get(env, "") or default)
        except ValueError:
            return default

    return (
        _int(mem, "AEGIS_VM_MEM", 2048),
        _int(smp, "AEGIS_VM_SMP", 2),
        cpu or os.environ.get("AEGIS_VM_CPU") or "qemu64,+ssse3,+sse4.1,+sse4.2,+popcnt,+aes,+pclmulqdq",
    )


def run_vm(initrd_path, disk_path, http_root, append, gui=False, extra_raw_disk=None, uefi_disk=None,
           bios=False, extra_disks=(), snapshot_boot=False, boot_usb=False, mem=None, smp=None, cpu=None, vga=None):
    """Lanza QEMU y bloquea hasta que termine.

    uefi_disk: disco de arranque (UEFI con OVMF, o BIOS/SeaBIOS con bios=True). extra_disks: lista de
    (ruta, usb[, snapshot]) o rutas; se agregan en orden (sdb, sdc...). snapshot_boot: el disco de arranque no se modifica.
    initrd_path/append/disk_path (arranque directo de kernel) pueden ir sin disco: disk_path=None.
    """
    global _proc, _vm_error
    _vm_error = None
    _stderr_tail.clear()
    handler = functools.partial(_QuietHandler, directory=http_root)
    srv = _ThreadedHTTP(("127.0.0.1", HTTP_PORT), handler)
    th = threading.Thread(target=srv.serve_forever, daemon=True)
    th.start()

    accel = detect_accel()
    mem_mb, smp_n, cpu_model = vm_settings(mem, smp, cpu)
    cmd = [
        QEMU_EXE,
        "-m", str(mem_mb),
        "-smp", str(smp_n),
        "-cpu", cpu_model,
    ]
    if accel == "whpx":
        cmd.extend(["-accel", "whpx,kernel-irqchip=off"])
    cmd.extend(["-accel", "tcg"])
    n_disk = 0
    if uefi_disk:
        if not bios:
            cmd.extend([
                "-machine", "q35",
                "-drive", f"if=pflash,format=raw,readonly=on,file={OVMF_CODE}",
            ])
        cmd.extend(drive_args(uefi_disk, n_disk, snapshot=snapshot_boot, usb=boot_usb))
        n_disk += 1
    else:
        cmd.extend(["-kernel", BASE_KERNEL, "-initrd", initrd_path, "-append", append])
        if disk_path:
            cmd.extend(["-hda", disk_path])
    if extra_raw_disk:
        cmd.extend(drive_args(extra_raw_disk, n_disk + 10))
    for item in extra_disks:
        path, usb, snap = (item, False, False) if isinstance(item, str) else (tuple(item) + (False, False))[:3]
        n_disk += 1
        cmd.extend(drive_args(path, n_disk, snapshot=snap, usb=usb))

    cmd.extend([
        "-usb", "-device", "usb-tablet",
        "-netdev", "user,id=net0,hostfwd=tcp::8765-:8765,hostfwd=tcp::8766-:8766,hostfwd=udp::8767-:8767",
        "-device", "e1000,netdev=net0",
        "-audiodev", "dsound,id=snd0",
        "-device", "intel-hda", "-device", "hda-duplex,audiodev=snd0",
        # 0.8.5: AEGIS_QEMU_VGADEV=1366x768 pone una VGA con esa resolucion (EDID) para probar paneles distintos
        # "virtio:1366x768" usa virtio-vga (la VGA normal solo admite anchos multiplo de 8: 1366 sale torcido)
        *(["-vga", "none", "-device", "%s,edid=on,xres=%s,yres=%s" % (("virtio-vga" if os.environ["AEGIS_QEMU_VGADEV"].startswith("virtio:") else "VGA"),
                                                                   *os.environ["AEGIS_QEMU_VGADEV"].replace("virtio:", "").split("x"))]
          if os.environ.get("AEGIS_QEMU_VGADEV") else
          ["-vga", vga or os.environ.get("AEGIS_QEMU_VGA") or ("std" if uefi_disk else "vmware")]),  # 0.8.3: AEGIS_QEMU_VGA=virtio|std|vmware tests the video drivers
        "-serial", f"tcp:127.0.0.1:{SERIAL_PORT},server,nowait",
        "-monitor", f"tcp:127.0.0.1:{MON_PORT},server,nowait",
        "-display", "gtk,zoom-to-fit=on" if gui else "none",
    ])
    print(f"QEMU: acelerador {accel}" + (" (lento: los tiempos por defecto se triplican)" if accel == "tcg" else ""), flush=True)
    try:
        proc = subprocess.Popen(cmd, stderr=subprocess.PIPE)
    except OSError as exc:
        srv.shutdown()
        srv.server_close()
        raise RuntimeError(f"No se pudo lanzar QEMU ({QEMU_EXE}): {exc}") from exc
    _proc = proc
    threading.Thread(target=_drain_stderr, args=(proc.stderr,), daemon=True).start()
    try:
        return proc.wait()
    except KeyboardInterrupt:
        proc.terminate()
        try:
            proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            proc.kill()
        return 0
    finally:
        srv.shutdown()
        srv.server_close()


def run_vm_thread(*args, **kwargs):
    """Destino de hilo para run_vm: guarda el error para que wait_serial lo vea."""
    global _vm_error
    try:
        run_vm(*args, **kwargs)
    except Exception as exc:  # noqa: BLE001 - se informa desde wait_serial
        _vm_error = str(exc)


# ---------------------------------------------------------------- serial

def wait_serial(timeout=60):
    deadline = time.time() + timeout
    probe_at = time.time() + PROBE_AFTER
    while time.time() < deadline:
        _check_vm_alive()
        try:
            s = socket.create_connection(("127.0.0.1", SERIAL_PORT), timeout=2.0)
        except OSError:
            time.sleep(0.4)
            continue
        s.settimeout(1.0)
        buf = b""
        try:
            while time.time() < deadline:
                _check_vm_alive()
                now = time.time()
                if now >= probe_at:
                    s.sendall(f"echo {PROBE_MARK}\n".encode("ascii"))
                    probe_at = now + PROBE_EVERY
                try:
                    chunk = s.recv(4096)
                except socket.timeout:
                    continue
                if not chunk:
                    break  # el serial se cerro: reconectar (o fallar si QEMU murio)
                buf += chunk
                lines = [ln.strip() for ln in buf.decode("utf-8", "replace").splitlines()]
                if READY_MARK in lines or PROBE_MARK in lines:
                    return
        except OSError:
            pass
        finally:
            s.close()
        time.sleep(0.4)
    raise TimeoutError(f"Timeout ({timeout} s) esperando serial de la VM")


def run_sh(http_root, script_text, timeout=180):
    cmd_path = os.path.join(http_root, "_cmd.sh")
    with open(cmd_path, "w", encoding="utf-8", newline="\n") as fh:
        fh.write(script_text)
    # busybox wget no tiene -t: el tiempo (-T 30) va en wget y los intentos en el bucle.
    # La sonda puede dar el serial por listo antes de que la red (DHCP) suba:
    # "Network is unreachable" falla al instante, asi que se espera 3 s entre intentos (~60 s).
    begin = f"__AEGIS_BEGIN_{uuid.uuid4().hex}__"
    line = (f"echo {begin}; ok=0; for i in $(seq 1 20); do wget -T 30 -qO /tmp/_cmd.sh http://10.0.2.2:{HTTP_PORT}/_cmd.sh "
            f"&& ok=1 && break; sleep 3; done; [ $ok = 1 ] && sh /tmp/_cmd.sh\n")

    s = socket.create_connection(("127.0.0.1", SERIAL_PORT), timeout=5.0)
    s.settimeout(2.0)
    flush_end = time.time() + 5.0  # L-6: tope al vaciado inicial
    try:
        while time.time() < flush_end and s.recv(4096):
            pass
    except (socket.timeout, OSError):
        pass
    s.sendall(line.encode("ascii"))

    buf = b""
    reason = ""
    deadline = time.time() + timeout
    marker = b"__AEGIS_RC="
    begin_re = re.compile(re.escape(begin.encode("ascii")) + rb"\r?\n")
    done = False
    while time.time() < deadline:
        try:
            _check_vm_alive()
        except RuntimeError as exc:
            reason = str(exc)
            break
        try:
            chunk = s.recv(8192)
        except socket.timeout:
            continue
        except OSError as exc:
            reason = f"Error en el serial: {exc}"
            break
        if not chunk:  # A-1: b"" = el otro lado cerro el socket
            reason = "La VM cerro el serial (QEMU termino o se reinicio)."
            break
        buf += chunk
        # L-7: solo vale el RC que viene despues de la linea del marcador (no el eco "echo marcador;").
        m = begin_re.search(buf)
        if m:
            after = buf[m.end():]
            if marker in after:
                tail = after[after.find(marker):]
                if b"__\n" in tail or tail.endswith(b"__") or b"__\r" in tail:
                    done = True
                    break
    s.close()
    if not done and not reason:
        reason = f"Tiempo agotado ({timeout} s) esperando el fin del script."
    m = begin_re.search(buf)
    text = buf[m.end():].decode("utf-8", "replace") if m else ""
    rc = -1
    out = []
    for ln in text.splitlines():
        if ln.startswith("__AEGIS_RC="):
            try:
                rc = int(ln.split("=")[1].rstrip("_"))
            except ValueError:
                pass
        elif ln != READY_MARK:
            out.append(ln)
    if reason:
        out.append(f"[aegisctl] {reason}")
    return rc, "\n".join(out)


# ---------------------------------------------------------------- monitor

def monitor_cmd(cmd_str):
    s = socket.create_connection(("127.0.0.1", MON_PORT), timeout=5.0)
    s.settimeout(2.0)

    def read_prompt(limit=3.0):
        buf = b""
        end = time.time() + limit
        while time.time() < end and b"(qemu)" not in buf:
            try:
                chunk = s.recv(4096)
            except (socket.timeout, OSError):
                break
            if not chunk:
                break
            buf += chunk
        return buf

    try:
        read_prompt()  # banner
        s.sendall((cmd_str + "\n").encode("ascii"))
        return read_prompt().decode("utf-8", "replace")
    finally:
        s.close()


def screendump(out_png):
    ppm = out_png + ".ppm"
    if os.path.exists(ppm):
        os.remove(ppm)
    monitor_cmd(f'screendump "{ppm.replace(chr(92), "/")}"')
    last = -1
    for _ in range(50):  # hasta 5 s; el archivo debe dejar de crecer
        size = os.path.getsize(ppm) if os.path.isfile(ppm) else -1
        if size > 64 and size == last:
            break
        last = size
        time.sleep(0.1)
    if not os.path.isfile(ppm) or os.path.getsize(ppm) <= 64:
        raise RuntimeError(f"QEMU no creo la captura {ppm}; la VM puede no tener pantalla (-display none) o estar colgada.")
    w, h = ppm_to_png(ppm, out_png)
    os.remove(ppm)
    return w, h


def ppm_stats(ppm_path, step=5):
    """(ancho, alto, fraccion_no_negra, colores_distintos) de una captura PPM, mirando 1 de cada `step` pixeles.

    Una pantalla de texto de arranque da casi todo negro y pocos colores; la TV dibujada da lo contrario.
    """
    with open(ppm_path, "rb") as fh:
        data = fh.read()
    pos, tokens = 0, []
    while len(tokens) < 4:
        while data[pos:pos + 1] in (b" ", b"\t", b"\r", b"\n"):
            pos += 1
        start = pos
        while data[pos:pos + 1] not in (b" ", b"\t", b"\r", b"\n", b""):
            pos += 1
        tokens.append(data[start:pos])
    pos += 1
    w, h = int(tokens[1]), int(tokens[2])
    pix = data[pos:pos + w * h * 3]
    seen, nonblack, total = set(), 0, 0
    for i in range(0, len(pix) - 2, 3 * step):
        r, g, b = pix[i], pix[i + 1], pix[i + 2]
        total += 1
        if r > 24 or g > 24 or b > 24:
            nonblack += 1
        seen.add((r >> 4, g >> 4, b >> 4))
    return w, h, (nonblack / total if total else 0.0), len(seen)


def screen_check(out_png):
    """Captura la pantalla a out_png y devuelve (ancho, alto, fraccion_no_negra, colores)."""
    ppm = out_png + ".ppm"
    if os.path.exists(ppm):
        os.remove(ppm)
    monitor_cmd(f'screendump "{ppm.replace(chr(92), "/")}"')
    last = -1
    for _ in range(50):
        size = os.path.getsize(ppm) if os.path.isfile(ppm) else -1
        if size > 64 and size == last:
            break
        last = size
        time.sleep(0.1)
    if not os.path.isfile(ppm) or os.path.getsize(ppm) <= 64:
        raise RuntimeError(f"QEMU no creo la captura {ppm}.")
    stats = ppm_stats(ppm)
    ppm_to_png(ppm, out_png)
    os.remove(ppm)
    return stats


def free_memory_mb():
    """Memoria fisica libre de Windows en MB (0 si no se puede leer)."""
    import ctypes

    class _MemStatus(ctypes.Structure):
        _fields_ = [("dwLength", ctypes.c_ulong), ("dwMemoryLoad", ctypes.c_ulong),
                    ("ullTotalPhys", ctypes.c_ulonglong), ("ullAvailPhys", ctypes.c_ulonglong),
                    ("ullTotalPageFile", ctypes.c_ulonglong), ("ullAvailPageFile", ctypes.c_ulonglong),
                    ("ullTotalVirtual", ctypes.c_ulonglong), ("ullAvailVirtual", ctypes.c_ulonglong),
                    ("ullAvailExtendedVirtual", ctypes.c_ulonglong)]

    try:
        st = _MemStatus()
        st.dwLength = ctypes.sizeof(_MemStatus)
        ctypes.windll.kernel32.GlobalMemoryStatusEx(ctypes.byref(st))
        return int(st.ullAvailPhys // (1024 * 1024))
    except (AttributeError, OSError):
        return 0


def wait_free_memory(min_mb=3072, pause=60, max_wait=1800, log=print, sleep=time.sleep, free_fn=None):
    """Espera hasta que haya min_mb libres (pausas de `pause` s, hasta `max_wait` s). False si no se logro."""
    free_fn = free_fn or free_memory_mb
    waited = 0
    while True:
        free = free_fn()
        if free >= min_mb or free == 0:  # 0 = no se pudo medir: no bloquear
            return True
        if waited >= max_wait:
            log(f"Memoria libre {free} MB < {min_mb} MB tras {waited} s: no se lanza la VM.")
            return False
        log(f"Memoria libre {free} MB < {min_mb} MB; espero {pause} s ({waited}/{max_wait} s).")
        sleep(pause)
        waited += pause


def stop_vm(wait=5.0):
    """Manda quit al monitor; si QEMU sigue vivo tras `wait` s, lo mata. False si no murio."""
    try:
        monitor_cmd("quit")
    except OSError:
        pass
    p = _proc
    if p is None:
        return True
    try:
        p.wait(timeout=wait)
    except subprocess.TimeoutExpired:
        p.kill()
        try:
            p.wait(timeout=5)
        except subprocess.TimeoutExpired:
            return False
    return True
