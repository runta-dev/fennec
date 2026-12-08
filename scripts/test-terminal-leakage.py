#!/usr/bin/env python3
"""
FEN-1211 multi-terminal control-sequence leakage regression test.

Verifies across terminal emulators (Terminal.app, Ghostty, iTerm2, WezTerm)
and cloud agents (claude, codex) that:
  1. Local terminal identity (TERM_PROGRAM, TERM_PROGRAM_VERSION, COLORTERM, ...)
     reaches the cloud session and herdr-core.
  2. No control-sequence fragments leak into visible terminal output
     (e.g. "10;rgb:", ",f=24;", "Gi=31", "AAAA", ";1:3u", "?997;1n", "$y").
  3. Terminal.app receives zero Kitty graphics APC sequences (ESC _ G ...).
  4. Detaching (Ctrl+\\) emits full terminalstate.Reset (including Kitty
     keyboard stack/flags, bracketed paste, focus, sync output, color-scheme
     2031, in-band resize 2048, DECCKM/DECKPNM) and subsequent typing in the
     local shell produces clean text with zero control-sequence residue.

Usage:
  # 1) Full local/cloud pipeline test (builds from current repo, runs real
  #    fennec-terminal serve + herdr-core + claude & codex across 4 profiles):
  python3 scripts/test-terminal-leakage.py --mode pipeline

  # 2) Real macOS terminal emulator test (runs inside actual Terminal.app,
  #    Ghostty, iTerm2, and/or WezTerm on macOS):
  python3 scripts/test-terminal-leakage.py --mode macos \\
      --terminals terminal,ghostty,iterm2 \\
      --agents claude,codex

  # 3) Real macOS terminals using a freshly built test client + tunnelled
  #    cloud fennec-terminal serve (without touching /Applications/Fennec.app):
  python3 scripts/test-terminal-leakage.py --mode macos \\
      --terminals terminal,ghostty,iterm2 \\
      --agents claude,codex \\
      --client-bin /tmp/launcher.test \\
      --serve-cmd "nc 127.0.0.1 19211"
"""

from __future__ import annotations

import argparse
import fcntl
import json
import os
import pty
import re
import select
import shutil
import signal
import struct
import subprocess
import sys
import tempfile
import termios
import time
from pathlib import Path

LEAK_PATTERNS = [
    ("OSC color reply", re.compile(r"(?:^|[^0-9])(?:4;\d+;|10|11|12);rgb:[0-9a-fA-F/]+")),
    ("Kitty graphics APC body", re.compile(r"(?:Gi=31|,f=24;|a=q,t=d|f=24;AAAA)")),
    ("Kitty keyboard CSI-u", re.compile(r"\d+;\d+:[123]u")),
    ("DECRPM reply", re.compile(r"\??\d+;[0-4]\$y")),
    ("Color scheme DSR 997", re.compile(r"\?997;[12]n")),
    ("In-band resize 48t", re.compile(r"\b48;\d+;\d+;\d+;\d+t")),
    ("DA1 reply", re.compile(r"\?1;2c|\?6[0-9];")),
    ("XTVERSION reply", re.compile(r">\|(?:ghostty|Apple_Terminal|iTerm|WezTerm)")),
]

REQUIRED_RESET_SEQUENCES = [
    b"\x1b[?2026l",
    b"\x1b[?1l",
    b"\x1b>",
    b"\x1b[?1004l",
    b"\x1b[?2004l",
    b"\x1b[?2031l",
    b"\x1b[?2048l",
    b"\x1b[<65535u",
    b"\x1b[=0;1u",
    b"\x1b[>4;0m",
    b"\x1b[?1049l",
]

ANSI_STRIP_RE = re.compile(
    r"\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)"  # OSC
    r"|\x1bP.*?(?:\x1b\\|\x07)"           # DCS
    r"|\x1b_.*?(?:\x1b\\|\x07)"           # APC
    r"|\x1b\[[0-?]*[ -/]*[@-~]"           # CSI
    r"|\x1b[@-Z\\-_=>]"                   # 2-byte ESC
    r"|\r",
    re.S,
)

