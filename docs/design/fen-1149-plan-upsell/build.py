"""Builds the FEN-1149 mockup pages. Run: python3 -I build.py OUTDIR"""
import pathlib, sys

OUT = pathlib.Path(sys.argv[1])
CSS = (pathlib.Path(__file__).parent / "base.css").read_text()


def page(name, body, width):
    OUT.joinpath(name + ".html").write_text(
        f"<!doctype html><meta charset=utf-8><style>{CSS}</style>"
        f"<body style='width:{width}px'>{body}</body>")


def sidebar():
    projects = [("F", "Fennec", True), ("R", "Runta", False), ("B", "Blog", False)]
    rows = "".join(
        f"<div class='row{' sel' if s else ''}'><span class=pi>{i}</span>{n}</div>" for i, n, s in projects)
    return (f"<div class=side><div class=lbl>项目</div>{rows}"
            "<div class=foot><span class=av>S</span>Shiqi<span class=mute style='margin-left:auto;font-size:11.5px'>按量付费</span></div></div>")


def right_pane(state):
    if state == "stopped":
        dot, st = "var(--muted)", "云电脑已停止"
    else:
        dot, st = "var(--ok)", "运行中 · 12 分钟"
    rows = [("修复登录重试", st), ("同步 iOS 翻译", "等待中" if state == "stopped" else "运行中 · 3 分钟")]
    html = "".join(
        f"<div class=srow><div class=t>{t}</div><div class=s><span class=dot style='background:{dot}'></span>{s}</div></div>"
        for t, s in rows)
    return f"<div class=rp><div class=tabs><span class=on>活动</span><span>路线图</span><span>用量</span></div>{html}</div>"


MSGS = """
<div class=msgs>
 <div class='bub me'>把登录失败后的重试改成指数退避，最多 5 次</div>
 <div><div class=who>Claude</div><div class=bub>已改好并推到 main，提交 4f2c91a。重试间隔 1s / 2s / 4s / 8s / 16s，第 5 次失败后显示原因和「重新登录」。</div></div>
 <div class='bub me'>iOS 那边的翻译也同步一下</div>
</div>"""


def window(notice, state="running", composer="给 Fennec 发消息"):
    return (f"<div class=win>{sidebar()}<div class=center><div class=top>Fennec<span class=m>频道</span></div>"
            f"{notice}{MSGS}<div class=composer>{composer}</div></div>{right_pane(state)}</div>")


def notes(*sections):
    return "<div class=notes>" + "".join(f"<section><h3>{h}</h3>{b}</section>" for h, b in sections) + "</div>"


def dl(rows):
    return "<dl>" + "".join(f"<dt>{k}</dt><dd>{v}</dd>" for k, v in rows) + "</dl>"


# 1. Desktop, low balance --------------------------------------------------------
low = """<div class='notice warn'><div class=tx>
 <div class=h>余额剩 <span class=num>$8.40</span>，按最近 7 天用量约可再用 2 天</div>
 <div class=d>用完后云电脑会停止。Runta 月度节省计划按月固定价格，云电脑全月在线。</div></div>
 <button class='btn primary'>选择套餐</button><span class=x>×</span></div>"""
