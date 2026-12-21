---
version: alpha
name: FreeType
description: FreeType Windows 输入法设置窗口界面设计系统，附候选窗等锁定打字界面的现有基准
---

# FreeType 界面设计规范

本文是 FreeType 界面的对齐基准。改动设置窗口的布局、颜色、字号、间距或组件前，先读本文；新界面按本文取值，不另起一套。规则与代码不一致时，先确认哪一边是对的，再同时改代码和本文。

除特殊说明外，本文所有 `px` 数值在实现中对应 Windows / mygo 逻辑像素（DIP），并随系统文字缩放与 DPI 适配。

## Overview

FreeType 设置窗口是一套克制、哑光、工具导向的 Windows 桌面工作台。画面以冷灰画布为底，通过单层纯白（或深炭）分组面板与 1px 缩进细线建立清晰结构；大面积中性灰承担视觉秩序，仅在品牌标识、复选框勾选与统计热力图中克制地使用品牌粉。界面不依赖卡片套卡片、装饰性投影或营销式副标题，让用户迅速定位开关、词库和快捷键设置，同时把全部运行期打字流畅度让位于输入路径。

### 核心原则

1. 层级靠字号、字重、间距和对齐表达，不靠边框、阴影、底色块或解释文字。
2. 中性色占绝大部分面积；通用控件与复选框的强调色沿用 `cc0c59da97d568e7e27720c7b4a533fca168295e`：通用控件用灰色，复选框勾选用品牌粉；统计图和键盘热度图保留当前粉色色阶。
3. 一层分组：页面上是分组面板，面板里只有行和细线；面板里不再套面板、卡片或带底色的框。
4. 留白宁多勿少；所有间距取 4 的倍数。
5. 文字只写操作需要的信息：默认值、前提、限制、风险和后果。不写标语、副标题和复述标题的说明。

### 适用范围

| 界面 | 代码位置 | 适用方式 |
| --- | --- | --- |
| 设置窗口（含弹窗、搜索、统计） | `windows/app` | 全部按本文执行 |
| 候选窗、整句编辑区、候选右键菜单 | `windows/tsf/src/ui` | 保持定位稳定；候选窗尺寸按用户选择的间距计算，见「锁定界面」 |
| 悬浮状态栏、状态提示 | `windows/server/src/desktop.rs` | 同上 |
| 托盘右键菜单 | `windows/app/tray_menu_windows.go` | 使用 mygo 原生菜单，字号、行高和缩放沿用上游默认值 |
| 宠物预览与桌面形象 | `windows/app/mascot*` | 设置页沿用本文；形象、键帽与睡眠动画保留来源项目外观 |
| 任务栏「中 / 英」按钮 | 系统原生菜单与图标 | 跟随 Windows |

打字时出现的界面（候选窗、编辑区、状态栏、提示）以打字流畅为先：它们的位置、尺寸、排版和交互不随设置页改版改变，也不得让按键应答变慢、候选窗迟出或闪烁。用户主动调整候选间距时，窗口大小、底色块和点击区域一起更新，定位规则保持不变。

连续输入字母、数字或符号时，沿用普通候选窗，不增加标题、操作说明或独立面板。窗口尺寸只按现有内容排版规则计算。验收须让真实输入经过服务端再进入候选窗，核对输入符号前后的候选行位置、行高、窗口定位和点击区域；只测试输入结果或孤立的窗口组件不够。

## Colors

```yaml
colors:
  primary: "#27272a"
  on-primary: "#ffffff"
  brand-pink: "#ffb3fa"
  ink-on-pink: "#18181b"
  light:
    page: "#f5f5f7"
    page-hover: "#ececf0"
    chosen: "#e6e6ea"
    card: "#ffffff"
    card-hover: "#f5f5f7"
    border: "#dedee2"
    text: "#181818"
    muted: "#6a6a6a"
    subtle: "#f2f2f4"
    surface-hover: "#e8e8eb"
    surface-pressed: "#dedee2"
    control-border: "#cfcfd4"
  dark:
    primary: "#f2f2f2"
    on-primary: "#18181b"
    page: "#161618"
    page-hover: "#222226"
    chosen: "#44444c"
    card: "#222225"
    card-hover: "#2a2a2e"
    border: "#36363b"
    text: "#f2f2f2"
    muted: "#a3a3a3"
    subtle: "#2c2c30"
    surface-hover: "#36363b"
    surface-pressed: "#62626b"
    control-border: "#4a4a50"
    danger: "#f87171"
```

浅色主题的按钮强调色（`#27272a` / `#ffffff`，复选框勾选与品牌标识 `#ffb3fa`）及整体浅色配色表（`colors.light.*`）按项目工作约定锁定不变；后续视觉优化仅可调整信息层级、排版、交互原语或深色可读性，不得改动浅色配色。

「候选窗与外观」的主题分段按钮提供「跟随系统 / 浅色 / 深色」，默认跟随系统；设置页、候选窗、候选菜单和状态提示共用选择，保存后立即生效。自定义候选配色保持原值；高对比度设置页继续采用系统无障碍颜色。

颜色令牌定义在 `windows/app/widgets.go` 顶部，代码里不写散落的颜色，需要新值时先加令牌并更新下表：

