"""Mide memoria y procesos de una VM Aegis que ya esta corriendo (aegisctl run) y falla si se pasa de un limite.

Uso:
    python build/aegisctl.py --out <out> run        (en otra terminal, esperar ~90 s)
    python build/bench_vm.py --out <out> --max-used-mb 700 --max-ui-rss-mb 120
"""

import argparse
import os
import re
import subprocess
import sys
import tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

GUEST_SCRIPT = """echo MEM_TOTAL=$(awk '/MemTotal/ {print int($2/1024)}' /proc/meminfo)
echo MEM_AVAIL=$(awk '/MemAvailable/ {print int($2/1024)}' /proc/meminfo)
echo UI_RSS=$(ps -o rss,args | awk '/aegis-ui/ && !/awk/ && !/supervise/ {v=$1; if (v ~ /m$/) {sub(/m/,"",v); print int(v)} else {print int(v/1024)}; exit}')
echo D_RSS=$(ps -o rss,args | awk '/aegisd serve/ && !/awk/ && !/supervise/ {v=$1; if (v ~ /m$/) {sub(/m/,"",v); print int(v)} else {print int(v/1024)}; exit}')
echo PROCS=$(ps | wc -l)
echo GOV=$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_governor 2>/dev/null || echo none)
echo SWAPS=$(tail -n +2 /proc/swaps | wc -l)
echo UPTIME=$(cut -d. -f1 /proc/uptime)
"""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", required=True)
    ap.add_argument("--max-used-mb", type=int, default=0, help="falla si MemTotal-MemAvailable supera esto")
    ap.add_argument("--max-ui-rss-mb", type=int, default=0)
    ap.add_argument("--max-boot-sec", type=int, default=0, help="falla si el equipo tardo mas en estar listo")
    ap.add_argument("--proc-timeout", type=int, default=90, help="segundos maximos para el subproceso aegisctl")
    args = ap.parse_args()

    with tempfile.NamedTemporaryFile("w", suffix=".sh", delete=False, newline="\n") as fh:
        fh.write(GUEST_SCRIPT)
        script = fh.name
    try:
        try:
            res = subprocess.run(
                [sys.executable, os.path.join(ROOT, "build", "aegisctl.py"), "--out", args.out, "sh", "--file", script, "--timeout", "60"],
                capture_output=True, text=True, cwd=ROOT, timeout=args.proc_timeout,
            )
        except subprocess.TimeoutExpired:
            print(f"aegisctl no respondio en {args.proc_timeout} s (VM apagada o serial colgado).")
            return 2
    finally:
        os.unlink(script)
    vals = dict(re.findall(r"^([A-Z_]+)=(.*)$", res.stdout, re.M))
    if "MEM_TOTAL" not in vals:
        print("No se pudo leer la VM:\n", res.stdout, res.stderr)
        return 2

    def num(key):
        try:
            return int(vals.get(key, "0") or 0)
        except ValueError:
            return 0

    used = num("MEM_TOTAL") - num("MEM_AVAIL")
    print(f"RAM usada: {used} MB de {num('MEM_TOTAL')} MB (libre {num('MEM_AVAIL')} MB)")
    print(f"aegis-ui: {num('UI_RSS')} MB | aegisd: {num('D_RSS')} MB | procesos: {num('PROCS')}")
    print(f"governor: {vals.get('GOV')} | zram/swap activos: {num('SWAPS')} | encendido hace: {num('UPTIME')} s")

    bad = []
    if args.max_used_mb and used > args.max_used_mb:
        bad.append(f"RAM usada {used} MB > {args.max_used_mb} MB")
    if args.max_ui_rss_mb and num("UI_RSS") > args.max_ui_rss_mb:
        bad.append(f"aegis-ui {num('UI_RSS')} MB > {args.max_ui_rss_mb} MB")
    if args.max_boot_sec and num("UPTIME") > args.max_boot_sec and num("UI_RSS") == 0:
        bad.append("la interfaz no arranco a tiempo")
    for b in bad:
        print("FALLA:", b)
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