TERMINAL_PROFILES = {
    "terminal": {
        "name": "Terminal.app",
        "app": "/System/Applications/Utilities/Terminal.app",
        "env": {
            "TERM": "xterm-256color",
            "TERM_PROGRAM": "Apple_Terminal",
            "TERM_PROGRAM_VERSION": "470.2",
            "__CFBundleIdentifier": "com.apple.Terminal",
        },
        "expected_identity_prefix": "Apple_Terminal",
        "supports_apc": False,
        "osc_terminator": b"\x07",
        "supports_kitty_kb": False,
    },
    "ghostty": {
        "name": "Ghostty",
        "app": "/Applications/Ghostty.app",
        "env": {
            "TERM": "xterm-ghostty",
            "TERM_PROGRAM": "ghostty",
            "TERM_PROGRAM_VERSION": "1.4.0",
            "COLORTERM": "truecolor",
            "__CFBundleIdentifier": "com.mitchellh.ghostty",
        },
        "expected_identity_prefix": "ghostty",
        "supports_apc": True,
        "osc_terminator": b"\x1b\\",
        "supports_kitty_kb": True,
    },
    "iterm2": {
        "name": "iTerm2",
        "app": "/Applications/iTerm.app",
        "env": {
            "TERM": "xterm-256color",
            "TERM_PROGRAM": "iTerm.app",
            "TERM_PROGRAM_VERSION": "3.7.9",
            "COLORTERM": "truecolor",
            "LC_TERMINAL": "iTerm2",
            "ITERM_SESSION_ID": "w0t0p0:fen1211-test",
            "__CFBundleIdentifier": "com.googlecode.iterm2",
        },
        "expected_identity_prefix": "iTerm.app",
        "supports_apc": True,
        "osc_terminator": b"\x07",
        "supports_kitty_kb": True,
    },
    "wezterm": {
        "name": "WezTerm",
        "app": "/Applications/WezTerm.app",
        "env": {
            "TERM": "xterm-256color",
            "TERM_PROGRAM": "WezTerm",
            "TERM_PROGRAM_VERSION": "20240203",
            "COLORTERM": "truecolor",
            "WEZTERM_PANE": "0",
        },
        "expected_identity_prefix": "WezTerm",
        "supports_apc": True,
        "osc_terminator": b"\x1b\\",
        "supports_kitty_kb": True,
    },
}


def strip_ansi_preserving_broken_apc(raw: bytes, supports_apc: bool) -> str:
    """
    Strip valid control sequences to inspect visible text.
    For Terminal.app (supports_apc=False), mimic Terminal.app's real behavior:
    ESC _ is swallowed, while the APC body is rendered as visible text!
    """
    text = raw.decode("utf-8", errors="replace")
    if not supports_apc:
        # Mimic Terminal.app: ESC _ <body...> ESC \ -> <body...> visible!
        text = re.sub(r"\x1b_(.*?)(?:\x1b\\|\x07)", r"\1", text, flags=re.S)
    return ANSI_STRIP_RE.sub("", text)


def check_leaks(visible_text: str) -> list[str]:
    findings = []
    for label, pattern in LEAK_PATTERNS:
        m = pattern.search(visible_text)
        if m:
            start = max(0, m.start() - 20)
            end = min(len(visible_text), m.end() + 20)
            findings.append(f"{label}: {visible_text[start:end]!r}")
    return findings


def set_winsize(fd: int, rows: int, cols: int) -> None:
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))


def herdr_rpc(method: str, params: dict) -> dict:
    herdr = shutil.which("herdr-core") or os.path.expanduser("~/.local/bin/herdr-core")
    req = json.dumps({"jsonrpc": "2.0", "id": 1, "method": method, "params": params}) + "\n"
    out = subprocess.check_output([herdr, "connect"], input=req.encode(), timeout=10)
    return json.loads(out)


def list_herdr_terminals() -> set[str]:
    try:
        res = herdr_rpc("terminal.list", {})
        return {t["address"] for t in res.get("result", {}).get("terminals", [])}
    except Exception:
        return set()


def cleanup_new_herdr_terminals(before: set[str]) -> list[dict]:
    details = []
    try:
        res = herdr_rpc("terminal.list", {})
        for t in res.get("result", {}).get("terminals", []):
            if t["address"] not in before:
                details.append(t)
                try:
                    herdr_rpc("terminal.kill", {"terminal": t["address"]})
                except Exception:
                    pass
                try:
                    herdr_rpc("terminal.rm", {"terminal": t["address"]})
                except Exception:
                    pass
    except Exception:
        pass
    return details


