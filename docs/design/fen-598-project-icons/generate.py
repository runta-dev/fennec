#!/usr/bin/env python3
"""Generate FEN-598 high-contrast project icon design sheets (dark, light, palette/sizes)."""

import base64
import os
from pathlib import Path

OUT_DIR = Path("/root/repos/runta-dev/fennec/docs/design/fen-598-project-icons")
WORKSPACE_DIR = Path("/root/.fen/5ee447fde7b551f5e673847bc748b188/fen598")
OLD_ICONS_DIR = WORKSPACE_DIR / "old_icons"

OUT_DIR.mkdir(parents=True, exist_ok=True)
WORKSPACE_DIR.mkdir(parents=True, exist_ok=True)


def b64_png(path: Path) -> str:
    return "data:image/png;base64," + base64.b64encode(path.read_bytes()).decode("ascii")


# Load actual current icons extracted from ~/.fen/board/projects/*/project.json
OLD_ICONS = {
    "fennec": {
        "light": b64_png(OLD_ICONS_DIR / "fennec_icon.png"),
        "dark": b64_png(OLD_ICONS_DIR / "fennec_icon.png"),  # currently has no icon_dark
    },
    "macos": {
        "light": b64_png(OLD_ICONS_DIR / "macos_icon.png"),
        "dark": b64_png(OLD_ICONS_DIR / "macos_icon_dark.png"),
    },
    "prismtv": {
        "light": b64_png(OLD_ICONS_DIR / "prismtv_icon.png"),
        "dark": b64_png(OLD_ICONS_DIR / "prismtv_icon_dark.png"),
    },
    "deepseek": {
        "light": b64_png(OLD_ICONS_DIR / "deepseek_icon.png"),
        "dark": b64_png(OLD_ICONS_DIR / "deepseek_icon_dark.png"),
    },
    "blog": {
        "light": b64_png(OLD_ICONS_DIR / "blog_icon.png"),
        "dark": b64_png(OLD_ICONS_DIR / "blog_icon_dark.png"),
    },
    "cli": None,      # letter fallback C
    "browser": None,  # letter fallback B
}

# 10-color palettes
# Direction A: Vibrant saturated solid circle + crisp white solid rounded silhouette
PALETTE_A = {
    "red":    ("#EF4444", "#FFFFFF"),
    "orange": ("#F97316", "#FFFFFF"),
    "amber":  ("#DF9400", "#FFFFFF"),
    "green":  ("#16A34A", "#FFFFFF"),
    "teal":   ("#0D9488", "#FFFFFF"),
    "blue":   ("#2563EB", "#FFFFFF"),
    "indigo": ("#4F46E5", "#FFFFFF"),
    "violet": ("#7C3AED", "#FFFFFF"),
    "pink":   ("#EC4899", "#FFFFFF"),
    "gray":   ("#526071", "#FFFFFF"),
}

# Direction B: Bright vivid pop circle (Grok Bot energy) + deep ink solid rounded silhouette
PALETTE_B = {
    "red":    ("#FF5A67", "#141416"),
    "orange": ("#FF9B38", "#141416"),
    "amber":  ("#FFD13B", "#141416"),
    "green":  ("#34D97B", "#141416"),
    "teal":   ("#2DD4BF", "#141416"),
    "blue":   ("#4DA6FF", "#141416"),
    "indigo": ("#818CF8", "#141416"),
    "violet": ("#B794FF", "#141416"),
    "pink":   ("#FF6BB5", "#141416"),
    "gray":   ("#9BA8B8", "#141416"),
}

# Direction C: Vibrant saturated solid circle + thick rounded white stroke + soft white duotone fill
PALETTE_C = {
    "red":    ("#E5484D", "#FFFFFF"),
    "orange": ("#F76B15", "#FFFFFF"),
    "amber":  ("#E5A000", "#FFFFFF"),
    "green":  ("#1FA855", "#FFFFFF"),
    "teal":   ("#12A594", "#FFFFFF"),
    "blue":   ("#2578F5", "#FFFFFF"),
    "indigo": ("#5B5BD6", "#FFFFFF"),
    "violet": ("#8E4EC6", "#FFFFFF"),
    "pink":   ("#E93D82", "#FFFFFF"),
    "gray":   ("#586575", "#FFFFFF"),
}

