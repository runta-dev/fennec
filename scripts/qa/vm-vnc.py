#!/usr/bin/env python3
"""Zero-dependency RFB (VNC) client for Tart --vnc-experimental VMs.

Advertises Raw(0), DesktopSize(-223), and ExtendedDesktopSize(-308) so Apple
Virtualization.Framework VNC servers stay stable and deliver full 1920x1080 frames.
"""
import socket
import struct
import sys
import time
import zlib

# Standard FIPS 46-3 DES tables for RFB Type-2 VNC auth (two 8-byte blocks)
_IP = [
    58,50,42,34,26,18,10,2, 60,52,44,36,28,20,12,4,
    62,54,46,38,30,22,14,6, 64,56,48,40,32,24,16,8,
    57,49,41,33,25,17,9,1,  59,51,43,35,27,19,11,3,
    61,53,45,37,29,21,13,5, 63,55,47,39,31,23,15,7,
]
_FP = [
    40,8,48,16,56,24,64,32, 39,7,47,15,55,23,63,31,
    38,6,46,14,54,22,62,30, 37,5,45,13,53,21,61,29,
    36,4,44,12,52,20,60,28, 35,3,43,11,51,19,59,27,
    34,2,42,10,50,18,58,26, 33,1,41,9,49,17,57,25,
]
_E = [
    32,1,2,3,4,5,     4,5,6,7,8,9,     8,9,10,11,12,13,   12,13,14,15,16,17,
    16,17,18,19,20,21, 20,21,22,23,24,25, 24,25,26,27,28,29, 28,29,30,31,32,1,
]
_P = [
    16,7,20,21,29,12,28,17, 1,15,23,26,5,18,31,10,
    2,8,24,14,32,27,3,9,    19,13,30,6,22,11,4,25,
]
_PC1 = [
    57,49,41,33,25,17,9,  1,58,50,42,34,26,18,
    10,2,59,51,43,35,27,  19,11,3,60,52,44,36,
    63,55,47,39,31,23,15, 7,62,54,46,38,30,22,
    14,6,61,53,45,37,29,  21,13,5,28,20,12,4,
]
_PC2 = [
    14,17,11,24,1,5,3,28,   15,6,21,10,23,19,12,4,
    26,8,16,7,27,20,13,2,   41,52,31,37,47,55,30,40,
    51,45,33,48,44,49,39,56, 34,53,46,42,50,36,29,32,
]
_SHIFTS = [1,1,2,2,2,2,2,2,1,2,2,2,2,2,2,1]
_SBOX = [
    [14,4,13,1,2,15,11,8,3,10,6,12,5,9,0,7, 0,15,7,4,14,2,13,1,10,6,12,11,9,5,3,8,
     4,1,14,8,13,6,2,11,15,12,9,7,3,10,5,0, 15,12,8,2,4,9,1,7,5,11,3,14,10,0,6,13],
    [15,1,8,14,6,11,3,4,9,7,2,13,12,0,5,10, 3,13,4,7,15,2,8,14,12,0,1,10,6,9,11,5,
     0,14,7,11,10,4,13,1,5,8,12,6,9,3,2,15, 13,8,10,1,3,15,4,2,11,6,7,12,0,5,14,9],
    [10,0,9,14,6,3,15,5,1,13,12,7,11,4,2,8, 13,7,0,9,3,4,6,10,2,8,5,14,12,11,15,1,
     13,6,4,9,8,15,3,0,11,1,2,12,5,10,14,7, 1,10,13,0,6,9,8,7,4,15,14,3,11,5,2,12],
    [7,13,14,3,0,6,9,10,1,2,8,5,11,12,4,15, 13,8,11,5,6,15,0,3,4,7,2,12,1,10,14,9,
     10,6,9,0,12,11,7,13,15,1,3,14,5,2,8,4, 3,15,0,6,10,1,13,8,9,4,5,11,12,7,2,14],
    [2,12,4,1,7,10,11,6,8,5,3,15,13,0,14,9, 14,11,2,12,4,7,13,1,5,0,15,10,3,9,8,6,
     4,2,1,11,10,13,7,8,15,9,12,5,6,3,0,14, 11,8,12,7,1,14,2,13,6,15,0,9,10,4,5,3],
    [12,1,10,15,9,2,6,8,0,13,3,4,14,7,5,11, 10,15,4,2,7,12,9,5,6,1,13,14,0,11,3,8,
     9,14,15,5,2,8,12,3,7,0,4,10,1,13,11,6, 4,3,2,12,9,5,15,10,11,14,1,7,6,0,8,13],
    [4,11,2,14,15,0,8,13,3,12,9,7,5,10,6,1, 13,0,11,7,4,9,1,10,14,3,5,12,2,15,8,6,
     1,4,11,13,12,3,7,14,10,15,6,8,0,5,9,2, 6,11,13,8,1,4,10,7,9,5,0,15,14,2,3,12],
    [13,2,8,4,6,15,11,1,10,9,3,14,5,0,12,7, 1,15,13,8,10,3,7,4,12,5,6,11,0,14,9,2,
     7,11,4,1,9,12,14,2,0,6,10,13,15,3,5,8, 2,1,14,7,4,10,8,13,15,12,9,0,3,5,6,11],
]