page("1-desktop-low", "<div class=sheet><div><p class=caption>Desktop · 频道页 · 余额低于 $10（第一次提醒）</p>"
     + window(low) + "</div>" + notes(
    ("触发", dl([("条件", "未开通套餐，且余额 ≤ $10 或按 7 天平均用量估算 ≤ 3 天，先到先触发"),
                 ("第二次", "余额 ≤ $2 或估算 ≤ 12 小时：同一条提示，文案换成「约还能用 N 小时」")])),
    ("文案", dl([("标题 zh", "余额剩 $8.40，按最近 7 天用量约可再用 2 天"),
                 ("标题 en", "<span class=en>$8.40 left, about 2 days at your recent usage</span>"),
                 ("说明 zh", "用完后云电脑会停止。Runta 月度节省计划按月固定价格，云电脑全月在线。"),
                 ("说明 en", "<span class=en>Your cloud computer stops when it runs out. A Runta saving plan keeps it on all month for one price.</span>"),
                 ("主按钮", "选择套餐 / Choose a plan → 打开套餐对比（图 3）"),
                 ("次按钮", "无；右侧 × 关闭")])),
    ("关闭与再提示", dl([("可关闭", "可以，× 关闭后本阶段不再出现"),
                        ("再提示", "进入第二阶段（≤ $2）再出现一次；同时发一条系统通知"),
                        ("位置", "只在当前频道顶部出现一条，不在每个项目重复；所有项目共享关闭状态")])),
), 1640)

# 2. Desktop, exhausted -------------------------------------------------------------
out = """<div class='notice warn'><div class=tx>
 <div class=h>$50 免费额度已用完，云电脑已停止</div>
 <div class=d>开通 Runta 月度节省计划或充值后，云电脑会自动启动；文件和会话都保留。</div></div>
 <button class=btn>充值</button><button class='btn primary'>选择套餐</button></div>"""
page("2-desktop-out", "<div class=sheet><div><p class=caption>Desktop · 频道页 · 余额用完（云电脑已停止）</p>"
     + window(out, "stopped", "云电脑恢复后开始处理新消息") + "</div>" + notes(
    ("Runta 现在的行为（已查源码）", "余额 ≤ 0 且没有可用套餐 → 账户 <code>restricted / balance_exhausted</code> → "
     "<code>force_shutdown_tenant_runtimes</code> 把所有云电脑设为 SHUTDOWN；新建/启动返回 <code>billing_restricted</code>。"
     "开通套餐时 <code>ChangePlan</code> 立刻刷新访问状态，无余额也能再启动。"),
    ("假设（待确认）", "SHUTDOWN 保留磁盘，重新启动后文件、会话记录还在；停机期间磁盘小时是否继续计费未查到。"
     "Mac 本地的 agent 和终端不受影响。"),
    ("文案", dl([("标题 zh", "$50 免费额度已用完，云电脑已停止（充过值的用户：余额已用完，云电脑已停止）"),
                 ("标题 en", "<span class=en>Your $50 free credit is used up, and your cloud computer has stopped</span>"),
                 ("说明 zh", "开通 Runta 月度节省计划或充值后，云电脑会自动启动；文件和会话都保留。"),
                 ("说明 en", "<span class=en>Choose a Runta saving plan or add credits and it starts again on its own. Your files and sessions are kept.</span>"),
                 ("主按钮", "选择套餐 / Choose a plan"),
                 ("次按钮", "充值 / Add credits → Runta 账单页充值"),
                 ("关闭", "不能关闭，直到账户恢复"),
                 ("输入框", "仍可发消息，排队等云电脑恢复后处理")])),
    ("恢复", "回到 Fennec 时每 5 秒查一次套餐和余额（最多 10 分钟）；开通成功后提示条换成「已开通 Pro，云电脑正在启动」，启动完成后消失。"),
), 1640)

# 3. Plan chooser -------------------------------------------------------------------
def plan(name, price, spec, hours, fit, primary, tag=""):
    btn = "btn primary" if primary else "btn"
    rows = "".join(f"<div class=hr><span>{k}</span><span class=num>{v}</span></div>" for k, v in hours)
    return f"""<div class=plan><div class=pn>{name} {tag}</div>
<div class=pp><span class=num>{price}</span><span class=mute> / 月</span></div>
<div class=ps>{spec}</div><div class=hl>每月包含</div>{rows}
<div class=fit>{fit}</div><button class='{btn} wide'>选择 {name}</button></div>"""