# Solid rounded glyphs on a 24x24 grid (for Direction A & B)
# Designed with generous rounding, bold proportions (~19-20 of 24 units), and clean negative-space cutouts.
# Using {fg} for foreground and {bg} for negative-space cutouts so rendering is crisp in every SVG engine (including oksvg).
SOLID_GLYPHS = {
    # Fennec: cute rounded fennec fox head with big rounded ears, eyes, and nose
    "fennec": """
        <path fill="{fg}" d="M4.2 3.2C3.3 2.7 2.4 3.4 2.6 4.4L4.3 12.1C4.5 16.3 7.8 20.6 12 21.4C16.2 20.6 19.5 16.3 19.7 12.1L21.4 4.4C21.6 3.4 20.7 2.7 19.8 3.2L14.5 6.4C13.7 6.1 12.9 6.0 12 6.0C11.1 6.0 10.3 6.1 9.5 6.4L4.2 3.2Z"/>
        <circle cx="8.9" cy="12.6" r="1.45" fill="{bg}"/>
        <circle cx="15.1" cy="12.6" r="1.45" fill="{bg}"/>
        <ellipse cx="12" cy="16.5" rx="1.6" ry="1.15" fill="{bg}"/>
    """,
    # MacOS 配置: plump rounded laptop with clean screen cutout and pill base
    "macos": """
        <rect x="4" y="4.5" width="16" height="11.2" rx="2.4" fill="{fg}"/>
        <rect x="6.5" y="7" width="11" height="6.2" rx="1.1" fill="{bg}"/>
        <rect x="2" y="17.2" width="20" height="2.6" rx="1.3" fill="{fg}"/>
    """,
    # PrismTV: rounded TV body with bold play/prism triangle cutout + sturdy base
    "prismtv": """
        <rect x="2.5" y="4" width="19" height="13.5" rx="3.2" fill="{fg}"/>
        <path fill="{bg}" d="M12 7.5L15.8 14H8.2L12 7.5Z"/>
        <rect x="7.5" y="19" width="9" height="2.2" rx="1.1" fill="{fg}"/>
    """,
    # DeepSeek部署: bold rounded AI chip with 8 chunky rounded pins and inner core cutout
    "deepseek": """
        <rect x="5.8" y="5.8" width="12.4" height="12.4" rx="2.8" fill="{fg}"/>
        <rect x="9.2" y="9.2" width="5.6" height="5.6" rx="1.2" fill="{bg}"/>
        <rect x="8.3" y="2.2" width="2.2" height="3.2" rx="1.1" fill="{fg}"/>
        <rect x="13.5" y="2.2" width="2.2" height="3.2" rx="1.1" fill="{fg}"/>
        <rect x="8.3" y="18.6" width="2.2" height="3.2" rx="1.1" fill="{fg}"/>
        <rect x="13.5" y="18.6" width="2.2" height="3.2" rx="1.1" fill="{fg}"/>
        <rect x="2.2" y="8.3" width="3.2" height="2.2" rx="1.1" fill="{fg}"/>
        <rect x="2.2" y="13.5" width="3.2" height="2.2" rx="1.1" fill="{fg}"/>
        <rect x="18.6" y="8.3" width="3.2" height="2.2" rx="1.1" fill="{fg}"/>
        <rect x="18.6" y="13.5" width="3.2" height="2.2" rx="1.1" fill="{fg}"/>
    """,
    # Blog: chunky rounded pencil angled at 45 deg with collar cutout
    "blog": """
        <path fill="{fg}" d="M16.2 3.1C17.1 2.2 18.6 2.2 19.5 3.1L20.9 4.5C21.8 5.4 21.8 6.9 20.9 7.8L10.2 18.5C9.7 19.0 9.1 19.3 8.4 19.5L4.1 20.6C3.3 20.8 2.6 20.1 2.8 19.3L3.9 15.0C4.1 14.3 4.4 13.7 4.9 13.2L16.2 3.1Z"/>
        <line x1="13.4" y1="5.7" x2="18.3" y2="10.6" stroke="{bg}" stroke-width="1.8" stroke-linecap="round"/>
    """,
    # CLI acceptance: rounded terminal window with bold >_ prompt cutout
    "cli": """
        <rect x="2.5" y="4" width="19" height="16" rx="3.4" fill="{fg}"/>
        <path fill="none" stroke="{bg}" stroke-width="2.3" stroke-linecap="round" stroke-linejoin="round" d="M6.8 9.2L10.3 12L6.8 14.8"/>
        <line x1="12.2" y1="14.8" x2="17.2" y2="14.8" stroke="{bg}" stroke-width="2.3" stroke-linecap="round"/>
    """,
    # Browser acceptance: rounded browser window with top bar dots & clean viewport cutout
    "browser": """
        <rect x="2.5" y="4" width="19" height="16" rx="3.4" fill="{fg}"/>
        <circle cx="6.2" cy="7.3" r="1.0" fill="{bg}"/>
        <circle cx="9.2" cy="7.3" r="1.0" fill="{bg}"/>
        <rect x="5" y="10.2" width="14" height="7.3" rx="1.5" fill="{bg}"/>
    """,
}