| 用途 | 规范令牌 | Go 令牌 | 浅色 | 深色 |
| --- | --- | --- | --- | --- |
| 页面底色（侧边栏和内容区） | `colors.<mode>.page` | `palette.page` | `#f5f5f7` | `#161618` |
| 侧边栏悬停 | `colors.<mode>.page-hover` | `palette.pageHover` | `#ececf0` | `#222226` |
| 侧边栏选中 | `colors.<mode>.chosen` | `palette.chosen` | `#e6e6ea` | `#44444c` |
| 分组面板 | `colors.<mode>.card` | `palette.card` | `#ffffff` | `#222225` |
| 面板内悬停（搜索结果等可点行） | `colors.<mode>.card-hover` | `palette.cardHover` | `#f5f5f7` | `#2a2a2e` |
| 分隔线、小框边 | `colors.<mode>.border` | `palette.border` | `#dedee2` | `#36363b` |
| 主文字 | `colors.<mode>.text` | `palette.text` | `#181818` | `#f2f2f2` |
| 次要文字 | `colors.<mode>.muted` | `palette.muted` | `#6a6a6a` | `#a3a3a3` |
| 键帽、标签底色与控件面 | `colors.<mode>.subtle` | `palette.subtle`、`Theme.Surface` | `#f2f2f4` | `#2c2c30` |
| 控件悬停 | `colors.<mode>.surface-hover` | `Theme.SurfaceHover` | `#e8e8eb` | `#36363b` |
| 分段按钮选中、控件按下 | `colors.<mode>.surface-pressed` | `Theme.SurfacePressed` | `#dedee2` | `#62626b` |
| 控件边框 | `colors.<mode>.control-border` | `Theme.Border` | `#cfcfd4` | `#4a4a50` |
| 通用强调色、焦点环 | `colors.primary` / `colors.dark.primary` | `Theme.Accent`、`Theme.Focus` | `#27272a` | `#f2f2f2` |
| 品牌图标、复选框勾选 | `colors.brand-pink` | `brandPink` | `#ffb3fa` | `#ffb3fa` |
| 品牌粉上的文字 | `colors.ink-on-pink` | `inkOnPink` | `#18181b` | `#18181b` |
| 深色错误文字与边框 | `colors.dark.danger` | `Theme.Danger` | 沿用 mygo 默认 | `#f87171` |

- 通用强调色用于开关打开、主按钮、普通进度条和焦点环；文字颜色由 mygo 根据强调色选择。同一页面最多一个实底主操作；弹窗打开时以弹窗操作为主。恢复预览打开时突出确认合并或替换，立即同步退为普通按钮。
- 深色下开关关闭时为灰色底条，启用时为近白底条；圆钮始终保持白色，并在内部加 0.5 DIP 的细边框（`switchKnobBorderWidth`），颜色为 `Theme.Border` 混合 45% 白色。分段按钮和侧边栏的选中底色使用更亮的灰色，与未选中和悬停状态区分。
- 复选框勾选后使用品牌粉和深色勾号，未勾选时的悬停边框使用通用强调色。
- 错误、成功在浅色下沿用 mygo 主题的 `Danger`、`Success`；深色下面板错误文字改用 `#f87171`（对比度 6.3:1），只用于文字、图标与错误胶囊边框，不画彩色状态点。
- 统计图只用粉色的深浅：最重要的数据用最深一级，其余依次变浅，再接 `muted`、`border` 灰（`windows/app/stats_views.go` 的 `statsAccent`、`statsShades`，色阶来自 `windows/app/stats_keyboard.go` 的 `keyboardHeatColors`）；候选命中进度条沿用品牌粉。
- 高对比度模式下不使用以上颜色，全部跟随系统主题；面板补一圈边框。
- 不用渐变、高饱和色、霓虹色。

## Typography

```yaml
typography:
  heading:
    fontFamily: "FreeType UI Latin, FreeType UI Digits, FreeType UI Chinese"
    fontSize: 17px
    fontWeight: 600
    lineHeight: 1.4
  section:
    fontFamily: "FreeType UI Latin, FreeType UI Digits, FreeType UI Chinese"
    fontSize: 15px
    fontWeight: 600
    lineHeight: 1.4
  body-strong:
    fontFamily: "FreeType UI Latin, FreeType UI Digits, FreeType UI Chinese"
    fontSize: 14px
    fontWeight: 500
    lineHeight: 1.4
  body:
    fontFamily: "FreeType UI Latin, FreeType UI Digits, FreeType UI Chinese"
    fontSize: 14px
    fontWeight: 400
    lineHeight: 1.4
  caption:
    fontFamily: "FreeType UI Latin, FreeType UI Digits, FreeType UI Chinese"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 1.5
  caption-tabular:
    fontFamily: "FreeType UI Latin, FreeType UI Digits, FreeType UI Chinese"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 1.5
    fontFeature: "tnum"
  keycap:
    fontFamily: "FreeType UI Latin, FreeType UI Digits, FreeType UI Chinese"
    fontSize: 13px
    fontWeight: 500
    lineHeight: 1.4
```

设置窗口的英文使用 Google Sans，数字 0–9 使用 Google Sans Code，中文使用 Noto Sans SC。三套字形子集随应用提供，只在应用内注册，不安装到系统，不列入候选字体，缺字由系统补齐。候选预览沿用用户选择，托盘菜单使用 mygo 默认字体。所有设置字号均经 `textSize(c, …)` 换算，跟随 Windows 的文字大小设置同步缩放。