chooser_css = """
.scrim{position:absolute;inset:0;background:#000000a6}
.modal{position:absolute;left:50%;top:50%;transform:translate(-50%,-50%);width:640px;background:var(--popover);border:1px solid var(--line);border-radius:14px;padding:22px 24px 18px;box-shadow:0 20px 60px #000a}
.modal h2{margin:0 0 16px;font-size:16px;font-weight:600}
.cols{display:grid;grid-template-columns:1fr 1px 1fr;gap:0 22px}
.vr{background:var(--sep)}
.pn{font-size:14px;font-weight:600;display:flex;gap:8px;align-items:center}
.pp{font-size:26px;font-weight:600;margin:4px 0 2px}
.ps{color:var(--muted);font-size:12px;margin-bottom:12px}
.hl{font-size:11.5px;color:var(--muted);margin-bottom:4px}
.hr{display:flex;justify-content:space-between;padding:5px 0;border-bottom:1px solid var(--sep);font-size:12.5px}
.fit{color:#cfcfcf;font-size:12.5px;margin:12px 0 14px;min-height:38px}
.wide{width:100%;padding:8px}
.mfoot{margin-top:16px;padding-top:12px;border-top:1px solid var(--sep);font-size:12px;color:var(--muted);display:flex;justify-content:space-between}
"""
cols = (plan("Starter", "$30", "2–4 vCPU · 4–8 GiB 内存 · 50 GiB 磁盘",
             [("CPU", "3,000 vCPU 小时"), ("内存", "6,000 GiB 小时"), ("磁盘", "37,500 GiB 小时")],
             "一两个项目，日常写代码、改 bug", False)
        + "<div class=vr></div>"
        + plan("Pro", "$50", "4–8 vCPU · 8–16 GiB 内存 · 100 GiB 磁盘",
               [("CPU", "6,000 vCPU 小时"), ("内存", "12,000 GiB 小时"), ("磁盘", "75,000 GiB 小时")],
               "多个代理同时跑，大仓库构建和测试", True, "<span class=tag>和现在的云电脑同规格</span>"))
modal = f"""<div class=modal><h2>选择 Runta 月度节省计划</h2><div class=cols>{cols}</div>
<div class=mfoot><span>额度够一台云电脑按上限全月运行（750 小时）；超出部分按标准价从余额扣</span></div>
<div class=mfoot style='border:0;margin-top:2px;padding-top:0'><span>在 Runta 账单页完成付款，可随时取消</span><button class='btn ghost'>取消</button></div></div>"""
page("3-desktop-plans", f"<style>{chooser_css}</style><div class=sheet><div><p class=caption>Desktop · 套餐对比（从提示条、设置、Menubar 打开）</p>"
     f"<div style='position:relative'>{window(out, 'stopped')}<div class=scrim></div>{modal}</div></div>" + notes(
    ("数据", "价格和每月小时数取自 Runta <code>docs/fennec-plans.md</code> 与 Integration 配置（PR #2218）；规格取自 "
     "<code>internal/runta/shape.go</code>。新用户现在的云电脑上限是 8 vCPU / 16 GiB / 100 GiB，和 Pro 相同；选 Starter 会降到 4 vCPU / 8 GiB、磁盘 50 GiB。"),
    ("按钮去哪", "公开 API 没有套餐写接口（设备凭证无 billing 写权限），所以「选择 Starter / Pro」在浏览器打开 Runta 账单页并预选套餐："
     "<code>dashboard.runta.com/billing?plan=pro</code>。首次开通需要保存付款方式；$50 注册赠金不能付月费。"),
    ("Starter 磁盘提醒", "已用磁盘 > 40 GiB 时，Starter 栏下方加一行：「你的云电脑已用 46 GiB，Starter 磁盘为 50 GiB」。"),
    ("英文", dl([("标题", "<span class=en>Choose a Runta saving plan</span>"),
                 ("每月包含", "<span class=en>Included each month · 3,000 vCPU-hours · 6,000 GiB-hours memory · 37,500 GiB-hours disk</span>"),
                 ("Starter", "<span class=en>For one or two projects and everyday coding</span>"),
                 ("Pro", "<span class=en>For several agents at once and large builds and tests</span>"),
                 ("标签", "<span class=en>Same size as your cloud computer now</span>"),
                 ("脚注", "<span class=en>Enough for one cloud computer at full size all month (750 hours). Usage beyond that is charged from your balance at list price.</span>"),
                 ("脚注 2", "<span class=en>You'll pay on the Runta billing page. Cancel anytime.</span>")])),
    ("推荐", "Pro 用主按钮并标「和现在的云电脑同规格」，避免用户开通后发现机器变小。"),
), 1640)