# Direction C: Bold rounded duotone (thick 2.3 stroke + 0.24 white fill) on 24x24 grid
DUOTONE_GLYPHS = {
    "fennec": """
        <path fill="{fg}" fill-opacity="0.24" stroke="{fg}" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"
              d="M4.2 3.8L5.2 12.2C5.4 16.0 8.3 19.6 12 20.4C15.7 19.6 18.6 16.0 18.8 12.2L19.8 3.8L14.4 7.2C13.6 7.0 12.8 6.9 12 6.9C11.2 6.9 10.4 7.0 9.6 7.2L4.2 3.8Z"/>
        <circle cx="9.2" cy="12.8" r="1.1" fill="{fg}"/>
        <circle cx="14.8" cy="12.8" r="1.1" fill="{fg}"/>
    """,
    "macos": """
        <rect x="4.5" y="5" width="15" height="10.5" rx="2" fill="{fg}" fill-opacity="0.24" stroke="{fg}" stroke-width="2.2" stroke-linejoin="round"/>
        <line x1="2.5" y1="18.8" x2="21.5" y2="18.8" stroke="{fg}" stroke-width="2.4" stroke-linecap="round"/>
    """,
    "prismtv": """
        <rect x="3" y="4.5" width="18" height="12.5" rx="2.6" fill="{fg}" fill-opacity="0.24" stroke="{fg}" stroke-width="2.2" stroke-linejoin="round"/>
        <path fill="{fg}" d="M12 7.8L15.1 13.4H8.9L12 7.8Z"/>
        <line x1="8" y1="20" x2="16" y2="20" stroke="{fg}" stroke-width="2.3" stroke-linecap="round"/>
    """,
    "deepseek": """
        <rect x="6.5" y="6.5" width="11" height="11" rx="2.2" fill="{fg}" fill-opacity="0.24" stroke="{fg}" stroke-width="2.2"/>
        <rect x="10" y="10" width="4" height="4" rx="0.8" fill="{fg}"/>
        <path stroke="{fg}" stroke-width="2.2" stroke-linecap="round" d="M9.5 3V6M14.5 3V6M9.5 18V21M14.5 18V21M3 9.5H6M3 14.5H6M18 9.5H21M18 14.5H21"/>
    """,
    "blog": """
        <path fill="{fg}" fill-opacity="0.24" stroke="{fg}" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"
              d="M16.5 3.6C17.3 2.8 18.6 2.8 19.4 3.6L20.4 4.6C21.2 5.4 21.2 6.7 20.4 7.5L9.8 18.1L4 19.8L5.7 14L16.5 3.6Z"/>
        <line x1="13.8" y1="6.3" x2="17.7" y2="10.2" stroke="{fg}" stroke-width="2.1" stroke-linecap="round"/>
    """,
    "cli": """
        <rect x="3" y="4.5" width="18" height="15" rx="2.8" fill="{fg}" fill-opacity="0.24" stroke="{fg}" stroke-width="2.2"/>
        <path fill="none" stroke="{fg}" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" d="M7.2 9.6L10.4 12.1L7.2 14.6"/>
        <line x1="12.4" y1="14.6" x2="16.8" y2="14.6" stroke="{fg}" stroke-width="2.2" stroke-linecap="round"/>
    """,
    "browser": """
        <rect x="3" y="4.5" width="18" height="15" rx="2.8" fill="{fg}" fill-opacity="0.24" stroke="{fg}" stroke-width="2.2"/>
        <line x1="3.5" y1="9.5" x2="20.5" y2="9.5" stroke="{fg}" stroke-width="2.0"/>
        <circle cx="6.6" cy="7" r="0.9" fill="{fg}"/>
        <circle cx="9.6" cy="7" r="0.9" fill="{fg}"/>
    """,
}