设置窗口将 `palette.page` 实色直接设为根层背景，高对比度使用系统背景。静止文字及其祖先不保留淡入透明度或位置、缩放变换。以同主题实色背景的原生文字为参照，核对静止后的次像素渲染；不强制开启系统已关闭的 ClearType。桌面宠物等确实需要透出桌面的窗口不铺实底。

| 规范令牌 | Go 令牌 | 字号 | 字重 | 颜色 | 用于 |
| --- | --- | --- | --- | --- | --- |
| `typography.heading` | `fontHeading` | 17 | 600 | 主文字 | 弹窗标题、状态卡标题、同步时间等单个数值 |
| `typography.section` | `fontSection` | 15 | 600 | 主文字 | 分组标题、列表标题 |
| `typography.body-strong` | `fontBody` | 14 | 500 | 主文字 | 一级设置名 |
| `typography.body` | `fontBody` | 14 | 400 | 主文字 | 子项名、正文 |
| `typography.caption` | `fontCaption` | 13 | 400 | 次要文字 | 设置说明、面板下说明、空状态、数量 |
| `typography.caption-tabular` | `fontCaption` + `tnum` | 13 | 400 | 次要文字 | 列表已选条数、统计数字 |
| `typography.keycap` | `fontCaption` | 13 | 500 | 主文字 | 键帽 |

- 13 是最小字号，不再用 12、12.5。例外：键盘热度图键帽上的字随图缩放。
- 不用 700 以上的字重。说明文字行高 1.5，标题与设置名行高 1.4。

## Layout

```yaml
spacing:
  space1: 4px
  space2: 8px
  space3: 12px
  space4: 16px
  space5: 20px
  space6: 24px
  space8: 32px
  space10: 40px
  space12: 48px
  row-inset: 20px
  sub-indent: 24px
  scroll-gutter: 16px
  highlight-outer-x: 8px
  highlight-pad-x: 12px
  sidebar-width: 236px
  content-max-width: 860px
  min-window-width: 780px
  min-window-height: 540px
  row-min-height: 64px
  sub-row-min-height: 52px
  mini-height: 24px
  pill-height: 20px
  pill-inset: 6px
  control-height: 28px
  primary-height: 30px
  number-input-width: 120px
  confirm-dialog-width: 440px
  confirm-dialog-body-max-height: 280px
  shortcut-dialog-width: 480px
  shortcut-recorder-height: 64px
  date-format-dialog-width: 500px
  date-format-editor-height: 160px
  date-format-preview-height: 80px
  dict-conversion-width: 560px
  dict-conversion-body-height: 260px
  mascot-preview-height: 280px
  mascot-preview-min-height: 160px
```

### 间距节奏

间距令牌定义在 `windows/app/widgets.go` 顶部，所有布局间距均取 4 的倍数。

| 规范令牌 | Go 令牌 | 值 | 常见用途 |
| --- | --- | --- | --- |
| `spacing.space1` | `space1` | 4 | 标题与说明之间、标签内图文之间 |
| `spacing.space2` | `space2` | 8 | 控件之间、页面列中相邻块之间、无标题分组前 |
| `spacing.space3` | `space3` | 12 | 分组标题与面板之间、表单字段之间、子项行上下内边距 |
| `spacing.space4` | `space4` | 16 | 一级设置行上下内边距、行内文字与控件之间 |
| `spacing.row-inset` | `space5` / `rowInset` | 20 | 面板左右内边距；面板外的标题和说明也缩进 20，与面板内文字对齐（项目约定） |
| `spacing.sub-indent` | `space6` / `subIndent` | 24 | 有标题分组前的外边距（加上列间距共 32）、每级子项缩进 |
| `spacing.highlight-outer-x` | `highlightOuterX` | 8 | 状态底色块外侧距面板边缘的最小水平留白 |
| `spacing.highlight-pad-x` | `highlightPadX` | 12 | 状态底色块内侧距首尾文字、复选框或行尾按钮的对称水平留白 |
| `spacing.space10` | `space10` | 40 | 内容区左右边距、导航项最小高度 |
| `spacing.space12` | `space12` | 48 | 内容区底部留白 |