# 4. Adjacent states ----------------------------------------------------------------
states = [
    ("1 · 付款失败 / 账户被限制（最高优先）", "err",
     "付款失败，云电脑已停止", "在 Runta 账单页更新付款方式后会自动恢复。", ["<button class='btn primary'>更新付款方式</button>"], False,
     "<span class=en>Payment failed, and your cloud computer has stopped · Update payment method</span>"),
    ("2 · 余额用完，未开通套餐", "warn",
     "$50 免费额度已用完，云电脑已停止", "开通 Runta 月度节省计划或充值后，云电脑会自动启动；文件和会话都保留。",
     ["<button class=btn>充值</button>", "<button class='btn primary'>选择套餐</button>"], False, "见图 2"),
    ("3 · 套餐续费失败（3 天宽限期内，云电脑仍运行）", "warn",
     "Pro 续费没有扣款成功", "12 月 10 日前未付款，套餐会结束，之后从余额扣费。",
     ["<button class='btn primary'>更新付款方式</button>"], True,
     "<span class=en>Your Pro renewal didn't go through · Pay by Dec 10 or the plan ends and usage is charged from your balance</span>"),
    ("4 · 套餐额度用完（如第二台云电脑），余额也为 0", "warn",
     "本月 Pro 额度已用完，云电脑已停止", "1 月 7 日额度重置；在此之前充值即可继续使用。",
     ["<button class='btn primary'>充值</button>"], False,
     "<span class=en>This month's Pro hours are used up, and your cloud computer has stopped · Resets Jan 7 · Add credits</span>"),
    ("5 · 已取消套餐，到期后余额不足 3 天", "neutral",
     "Pro 将于 1 月 7 日结束，之后按量付费", "余额 $1.20，到期后约可用 8 小时。",
     ["<button class=btn>管理套餐</button>"], True,
     "<span class=en>Pro ends on Jan 7, then pay as you go · $1.20 left, about 8 hours after that</span>"),
    ("6 · 已开通套餐、额度充足", "none", "", "", [], False, "不显示提示条；余额提醒全部关闭。用量页显示套餐剩余小时。"),
]
rows = ""
for label, kind, h, d, btns, closable, en in states:
    if kind == "none":
        strip = "<div class=empty>（无提示条）</div>"
    else:
        cls = {"err": "notice err", "warn": "notice warn", "neutral": "notice"}[kind]
        x = "<span class=x>×</span>" if closable else ""
        strip = f"<div class='{cls}' style='margin:0'><div class=tx><div class=h>{h}</div><div class=d>{d}</div></div>{''.join(btns)}{x}</div>"
    rows += f"<div class=st><div class=sl>{label}</div>{strip}<div class=se>{en}</div></div>"