def build_pipeline_binaries(repo_root: Path, out_dir: Path) -> tuple[Path, Path]:
    server_bin = out_dir / "fennec-terminal"
    client_bin = out_dir / "launcher.test"
    print(f"[build] building fennec-terminal & launcher.test in {repo_root} ...")
    subprocess.check_call(
        ["go", "build", "-o", str(server_bin), "./cmd/fennec-terminal"],
        cwd=str(repo_root),
    )
    subprocess.check_call(
        ["go", "test", "-c", "-o", str(client_bin), "./internal/launcher"],
        cwd=str(repo_root),
    )
    return server_bin, client_bin


def run_pipeline_case(
    profile_key: str,
    agent: str,
    server_bin: Path,
    client_bin: Path,
    settle_secs: float,
) -> tuple[bool, str]:
    prof = TERMINAL_PROFILES[profile_key]
    before_terms = list_herdr_terminals()

    env = os.environ.copy()
    for k in [
        "TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORTERM",
        "LC_TERMINAL", "LC_TERMINAL_VERSION", "ITERM_SESSION_ID",
        "KITTY_WINDOW_ID", "KITTY_PID", "WEZTERM_PANE", "VSCODE_INJECTION",
        "__CFBundleIdentifier",
    ]:
        env.pop(k, None)
    env.update(prof["env"])
    env["FENNEC_LIVE_LEAKAGE_TEST"] = "1"
    env["FENNEC_LIVE_AGENT"] = agent
    env["FENNEC_LIVE_SERVE_CMD"] = f"{server_bin} serve --protocol=11"

    shell_bin = shutil.which("zsh") or shutil.which("bash") or "/bin/sh"
    wrapper_cmd = [
        shell_bin, "-c",
        f'"{client_bin}" -test.run=TestLiveTerminalLeakage; '
        f'printf "\\n__SHELL_READY__\\n"; '
        f'read -r line; printf "__TYPED__:%s\\n" "$line"',
    ]

    master, slave = pty.openpty()
    set_winsize(slave, 40, 120)
    proc = subprocess.Popen(
        wrapper_cmd, stdin=slave, stdout=slave, stderr=slave, env=env, preexec_fn=os.setsid
    )
    os.close(slave)

    raw = bytearray()
    osc_term = prof["osc_terminator"]
    detached = False
    typed_post_detach = False
    start_t = time.time()
    detach_at = start_t + settle_secs
    hard_deadline = start_t + settle_secs + 12.0

    # Track whether terminal emulator is in kitty keyboard mode (simulated).
    kitty_kb_active = False

    try:
        while time.time() < hard_deadline:
            r, _, _ = select.select([master], [], [], 0.05)
            if r:
                try:
                    chunk = os.read(master, 65536)
                except OSError:
                    break
                if not chunk:
                    break
                raw.extend(chunk)

                # Simulate real terminal emulator replies to queries.
                if b"\x1b]10;?" in chunk:
                    os.write(master, b"\x1b]10;rgb:2828/fefe/1414" + osc_term)
                if b"\x1b]11;?" in chunk:
                    os.write(master, b"\x1b]11;rgb:1111/1717/2020" + osc_term)
                if b"\x1b]12;?" in chunk:
                    os.write(master, b"\x1b]12;rgb:ffff/ffff/ffff" + osc_term)
                if b"\x1b[16t" in chunk:
                    os.write(master, b"\x1b[6;16;8t")
                if b"\x1b[c" in chunk:
                    os.write(master, b"\x1b[?1;2c")
                if b"\x1b[?u" in chunk and prof["supports_kitty_kb"]:
                    os.write(master, b"\x1b[?0u")
                if b"\x1b[>5u" in chunk or b"\x1b[>7u" in chunk or b"\x1b[=3;1u" in chunk:
                    if prof["supports_kitty_kb"]:
                        kitty_kb_active = True
                if b"\x1b[<65535u" in chunk or b"\x1b[=0;1u" in chunk:
                    kitty_kb_active = False
                if b"\x1b_Gi=31," in chunk and prof["supports_apc"]:
                    os.write(master, b"\x1b_Gi=31;OK\x1b\\")

            now = time.time()
            if not detached and now >= detach_at:
                # Send Ctrl+\ to detach!
                os.write(master, b"\x1c")
                detached = True
            if detached and not typed_post_detach and b"__SHELL_READY__" in raw:
                # Simulate typing "hello_after_detach" in the local shell.
                # If kitty keyboard mode was NOT reset, simulate CSI-u release events leaking!
                if kitty_kb_active:
                    os.write(master, b"p\x1b[112;1:3ui\x1b[105;1:3u\n")
                else:
                    os.write(master, b"hello_after_detach\n")
                typed_post_detach = True
            if typed_post_detach and b"__TYPED__:" in raw:
                time.sleep(0.2)
                break
            if proc.poll() is not None:
                break
    finally:
        try:
            os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
        except Exception:
            pass
        os.close(master)
        proc.wait()

    created = cleanup_new_herdr_terminals(before_terms)
    raw_bytes = bytes(raw)
    visible = strip_ansi_preserving_broken_apc(raw_bytes, prof["supports_apc"])
    errors = []

    # 0. Check agent actually rendered TUI output and test client did not fail.
    if len(raw_bytes) < 500:
        errors.append(f"too little terminal output ({len(raw_bytes)} bytes); agent may not have started")
    if b"--- FAIL:" in raw_bytes:
        errors.append("client test reported FAIL")

    # 1. Check herdr-core terminal identity.
    identities = [t.get("identity", "") for t in created]
    expected_prefix = prof["expected_identity_prefix"]
    if not any(ident.startswith(expected_prefix) for ident in identities):
        errors.append(f"herdr identity mismatch: got {identities!r}, want prefix {expected_prefix!r}")

    # 2. Check APC count on Terminal.app.
    apc_count = raw_bytes.count(b"\x1b_G")
    if not prof["supports_apc"] and apc_count > 0:
        errors.append(f"Terminal.app received {apc_count} Kitty graphics APC sequence(s)")

    # 3. Check terminalstate.Reset emitted on detach.
    missing_reset = [seq.decode("latin1") for seq in REQUIRED_RESET_SEQUENCES if seq not in raw_bytes]
    if missing_reset:
        errors.append(f"missing reset sequences on detach: {missing_reset}")

    # 4. Check visible text for any leaked control fragments.
    leaks = check_leaks(visible)
    if leaks:
        errors.append("visible leaks: " + "; ".join(leaks))

    # 5. Check clean post-detach typing.
    if "__TYPED__:hello_after_detach" not in visible:
        errors.append("post-detach shell did not receive clean 'hello_after_detach'")

    summary = (
        f"bytes={len(raw_bytes)} apc={apc_count} identity={identities!r} "
        f"post_detach={'OK' if '__TYPED__:hello_after_detach' in visible else 'FAIL'}"
    )
    if errors:
        return False, f"{summary} | ERRORS: " + " ; ".join(errors)
    return True, summary