- 布局间距只用 4 的倍数。控件内部、锁定界面和图形内部（色卡示意、键盘热度图键帽、图表柱）独立取值。
- **控件主次**：100% 文字时，行内删除、批量操作和预览工具用 `miniAction`，高 24，水平内边距 8。常规按钮用 `actionButton`，高 28，水平内边距 10。独立主操作用 `standaloneAction`，高 30，水平内边距 12；与其他控件并排时用 `primaryAction`，同高 28。靠实底和字重区分主次，不把整排按钮放大。
- **表单**：单行输入、搜索、下拉、数字输入和分段选择与常规按钮同高。控件字号 13；每增加 1 DIP 字号，控件增加 1.5 DIP 高度。多行编辑、导航、开关、托盘与打字界面保持各自尺寸。文字放大后，导航名称可换行，服务状态与操作组可分行。
- 一级设置行最小高 64（`rowMinHeight`），子项行最小高 52（`subRowMin`）。
- 数字输入框统一宽 120；下拉框按内容取 120–280。快捷键页的下拉框例外：全部同宽，取所有选项中最长文字的宽度（含录入的自定义组合），随文字缩放，不设上限（`shortcutSelectWidth`）。
- 同步代理位于 WebDAV 和 S3 共用的连接区，选择框宽 120，随文字缩放。仅 HTTP(S) 和 SOCKS5 展开地址及可选认证字段，窄屏时账号和密码分行，结果紧邻「保存并测试连接」。
- 滚动条须保留独立操作空间。纵向滚动内容右侧、横向内容下方至少留 16 DIP（`scrollGutter`），包含列表、弹窗和多行输入框。表情与符号工具面板在同一次翻页中保持格宽、行高和翻页按钮位置固定。
- **状态底色内外双侧留白**：列表行、搜索结果与搜索定位块的状态底色（`rowHighlight`）统一保持外不贴边、内不贴内容——外侧距面板边至少 8 DIP（`highlightOuterX`）、距分隔线 4 DIP（`space1`）、距右侧滚动条通道 16 DIP（`scrollGutter`）；内侧使首尾文字、复选框与行尾控件距色块边缘左右对称各留 12 DIP（`highlightPadX`）。可滚动列表行统一复用 `applyListRowStyle`，右侧内边距叠加预留 `scrollGutter + highlightPadX`（28 DIP），避免内容与滚动条通道共用同一段宽度导致行尾按钮贴边。

### 窗口结构

| 区域 | 规格 |
| --- | --- |
| 标题栏 | 隐藏系统标题栏；顶部一条可拖动区，高度取系统标题栏高度且不低于 32 |
| 侧边栏 | 宽 236（`sidebar-width`）；顶部 32 像素品牌图标加「FreeType」（16 / 600），不加副标题；导航项之间 4；底部固定「搜索设置」 |
| 内容区 | 左右各 40，顶部 8，底部 48；内容列最大宽 860（`content-max-width`），宽窗口两侧留空相等；列内相邻块间距 8 |
| 最小窗口 | 780 × 540（`min-window-width` × `min-window-height`），文字放大 150% 时也不得横向溢出 |

## Elevation & Depth

设置窗口采用「色调分层（Tonal Layers）」表达层级，不使用传统投影：

- **第 1 层（页面画布）**：`page`（浅色 `#f5f5f7` / 深色 `#161618`），覆盖侧边栏与内容区背景。
- **第 2 层（单层分组面板）**：`card`（浅色 `#ffffff` / 深色 `#222225`），无边框、无阴影；仅高对比度模式下补一圈 1px `border` 轮廓。禁止在面板内部嵌套子面板、小卡片或带底色框。
- **面板内分组与从属层级**：同组设置项之间仅画一条 1px `border` 细线（左右留 20px 与文字对齐，首尾不加线）。父项展开的子项通过 `subIndent`（24px）缩进加顶部 1px 细线表达从属关系，不画底色框或侧边条。
- **第 3 层（浮层）**：仅弹窗、菜单、提示气泡保留 mygo 默认的一层淡阴影。候选窗预览为还原系统真实窗口效果（`CS_DROPSHADOW`），保留一层淡阴影，其外围预览舞台本身仍是无投影的普通面板。

## Shapes

```yaml
rounded:
  control: 8px
  pill: 5px
  panel: 16px
  preview-window: 8px
  preview-item: 4px
  chart-bar: 4px
```

设置窗口收敛为统一的主圆角阶梯，保证同一视图内轮廓一致：

| 规范令牌 | Go 令牌 | 值 | 用于 |
| --- | --- | --- | --- |
| `rounded.control` | `controlRadius` | 8 | 按钮、输入框、下拉框、导航项、色卡、提示底色块、宠物预览舞台 |
| `rounded.pill` | `pillRadius` | 5 | 状态标签、键帽、按键统计标签 |
| `rounded.panel` | `panelRadius` | 16 | 分组面板、搜索结果面板 |
| `rounded.preview-window` | `previewWindowRadius` | 8 | 候选窗预览外窗（模仿 Windows 11 `DWMWCP_ROUND`） |
| `rounded.preview-item` | `previewItemRadius` | 4 | 候选窗预览选中与悬停底色块（对应 `paint.rs`） |
| `rounded.chart-bar` | — | 4 | 统计柱状图柱条顶部圆角（`stats_views.go`） |
| mygo 默认 | — | — | 弹窗、菜单、提示气泡，不改 |

界面图标统一取自 Solar Icons 的 Linear 风格 SVG，保存在 `windows/app/assets/solar` 并随应用嵌入。图标按当前文字颜色自动着色，深浅主题与选中态保持一致。

## Motion

| 动效名称 | Go 令牌 / 实现 | 时长 | 延迟 | 缓动曲线 | 用途 |
| --- | --- | --- | --- | --- | --- |
| `switch-knob` | `settingsSwitch` | `140ms` | `0ms` | `ease-out` | 深色模式下开关圆钮滑移 |
| `intent-reveal` | `revealDuration` | `160ms` | `0ms` | `ease-out` | 列表行次要操作淡入淡出 |
| `state-change` | mygo 默认过渡 | `180ms` | `0ms` | `ease-out` | 按钮、复选框等控件状态切换 |
| `surface-transition` | mygo 默认过渡 | `220ms` | `0ms` | `ease-out` | 弹窗与折叠区域出现、收起 |