states_css = """.board{width:900px;flex:none}.st{padding:14px 0;border-top:1px solid #ffffff14}.st:first-child{border-top:0}
.sl{font-size:12px;color:#9a9a9a;margin-bottom:8px}.se{font-size:11.5px;color:#8a8a8a;margin-top:6px}
.empty{padding:12px;border:1px dashed #ffffff1f;border-radius:10px;color:#777;font-size:12px;text-align:center}"""
page("4-states", f"<style>{states_css}</style><div class=sheet><div class=board><p class=caption>相邻状态 · 同一时间只显示优先级最高的一条</p>{rows}</div>" + notes(
    ("规则", "提示条只有一个槽位，按 1 → 5 的优先级取第一条；Menubar 和 iOS 用同一个判断结果，三端不会说法不一致。"),
    ("数据来源", dl([("1", "<code>access_state=restricted</code>，<code>restriction_reason=payment_failed|manual</code>"),
                     ("2", "<code>balance ≤ 0</code> 且没有可用套餐（<code>balance_exhausted</code>）"),
                     ("3", "套餐发票未付；Runta 3 天后在下一个整点结束该套餐（<code>plan_invoice_unpaid</code>）。Fennec 现在读不到发票状态，需要 Runta 在 <code>/billing/plan</code> 加字段"),
                     ("4", "<code>plan_exhausted=true</code> 且余额 ≤ 0"),
                     ("5", "<code>plan_ends_at</code> 已设置"),
                     ("6", "<code>plan_active</code> 且未用完")])),
    ("「manual」", "人工限制不引导付费，只写「账户已被限制，请联系 support@runta.com」。"),
), 1360)

# 5. Menubar ------------------------------------------------------------------------
mb_css = """.mb{--bg:#1b1c20;--card:#25262c;--expanded:#212227;--text:#eeeef0;--muted:#9c9ca6;--line:rgba(255,255,255,.07);
width:360px;height:470px;border-radius:12px;background:var(--bg);color:var(--text);border:1px solid #ffffff1f;overflow:hidden;display:flex;flex-direction:column;font-size:13px;flex:none}
.mb header{height:46px;display:flex;align-items:center;padding:0 14px;gap:8px;font-weight:600}
.mb header .acct{margin-left:auto;font-weight:400;color:var(--muted);font-size:12px}
.mb nav{display:flex;gap:4px;margin:0 11px 9px}
.mb nav b{flex:1;text-align:center;font-weight:400;color:var(--muted);height:28px;line-height:28px;border-radius:7px;font-size:12.5px}
.mb nav b.on{background:var(--card);color:var(--text);font-weight:600;border:1px solid var(--line)}
.mb main{padding:0 11px;flex:1}
.mbn{border-radius:9px;padding:9px 10px;margin-bottom:8px;font-size:12px;background:var(--tint);border:1px solid #f38d2540}
.mbn .h{font-weight:500}.mbn .d{color:#d9c2aa;font-size:11.5px;margin-top:2px}
.mbn .a{display:flex;gap:6px;margin-top:8px;justify-content:flex-end}
.mbn .btn{font-size:12px;padding:3px 10px;border-radius:7px}
.card{background:var(--card);border:1px solid var(--line);border-radius:10px;overflow:hidden}
.card .r{display:flex;align-items:center;gap:9px;padding:9px 12px;border-top:1px solid var(--line)}
.card .r:first-child{border-top:0;font-weight:500}
.card .r .s{margin-left:auto;font-size:11.5px;color:var(--muted)}
.mb footer{height:33px;border-top:1px solid var(--line);display:flex;align-items:center;justify-content:space-between;padding:0 14px;color:var(--muted);font-size:12px}
.toast{width:360px;border-radius:14px;background:#2a2a2ee6;border:1px solid #ffffff1a;padding:11px 13px;display:flex;gap:10px;font-size:12.5px;margin-bottom:16px}
.toast .ic{width:30px;height:30px;border-radius:7px;background:#f38d25;flex:none}
.toast .t{font-weight:600}.toast .b{color:#cfcfcf}"""
def mb(notice, footer, runtime):
    return f"""<div class=mb><header>Fennec<span class=acct>Shiqi</span></header>
<nav><b class=on>会话</b><b>代理</b><b>服务商</b><b>机器</b></nav><main>{notice}
<div class=card><div class=r>云电脑<span class=s>{runtime}</span></div>
<div class=r>修复登录重试<span class=s>Claude</span></div><div class=r>同步 iOS 翻译<span class=s>Codex</span></div></div></main>
<footer><span>{footer}</span><span>v0.5.52</span></footer></div>"""
mb_low = """<div class=mbn><div class=h>余额剩 $8.40，约可再用 2 天</div><div class=a><button class='btn ghost'>稍后</button><button class='btn primary'>选择套餐</button></div></div>"""
mb_out = """<div class=mbn><div class=h>$50 免费额度已用完，云电脑已停止</div><div class=d>开通套餐或充值后会自动启动</div><div class=a><button class=btn>充值</button><button class='btn primary'>选择套餐</button></div></div>"""
toasts = """<div class=toast><div class=ic></div><div><div class=t>Fennec</div><div class=b>余额剩 $8.40，约可再用 2 天。选择 Runta 月度节省计划，云电脑全月在线。</div></div></div>
<div class=toast><div class=ic></div><div><div class=t>Fennec</div><div class=b>$50 免费额度已用完，云电脑已停止。</div></div></div>"""
page("5-menubar", f"<style>{mb_css}</style><div class=sheet>"
     f"<div><p class=caption>Menubar · 余额低</p>{mb(mb_low, '余额 $8.40', '运行中')}</div>"
     f"<div><p class=caption>Menubar · 已用完</p>{mb(mb_out, '余额 $0.00', '已停止')}</div>"
     f"<div><p class=caption>macOS 系统通知（每阶段一次）</p>{toasts}</div>" + notes(
    ("位置", "「会话」页顶部一条，和 Desktop 同一个状态、同一份文案（短版：只留标题）。页脚原来的余额文字保留。"),
    ("按钮", dl([("低余额", "主：选择套餐（打开 Desktop 的套餐对比；没装 Desktop 时直接打开 Runta 账单页）· 次：稍后"),
                 ("已用完", "主：选择套餐 · 次：充值；不能关闭")])),
    ("「稍后」", "隐藏到下一个阶段（≤ $2）。和 Desktop 的 × 共享状态：任一处关闭，两处都隐藏。"),
    ("系统通知", "只在 ≤ $10、≤ $2、用完三个时刻各发一次；点通知打开 Desktop 频道。英文：<span class=en>$8.40 left, about 2 days. A Runta saving plan keeps your cloud computer on all month.</span> / <span class=en>Your $50 free credit is used up, and your cloud computer has stopped.</span>"),
), 1640)