def _permute(bits, table):
    return [bits[i - 1] for i in table]

def _bytes_to_bits(b):
    out = []
    for byte in b:
        for i in range(7, -1, -1):
            out.append((byte >> i) & 1)
    return out

def _bits_to_bytes(bits):
    out = bytearray()
    for i in range(0, len(bits), 8):
        v = 0
        for b in bits[i:i+8]:
            v = (v << 1) | b
        out.append(v)
    return bytes(out)

def _des_encrypt_block(key8, block8):
    kbits = _permute(_bytes_to_bits(key8), _PC1)
    c, d = kbits[:28], kbits[28:]
    subkeys = []
    for sh in _SHIFTS:
        c = c[sh:] + c[:sh]
        d = d[sh:] + d[:sh]
        subkeys.append(_permute(c + d, _PC2))
    bits = _permute(_bytes_to_bits(block8), _IP)
    l, r = bits[:32], bits[32:]
    for sk in subkeys:
        er = _permute(r, _E)
        x = [a ^ b for a, b in zip(er, sk)]
        sout = []
        for i in range(8):
            chunk = x[i*6:(i+1)*6]
            row = (chunk[0] << 1) | chunk[5]
            col = (chunk[1] << 3) | (chunk[2] << 2) | (chunk[3] << 1) | chunk[4]
            val = _SBOX[i][row * 16 + col]
            sout.extend([(val >> 3) & 1, (val >> 2) & 1, (val >> 1) & 1, val & 1])
        f = _permute(sout, _P)
        l, r = r, [a ^ b for a, b in zip(l, f)]
    return _bits_to_bytes(_permute(r + l, _FP))

def _vnc_auth_response(password, challenge):
    raw = password.encode("ascii")[:8].ljust(8, b"\x00")
    key = bytes(int(f"{b:08b}"[::-1], 2) for b in raw)
    return _des_encrypt_block(key, challenge[:8]) + _des_encrypt_block(key, challenge[8:16])

def _recv_exact(sock, n):
    buf = bytearray()
    while len(buf) < n:
        chunk = sock.recv(n - len(buf))
        if not chunk:
            raise EOFError(f"RFB EOF ({len(buf)}/{n})")
        buf.extend(chunk)
    return bytes(buf)

def _write_png_rgba(path, w, h, rgba_bytes):
    stride = w * 4
    rows = bytearray()
    mv = memoryview(rgba_bytes)
    for y in range(h):
        rows.append(0)
        rows.extend(mv[y * stride:(y + 1) * stride])
    comp = zlib.compress(bytes(rows), level=1)
    def chunk(tag, data):
        return struct.pack("!I", len(data)) + tag + data + struct.pack("!I", zlib.crc32(tag + data) & 0xFFFFFFFF)
    ihdr = struct.pack("!IIBBBBB", w, h, 8, 6, 0, 0, 0)
    png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", comp) + chunk(b"IEND", b"")
    with open(path, "wb") as f:
        f.write(png)