动效只服务于状态辨识，不用于装饰：

- 时长整体控制在 150–250ms 区间，使用 mygo 默认的 `ease-out` 曲线；列表行次要操作淡入淡出使用 `revealDuration`（`160ms`），深色开关圆钮滑移使用 `140ms`。
- 不加悬停上浮、放大或阴影变化；仅变换位置或透明度，避免触发布局重排与窗口闪烁。
- 当系统启用「减少动态效果」时，由 mygo 直接跳到终态。

## Voice & Content Strategy

- **语气与风格**：冷静、直接、工具导向。使用常用词、短句和明确动作；不写页面副标题、口号标语和「点此可以……」式引导。
- **术语与唯一名称**：用户可见名称统一为 `FreeType`；同一概念只用一个名称。设置名称、说明和搜索关键词集中维护在 `windows/app/search.go` 的 `settingsItems`，三者共用一份数据源；说明只复述标题时删去说明，把检索词移到关键词。
- **标点与句式**：UI 句末不加标点，句间用「；」分隔；保留默认值、前提条件、限制范围与操作后果，不靠删掉条件缩短文字。代码、路径、域名、版本号、按键与符号示例保持原样。
- **按钮与开关标签**：操作按钮用动词短语写明结果；开关旁不写「开 / 关」，状态由开关位置与强调色直接表达。
- **空状态与故障提示**：说明现状及必要下一步；错误与成功沿用 `Danger`、`Success` 文字和图标，不画彩色状态点。
- **数字与单位**：计数、已选条数与统计数值使用等宽数字（`tnum`），避免列表更新或统计刷新时数字左右跳动。

## Components

```yaml
components:
  page-canvas-light:
    backgroundColor: "{colors.light.page}"
    textColor: "{colors.light.text}"
  page-canvas-dark:
    backgroundColor: "{colors.dark.page}"
    textColor: "{colors.dark.text}"
  panel-light:
    backgroundColor: "{colors.light.card}"
    textColor: "{colors.light.text}"
    rounded: "{rounded.panel}"
    padding: "{spacing.row-inset}"
  panel-dark:
    backgroundColor: "{colors.dark.card}"
    textColor: "{colors.dark.text}"
    rounded: "{rounded.panel}"
    padding: "{spacing.row-inset}"
  panel-caption-light:
    backgroundColor: "{colors.light.card}"
    textColor: "{colors.light.muted}"
    typography: "{typography.caption}"
  panel-caption-dark:
    backgroundColor: "{colors.dark.card}"
    textColor: "{colors.dark.muted}"
    typography: "{typography.caption}"
  panel-row-hover-light:
    backgroundColor: "{colors.light.card-hover}"
    textColor: "{colors.light.text}"
    typography: "{typography.body}"
    padding: "{spacing.space3}"
  panel-row-hover-dark:
    backgroundColor: "{colors.dark.card-hover}"
    textColor: "{colors.dark.text}"
    typography: "{typography.body}"
    padding: "{spacing.space3}"
  nav-item-hover-light:
    backgroundColor: "{colors.light.page-hover}"
    textColor: "{colors.light.text}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    height: "{spacing.space10}"
  nav-item-hover-dark:
    backgroundColor: "{colors.dark.page-hover}"
    textColor: "{colors.dark.text}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    height: "{spacing.space10}"
  nav-item-chosen-light:
    backgroundColor: "{colors.light.chosen}"
    textColor: "{colors.light.text}"
    typography: "{typography.body-strong}"
    rounded: "{rounded.control}"
    height: "{spacing.space10}"
  nav-item-chosen-dark:
    backgroundColor: "{colors.dark.chosen}"
    textColor: "{colors.dark.text}"
    typography: "{typography.body-strong}"
    rounded: "{rounded.control}"
    height: "{spacing.space10}"
  button-primary-light:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    typography: "{typography.keycap}"
    rounded: "{rounded.control}"
  button-primary-dark:
    backgroundColor: "{colors.dark.primary}"
    textColor: "{colors.dark.on-primary}"
    typography: "{typography.keycap}"
    rounded: "{rounded.control}"
  button-secondary-light:
    backgroundColor: "{colors.light.subtle}"
    textColor: "{colors.light.text}"
    typography: "{typography.caption}"
    rounded: "{rounded.control}"
  button-secondary-hover-light:
    backgroundColor: "{colors.light.surface-hover}"
    textColor: "{colors.light.text}"
  button-secondary-pressed-light:
    backgroundColor: "{colors.light.surface-pressed}"
    textColor: "{colors.light.text}"
  button-secondary-dark:
    backgroundColor: "{colors.dark.subtle}"
    textColor: "{colors.dark.text}"
    typography: "{typography.caption}"
    rounded: "{rounded.control}"
  button-secondary-hover-dark:
    backgroundColor: "{colors.dark.surface-hover}"
    textColor: "{colors.dark.text}"
  button-secondary-pressed-dark:
    backgroundColor: "{colors.dark.surface-pressed}"
    textColor: "{colors.dark.text}"
  checkbox-checked:
    backgroundColor: "{colors.brand-pink}"
    textColor: "{colors.ink-on-pink}"
    rounded: "{rounded.control}"
  keycap-light:
    backgroundColor: "{colors.light.subtle}"
    textColor: "{colors.light.text}"
    typography: "{typography.keycap}"
    rounded: "{rounded.pill}"
    padding: "{spacing.pill-inset}"
  keycap-dark:
    backgroundColor: "{colors.dark.subtle}"
    textColor: "{colors.dark.text}"
    typography: "{typography.keycap}"
    rounded: "{rounded.pill}"
    padding: "{spacing.pill-inset}"
  pill-neutral-light:
    backgroundColor: "{colors.light.subtle}"
    textColor: "{colors.light.muted}"
    typography: "{typography.caption-tabular}"
    rounded: "{rounded.pill}"
    padding: "{spacing.pill-inset}"
  pill-neutral-dark:
    backgroundColor: "{colors.dark.subtle}"
    textColor: "{colors.dark.muted}"
    typography: "{typography.caption-tabular}"
    rounded: "{rounded.pill}"
    padding: "{spacing.pill-inset}"
  pill-active-light:
    backgroundColor: "{colors.light.chosen}"
    textColor: "{colors.light.text}"
    typography: "{typography.keycap}"
    rounded: "{rounded.pill}"
    padding: "{spacing.pill-inset}"
  pill-active-dark:
    backgroundColor: "{colors.dark.chosen}"
    textColor: "{colors.dark.text}"
    typography: "{typography.keycap}"
    rounded: "{rounded.pill}"
    padding: "{spacing.pill-inset}"
  pill-danger-dark:
    backgroundColor: "{colors.dark.card}"
    textColor: "{colors.dark.danger}"
    typography: "{typography.keycap}"
    rounded: "{rounded.pill}"
    padding: "{spacing.pill-inset}"
  divider-light:
    backgroundColor: "{colors.light.border}"
    height: 1px
  divider-dark:
    backgroundColor: "{colors.dark.border}"
    height: 1px
  control-outline-light:
    backgroundColor: "{colors.light.control-border}"
    height: 1px
  control-outline-dark:
    backgroundColor: "{colors.dark.control-border}"
    height: 1px
  dialog-confirm:
    width: "{spacing.confirm-dialog-width}"
    typography: "{typography.heading}"
    padding: "{spacing.space4}"
```