PROJECTS = [
    {
        "slug": "fennec",
        "name": "Fennec",
        "preview": "我们生成的图标比较圆润，但是对比度不够…",
        "color_key": "orange",
        "selected": True,
        "dot": None,
        "initial": "F",
    },
    {
        "slug": "macos",
        "name": "MacOS 配置",
        "preview": "剩下几项都要你亲手做或你来定，我这边…",
        "color_key": "gray",
        "selected": False,
        "dot": "orange",
        "initial": "M",
    },
    {
        "slug": "prismtv",
        "name": "PrismTV",
        "preview": "Yes, in normal standby we can. The TV…",
        "color_key": "red",
        "selected": False,
        "dot": None,
        "initial": "P",
    },
    {
        "slug": "deepseek",
        "name": "DeepSeek部署",
        "preview": "好，这个项目先停下，在你说恢复之前我…",
        "color_key": "blue",
        "selected": False,
        "dot": "orange",
        "initial": "D",
    },
    {
        "slug": "blog",
        "name": "Blog",
        "preview": "手机溢出检查已改成直接查 /zh/ 地址…",
        "color_key": "green",
        "selected": False,
        "dot": None,
        "initial": "B",
    },
    {
        "slug": "cli",
        "name": "CLI acceptance FEN-551",
        "preview": "Correction on CLI-3: there won't be a F…",
        "color_key": "amber",
        "selected": False,
        "dot": None,
        "initial": "C",
    },
    {
        "slug": "browser",
        "name": "Browser acceptance",
        "preview": "这个项目看起来只是 FEN-559 的临时浏…",
        "color_key": "violet",
        "selected": False,
        "dot": "green",
        "initial": "B",
    },
]


def render_new_svg(variant: str, slug: str, color_key: str, size: int = 36) -> str:
    if variant == "A":
        bg, fg = PALETTE_A[color_key]
        inner = SOLID_GLYPHS[slug].format(bg=bg, fg=fg)
    elif variant == "B":
        bg, fg = PALETTE_B[color_key]
        inner = SOLID_GLYPHS[slug].format(bg=bg, fg=fg)
    elif variant == "C":
        bg, fg = PALETTE_C[color_key]
        inner = DUOTONE_GLYPHS[slug].format(bg=bg, fg=fg)
    else:
        raise ValueError(variant)
    # 62.5% glyph scale: 160/256 centered at (48, 48), scale = 160/24 = 6.666667
    return f"""<svg xmlns="http://www.w3.org/2000/svg" width="{size}" height="{size}" viewBox="0 0 256 256" style="border-radius:50%;display:block;flex-shrink:0;">
        <circle cx="128" cy="128" r="128" fill="{bg}"/>
        <g transform="translate(48 48) scale(6.666667)">{inner}</g>
    </svg>"""


def render_letter_mark(initial: str, variant: str, color_key: str, theme: str, size: int = 36) -> str:
    if variant == "OLD":
        # Exact old mark_colors for #f38d25 (orange) from desktop/src/ui.rs
        if theme == "dark":
            bg, fg = "#45301c", "#f6bd86"
        else:
            bg, fg = "#fdeddd", "#ab6216"
        weight = "500"
    elif variant == "A":
        bg, fg = PALETTE_A[color_key]
        weight = "700"
    elif variant == "B":
        bg, fg = PALETTE_B[color_key]
        weight = "700"
    else:
        bg, fg = PALETTE_C[color_key]
        weight = "700"
    font_size = round(size * 0.46)
    return (
        f'<div style="width:{size}px;height:{size}px;border-radius:50%;background:{bg};color:{fg};'
        f'display:flex;align-items:center;justify-content:center;font-size:{font_size}px;'
        f'font-weight:{weight};flex-shrink:0;line-height:1;">{initial}</div>'
    )