# Apple Virtualization.framework's VNC server (Tart --vnc-experimental) maps X
# keysyms to Mac keys its own way, verified with an in-guest key probe (FEN-1090):
#   Alt_L / Alt_R   -> Command (left 55 / right 54)
#   Meta_L / Meta_R -> Option  (left 58 / right 61)
#   Super_*, Hyper_*, Mode_switch, ISO_Level3_Shift -> dropped
#   Page_Up/Down, Home, End (and keypad variants)    -> dropped; the server also
#   closes the connection on the QEMU extended-key message, so no scancode path.
# fennec-test-slot sends combos with those four keys through an in-guest CGEvent
# instead (GUEST_KEYS there); this helper refuses them rather than drop them silently.
KEYSYMS = {
    "Return": 0xFF0D, "Enter": 0xFF0D, "Tab": 0xFF09, "Escape": 0xFF1B, "Esc": 0xFF1B,
    "BackSpace": 0xFF08, "Delete": 0xFFFF, "Space": 0x0020, "space": 0x0020,
    "Left": 0xFF51, "Up": 0xFF52, "Right": 0xFF53, "Down": 0xFF54,
    "Shift_L": 0xFFE1, "Shift_R": 0xFFE2, "Shift": 0xFFE1,
    "Control_L": 0xFFE3, "Control_R": 0xFFE4, "Control": 0xFFE3, "Ctrl": 0xFFE3,
    # Command: the server's Alt keysyms.
    "Alt_L": 0xFFE9, "Alt_R": 0xFFEA, "Cmd": 0xFFE9, "Command": 0xFFE9, "Cmd_R": 0xFFEA,
    # Option: the server's Meta keysyms.
    "Meta_L": 0xFFE7, "Meta_R": 0xFFE8, "Option": 0xFFE7, "Option_L": 0xFFE7,
    "Option_R": 0xFFE8, "Opt": 0xFFE7,
    "Super_L": 0xFFEB, "Super_R": 0xFFEC,
    **{f"F{i}": 0xFFBD + i for i in range(1, 13)},
}
# Characters typed with Shift on a US keyboard; `type` holds Shift_L for them.
SHIFTED = set("ABCDEFGHIJKLMNOPQRSTUVWXYZ~!@#$%^&*()_+{}|:\"<>?")
DROPPED_BY_SERVER = {"Page_Up", "Prior", "PgUp", "Page_Down", "Next", "PgDn", "Home", "End",
                     0xFF50, 0xFF55, 0xFF56, 0xFF57, 0xFF95, 0xFF9A, 0xFF9B, 0xFF9C}


def keysym(name):
    if name in DROPPED_BY_SERVER:
        raise SystemExit(f"{name}: Tart VNC drops this key; use `fennec-test-slot key`, which posts it inside the guest")
    if name in KEYSYMS:
        return KEYSYMS[name]
    if len(name) == 1:
        return ord(name)
    try:
        ks = int(name, 0)
    except ValueError:
        raise SystemExit(f"unknown key {name!r}: use a name from KEYSYMS, one character, or a hex keysym like 0x2c")
    if ks in DROPPED_BY_SERVER:
        raise SystemExit(f"{name}: Tart VNC drops this key; use `fennec-test-slot key`, which posts it inside the guest")
    return ks

class RFBClient:
    def __init__(self, host, port, password, timeout=15):
        self.s = socket.create_connection((host, int(port)), timeout=timeout)
        _recv_exact(self.s, 12)
        self.s.sendall(b"RFB 003.008\n")
        n = _recv_exact(self.s, 1)[0]
        types = list(_recv_exact(self.s, n))
        if 2 not in types:
            raise RuntimeError(f"RFB type 2 auth not offered: {types}")
        self.s.sendall(b"\x02")
        challenge = _recv_exact(self.s, 16)
        self.s.sendall(_vnc_auth_response(password, challenge))
        res = struct.unpack("!I", _recv_exact(self.s, 4))[0]
        if res != 0:
            raise PermissionError(f"RFB auth failed: {res}")
        self.s.sendall(b"\x01")
        init = _recv_exact(self.s, 24)
        self.w, self.h = struct.unpack("!HH", init[:4])
        name_len = struct.unpack("!I", init[20:24])[0]
        _recv_exact(self.s, name_len)
        # Pixel format: 32bpp RGBA (red_shift=0, green_shift=8, blue_shift=16)
        self.s.sendall(struct.pack("!BBBBBBBBHHHBBBxxx", 0, 0, 0, 0, 32, 24, 0, 1, 255, 255, 255, 0, 8, 16))
        # Encodings: Raw(0), DesktopSize(-223), ExtendedDesktopSize(-308)
        encs = [0, -223, -308]
        self.s.sendall(struct.pack("!BBH" + "i" * len(encs), 2, 0, len(encs), *encs))

    def close(self):
        self.s.close()

    def pointer(self, x, y, mask=0):
        self.s.sendall(struct.pack("!BBHH", 5, mask, int(x), int(y)))

    def key_event(self, keysym, down):
        self.s.sendall(struct.pack("!BBxxI", 4, 1 if down else 0, keysym))

    def screenshot(self, out_path):
        self.s.sendall(struct.pack("!BBHHHH", 3, 0, 0, 0, self.w, self.h))
        fb = bytearray(self.w * self.h * 4)
        for _ in range(16):
            msg_type = _recv_exact(self.s, 1)[0]
            if msg_type == 0:
                _recv_exact(self.s, 1)
                nrects = struct.unpack("!H", _recv_exact(self.s, 2))[0]
                got_pixels = False
                for _r in range(nrects):
                    rx, ry, rw, rh, enc = struct.unpack("!HHHHi", _recv_exact(self.s, 12))
                    if enc == 0:
                        raw = _recv_exact(self.s, rw * rh * 4)
                        if rx == 0 and ry == 0 and rw == self.w and rh == self.h:
                            fb = bytearray(raw)
                        else:
                            for row in range(rh):
                                dst = ((ry + row) * self.w + rx) * 4
                                src = row * rw * 4
                                fb[dst:dst + rw * 4] = raw[src:src + rw * 4]
                        got_pixels = True
                    elif enc == -223:
                        self.w, self.h = rw, rh
                        fb = bytearray(self.w * self.h * 4)
                        self.s.sendall(struct.pack("!BBHHHH", 3, 0, 0, 0, self.w, self.h))
                    elif enc == -308:
                        nscr = _recv_exact(self.s, 4)[0]
                        _recv_exact(self.s, nscr * 16)
                        self.w, self.h = rw, rh
                        fb = bytearray(self.w * self.h * 4)
                        self.s.sendall(struct.pack("!BBHHHH", 3, 0, 0, 0, self.w, self.h))
                    else:
                        raise ValueError(f"Unsupported RFB encoding: {enc}")
                if got_pixels:
                    fb[3::4] = bytes([255]) * (self.w * self.h)
                    _write_png_rgba(out_path, self.w, self.h, fb)
                    return self.w, self.h
            elif msg_type == 3:
                _recv_exact(self.s, 3)
                tlen = struct.unpack("!I", _recv_exact(self.s, 4))[0]
                _recv_exact(self.s, tlen)
            elif msg_type == 2:
                pass
        raise TimeoutError("Did not receive framebuffer pixels")