所有组件实现在 `windows/app/widgets.go`，页面代码只组合它们，不直接写散落的布局或配色参数：

- **内容区顶部**：侧栏标识当前页，设置页和搜索结果不再重复显示页面标题或预留标题高度。必要的使用条件、限制和隐私说明用 `hint` 与正文左对齐。保留分组标题、服务名称和弹窗标题。
- **分组** `section(title, fn)` / `sectionWithInfo(title, tipLabel, tip, fn)`：分组标题（可为空）加一块面板；面板内每项之间一条 1 像素细线，首尾不加线。低频格式规则或补充说明收进标题右侧的 `infoHint`（24 × 24 可聚焦 `(i)` 图标），保持标题左边缘与面板内文字对齐且不铺文字墙。
- **面板** `panel()`：白底（深色为浅一级的灰），圆角 16，无边框、无阴影。不嵌套。
- **设置行** `row` / `rowWithMeta` / `switchLine` / `choose`：左边名称与说明，右边控件；放不下时控件整组换到下一行，不缩小文字。开关旁不写「开 / 关」。点名称也能切换开关。需要呈现就绪/下载/版本/条数状态的行使用 `rowWithMeta`，在标题旁展示紧凑胶囊或 24 × 24 外链图标按钮（`linkIconButton`，沿用 `infoHint` 尺寸与悬停态），并在底部以 `errorText` 直接显示故障原因。
- **状态标签** `statusPill(text, tone)`：标准高度 20（`pillHeight`），左右各 6（`pillInset`），圆角 5，长文可换行。单行标签低于行内按钮。中性标签用 13 / 400 和等宽数字显示版本、体积与条数；活跃状态用 13 / 500 加勾号。两者默认不描边。提醒用信息图标，错误用危险色；提醒、错误和高对比度下保留细边。
- **子项** `settingGroup` + `subGroup` / `nestedSubGroup`：父项展开的从属设置每级缩进 24；子项之间和子项区顶部各一条细线，细线从缩进处开始。不画底色框或侧边条。
- **表单区** `subContent`：子项里的输入框、勾选网格，上下各 12。
- **列表**：同类记录共用一个面板；所有可滚动列表与软件/模型挑选弹窗均在滚动区上方固定放置搜索框（`listHeader`、`inlineListSearchBar` 或 `searchableSelect`），并在列表与下拉弹窗右侧独立预留 16 DIP（`scrollGutter`）滚动条通道，滚动条不遮挡文字、按钮或底色块。多选列表用 `listBatchBar` 提供三态全选、计数、取消选择和删除。选中、悬停和键盘焦点使用 `rowHighlight`，圆角 8，距面板左右至少 8、上下细线至少 4，给滚动条留 16；面板内嵌可滚动列表使用 `applyInlineListRowStyle` 与 `inlineListDivider`，复杂表单块使用 `blockHeader` 保持标题层级一致。单条删除用 `onIntent` 在悬停或聚焦时淡入，隐藏时仍可用 Tab 聚焦。仅在文本被截断或有未显示的后续行时提示全文。
- **列表标题** `listHeader(title, controls)`：在面板上方，左边标题加条数，右边搜索框或刷新按钮。
- **说明** `hint`（面板下）和 `caption`（面板内）：13 号次要文字，与面板内文字左对齐。
- **状态与故障提示**：使用 `statusPill`、标题加粗、1 像素细线与 `errorText` 直接呈现状态和恢复动作；面板内不再嵌套 `subtle` 底色框。
- **键帽** `keyCap`：13 / 500，`subtle` 底加 `border` 边，圆角 5，上下各 1、左右各 6；按键统计标签采用相同内边距与圆角。
- **搜索结果**：指令和设置分别成组；每条是可聚焦的按钮行，标题后跟「页面 · 分组」，同名时只写一次。方向键切换结果时让选中行进入视口，手动滚动不强制回跳；定位目标使用圆角高亮，不画左侧竖条。搜索快捷键放在悬停提示里。
- **弹窗**：使用 mygo 的 `Modal` 与统一的 `confirmDialog` / `confirmDialogBody`（不再使用 `ui.AlertDialog`）；`confirmDialogWidth` 440、`confirmDialogBodyMaxHeight` 280；标题 17 / 600（行高 1.4），正文次要文字（行高 1.5），按钮右对齐，确认在最右。弹窗内分组靠留白，不加底色框。
- **快捷键录入弹窗**：`shortcutDialogWidth` 480、`shortcutRecorderHeight` 最小高 64；非文字录入区接收组合键，确认后保存；预设选项和关闭继续保留。
- **日期格式弹窗**：`dateFormatDialogWidth` 500、`dateFormatEditorHeight` 160、`dateFormatPreviewHeight` 80；输入区与预览区各自滚动，最小窗口和 150% 文字下保留操作按钮。
- **辅助候选勾选**：沿用模糊音的 `settingGroup`、`subContent` 和可换行复选框；日期、时间分别展示当前格式示例，积分、括号按触发词展示符号；日期选项宽 `candidateDateOptionWidth` 220，符号选项宽 `candidateSymbolOptionWidth` 64，文字放大时同步缩放；直接在开关下展开，勾选后自动保存，不用弹窗、搜索、分页或单独保存按钮；默认全选，四项及以下的符号不增加选项
- **词库转换弹窗**：`dictionaryConversionWidth` 560、`dictionaryConversionBodyHeight` 260；来源和格式放入可滚动正文，结果区限高 64 并滚动，操作按钮留在正文外；转换期间保留取消按钮。
- **字体粗细**：在字体与字号之间列出所选字体已安装的直立款式。默认选常规；预览和候选窗使用同一款式。
- **候选窗预览**：模仿真实候选窗，窗口圆角 8（Windows 11 `DWMWCP_ROUND`）、选中底色块圆角 4（`paint.rs`），不套用设置页令牌（`previewWindowRadius`、`previewItemRadius`）；预览窗保留一层淡阴影，模仿系统投影。预览舞台本身是一块普通面板。
- **候选间距**：在「候选窗与外观 → 外观」分别调整窗口左右边距、窗口上下边距、候选词左右留白和候选词上下留白；数值以每侧逻辑像素计，步长 1。窗口边距范围 2–24（`candidateWindowPaddingMin` / `candidatePaddingMax`），候选词左右 0–24，上下 0–16（`candidateItemPaddingYMax`）。默认依次为 8、8、6、3，旧配置保持这些值；「紧凑」依次设为 4、4、3、1，「恢复默认间距」只恢复这四项。预览随编辑立即更新，保存后实际候选窗生效；文字按实际字形保留防裁切空间。这里不受设置页间距为 4 的倍数约束。
- **宠物预览**：吸顶面板内放操作按钮与内容舞台，滚动时仍可查看。舞台最高 280 DIP（`mascotPreviewHeight`）；窗口较矮时取窗口高度的一半减 96，最低 160 DIP（`mascotPreviewMinHeight`），让下方设置项保留约一半可视高度，形象等比缩小不裁切。按钮放不下时整组换到标题下一行，标题不换行。白边开启后每侧增加「向上取整的白边宽度 + 2 DIP」透明边距，外部高度随之增长，内容大小不变。舞台使用 `palette.subtle` 实色背景和 `controlRadius` 圆角。背景与形象在同一 mygo 原生画面中绘制，切页首帧即显示实色背景，不等待浏览器或脚本；桌面与预览共用三维场景与绘制组件。验收须检查从其他页面切入及反复切换时的整窗原生画面。背景跟随深浅主题及高对比度；直播模式改用所选抠像背景。复用桌面渲染器，设置变化同步预览，滑杆松开后保存并应用到桌面；切换页面销毁预览。白边 0–6 像素，0 表示关闭；输入法候选窗不因宠物移动、缩放或改变点击区域；重叠时保持候选窗在上方。默认位置在候选右端上方，底部轻微重叠，右侧略微突出；从常驻切到候选时直接到位，只有后续跟随位移使用缓动；目标持续变化时从当前位置继续，停稳后停止位置更新。