def render_old_icon(slug: str, initial: str, theme: str, size: int = 36) -> str:
    data = OLD_ICONS[slug]
    if data is None:
        return render_letter_mark(initial, "OLD", "amber", theme, size)
    src = data[theme]
    return f'<img src="{src}" width="{size}" height="{size}" style="border-radius:50%;display:block;flex-shrink:0;" />'


def render_sidebar_column(title: str, subtitle: str, badge: str, variant: str, theme: str) -> str:
    is_dark = theme == "dark"
    sb_bg = "#0e0e0e" if is_dark else "#f2f2f5"
    sb_border = "#242424" if is_dark else "#dcdce2"
    sel_bg = "#1f1f1f" if is_dark else "#e4e4ea"
    text_main = "#fafafa" if is_dark else "#1c1c21"
    text_muted = "#adadad" if is_dark else "#7a7a84"
    dot_orange = "#f38d25"
    dot_green = "#5fc081" if is_dark else "#2f9a58"

    rows_html = []
    for p in PROJECTS:
        if variant == "OLD":
            icon_html = render_old_icon(p["slug"], p["initial"], theme, 36)
        else:
            icon_html = render_new_svg(variant, p["slug"], p["color_key"], 36)

        dot_html = ""
        if p["dot"] == "orange":
            dot_html = f'<span class="dot" style="background:{dot_orange};"></span>'
        elif p["dot"] == "green":
            dot_html = f'<span class="dot" style="background:{dot_green};"></span>'

        row_bg = sel_bg if p["selected"] else "transparent"
        name_color = text_main if p["selected"] else text_main
        rows_html.append(f"""
            <div class="rail-row" style="background:{row_bg};">
                <div class="icon-wrap">{icon_html}{dot_html}</div>
                <div class="row-text">
                    <div class="row-name" style="color:{name_color};">{p['name']}</div>
                    <div class="row-preview" style="color:{text_muted};">{p['preview']}</div>
                </div>
            </div>
        """)

    # Mini strip for letter fallback (C / B) at bottom of sidebar
    fallback_c = render_letter_mark("C", variant, "amber", theme, 28)
    fallback_b = render_letter_mark("B", variant, "violet", theme, 28)

    badge_html = f'<span class="badge">{badge}</span>' if badge else ""
    return f"""
    <div class="col">
        <div class="col-header">
            <div class="col-title-row">
                <span class="col-title">{title}</span>
                {badge_html}
            </div>
            <div class="col-sub">{subtitle}</div>
        </div>
        <div class="sidebar" style="background:{sb_bg};border-color:{sb_border};">
            <div class="traffic">
                <span style="background:#ff5f57;"></span>
                <span style="background:#febc2e;"></span>
                <span style="background:#28c840;"></span>
            </div>
            <div class="rail-list">
                {''.join(rows_html)}
            </div>
            <div class="fallback-strip" style="border-color:{sb_border};color:{text_muted};">
                <span>无图标首字母：</span>
                {fallback_c}
                {fallback_b}
            </div>
        </div>
    </div>
    """


BASE_CSS = """
* { box-sizing: border-box; margin: 0; padding: 0; }
html, body { overflow: hidden; }
body {
    font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Noto Sans CJK SC", "Helvetica Neue", sans-serif;
    padding: 28px 32px 32px;
    -webkit-font-smoothing: antialiased;
}
.page-header {
    margin-bottom: 22px;
    display: flex;
    justify-content: space-between;
    align-items: flex-end;
    gap: 24px;
}
.page-title { font-size: 22px; font-weight: 700; letter-spacing: -0.02em; }
.page-desc { font-size: 13px; margin-top: 4px; opacity: 0.72; }
.meta-tag { font-size: 12px; opacity: 0.6; white-space: nowrap; }
.grid {
    display: grid;
    grid-template-columns: repeat(4, 308px);
    gap: 20px;
}
.col-header { margin-bottom: 10px; min-height: 46px; }
.col-title-row { display: flex; align-items: center; gap: 8px; }
.col-title { font-size: 14.5px; font-weight: 700; }
.badge {
    font-size: 11px; font-weight: 600; padding: 2px 7px; border-radius: 99px;
    background: #f97316; color: #fff;
}
.col-sub { font-size: 12px; opacity: 0.68; margin-top: 3px; line-height: 1.35; }
.sidebar {
    border-radius: 14px;
    border: 1px solid;
    padding: 12px 10px 10px;
}
.traffic {
    display: flex; gap: 7px; padding: 2px 6px 12px;
}
.traffic span {
    width: 11px; height: 11px; border-radius: 50%; display: block;
}
.rail-list { display: flex; flex-direction: column; gap: 2px; }
.rail-row {
    height: 54px;
    padding: 0 8px;
    border-radius: 10px;
    display: flex;
    align-items: center;
    gap: 10px;
}
.icon-wrap {
    width: 38px; height: 38px;
    display: flex; align-items: center; justify-content: center;
    position: relative; flex-shrink: 0;
}
.dot {
    position: absolute;
    right: 0px; bottom: 0px;
    width: 8px; height: 8px;
    border-radius: 50%;
}
.row-text { min-width: 0; flex: 1; }
.row-name {
    font-size: 13.5px; font-weight: 500;
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
    line-height: 1.3;
}
.row-preview {
    font-size: 12px;
    white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
    margin-top: 2px;
    line-height: 1.3;
}
.fallback-strip {
    margin-top: 10px;
    padding: 10px 8px 2px;
    border-top: 1px solid;
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 11.5px;
}
"""