def main():
    if len(sys.argv) < 5:
        print("Usage: fennec-vm-vnc <screenshot|click|dclick|rclick|move|type|key> <host> <port> <pass> [args...]", file=sys.stderr)
        sys.exit(2)
    cmd, host, port, pw = sys.argv[1:5]
    args = sys.argv[5:]
    c = RFBClient(host, port, pw)
    try:
        if cmd == "screenshot":
            w, h = c.screenshot(args[0])
            print(f"{args[0]} {w}x{h}")
        elif cmd == "move":
            c.pointer(int(args[0]), int(args[1]), 0)
        elif cmd == "click":
            x, y = int(args[0]), int(args[1])
            c.pointer(x, y, 0); time.sleep(0.05)
            c.pointer(x, y, 1); time.sleep(0.05)
            c.pointer(x, y, 0)
        elif cmd == "dclick":
            x, y = int(args[0]), int(args[1])
            for _ in range(2):
                c.pointer(x, y, 0); time.sleep(0.04)
                c.pointer(x, y, 1); time.sleep(0.04)
                c.pointer(x, y, 0); time.sleep(0.08)
        elif cmd == "rclick":
            x, y = int(args[0]), int(args[1])
            c.pointer(x, y, 0); time.sleep(0.05)
            c.pointer(x, y, 4); time.sleep(0.05)
            c.pointer(x, y, 0)
        elif cmd == "type":
            text = " ".join(args)
            for ch in text:
                ks = ord(ch)
                # The server maps a keysym to its key and ignores case and the
                # shifted symbol ('A' typed 'a', '!' typed '1'; FEN-1094), so
                # hold Shift ourselves for those.
                shift = ch in SHIFTED
                if shift:
                    c.key_event(KEYSYMS["Shift_L"], True); time.sleep(0.02)
                c.key_event(ks, True); time.sleep(0.02)
                c.key_event(ks, False); time.sleep(0.03)
                if shift:
                    c.key_event(KEYSYMS["Shift_L"], False); time.sleep(0.02)
        elif cmd == "key":
            parts = args[0].split("+") if args[0] != "+" else ["+"]
            syms = [keysym(p) for p in parts]
            for ks in syms:
                c.key_event(ks, True); time.sleep(0.02)
            for ks in reversed(syms):
                c.key_event(ks, False); time.sleep(0.02)
        else:
            print(f"Unknown command: {cmd}", file=sys.stderr)
            sys.exit(2)
    finally:
        c.close()

if __name__ == "__main__":
    main()