## Do's and Don'ts

- **Do** 优先保证打字流畅与「锁定界面」稳定；不为了设置页视觉统一改动候选窗、编辑区或悬浮状态栏的尺寸、定位与交互。
- **Do** 保持单层分组面板：页面列里放面板，面板里只有设置行、缩进子项与 1px 细线。
- **Do** 让分组标题、列表标题、面板下说明和面板内文字共同对齐 `20px`（`rowInset`）左边缘。
- **Do** 所有布局间距取 4 的倍数；纵向与横向滚动区为滚动条保留至少 `16px`（`scrollGutter`）独立空间。
- **Do** 使用 `onIntent` 隐藏列表次要操作时，保留控件在布局和 Tab 顺序中，确保键盘焦点进入行内时自动显现。
- **Don't** 在分组面板内部再套面板、卡片、带底色框或侧边条，也不给普通面板加边框或阴影（高对比度模式除外）。
- **Don't** 把品牌粉用于通用按钮、开关轨道、焦点环或普通卡片背景；品牌粉仅限品牌图标、已勾选复选框及统计热力图。
- **Don't** 使用渐变、霓虹色、彩色状态点、大于 600 的字重，或小于 `13px` 的设置界面文字。
- **Don't** 编写页面副标题、宣传标语或「点此可以……」式引导文案，也不在开关旁写「开 / 关」。