def build_sidebar_sheet(theme: str) -> str:
    is_dark = theme == "dark"
    page_bg = "#070708" if is_dark else "#e7e7ec"
    page_fg = "#f5f5f7" if is_dark else "#18181b"
    title_label = "深色侧栏对比（#0e0e0e）" if is_dark else "亮色侧栏对比（#f2f2f5）"

    cols = [
        render_sidebar_column(
            "旧版现状",
            "低饱和暗底/浅底 + 细线小图（50% 占比），对比度弱",
            "", "OLD", theme,
        ),
        render_sidebar_column(
            "方案 A · 饱满纯色 + 白色实心",
            "高饱和纯色正圆 + 62% 圆润白实心剪影，深浅通用",
            "推荐", "A", theme,
        ),
        render_sidebar_column(
            "方案 B · 高亮糖果底 + 深墨实心",
            "Grok Bot 质感：高亮糖果纯色 + #141416 深墨实心",
            "", "B", theme,
        ),
        render_sidebar_column(
            "方案 C · 纯色底 + 粗圆双层描边",
            "高饱和纯色正圆 + 2.2 粗白描边与 24% 柔白填充",
            "", "C", theme,
        ),
    ]

    return f"""<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<style>{BASE_CSS}</style>
</head>
<body style="background:{page_bg};color:{page_fg};">
    <div class="page-header">
        <div>
            <div class="page-title">FEN-598 项目图标高对比度方案 — {title_label}</div>
            <div class="page-desc">保留扁平矢量 SVG、50% 正圆、无阴影；主体放大至 62% 直径、增强圆润实心质感与底色饱和度（36 px 实际侧栏尺寸）</div>
        </div>
        <div class="meta-tag">7 个现有项目 · 实际尺寸 36 px</div>
    </div>
    <div class="grid">
        {''.join(cols)}
    </div>
</body>
</html>"""


