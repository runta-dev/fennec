"""Builds the FEN-1170 Menubar Fenbase mockups in one language.

Run: python3 -I build.py OUTDIR zh|en
"""
import pathlib, sys

OUT = pathlib.Path(sys.argv[1])
LANG = sys.argv[2] if len(sys.argv) > 2 else "zh"
OUT.mkdir(parents=True, exist_ok=True)
CSS = (pathlib.Path(__file__).parent / "base.css").read_text()


def L(zh, en):
    return en if LANG == "en" else zh


MB_CSS = """.mb{--bg:#1d1e22;--card:#25262c;--text:#eeeef0;--muted:#9c9ca6;--line:rgba(255,255,255,.08);
width:400px;border-radius:16px;background:var(--bg);color:var(--text);border:1px solid #ffffff1f;overflow:hidden;display:flex;flex-direction:column;font-size:13.5px;flex:none}
.mb header{height:52px;display:flex;align-items:center;padding:0 18px;gap:10px;font-weight:600;font-size:15px}
.fox{width:22px;height:22px;border-radius:6px;background:#f38d25}
.mb header .who{margin-left:auto;font-weight:400;background:#2a2b31;border-radius:8px;padding:4px 10px;font-size:13px}
.mb header .ic{color:var(--muted);font-weight:400;font-size:15px;width:22px;text-align:center}
.mb main{padding:0 14px 14px;display:flex;flex-direction:column;gap:10px}
.back{color:var(--muted);font-size:13px;padding:0 4px 2px}
.card{background:var(--card);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.r{display:flex;align-items:center;gap:10px;padding:12px 14px;border-top:1px solid var(--line)}
.r:first-child{border-top:0}.r .v{margin-left:auto;color:var(--muted)}
.r .tx{flex:1;min-width:0}.r .s{font-size:12px;color:var(--muted);margin-top:1px}
.r .ico{width:16px;height:16px;border:1.4px solid var(--muted);border-radius:4px;flex:none}
.mb .btn{font-size:12.5px;border-radius:8px}
.mb .btn.wide{width:100%;padding:7px}
.link{color:var(--muted);font-size:12.5px;text-align:center;padding:2px 0 0}
.bar{height:3px;border-radius:2px;background:#ffffff14;overflow:hidden}.bar i{display:block;height:100%;width:42%;background:#f38d25}
.field{flex:1;height:30px;border:1px solid #ffffff24;border-radius:7px;padding:0 9px;display:flex;align-items:center;color:#7d7d86;font-size:12.5px;font-family:"JetBrains Mono",monospace;min-width:0;overflow:hidden;white-space:nowrap}
.mono{font-family:"JetBrains Mono",monospace;font-size:12px}
.err{font-size:12px;color:#e9a29c}
.grid{display:grid;grid-template-columns:repeat(3,400px);gap:22px 22px}
.cap{font-size:12px;color:#7d7d7d;margin:0 0 8px}
"""


def mb(body):
    return (f"<div class=mb><header><span class=fox></span>Fennec<span class=who>Shiqi Mei</span>"
            f"<span class=ic>◔</span><span class=ic>⚙</span></header><main>"
            f"<div class=back>‹ {L('账户', 'Account')}</div>{body}</main></div>")


ACCOUNT = (f"<div class=card><div class=r>Shiqi Mei<span class=badge style='margin-left:auto;font-size:12px;color:#e8b878;border:1px solid #f38d2566;background:#392c2180;border-radius:7px;padding:3px 9px'>Pro</span></div></div>")
FB = "Fenbase"
TARGET = "fennec://shiqi@fb-7k2q.runta.cloud/default"


def card(*rows):
    return "<div class=card>" + "".join(rows) + "</div>"


def row(icon, title, sub="", right=""):
    s = f"<div class=s>{sub}</div>" if sub else ""
    return f"<div class=r><div class=tx>{title}{s}</div>{right}</div>"


