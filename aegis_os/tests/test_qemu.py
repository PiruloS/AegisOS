"""Pruebas de qemu.py sin QEMU: un socket falso hace de serial de la VM."""

import os
import re
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "build"))

from aegis_build import qemu


def _free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


def _begin_from(line):
    """Saca de la linea enviada por run_sh el marcador __AEGIS_BEGIN_..__ y devuelve lo que imprimiria `echo`."""
    m = re.search(rb"__AEGIS_BEGIN_[0-9a-f]+__", line)
    return m.group(0) + b"\n"


class FakeSerial:
    """Acepta una conexion; `behavior(conn)` decide que hacer con ella."""

    def __init__(self, behavior):
        self.srv = socket.socket()
        self.srv.bind(("127.0.0.1", 0))
        self.srv.listen(1)
        self.port = self.srv.getsockname()[1]
        self.behavior = behavior
        self.th = threading.Thread(target=self._run, daemon=True)
        self.th.start()

    def _run(self):
        try:
            conn, _ = self.srv.accept()
            conn.settimeout(10)
            self.behavior(conn)
            conn.close()
        except OSError:
            pass

    def close(self):
        self.srv.close()


class QemuSerialTests(unittest.TestCase):
    def setUp(self):
        self._old = (qemu.SERIAL_PORT, qemu.MON_PORT, qemu._proc, qemu._vm_error)
        qemu._proc = None
        qemu._vm_error = None
        self.tmp = tempfile.TemporaryDirectory()

    def tearDown(self):
        qemu.SERIAL_PORT, qemu.MON_PORT, qemu._proc, qemu._vm_error = self._old
        self.tmp.cleanup()

    def test_run_sh_returns_when_serial_closes(self):
        """A-1: si la VM cierra el socket, run_sh sale pronto con rc -1 y un mensaje (no gira hasta el timeout)."""
        def behavior(conn):
            conn.recv(4096)  # llega la linea wget
            # y se cierra sin enviar __AEGIS_RC__

        fake = FakeSerial(behavior)
        qemu.SERIAL_PORT = fake.port
        t0 = time.time()
        rc, out = qemu.run_sh(self.tmp.name, "echo hola\n", timeout=60)
        fake.close()
        self.assertEqual(rc, -1)
        self.assertIn("cerro el serial", out)
        self.assertLess(time.time() - t0, 15)

    def test_run_sh_reads_rc(self):
        def behavior(conn):
            conn.sendall(_begin_from(conn.recv(4096)) + b"hola\n__AEGIS_RC=0__\n")
            time.sleep(0.5)

        fake = FakeSerial(behavior)
        qemu.SERIAL_PORT = fake.port
        rc, out = qemu.run_sh(self.tmp.name, "echo hola\n", timeout=30)
        fake.close()
        self.assertEqual(rc, 0)
        self.assertIn("hola", out)
        with open(os.path.join(self.tmp.name, "_cmd.sh"), encoding="utf-8") as fh:
            self.assertEqual(fh.read(), "echo hola\n")

    def test_run_sh_ignores_stale_rc_before_begin_marker(self):
        """L-7: un __AEGIS_RC=0__ de una sonda vieja (antes del marcador) no cuenta."""
        def behavior(conn):
            line = conn.recv(4096)
            conn.sendall(b"__AEGIS_RC=0__\n")  # rafaga de una sonda vieja
            time.sleep(0.3)
            conn.sendall(line + _begin_from(line) + b"salida\n__AEGIS_RC=7__\n")  # eco + marcador + rc real
            time.sleep(0.5)

        fake = FakeSerial(behavior)
        qemu.SERIAL_PORT = fake.port
        rc, out = qemu.run_sh(self.tmp.name, "exit 7\n", timeout=30)
        fake.close()
        self.assertEqual(rc, 7)
        self.assertIn("salida", out)

    def test_run_sh_without_begin_marker_does_not_accept_rc(self):
        def behavior(conn):
            conn.recv(4096)
            conn.sendall(b"__AEGIS_RC=0__\n")
            time.sleep(2.5)

        fake = FakeSerial(behavior)
        qemu.SERIAL_PORT = fake.port
        rc, out = qemu.run_sh(self.tmp.name, "echo hola\n", timeout=2)
        fake.close()
        self.assertEqual(rc, -1)
        self.assertIn("Tiempo agotado", out)

    def test_run_sh_initial_flush_has_5s_limit(self):
        """L-6: una consola que escribe sin parar no deja colgado el vaciado inicial."""
        stop = threading.Event()

        def behavior(conn):
            conn.settimeout(0.05)
            line = b""
            t_end = time.time() + 20
            while not stop.is_set() and time.time() < t_end:
                try:
                    conn.sendall(b"kernel: ruido\n")
                except OSError:
                    return
                try:
                    data = conn.recv(4096)
                    if data:
                        line = data
                        break
                except socket.timeout:
                    pass
                time.sleep(0.02)
            if line:
                conn.sendall(_begin_from(line) + b"__AEGIS_RC=0__\n")
                time.sleep(0.3)

        fake = FakeSerial(behavior)
        qemu.SERIAL_PORT = fake.port
        t0 = time.time()
        rc, _ = qemu.run_sh(self.tmp.name, "echo hola\n", timeout=30)
        stop.set()
        fake.close()
        self.assertEqual(rc, 0)
        self.assertLess(time.time() - t0, 12)

    def test_check_ports_reports_busy_udp_port(self):
        u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        u.bind(("127.0.0.1", 0))
        old = qemu.UDP_FWD_PORTS
        qemu.UDP_FWD_PORTS = (u.getsockname()[1],)
        qemu.SERIAL_PORT = _free_port()
        qemu.MON_PORT = _free_port()
        old_fwd, old_http = qemu.FWD_PORTS, qemu.HTTP_PORT
        qemu.FWD_PORTS = (_free_port(),)
        qemu.HTTP_PORT = _free_port()
        try:
            with self.assertRaises(RuntimeError) as cm:
                qemu.check_ports()
            self.assertIn("UDP", str(cm.exception))
            self.assertIn(str(qemu.UDP_FWD_PORTS[0]), str(cm.exception))
        finally:
            qemu.UDP_FWD_PORTS, qemu.FWD_PORTS, qemu.HTTP_PORT = old, old_fwd, old_http
            u.close()

    def test_wait_serial_sees_ready_marker(self):
        def behavior(conn):
            conn.sendall(b"boot...\n__AEGIS_SERIAL_READY__\n")
            time.sleep(0.5)

        fake = FakeSerial(behavior)
        qemu.SERIAL_PORT = fake.port
        qemu.wait_serial(timeout=10)
        fake.close()

    def test_wait_serial_fails_fast_if_qemu_died(self):
        qemu.SERIAL_PORT = _free_port()  # nadie escucha
        qemu._proc = subprocess.Popen([sys.executable, "-c", "pass"])
        qemu._proc.wait()
        t0 = time.time()
        with self.assertRaises(RuntimeError):
            qemu.wait_serial(timeout=60)
        self.assertLess(time.time() - t0, 5)

    def test_check_ports_reports_busy_port(self):
        s = socket.socket()
        s.bind(("127.0.0.1", 0))
        s.listen(1)
        qemu.SERIAL_PORT = s.getsockname()[1]
        qemu.MON_PORT = _free_port()
        try:
            with self.assertRaises(RuntimeError) as cm:
                qemu.check_ports()
            self.assertIn(str(qemu.SERIAL_PORT), str(cm.exception))
        finally:
            s.close()

    def test_stop_vm_kills_stuck_process(self):
        """A-3: el monitor no responde, pero stop_vm mata el proceso tras el plazo."""
        qemu.MON_PORT = _free_port()  # connection refused
        qemu._proc = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(60)"])
        self.assertTrue(qemu.stop_vm(wait=0.5))
        self.assertIsNotNone(qemu._proc.poll())

    def test_ppm_to_png(self):
        ppm = os.path.join(self.tmp.name, "a.ppm")
        png = os.path.join(self.tmp.name, "a.png")
        with open(ppm, "wb") as fh:
            fh.write(b"P6\n2 1\n255\n" + bytes([255, 0, 0, 0, 255, 0]))
        self.assertEqual(qemu.ppm_to_png(ppm, png), (2, 1))
        with open(png, "rb") as fh:
            self.assertEqual(fh.read(8), b"\x89PNG\r\n\x1a\n")


if __name__ == "__main__":
    unittest.main()
