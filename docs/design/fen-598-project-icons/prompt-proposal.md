# FEN-598 项目图标高对比度方案与 Prompt 改动说明

## 现状问题（FEN-474 方案 B）
- **底色对比度不足**：`internal/board/project_icon.go` 的深色底色在 OKLCH `L 0.30 C 0.045`（如 `#422522`、`#173526`、`#2e2e2e`），贴近深色侧栏 `#0e0e0e`；浅色底色 `L 0.94 C 0.035` 也贴近亮色侧栏 `#f2f2f5`。
- **图形偏小且线条过细**：图形仅占 256 px 直径的 50%（128 px，36 px 侧栏下约 18 px），描边 1.6（约 1.2 px），在深色下发灰、不易一眼区分。
- **无图标首字母同样偏暗**：`desktop/src/ui.rs` 中 `mark_colors` 深色底亮度仅 `0.19`，导致 `C`/`B` 等默认头像发暗发灰。

## 新 Prompt 与合成规则改动（待选定方案后落地）

### 1. `iconStyle`（`internal/board/project_info.go`）
- **方案 A / B（实心圆润剪影，推荐）**：
  > Icon style (a bold, rounded flat silhouette on a vibrant solid circle): write only the foreground glyph as an SVG with `viewBox="0 0 24 24"`, using filled rounded shapes (`fill="currentColor"`, generous corner radii / smooth curves, no thin hairlines). Use `fill="background"` (or simple cutouts) only for 1–3 clear interior details (such as eyes, a screen, or a prompt mark) so they read cleanly at 20 px. Fill about 19–20 of the 24 units and centre on the grid; no gradients, shadows, text, or transforms. Use only `<path>`, `<circle>`, `<ellipse>`, `<rect>`, `<line>`, `<polyline>`, and `<polygon>`, at most 24 shapes. Pick a colour name after the file: `red, orange, amber, green, teal, blue, indigo, violet, pink, gray`.
- **方案 C（粗圆双层描边 Duotone）**：
  - 沿用现有 `viewBox="0 0 24 24"` 线稿结构，但要求图形更简洁饱满（占 19–20/24 格、优先闭合圆角形状），由代码统一施加 `stroke="#FFFFFF"`、`stroke-width="2.2"`、圆角端点与 `fill="#FFFFFF" fill-opacity="0.24"`。

### 2. 合成与色板（`internal/board/project_icon.go`）
- **主体放大**：从 `translate(64 64) scale(5.333333)`（50% 直径）调整为 `translate(48 48) scale(6.666667)`（62.5% 直径，160/256 px）。
- **高饱和纯色板**：换成高饱和、高辨识度的 10 色板（单张图同时在深色 `#0e0e0e` 和亮色 `#f2f2f5` 侧栏清晰可见，不再因缺 `icon_dark` 导致深浅不一致）。
- **无图标首字母 `project_mark`（`desktop/src/ui.rs`）**：同步使用同套高饱和纯色圆底 + 加粗高对比首字母（方案 A/C 为白色粗体，方案 B 为 `#141416` 深墨粗体）。

### 3. 保留的既有约束（不推翻 FEN-380 / FEN-474 已定方向）
- 扁平矢量 SVG（无渐变、无滤镜、无文字）。
- 统一 50% 正圆裁切。
- 任何状态不加阴影或外描边；状态小圆点仍在右下角且无外圈描边。