screens = [
    (L("1 未连接（默认路径：一键新建）", "1 Not connected (default: one click)"),
     mb(ACCOUNT + card(
         row(True, FB, L("会话和工作区放在一台一直在线的服务器上", "Keeps sessions and workspaces on an always-on server")),
         f"<div class=r style='flex-direction:column;align-items:stretch;gap:8px'><button class='btn primary wide'>{L('在 Runta 上新建', 'Create on Runta')}</button>"
         f"<div class=link>{L('已有服务器？输入连接串', 'Have a server? Enter a connection string')}</div></div>"))),
    (L("2 新建中", "2 Creating"),
     mb(ACCOUNT + card(
         row(True, FB, L("正在 Runta 上新建，约 1 分钟", "Creating on Runta, about a minute")),
         "<div class=r><div class=bar style='flex:1'><i></i></div></div>"))),
    (L("3 已连接", "3 Connected"),
     mb(ACCOUNT + card(
         row(True, FB, L("已连接", "Connected"), f"<button class='btn ghost'>{L('断开', 'Disconnect')}</button>"),
         row(False, f"<span class=mono>{TARGET}</span>", L("Runta 托管 · 新加坡", "Hosted on Runta · Singapore")),
         row(False, L("连接串", "Connection string"), "", f"<button class=btn>{L('复制', 'Copy')}</button>")))),
    (L("4 输入连接串（次要入口）", "4 Enter a connection string (secondary)"),
     mb(ACCOUNT + card(
         row(True, FB),
         f"<div class=r><div class=field>fennec://user:••••@host/workspace</div><button class='btn primary'>{L('连接', 'Connect')}</button></div>",
         f"<div class=r style='border-top:0;padding-top:0'><div class=link style='text-align:left'>{L('改用 Runta 一键新建', 'Create on Runta instead')}</div></div>"))),
    (L("5 连接失败", "5 Could not connect"),
     mb(ACCOUNT + card(
         row(True, FB),
         f"<div class=r><div class=field>fennec://shiqi:••••@fb.example.com/default</div><button class='btn primary'>{L('连接', 'Connect')}</button></div>",
         f"<div class=r style='border-top:0;padding-top:0'><span class=err>{L('用户名或密码不对', 'Wrong user name or password')}</span></div>"))),
    (L("6 新建失败", "6 Creation failed"),
     mb(ACCOUNT + card(
         row(True, FB, L("Runta 暂时无法新建，稍后再试或输入连接串", "Runta could not create it. Try again later or enter a connection string")),
         f"<div class=r style='gap:8px;justify-content:flex-end'><button class='btn ghost'>{L('输入连接串', 'Enter a connection string')}</button><button class='btn primary'>{L('重试', 'Try again')}</button></div>"))),
]

notes = [
    (L("位置", "Where"), L("账户页里，账户卡下面一张 Fenbase 卡。不加新标签页：大多数人只在第一次设置时来这里。",
                          "On the Account page, one Fenbase card under the account card. No new tab: most people visit it once.")),
    (L("默认路径", "Default path"), L("一个按钮「在 Runta 上新建」：Runta 建好托管 Fenbase，把连接串交给 Fennec，守护进程保存并连上；CLI 和 Desktop 同时生效，用户不碰连接串。",
                                   "One button, Create on Runta: Runta provisions a hosted Fenbase and hands the connection string to Fennec; the daemon saves it and connects. The CLI and Desktop switch too; the person never sees the string.")),
    (L("次要入口", "Secondary"), L("一行灰色文字链接打开输入框；连接串遮住密码。连接前先验证，密码错不会替换已能用的连接。",
                                "A gray text link opens the field; the password is masked. The string is verified before saving, so a typo never replaces a working connection.")),
    (L("状态", "States"), L("只用一行灰色副标题说明（已连接 / 正在重连 / 用户名或密码不对），不加圆点、图标或提示条。进度条沿用 Machines 页细橙色样式。",
                          "One gray subtitle line (Connected / Reconnecting / Wrong user name or password); no dots, badges or banners. The progress bar reuses the thin orange Machines style.")),
    (L("现在", "Today"), L("Runta 还没有托管 Fenbase 接口，所以实现前 1、2、6 只能先隐藏按钮、直接显示 4。需要 Runta 提供什么见 runta-hosting.md。",
                         "Runta has no hosted Fenbase API yet, so until it does, screens 1, 2 and 6 hide the button and show 4 directly. What Runta needs: runta-hosting.md.")),
]

body = "<div class=grid>" + "".join(f"<div><p class=cap>{c}</p>{s}</div>" for c, s in screens) + "</div>"
note_html = "<div class=notes style='width:auto;max-width:1244px;margin-top:26px'>" + "".join(
    f"<section><h3>{h}</h3>{b}</section>" for h, b in notes) + "</div>"
title = L("FEN-1170 Menubar 接入 Fenbase（设计稿）", "FEN-1170 Menubar Fenbase connection (design)")
OUT.joinpath("index.html").write_text(
    f"<!doctype html><html lang={'en' if LANG == 'en' else 'zh-CN'}><meta charset=utf-8><title>{title}</title>"
    f"<style>{CSS}{MB_CSS}</style><body style='width:1300px'><div style='padding:28px'>"
    f"<h2 style='margin:0 0 18px;font-weight:600;font-size:17px'>{title}</h2>{body}{note_html}</div></body></html>")
