#!/usr/bin/env python3
"""Take the README's screenshots from the demo data. Needs tmux and chromium.

  scripts/shots.py OUTDIR [NSTUI [NSCLI]]     (default: the builds in build/)
"""
import html, os, re, signal, subprocess, sys, tempfile, time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

OUT = Path(sys.argv[1]).resolve()
NSTUI = os.path.abspath(sys.argv[2] if len(sys.argv) > 2 else "build/nstui")
NSCLI = os.path.abspath(sys.argv[3] if len(sys.argv) > 3 else "build/nscli")
TUI = {"tui-network": [], "tui-country": ["2"], "tui-thing": ["2", "j", "Enter"], "tui-sites": ["3"], "tui-site": ["4", "Enter"], "tui-limits": ["4", "Enter", "G"], "tui-events": ["5"], "tui-help": ["?"]}
BASE = ["#1d212c", "#ed8796", "#a6da95", "#eed49f", "#8aadf4", "#f5bde6", "#8bd5ca", "#b8c0e0"]


def colour(n):
    n = int(n)
    if n < 16:
        return BASE[n % 8]
    if n < 232:
        n -= 16
        return "#%02x%02x%02x" % tuple(0 if v == 0 else 55 + 40 * v for v in (n // 36, n // 6 % 6, n % 6))
    return "#%02x%02x%02x" % ((8 + 10 * (n - 232),) * 3)


def to_html(text):
    out, fg, bg, bold = [], "", "", False
    for part in re.split(r"(\x1b\[[0-9;]*m)", text):
        m = re.fullmatch(r"\x1b\[([0-9;]*)m", part)
        if not m:
            if part:
                out.append(f'<span style="color:{fg or "#e8ebf3"};background:{bg or "none"};font-weight:{700 if bold else 400}">{html.escape(part)}</span>')
            continue
        c = (m[1] or "0").split(";")
        while c:
            x = c.pop(0) or "0"
            if x == "0": fg = bg = ""; bold = False
            elif x == "1": bold = True
            elif x == "39": fg = ""
            elif x == "49": bg = ""
            elif x in ("38", "48") and c:
                kind = c.pop(0)
                v = colour(c.pop(0)) if kind == "5" else "#%02x%02x%02x" % tuple(int(c.pop(0)) for _ in range(3))
                if x == "38": fg = v
                else: bg = v
            elif x.isdigit() and 30 <= int(x) <= 37: fg = BASE[int(x) - 30]
    return "".join(out)


def chrome(url, png, size):
    with tempfile.TemporaryDirectory() as d:
        subprocess.run(["chromium", "--headless=new", "--disable-gpu", "--hide-scrollbars", f"--user-data-dir={d}", f"--window-size={size}",
                        "--virtual-time-budget=6000", f"--screenshot={png}", url], check=True, timeout=60, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def tui(item):
    name, keys = item
    sock = f"nscli-shot-{name}"
    t = lambda *a: subprocess.run(["tmux", "-L", sock, *a], check=True, capture_output=True, text=True).stdout
    t("-f", "/dev/null", "new-session", "-d", "-x", "140", "-y", "44", f"COLORTERM=truecolor TERM=xterm-256color {NSTUI} --demo")
    try:
        t("set", "-g", "default-terminal", "tmux-256color")
        time.sleep(4)
        for k in keys:
            t("send-keys", k)
            time.sleep(1)
        text = t("capture-pane", "-p", "-e", "-N")
    finally:
        t("kill-server")
    with tempfile.NamedTemporaryFile("w", suffix=".html", delete=False) as f:
        f.write(f'<meta charset=utf-8><body style="margin:0;background:#11131a"><pre style="margin:16px;font:14px/18px JetBrainsMono Nerd Font Mono,monospace">{to_html(text)}</pre>')
    chrome("file://" + f.name, OUT / f"{name}.png", "1215,830")
    os.unlink(f.name)


def web():
    p = subprocess.Popen([NSCLI, "panel", "--demo", "--print"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
    try:
        link = p.stdout.readline().strip()
        shots = {"panel-network": "#network", "panel-country": "#country", "panel-thing": "#item/paths.cloudflare", "panel-sites": "#sites", "panel-site": "#site/github.com", "panel-server": "#site/example-shop.ir", "panel-events": "#events", "panel-light": "?theme=light#network", "panel-phone": "#network", "panel-help": "#network/help"}
        def one(kv):
            name, where = kv
            q, _, h = where.partition("#")
            chrome(link + q.replace("?", "&") + "#" + h, OUT / f"{name}.png", "430,1500" if "phone" in name else "1360,2900" if name == "panel-site" else "1360,1500")
        with ThreadPoolExecutor(3) as ex:
            list(ex.map(one, shots.items()))
    finally:
        p.send_signal(signal.SIGINT)
        p.wait(10)


OUT.mkdir(parents=True, exist_ok=True)
with ThreadPoolExecutor(7) as ex:
    jobs = [ex.submit(tui, i) for i in TUI.items()]
    if "--tui" not in sys.argv:
        jobs.append(ex.submit(web))
    for j in jobs:
        j.result()