# 6. iOS ------------------------------------------------------------------------------
ios_css = """.ph{--bg:#0e0d0c;--surface:#1b1918;--line:#2f2b28;--fg:#f4f1ed;--fg2:#a39d96;--fg3:#6f6963;
width:390px;height:780px;border-radius:44px;background:var(--bg);border:1px solid #ffffff24;overflow:hidden;color:var(--fg);flex:none;font-size:15px;position:relative}
.sb{height:50px;display:flex;justify-content:space-between;align-items:flex-end;padding:0 30px 6px;font-size:14px;font-weight:600}
.nb{padding:8px 20px 12px;font-size:30px;font-weight:700}
.sec{margin:0 16px 14px;background:var(--surface);border-radius:14px;overflow:hidden}
.sec .r{display:flex;justify-content:space-between;padding:12px 14px;border-top:1px solid var(--line);font-size:14.5px}
.sec .r:first-child{border-top:0}
.sec .r .v{color:var(--fg2)}
.sech{margin:0 30px 6px;font-size:13px;color:var(--fg2)}
.ib{margin:0 16px 14px;padding:12px 14px;border-radius:14px;background:var(--surface)}
.ib .h{font-weight:600;font-size:15px}.ib .d{color:var(--fg2);font-size:13.5px;margin-top:3px}
.q{margin:0 16px;border-top:1px solid var(--line)}
.q div{padding:12px 4px;border-bottom:1px solid var(--line);font-size:14.5px}
.q span{display:block;font-size:12.5px;color:var(--fg2)}
.bar{height:6px;border-radius:3px;background:#2a2725;margin:8px 0 2px;overflow:hidden}.bar i{display:block;height:100%;background:#f38d25}"""
home = """<div class=ph><div class=sb><span>9:41</span><span>●●●</span></div><div class=nb>Fennec</div>
<div class=ib><div class=h>云电脑已暂停</div><div class=d>账户余额已用完。账户恢复后，排队中的请求会自动继续。</div></div>
<div class=q><div>修复登录重试<span>等待云电脑</span></div><div>同步 iOS 翻译<span>等待云电脑</span></div><div>更新官网定价页<span>已完成 · 昨天</span></div></div></div>"""
usage = """<div class=ph><div class=sb><span>9:41</span><span>●●●</span></div><div class=nb>用量</div>
<div class=sech>账单</div><div class=sec><div class=r>套餐<span class=v>按量付费</span></div>
<div class=r style='display:block'>余额<span class=v style='float:right'>$8.40</span><div class=bar><i style='width:17%'></i></div><span style='font-size:12.5px;color:var(--fg2)'>按最近 7 天用量约可再用 2 天</span></div>
<div class=r>本月花费<span class=v>$41.60</span></div></div>
<div class=sech>云电脑</div><div class=sec><div class=r>CPU<span class=v>1.3 / 8 vCPU</span></div><div class=r>内存<span class=v>4.9 / 16 GiB</span></div><div class=r>磁盘<span class=v>46 / 100 GiB</span></div></div></div>"""
plan_on = """<div class=ph><div class=sb><span>9:41</span><span>●●●</span></div><div class=nb>用量</div>
<div class=sech>账单</div><div class=sec><div class=r>Runta 月度节省计划<span class=v>Pro</span></div><div class=r>状态<span class=v>1 月 7 日续费</span></div></div>
<div class=sech>本月剩余</div><div class=sec><div class=r>CPU<span class=v>5,912 / 6,000 vCPU 小时</span></div><div class=r>内存<span class=v>11,840 / 12,000 GiB 小时</span></div><div class=r>磁盘<span class=v>74,210 / 75,000 GiB 小时</span></div></div></div>"""
page("6-ios", f"<style>{ios_css}</style><div class=sheet>"
     f"<div><p class=caption>iOS · 首页 · 已用完</p>{home}</div>"
     f"<div><p class=caption>iOS · 用量 · 余额低</p>{usage}</div>"
     f"<div><p class=caption>iOS · 用量 · 已开通</p>{plan_on}</div>" + notes(
    ("App Store 3.1.1", "iOS 里不放任何购买、充值、管理套餐的按钮或链接，也不写「去网页开通」「在 Mac 上选择套餐」这类引导；只陈述状态。"
     "现有 <code>BillingCard</code> 的「选择/管理 Runta 月度节省计划」和 <code>OutOfCreditsCard</code> 的按钮需在实现单里一并去掉（见 app-store-review-preparation）。"),
    ("文案", dl([("首页 zh", "云电脑已暂停 · 账户余额已用完。账户恢复后，排队中的请求会自动继续。"),
                 ("首页 en", "<span class=en>Cloud computer paused · Your account balance has run out. Queued requests continue once your account is active again.</span>"),
                 ("余额 zh", "按最近 7 天用量约可再用 2 天"),
                 ("余额 en", "<span class=en>About 2 days left at your recent usage</span>"),
                 ("关闭", "首页提示不能关闭，账户恢复后自动消失；余额低时首页不提示，只在用量页显示")])),
    ("推送", "只在用完时发一条：「云电脑已暂停：账户余额已用完」/ <span class=en>Cloud computer paused: your account balance has run out</span>。不发低余额推送（会被视为营销引导）。"),
    ("已开通", "照现有设计显示套餐名、续费日期和三项剩余小时（TASTE：开通后显示实际已用、总额和剩余）。"),
), 1720)