## 锁定界面

以下取值是现有行为的记录，用于核对，不随设置窗口改版调整。确需改动时，保留既有定位、排版和交互，并用真实服务进程实测逐键耗时。

| 界面 | 现有取值（按 100% 缩放） | 来源 |
| --- | --- | --- |
| 候选窗 | 默认窗口边距 8；候选项左右留白 6、上下留白 3；支持逐像素调节与紧凑预设；选中与悬停底色块圆角 4；窗口圆角由系统 `DWMWCP_ROUND` 决定；系统投影 `CS_DROPSHADOW` | `windows/tsf/src/ui/layout.rs`、`paint.rs`、`ui.rs`、`window_proc.rs` |
| 候选皮肤 | 内置粉、蓝、微信绿、搜狗和自定义配色；正文对比度至少 4.5:1（微信绿白字至少 1.95:1） | `windows/tsf/src/ui/theme.rs`、`windows/app/pages.go` |
| 整句编辑区 | 默认关闭；无投影；层级低于候选窗；一侧空间不足时换到另一侧，两侧都不足时收起 | `windows/tsf/src/ui/editor.rs` |
| 候选右键菜单 | 内边距 6；悬停底色块圆角 4 | `windows/tsf/src/ui/menu.rs` |
| 悬浮状态栏 | 按钮上下各留 4；悬停底色块圆角 6；默认在桌面右下角，距右 24、距下 16 | `windows/server/src/desktop.rs` |

间距划分参考[小狼毫固定修订中的布局选项](https://github.com/rime/weasel/blob/78ca35b4d2bacd8066ac4379b8ba5b2182b5ada7/output/data/weasel.yaml)：窗口边距与候选高亮留白独立。FreeType 使用现有原生排版，不引入其他输入法的渲染代码。紧凑设置用于普通候选、联想及普通多列候选；固定工具网格、独立编辑区和状态提示保留原有间距。

## 验收

改动界面或本设计文档后按顺序执行：

1. 运行设置界面测试，并导出离屏截图（不打开真实窗口，不接触当前桌面）：

   ```powershell
   $env:FREETYPE_SNAPSHOT_DIR = "$PWD\_temp\<任务>\shots"
   $env:FREETYPE_UI_RESOURCES = "$PWD\windows\app\resources"
   # 使用项目固定的 Go 工具链和依赖缓存
   $env:PATH = "$PWD\.local\toolchains\go1.27.4\bin;$env:PATH"
   $env:GOPATH = "$PWD\.local\gopath"
   cd windows\app; ..\..\.local\toolchains\go1.27.4\bin\go.exe test -count=1 .
   ```

   `TestSettingsPageLayoutMatrix` 为每页按浅色和深色分别输出正常、最小窗口、150% 文字、最小窗口 200% 文字、高对比度、125% 缩放和 125% DPI，共 14 张截图；其他测试输出弹窗、搜索、同步故障和统计等状态。
2. 逐张查看真实截图，核对：
   - 内容区无重复页名；分组标题、列表标题、面板外说明与面板内文字左对齐；
   - 右侧控件在同一面板内右对齐，最小窗口和放大文字时不越界、不截字；
   - 面板没有阴影，面板里没有带底色或边框的嵌套框；
   - 通用控件为灰色强调色，复选框勾选、统计图、键盘热度图和品牌图标保留粉色；
   - 列表的单条删除平时隐藏，悬停时出现；
   - 列表行、搜索结果与搜索定位块的悬停/选中底色在真实交互截图中满足外不贴边、内不贴内容且左右留白对称，滚动条不压住底色块；
   - 深色和高对比度下文字清楚可读。
3. `windows/app/design_test.go` 验证控件实际尺寸、下拉选项切换、搜索首尾循环、弹窗滚动隔离、列表次要操作、文字对齐、配色与对比度。新增约定能自动判断时补进该文件。
4. 校验本文的 DESIGN.md 规范格式、令牌引用与 WCAG AA 对比度（确认 `errors: 0` 且 `warnings: 0`）：

   ```powershell
   bunx @google/design.md lint docs/UI-DESIGN.md
   ```