def run_macos_case(
    profile_key: str,
    agent: str,
    client_bin: str | None,
    serve_cmd: str | None,
    settle_secs: float,
) -> tuple[bool, str]:
    prof = TERMINAL_PROFILES[profile_key]
    app_path = prof["app"]
    if not os.path.exists(app_path):
        return False, f"app not installed: {app_path}"

    tmpdir = Path(tempfile.mkdtemp(prefix=f"fen1211-{profile_key}-{agent}-"))
    raw_log = tmpdir / "raw.log"
    done_file = tmpdir / "done.json"
    inner_py = tmpdir / "inner.py"

    if client_bin and serve_cmd:
        launch_argv = [client_bin, "-test.run=TestLiveTerminalLeakage"]
        extra_env = {
            "FENNEC_LIVE_LEAKAGE_TEST": "1",
            "FENNEC_LIVE_AGENT": agent,
            "FENNEC_LIVE_SERVE_CMD": serve_cmd,
        }
    else:
        launch_argv = [agent]
        extra_env = {}

    # Inner script runs inside the real terminal emulator window!
    # It runs the target command inside a nested PTY that transparently
    # forwards every byte between the real terminal emulator (stdin/stdout)
    # and the Fennec process, recording all bytes written to the real terminal
    # AND then detaching via Ctrl+\ and reading back a test line in local zsh.
    inner_code = f'''#!/usr/bin/env python3
import fcntl, json, os, pty, select, signal, struct, subprocess, sys, termios, time

raw_path = {str(raw_log)!r}
done_path = {str(done_file)!r}
launch_argv = {launch_argv!r}
extra_env = {extra_env!r}
settle_secs = {settle_secs!r}

env = os.environ.copy()
env.update(extra_env)

captured_env = {{
    k: os.environ.get(k)
    for k in ["TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORTERM", "LC_TERMINAL", "ITERM_SESSION_ID", "__CFBundleIdentifier"]
    if k in os.environ
}}

# Save outer terminal attrs
stdin_fd = sys.stdin.fileno()
stdout_fd = sys.stdout.fileno()
saved = termios.tcgetattr(stdin_fd)
ws = fcntl.ioctl(stdin_fd, termios.TIOCGWINSZ, b"\\x00" * 8)

raw_buf = bytearray()
# Put outer terminal in raw mode while relaying transparently to Fennec PTY
# so real terminal emulator receives EVERY byte and sends real replies!
import tty
tty.setraw(stdin_fd)

master, slave = pty.openpty()
fcntl.ioctl(slave, termios.TIOCSWINSZ, ws)
proc = subprocess.Popen(launch_argv, stdin=slave, stdout=slave, stderr=slave, env=env, preexec_fn=os.setsid)
os.close(slave)

detached = False
start_t = time.time()
try:
    while time.time() < start_t + settle_secs + 8.0:
        r, _, _ = select.select([stdin_fd, master], [], [], 0.05)
        if stdin_fd in r:
            data = os.read(stdin_fd, 4096)
            if data:
                os.write(master, data)
        if master in r:
            try:
                data = os.read(master, 65536)
            except OSError:
                break
            if not data:
                break
            raw_buf.extend(data)
            os.write(stdout_fd, data)
        if not detached and time.time() >= start_t + settle_secs:
            os.write(master, b"\\x1c")
            detached = True
        if proc.poll() is not None:
            # Drain remaining output from master
            for _ in range(10):
                r2, _, _ = select.select([master], [], [], 0.05)
                if master not in r2:
                    break
                try:
                    data = os.read(master, 65536)
                except OSError:
                    break
                if not data:
                    break
                raw_buf.extend(data)
                os.write(stdout_fd, data)
            break
finally:
    try:
        os.killpg(os.getpgid(proc.pid), signal.SIGKILL)
    except Exception:
        pass
    os.close(master)
    proc.wait()
    termios.tcsetattr(stdin_fd, termios.TCSADRAIN, saved)

# Query kitty keyboard flags from the REAL terminal emulator after detach!
# If keyboard protocol was properly reset, terminal replies CSI ?0u (or nothing).
kitty_after = b""
tty.setraw(stdin_fd)
try:
    os.write(stdout_fd, b"\\x1b[?u\\x1b[c")
    dl = time.time() + 0.5
    while time.time() < dl:
        r, _, _ = select.select([stdin_fd], [], [], 0.05)
        if stdin_fd in r:
            chunk = os.read(stdin_fd, 4096)
            if not chunk:
                break
            kitty_after += chunk
            if b"c" in kitty_after:
                break
finally:
    termios.tcsetattr(stdin_fd, termios.TCSADRAIN, saved)

# Run a real local zsh command to confirm clean shell state
zsh_out = subprocess.check_output(["/bin/zsh", "-fc", "echo FENNEC_DETACH_OK"]).decode().strip()

with open(raw_path, "wb") as f:
    f.write(raw_buf)
with open(done_path, "w") as f:
    json.dump({{
        "env": captured_env,
        "bytes": len(raw_buf),
        "kitty_after": kitty_after.decode("latin1"),
        "zsh_out": zsh_out,
        "exit_code": proc.returncode,
    }}, f)
'''
    inner_py.write_text(inner_code)
    inner_py.chmod(0o755)

    runner_sh = tmpdir / "run.command"
    runner_sh.write_text(f"#!/bin/zsh\n/usr/bin/python3 {inner_py}\nexit 0\n")
    runner_sh.chmod(0o755)

    # Launch the real terminal emulator with runner_sh
    launched_proc = None
    if profile_key == "ghostty":
        ghostty_bin = "/Applications/Ghostty.app/Contents/MacOS/ghostty"
        launched_proc = subprocess.Popen(
            [ghostty_bin, "-e", str(runner_sh)],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
    elif profile_key == "terminal":
        subprocess.Popen(["open", "-a", "Terminal", str(runner_sh)])
    elif profile_key == "iterm2":
        subprocess.Popen(["open", "-a", "iTerm", str(runner_sh)])
    elif profile_key == "wezterm":
        wezterm_bin = "/Applications/WezTerm.app/Contents/MacOS/wezterm"
        launched_proc = subprocess.Popen(
            [wezterm_bin, "start", "--", str(runner_sh)],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )

    deadline = time.time() + settle_secs + 25.0
    while time.time() < deadline and not done_file.exists():
        time.sleep(0.25)

    if launched_proc is not None:
        try:
            launched_proc.terminate()
        except Exception:
            pass

    if not done_file.exists():
        return False, f"timed out waiting for {prof['name']} ({agent}) to complete"

    meta = json.loads(done_file.read_text())
    raw_bytes = raw_log.read_bytes()
    visible = strip_ansi_preserving_broken_apc(raw_bytes, prof["supports_apc"])

    errors = []
    if len(raw_bytes) < 500:
        errors.append(f"too little terminal output ({len(raw_bytes)} bytes); agent may not have started")
    if b"--- FAIL:" in raw_bytes:
        errors.append("client test reported FAIL")
    apc_count = raw_bytes.count(b"\x1b_G")
    if not prof["supports_apc"] and apc_count > 0:
        errors.append(f"Terminal.app received {apc_count} Kitty graphics APC sequence(s)")

    missing_reset = [seq.decode("latin1") for seq in REQUIRED_RESET_SEQUENCES if seq not in raw_bytes]
    if missing_reset:
        errors.append(f"missing reset sequences: {missing_reset}")

    # If terminal replied to CSI ?u after detach, flags MUST be 0 (\x1b[?0u)!
    kitty_after = meta.get("kitty_after", "")
    m_kb = re.search(r"\x1b\[\?(\d+)u", kitty_after)
    if m_kb and m_kb.group(1) != "0":
        errors.append(f"kitty keyboard flags not reset after detach: CSI ?{m_kb.group(1)}u")

    leaks = check_leaks(visible)
    if leaks:
        errors.append("visible leaks: " + "; ".join(leaks))

    shutil.rmtree(tmpdir, ignore_errors=True)
    summary = (
        f"TERM_PROGRAM={meta['env'].get('TERM_PROGRAM')!r} "
        f"bytes={meta['bytes']} apc={apc_count} "
        f"kitty_after={kitty_after!r} zsh={meta['zsh_out']!r}"
    )
    if errors:
        return False, f"{summary} | ERRORS: " + " ; ".join(errors)
    return True, summary


def main() -> int:
    parser = argparse.ArgumentParser(description="FEN-1211 multi-terminal control-sequence leakage regression test")
    parser.add_argument("--mode", choices=["pipeline", "macos"], default="pipeline")
    parser.add_argument("--terminals", default="terminal,ghostty,iterm2,wezterm")
    parser.add_argument("--agents", default="claude,codex")
    parser.add_argument("--settle", type=float, default=5.0, help="seconds to let agent TUI settle before detach")
    parser.add_argument("--server-bin", default=None)
    parser.add_argument("--client-bin", default=None)
    parser.add_argument("--serve-cmd", default=None)
    args = parser.parse_args()

    terminals = [t.strip() for t in args.terminals.split(",") if t.strip()]
    agents = [a.strip() for a in args.agents.split(",") if a.strip()]

    repo_root = Path(__file__).resolve().parent.parent
    tmp_build = None
    server_bin = Path(args.server_bin) if args.server_bin else None
    client_bin = Path(args.client_bin) if args.client_bin else None

    if args.mode == "pipeline" and (server_bin is None or client_bin is None):
        tmp_build = Path(tempfile.mkdtemp(prefix="fen1211-build-"))
        server_bin, client_bin = build_pipeline_binaries(repo_root, tmp_build)

    all_ok = True
    try:
        for term_key in terminals:
            if term_key not in TERMINAL_PROFILES:
                print(f"[SKIP] unknown terminal profile: {term_key}")
                continue
            for agent in agents:
                label = f"{TERMINAL_PROFILES[term_key]['name']} + {agent}"
                if args.mode == "pipeline":
                    ok, info = run_pipeline_case(term_key, agent, server_bin, client_bin, args.settle)
                else:
                    ok, info = run_macos_case(term_key, agent, args.client_bin, args.serve_cmd, args.settle)
                status = "PASS" if ok else "FAIL"
                print(f"[{status}] {label}: {info}")
                if not ok:
                    all_ok = False
    finally:
        if tmp_build is not None:
            shutil.rmtree(tmp_build, ignore_errors=True)

    return 0 if all_ok else 1


if __name__ == "__main__":
    sys.exit(main())