def build_detail_sheet() -> str:
    # Shows 64px / 36px / 20px legibility across all 7 projects + 10-color palette on dark & light
    def size_row(label: str, variant: str) -> str:
        items = []
        for p in PROJECTS:
            svg64 = render_new_svg(variant, p["slug"], p["color_key"], 56)
            svg36 = render_new_svg(variant, p["slug"], p["color_key"], 36)
            svg20 = render_new_svg(variant, p["slug"], p["color_key"], 20)
            items.append(f"""
                <div class="size-card">
                    <div class="size-trio">{svg64}{svg36}{svg20}</div>
                    <div class="size-label">{p['name']}</div>
                </div>
            """)
        return f"""
        <div class="section-row">
            <div class="section-name">{label}</div>
            <div class="size-grid">{''.join(items)}</div>
        </div>
        """

    def palette_row(label: str, pal: dict, bg_hex: str, text_hex: str) -> str:
        swatches = []
        for cname, (bg, fg) in pal.items():
            swatches.append(f"""
                <div class="swatch">
                    <div class="swatch-dot" style="background:{bg};color:{fg};">A</div>
                    <div class="swatch-name" style="color:{text_hex};">{cname}</div>
                    <div class="swatch-hex" style="color:{text_hex};">{bg}</div>
                </div>
            """)
        return f"""
        <div class="pal-box" style="background:{bg_hex};">
            <div class="pal-title" style="color:{text_hex};">{label}</div>
            <div class="swatch-row">{''.join(swatches)}</div>
        </div>
        """

    return f"""<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<style>
* {{ box-sizing: border-box; margin: 0; padding: 0; }}
html, body {{ overflow: hidden; }}
body {{
    font-family: -apple-system, BlinkMacSystemFont, "SF Pro Text", "PingFang SC", "Noto Sans CJK SC", sans-serif;
    background: #101012; color: #f5f5f7;
    padding: 28px 32px;
    -webkit-font-smoothing: antialiased;
}}
.title {{ font-size: 20px; font-weight: 700; margin-bottom: 4px; }}
.sub {{ font-size: 12.5px; opacity: 0.68; margin-bottom: 20px; }}
.section-row {{ margin-bottom: 18px; background: #17171a; border: 1px solid #26262b; border-radius: 12px; padding: 14px 16px; }}
.section-name {{ font-size: 13.5px; font-weight: 700; margin-bottom: 12px; }}
.size-grid {{ display: grid; grid-template-columns: repeat(7, 1fr); gap: 10px; }}
.size-card {{ background: #0e0e0e; border-radius: 10px; padding: 12px 8px 10px; text-align: center; }}
.size-trio {{ display: flex; align-items: flex-end; justify-content: center; gap: 7px; margin-bottom: 8px; }}
.size-label {{ font-size: 11px; opacity: 0.78; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }}
.pal-grid {{ display: grid; grid-template-columns: 1fr 1fr; gap: 14px; margin-top: 20px; }}
.pal-box {{ border-radius: 12px; padding: 14px 16px; border: 1px solid #2a2a30; }}
.pal-title {{ font-size: 12.5px; font-weight: 700; margin-bottom: 10px; }}
.swatch-row {{ display: grid; grid-template-columns: repeat(10, 1fr); gap: 6px; }}
.swatch {{ display: flex; flex-direction: column; align-items: center; gap: 4px; }}
.swatch-dot {{ width: 32px; height: 32px; border-radius: 50%; display: flex; align-items: center; justify-content: center; font-weight: 700; font-size: 14px; }}
.swatch-name {{ font-size: 10px; opacity: 0.85; }}
.swatch-hex {{ font-size: 9px; opacity: 0.55; font-family: ui-monospace, monospace; }}
</style>
</head>
<body>
    <div class="title">FEN-598 多尺寸清晰度（56 / 36 / 20 px）与 10 色板对比</div>
    <div class="sub">所有方案均由 24×24 扁平矢量图形 + 统一 10 色板自动合成，单张图同时适配深色 (#0e0e0e) 与亮色 (#f2f2f5) 侧栏</div>
    {size_row("方案 A · 饱满纯色 + 白色实心剪影（推荐）", "A")}
    {size_row("方案 B · 高亮糖果底 + 深墨实心剪影（Grok 质感）", "B")}
    {size_row("方案 C · 纯色底 + 粗圆双层描边（Duotone）", "C")}
    <div class="pal-grid">
        {palette_row("方案 A 色板 · 深色底 (#0e0e0e)", PALETTE_A, "#0e0e0e", "#f5f5f7")}
        {palette_row("方案 A 色板 · 亮色底 (#f2f2f5)", PALETTE_A, "#f2f2f5", "#1c1c21")}
        {palette_row("方案 B 色板 · 深色底 (#0e0e0e)", PALETTE_B, "#0e0e0e", "#f5f5f7")}
        {palette_row("方案 B 色板 · 亮色底 (#f2f2f5)", PALETTE_B, "#f2f2f5", "#1c1c21")}
    </div>
</body>
</html>"""


def main():
    (OUT_DIR / "dark-sidebar.html").write_text(build_sidebar_sheet("dark"), encoding="utf-8")
    (OUT_DIR / "light-sidebar.html").write_text(build_sidebar_sheet("light"), encoding="utf-8")
    (OUT_DIR / "palette-and-sizes.html").write_text(build_detail_sheet(), encoding="utf-8")
    print("Wrote HTML design sheets to", OUT_DIR)


if __name__ == "__main__":
    main()