# 0. Overview -------------------------------------------------------------------------
ov_css = """.ov{width:1180px;flex:none}.tl{display:grid;grid-template-columns:repeat(5,1fr);border-top:2px solid #333;margin-top:30px}
.tl>div{padding:14px 14px 0 0;position:relative}.tl>div:before{content:'';position:absolute;top:-7px;left:0;width:12px;height:12px;border-radius:50%;background:#333}
.tl>div.o:before{background:#f38d25}.tl b{display:block;font-size:20px;font-weight:600}.tl .k{color:#adadad;font-size:12.5px;margin:2px 0 8px}
.tl p{margin:0;font-size:12.5px;color:#cfcfcf}
table{border-collapse:collapse;width:100%;margin-top:34px;font-size:12.5px}th,td{text-align:left;padding:9px 10px;border-bottom:1px solid #ffffff12;vertical-align:top}
th{color:#8a8a8a;font-weight:400}td:first-child{color:#fafafa;white-space:nowrap}"""
tl = """<div class=tl>
<div><b>$50</b><div class=k>注册</div><p>不提示。用量页照常显示余额。</p></div>
<div class=o><b>≤ $10</b><div class=k>或估算 ≤ 3 天</div><p>频道顶部提示（可关）＋ Menubar 一条 ＋ 系统通知一次。iOS 只在用量页显示剩余天数。</p></div>
<div class=o><b>≤ $2</b><div class=k>或估算 ≤ 12 小时</div><p>同一提示再次出现（可关）＋ 系统通知一次。</p></div>
<div class=o><b>$0</b><div class=k>Runta 停止云电脑</div><p>不可关闭的提示；Desktop/Menubar 给「选择套餐」「充值」；iOS 中性说明＋一次推送。</p></div>
<div><b>开通</b><div class=k>Runta 账单页付款</div><p>Fennec 轮询到套餐生效后自动启动云电脑，提示消失，余额提醒全部关闭。</p></div></div>"""
table = """<table><tr><th>位置</th><th>≤ $10 / ≤ $2</th><th>用完</th><th>主按钮</th><th>次按钮</th></tr>
<tr><td>Desktop 频道</td><td>顶部提示条，可关闭</td><td>顶部提示条，不可关闭</td><td>选择套餐 → 套餐对比</td><td>用完时：充值</td></tr>
<tr><td>Desktop 设置 › 账单</td><td>余额行下方显示剩余天数</td><td>同上 ＋ 套餐对比内嵌</td><td>选择套餐</td><td>充值</td></tr>
<tr><td>Menubar</td><td>会话页顶部一条，可「稍后」</td><td>会话页顶部一条，不可关闭</td><td>选择套餐</td><td>稍后 / 充值</td></tr>
<tr><td>macOS 通知</td><td>每阶段一次</td><td>一次</td><td>点通知打开频道</td><td>—</td></tr>
<tr><td>iOS</td><td>只在用量页显示剩余天数</td><td>首页中性说明 ＋ 一次推送</td><td>无</td><td>无</td></tr></table>"""
page("0-overview", f"<style>{ov_css}</style><div class=sheet><div class=ov><p class=caption>触发时机与出现位置（未开通套餐的用户）</p>{tl}{table}</div>" + notes(
    ("为什么用金额和天数两个阈值", "用量差别很大：FEN-1145 实测一台轻用云电脑约 $0.15/小时（约 $3.6/天），满载 Pro 规格按标准价约 $0.67/小时。只用金额，重度用户会来不及；只用天数，刚注册时估算不稳。两个条件先到先触发；估算取最近 7 天平均。"),
    ("已开通套餐的用户", "不出现任何余额提醒；只有图 4 的相邻状态（续费失败、额度用完、已取消）。"),
    ("不做的", "不弹全屏 modal、不在每条消息下插提示、不加图标或倒计时动画。"),
), 1640)
