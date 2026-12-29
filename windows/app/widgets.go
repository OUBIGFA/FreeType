package main

import (
	"embed"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

// 设置窗口的设计令牌。取值和用法以 docs/UI-DESIGN.md 为准，改这里须同步改文档：
//  1. 间距只取 4 的倍数；分组面板左右各留 rowInset（项目约定 20 像素），面板内的行、
//     分组标题和面板下的说明都与这条边对齐；
//  2. 同组设置之间只画一条浅色细线；子项靠缩进表达从属，不再套底色框；
//  3. 分组面板无阴影；只有弹窗、菜单等浮层使用 mygo 默认的一层淡阴影；
//  4. 通用控件沿用中性灰强调色，品牌粉 brandPink 用于复选框勾选。
const (
	space1 float32 = 4
	space2 float32 = 8
	space3 float32 = 12
	space4 float32 = 16
	// Keep the full overlay scrollbar hit area clear of text and controls.
	scrollGutter         = space4
	space5       float32 = 20
	space6       float32 = 24
	space8       float32 = 32
	space10      float32 = 40
	space12      float32 = 48
	// 宠物预览舞台最高 280；窗口较矮时缩小，最低 160，见 mascotStageHeight。
	mascotPreviewHeight    float32 = 280
	mascotPreviewMinHeight float32 = 160
	// 候选窗尺寸独立于设置页栅格，允许逐像素调整；与协议中的校验范围一致。
	candidateWindowPaddingMin = 2
	candidatePaddingMax       = 24
	candidateItemPaddingYMax  = 16

	controlRadius float32 = 8
	pillRadius    float32 = 5
	pillHeight    float32 = 20
	pillInset     float32 = 6
	panelRadius   float32 = 16
	rowInset      float32 = space5
	// 状态底色块外侧距面板边 8、距右侧滚动条通道 16；内侧与首尾文字/控件对称保持 12。
	highlightOuterX float32 = space2
	highlightPadX   float32 = space3
	// 圆钮轮廓使用半 DIP 描边，避免在亮底条上显得过重。
	switchKnobBorderWidth float32 = 0.5
	// subIndent 是每深一级子项的缩进。
	subIndent float32 = space6

	fontHeading   float32 = 17
	fontSection   float32 = 15
	fontBody      float32 = 14
	fontCaption   float32 = 13
	controlHeight float32 = 28
	miniHeight    float32 = 24
	primaryHeight float32 = 30

	// 次要操作淡入淡出的时长，取 150–250ms 区间。
	revealDuration = 160 * time.Millisecond
	// 日期格式弹窗保留可滚动的输入与预览，让最小窗口仍能显示全部操作。
	shortcutDialogWidth            float32 = 480
	shortcutRecorderHeight         float32 = 64
	dateFormatDialogWidth          float32 = 500
	dateFormatEditorHeight         float32 = 160
	dateFormatPreviewHeight        float32 = 80
	candidateDateOptionWidth       float32 = 220
	candidateSymbolOptionWidth     float32 = 64
	dictionaryConversionWidth      float32 = 560
	dictionaryConversionBodyHeight float32 = 260
	confirmDialogWidth             float32 = 440
	confirmDialogBodyMaxHeight     float32 = 280
)

// 显式字号也跟随 Windows 的文字大小；Theme.Rem 已包含系统文字缩放。
func textSize(c *ui.Context, size float32) float32 { return c.Theme().Rem(size / 14) }

func controlSize(c *ui.Context, element ui.Element, height float32) ui.Element {
	font := textSize(c, fontCaption)
	scaled := height + max(0, font-fontCaption)*1.5
	return element.FontSize(font).Height(scaled).MinHeight(scaled).MaxWidthPercent(100)
}

func actionButton(c *ui.Context, label string) ui.Element {
	return controlSize(c, ui.Button(c, label), controlHeight).Padding(0, 10)
}

func primaryAction(c *ui.Context, label string) ui.Element {
	return controlSize(c, ui.PrimaryButton(c, label), controlHeight).Padding(0, space3).FontWeight(500)
}

func standaloneAction(c *ui.Context, label string) ui.Element {
	return controlSize(c, ui.PrimaryButton(c, label), primaryHeight).Padding(0, space3).FontWeight(500)
}

func miniAction(c *ui.Context, label string) ui.Element {
	return controlSize(c, ui.Button(c, label), miniHeight).Padding(0, space2)
}

func settingInput(c *ui.Context, value *string) ui.Element {
	return controlSize(c, ui.TextInput(c, value), controlHeight).Padding(0, space2)
}

func settingSearch(c *ui.Context, value *string) ui.Element {
	return controlSize(c, ui.SearchField(c, value), controlHeight).Padding(0, space2)
}

func settingSelect(c *ui.Context, value *string, options []string) ui.Element {
	theme := c.Theme()
	sel := ui.SelectBase(c, value)
	trigger := controlSize(c, sel.Trigger, controlHeight).
		Padding(0, 10).MinWidth(0).Radius(theme.Radius).
		Background(theme.Surface).Border(1, theme.Border).
		Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(space2).Cursor(ui.CursorPointer)
	if trigger.Hovered() {
		trigger.Background(theme.SurfaceHover)
	}
	var label ui.Element
	trigger.Children(func() {
		label = ui.Text(c, *value).SingleLine().MinWidth(0).Shrink(1)
		ui.Text(c, "▾").FontSize(textSize(c, 11)).TextColor(theme.TextMuted).Shrink(0)
	})
	if label.Truncated() {
		trigger.Tooltip(*value)
	}
	sel.Popup(func(panel ui.Element) {
		panel.Margin(space1, 0, 0, 0).Padding(space1).Radius(theme.Radius+2).
			Background(theme.Background).Border(1, theme.Border).
			Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.18))
		ui.Scroll(c).FillWidth().MaxHeight(280).Padding(0, scrollGutter, 0, 0).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				for _, opt := range options {
					item := sel.Item(opt).FillWidth().Padding(space1+2, space2+2).Radius(theme.Radius)
					switch {
					case item.Highlighted():
						item.Background(theme.Accent).TextColor(theme.AccentText)
					case opt == *value:
						item.Background(theme.Surface)
					}
					item.Children(func() {
						ui.Text(c, opt).SingleLine().MinWidth(0).Shrink(1)
					})
				}
			})
		})
	})
	return trigger
}

// searchableOption 是可搜索下拉列表中的一条候选项。
type searchableOption struct {
	Value  string
	Label  string
	Detail string
	Badge  string
	Search string
}

// searchableSelect 提供顶部固定搜索框与独立滚动条预留通道（scrollGutter）的可搜索下拉选框，
// 用于软件列表、AI 模型列表等较长候选项场景，滚动时搜索框固定在顶部且滚动条绝不遮挡文字。
func searchableSelect(
	c *ui.Context,
	label, display, searchLabel, searchPlaceholder, emptyText string,
	open *bool,
	query *string,
	options []searchableOption,
	selectedValue string,
	popupWidth float32,
	onOpen func(),
	onChoose func(value string),
) ui.Element {
	theme := c.Theme()
	p := colors(c)
	trigger := controlSize(c, ui.ButtonBase(c), controlHeight).
		Padding(0, 10).MinWidth(0).Radius(theme.Radius).
		Background(theme.Surface).Border(1, theme.Border).
		Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(space2).
		Cursor(ui.CursorPointer).Label(label)
	if trigger.Hovered() {
		trigger.Background(theme.SurfaceHover)
	}
	var textEl ui.Element
	trigger.Children(func() {
		textEl = ui.Text(c, display).SingleLine().MinWidth(0).Shrink(1)
		ui.Text(c, "▾").FontSize(textSize(c, 11)).TextColor(theme.TextMuted).Shrink(0)
	})
	if textEl.Truncated() {
		trigger.Tooltip(display)
	}
	if trigger.Clicked() {
		*open = !*open
		if *open && onOpen != nil {
			onOpen()
		}
	}
	if *open {
		ui.Popover(c, trigger, open, func() {
			width := max(popupWidth, trigger.Bounds().W)
			ui.Column(c).Width(width).MaxWidthPercent(100).Gap(space2).Padding(space1).Children(func() {
				q := strings.ToLower(strings.TrimSpace(*query))
				filtered := make([]searchableOption, 0, len(options))
				for _, opt := range options {
					if q == "" ||
						strings.Contains(strings.ToLower(opt.Label), q) ||
						strings.Contains(strings.ToLower(opt.Detail), q) ||
						strings.Contains(strings.ToLower(opt.Value), q) ||
						strings.Contains(strings.ToLower(opt.Search), q) {
						filtered = append(filtered, opt)
					}
				}
				// 固定顶部搜索框（位于滚动区外，随滚动保持固定）。
				settingSearch(c, query).Label(searchLabel).Placeholder(searchPlaceholder).FillWidth().AutoFocus()
				ui.Row(c).FillWidth().Padding(0, space1).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					summary := fmt.Sprintf("共 %d 项", len(options))
					if q != "" {
						summary = fmt.Sprintf("匹配 %d / %d 项", len(filtered), len(options))
					}
					ui.Text(c, summary).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum")
					if q != "" && miniAction(c, "清空").Label("清空"+searchLabel).Clicked() {
						*query = ""
					}
				})
				ui.Box(c).FillWidth().Height(1).Background(p.border)
				if len(filtered) == 0 {
					msg := emptyText
					if q != "" {
						msg = "没有匹配项"
					}
					ui.Column(c).FillWidth().Padding(space3, space2).AlignItems(ui.Center).Children(func() {
						caption(c, msg)
					})
					return
				}
				// 列表滚动区右侧独立预留 scrollGutter（16px），避免滚动条压住文字或胶囊。
				ui.Scroll(c).FillWidth().MaxHeight(260).Padding(0, scrollGutter, 0, 0).Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for _, opt := range filtered {
							opt := opt
							chosen := selectedValue != "" && opt.Value == selectedValue
							item := ui.ButtonBase(c).FillWidth().Padding(space1+2, space2).Radius(theme.Radius).
								Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(space2).
								Cursor(ui.CursorPointer).Label(opt.Label)
							switch {
							case item.Hovered() || item.FocusWithin():
								item.Background(p.cardHover)
							case chosen:
								item.Background(p.chosen)
							}
							item.Children(func() {
								ui.Column(c).Grow(1).Basis(0).MinWidth(0).Shrink(1).Gap(2).Children(func() {
									ui.Row(c).FillWidth().Gap(space2).AlignItems(ui.Center).Children(func() {
										lbl := ui.Text(c, opt.Label).SingleLine().MinWidth(0).Shrink(1)
										if chosen {
											lbl.FontWeight(600)
										}
										if opt.Badge != "" {
											statusPill(c, opt.Badge, pillNeutral)
										}
									})
									if opt.Detail != "" {
										d := ui.Text(c, opt.Detail).FontSize(textSize(c, fontCaption)).TextColor(p.muted).SingleLine().MinWidth(0).Shrink(1)
										if d.Truncated() {
											d.Tooltip(opt.Detail)
										}
									}
								})
							})
							if item.Clicked() {
								*open = false
								if onChoose != nil {
									onChoose(opt.Value)
								}
							}
						}
					})
				})
			})
		})
	}
	return trigger
}

func compactGroup(c *ui.Context, build func() ui.Element) ui.Element {
	theme := *c.Theme()
	theme.Spacing = 3
	var group ui.Element
	ui.Themed(c, &theme).Background(ui.Transparent).MaxWidthPercent(100).Children(func() {
		group = controlSize(c, build(), controlHeight)
	})
	return group
}

func settingSegments(c *ui.Context, selected *int, labels ...string) ui.Element {
	return compactGroup(c, func() ui.Element { return ui.Segmented(c, selected, labels...) })
}

func settingNumber(c *ui.Context, value *float64, low, high, step float64) ui.Element {
	return compactGroup(c, func() ui.Element { return ui.NumberInput(c, value, low, high, step) })
}

// brandPink 是 logo 和复选框勾选的粉色；上面的字固定用深色 inkOnPink。
var (
	brandPink = ui.Hex("#ffb3fa")
	inkOnPink = ui.Hex("#18181b")
)

const (
	uiDigits     = "FreeType UI Digits"
	uiLatin      = "FreeType UI Latin"
	uiChinese    = "FreeType UI Chinese"
	settingsFont = uiLatin + ", " + uiDigits + ", " + uiChinese
)

//go:embed assets/fonts/*.ttf
var settingsFonts embed.FS

var registerSettingsFonts = sync.OnceFunc(func() {
	for family, prefix := range map[string]string{uiDigits: "GoogleSansCode-Digits", uiLatin: "GoogleSans-Latin", uiChinese: "NotoSansSC-CJK"} {
		for _, weight := range []string{"Regular", "Medium", "SemiBold"} {
			data, err := settingsFonts.ReadFile("assets/fonts/" + prefix + "-" + weight + ".ttf")
			if err != nil {
				panic(err)
			}
			if err := ui.RegisterFont(data, family); err != nil {
				panic(err)
			}
		}
	}
})

func settingsTheme(c *ui.Context) *ui.Theme {
	registerSettingsFonts()
	theme := *c.Theme()
	theme.Font = settingsFont
	theme.Radius = controlRadius
	if c.Preferences().HighContrast {
		return &theme
	}
	p := colors(c)
	gray := ui.Hex("#27272a")
	if theme.Dark {
		// 深色下用更亮的启用色，与未启用开关的灰色轨道拉开明暗差。
		gray = ui.Hex("#f2f2f2")
	}
	result := theme.WithAccent(gray)
	result.Focus = gray
	result.Text, result.TextMuted = p.text, p.muted
	if theme.Dark {
		result.Surface = ui.Hex("#2c2c30")
		result.SurfaceHover = ui.Hex("#36363b")
		// 分段按钮使用此色表示选中；保留浅色文字的可读性。
		result.SurfacePressed = ui.Hex("#62626b")
		result.Border = ui.Hex("#4a4a50")
		// 深色面板（#222225）上改用更柔和且对比度达标的红字（6.3:1），浅色保持不变。
		result.Danger = ui.Hex("#f87171")
	} else {
		result.Surface = ui.Hex("#f2f2f4")
		result.SurfaceHover = ui.Hex("#e8e8eb")
		result.SurfacePressed = ui.Hex("#dedee2")
		result.Border = ui.Hex("#cfcfd4")
	}
	return result
}

// checkbox 保留原生勾选、键盘和无障碍行为；未勾选时沿用灰色，勾选后才用品牌粉。
func checkbox(c *ui.Context, checked *bool, label string) ui.Element {
	theme := *c.Theme()
	if *checked && !c.Preferences().HighContrast {
		theme.Accent, theme.AccentText = brandPink, inkOnPink
	}
	var control ui.Element
	ui.Themed(c, &theme).Background(ui.Transparent).Children(func() {
		control = ui.Checkbox(c, checked, label)
	})
	return control
}

// checkboxState 支持未选、半选和全选三种状态；有选中项时使用品牌粉。
func checkboxState(c *ui.Context, state *ui.CheckState, label string) ui.Element {
	theme := *c.Theme()
	if *state != ui.CheckOff && !c.Preferences().HighContrast {
		theme.Accent, theme.AccentText = brandPink, inkOnPink
	}
	var control ui.Element
	ui.Themed(c, &theme).Background(ui.Transparent).Children(func() {
		control = ui.CheckboxState(c, state, label)
	})
	return control
}

// palette 是界面用的中性色，跟随系统浅色 / 深色。
// pageHover 是页面底色上的悬停色（侧边栏），cardHover 是面板上的悬停色；
// border 是分隔线和小框的边，subtle 是键帽、标签这类小块的底色。
type palette struct {
	page, pageHover, card, cardHover, border, text, muted, subtle, chosen ui.Color
}

func colors(c *ui.Context) palette {
	if c.Preferences().HighContrast {
		theme := c.Theme()
		return palette{page: theme.Background, pageHover: theme.SurfaceHover, card: theme.Background, cardHover: theme.SurfaceHover,
			border: theme.Text, text: theme.Text, muted: theme.TextMuted, subtle: theme.Background, chosen: theme.SurfacePressed}
	}
	if c.Theme().Dark {
		return palette{
			page: ui.Hex("#161618"), pageHover: ui.Hex("#222226"), card: ui.Hex("#222225"), cardHover: ui.Hex("#2a2a2e"),
			border: ui.Hex("#36363b"), text: ui.Hex("#f2f2f2"), muted: ui.Hex("#a3a3a3"),
			subtle: ui.Hex("#2c2c30"), chosen: ui.Hex("#44444c"),
		}
	}
	return palette{
		page: ui.Hex("#f5f5f7"), pageHover: ui.Hex("#ececf0"), card: ui.Hex("#ffffff"), cardHover: ui.Hex("#f5f5f7"),
		border: ui.Hex("#dedee2"), text: ui.Hex("#181818"), muted: ui.Hex("#6a6a6a"),
		subtle: ui.Hex("#f2f2f4"), chosen: ui.Hex("#e6e6ea"),
	}
}

// 界面图标取自 Solar Icons 的 Linear 风格，SVG 原样保存在 assets/solar，
// 许可与署名文本随应用一起嵌入。ui.Icon 只取图形覆盖范围并按文字颜色着色，
// 所以原文件里的 stroke="black" 不必改写，深浅主题都跟随文字颜色。
//
//go:embed assets/solar/*.svg assets/solar-icons-*.txt
var solarAssets embed.FS

// solar 读取一个内置的 Solar Linear 图标；缺文件属于构建错误，启动即报出。
func solar(name string) *ui.SVG {
	data, err := solarAssets.ReadFile("assets/solar/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return ui.MustParseSVG(data)
}

// 侧边栏图标，按页面含义选取 Solar Linear 图标。
var icons = struct {
	general, candidates, typing, voice, features, shortcuts, dicts, phrases, common, learned, stats, mascot, sync, about *ui.SVG
}{
	general:    solar("settings"),
	candidates: solar("palette"),
	typing:     solar("keyboard"),
	voice:      solar("microphone"),
	features:   solar("stars-minimalistic"),
	shortcuts:  solar("command"),
	dicts:      solar("book"),
	phrases:    solar("chat-round-line"),
	common:     solar("clipboard-text"),
	learned:    solar("history"),
	stats:      solar("chart-2"),
	mascot:     solar("cat"),
	sync:       solar("cloud-upload"),
	about:      solar("info-circle"),
}

var (
	statusCheck        = solar("check")
	pinBadgeIcon       = solar("pin")
	paperclipBadgeIcon = solar("paperclip")
)

// navItem 是左边导航的一项：图标和名字；选中时浅灰底、字加粗。点了返回 true。
func navItem(c *ui.Context, icon *ui.SVG, name string, chosen bool) bool {
	p := colors(c)
	item := ui.ButtonBase(c).MinHeight(max(space10, textSize(c, space10))).Padding(space2, space3).Gap(space3).
		Radius(controlRadius).Justify(ui.Start).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(name)
	iconColor := p.muted
	if chosen {
		item.Background(p.chosen)
		iconColor = p.text
	} else if item.Hovered() {
		item.Background(p.pageHover)
	}
	item.Children(func() {
		ui.Icon(c, icon).FontSize(textSize(c, 16)).TextColor(iconColor)
		label := ui.Text(c, name).MinWidth(0).Shrink(1).Wrap()
		if chosen {
			label.FontWeight(600)
		}
	})
	return item.Clicked()
}

// panel 是一块分组面板：白底（深色为浅一级的灰）、大圆角、无边框无阴影；
// 高对比度主题下补一圈边框，保证面板轮廓可见。面板里不再嵌套面板。
func panel(c *ui.Context) ui.Element {
	p := colors(c)
	box := ui.Column(c).FillWidth().Radius(panelRadius).Background(p.card).Clip()
	if c.Preferences().HighContrast {
		box.Border(1, p.border)
	}
	return box
}

// sectionTitle 是分组标题，与面板内的文字左对齐。
func sectionTitle(c *ui.Context, title string) ui.Element {
	return ui.Text(c, title).FontSize(textSize(c, fontSection)).FontWeight(600).Margin(0, rowInset).Wrap()
}

// sectionTitleWithInfo 在分组标题右侧放置紧凑 (i) 信息图标，稳定预留 24px 行高并保持标题与面板内文字左对齐。
func sectionTitleWithInfo(c *ui.Context, title, tipLabel, tip string) ui.Element {
	return ui.Row(c).FillWidth().Padding(0, rowInset).Gap(space1).MinHeight(max(space6, textSize(c, space6))).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(textSize(c, fontSection)).FontWeight(600).Wrap()
		if tip != "" {
			infoHint(c, tipLabel, tip)
		}
	})
}

// section 是一组设置：只在相邻项目之间画浅色细线，首尾不增加分隔线。
// 有标题的分组与上方内容拉开 32 像素（含页面列的 8 像素间隙），无标题的拉开 16 像素。
func section(c *ui.Context, title string, fn func()) {
	p := colors(c)
	before := space6
	if title == "" {
		before = space2
	}
	ui.Column(c).Gap(space3).Margin(before, 0, 0, 0).Children(func() {
		if title != "" {
			sectionTitle(c, title)
		}
		panel(c).Padding(space1, rowInset).Children(func() {
			ui.Column(c).FillWidth().Gap(1).Dividers(1, p.border).Children(fn)
		})
	})
}

// sectionWithInfo 是带 (i) 悬停说明的分组：把低频格式或规则说明收进标题旁的提示按钮，避免铺成文字墙。
func sectionWithInfo(c *ui.Context, title, tipLabel, tip string, fn func()) {
	p := colors(c)
	before := space6
	if title == "" {
		before = space2
	}
	ui.Column(c).Gap(space3).Margin(before, 0, 0, 0).Children(func() {
		if title != "" {
			sectionTitleWithInfo(c, title, tipLabel, tip)
		}
		panel(c).Padding(space1, rowInset).Children(func() {
			ui.Column(c).FillWidth().Gap(1).Dividers(1, p.border).Children(fn)
		})
	})
}

// listHeader 是面板外、列表上方的一行：左边标题（常带条数，用等宽数字防止跳动），右边搜索框或按钮。
func listHeader(c *ui.Context, title string, controls func()) {
	ui.Row(c).Margin(space6, 0, 0, 0).Padding(0, 0, 0, rowInset).Gap(space3).Wrap().AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(textSize(c, fontSection)).FontWeight(600).FontFeatures("tnum").Grow(1).Basis(180).Wrap()
		controls()
	})
}

// texts 是一行左边的名字和说明。
func texts(c *ui.Context, title, desc string) ui.Element {
	return textsWithWeight(c, title, desc, 500)
}

// subTexts 是子项的名字和说明：字号相同，标题改用常规字重，层级靠缩进表达。
func subTexts(c *ui.Context, title, desc string) ui.Element {
	return textsWithWeight(c, title, desc, 400)
}

func textsWithWeight(c *ui.Context, title, desc string, weight int) ui.Element {
	return ui.Column(c).Grow(1).Basis(max(200, textSize(c, 160))).MinWidth(160).Shrink(1).Gap(space1).Children(func() {
		ui.Text(c, title).FontSize(textSize(c, fontBody)).FontWeight(weight).LineHeight(1.4).Wrap()
		if desc != "" {
			ui.Text(c, desc).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).LineHeight(1.5).Wrap()
		}
	})
}

// settingGroup 把父级设置项与它的次级项包在同一个区块单元内，
// 避免 section 的一级分隔线把父项和从属子项切开。
func settingGroup(c *ui.Context, parent func(), hasSub bool, sub func()) {
	ui.Column(c).FillWidth().Children(func() {
		parent()
		if hasSub && sub != nil {
			subGroup(c, sub)
		}
	})
}

// subLevel 是缩进一级的子项区：顶部和子项之间各一条细线，细线从缩进处开始，
// 不画底色框、侧边条或独立小卡片（docs/UI-DESIGN.md「层级」）。
func subLevel(c *ui.Context, fn func()) {
	p := colors(c)
	ui.Column(c).FillWidth().Padding(0, 0, 0, subIndent).Children(func() {
		ui.Column(c).FillWidth().BorderWidth(1, 0, 0, 0).BorderColor(p.border).Children(func() {
			ui.Column(c).FillWidth().Gap(1).Dividers(1, p.border).Children(fn)
		})
	})
}

// subGroup 承接父级开关展开后的所有二级项。
func subGroup(c *ui.Context, fn func()) { subLevel(c, fn) }

// nestedSubGroup 在二级子项内部呈现第三级从属关系，再缩进一级。
func nestedSubGroup(c *ui.Context, fn func()) { subLevel(c, fn) }

// subContent 用于次级分组内的表单、勾选网格等非单行内容，保持统一上下留白。
func subContent(c *ui.Context, fn func()) {
	ui.Column(c).FillWidth().Padding(space3, 0).Gap(space3).Children(fn)
}

// 一级设置行和子项行的上下内边距与最小高度。
const (
	rowPadding    = space4
	rowMinHeight  = 64
	subRowPadding = space3
	subRowMin     = 52
)

// line 是设置行的外框：左边文字，右边控件；放不下时控件整组换到下一行。
func line(c *ui.Context, sub bool) ui.Element {
	if sub {
		return ui.Row(c).FillWidth().Padding(subRowPadding, 0).Gap(space4).Wrap().AlignItems(ui.Center).MinHeight(subRowMin)
	}
	return ui.Row(c).FillWidth().Padding(rowPadding, 0).Gap(space4).Wrap().AlignItems(ui.Center).MinHeight(rowMinHeight)
}

func controls(c *ui.Context, control func()) {
	if control != nil {
		ui.Row(c).Gap(space2).Wrap().AlignItems(ui.Center).MinWidth(0).MaxWidthPercent(100).Shrink(1).Children(control)
	}
}

// row 是面板里的一行：左边名字和说明，右边 control 画的控件。
func row(c *ui.Context, title, desc string, control func()) {
	line(c, false).Children(func() {
		texts(c, title, desc)
		controls(c, control)
	})
}

// rowWithMeta 是带状态胶囊和显式错误行的设置行：标题与胶囊同排（主角与状态层），次要说明居中，风险/错误直出。
func rowWithMeta(c *ui.Context, title string, meta func(), desc, errMsg string, control func()) {
	line(c, false).Children(func() {
		ui.Column(c).Grow(1).Basis(max(200, textSize(c, 160))).MinWidth(160).Shrink(1).Gap(space1).Children(func() {
			ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, title).FontSize(textSize(c, fontBody)).FontWeight(500).LineHeight(1.4).Wrap()
				if meta != nil {
					meta()
				}
			})
			if desc != "" {
				ui.Text(c, desc).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).LineHeight(1.5).Wrap()
			}
			if errMsg != "" {
				ui.Row(c).FillWidth().Gap(space1).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.about).FontSize(textSize(c, 13)).TextColor(c.Theme().Danger)
					errorText(c, errMsg).FontWeight(500)
				})
			}
		})
		controls(c, control)
	})
}

// subRow 是子项区里的一行。
func subRow(c *ui.Context, title, desc string, control func()) {
	line(c, true).Children(func() {
		subTexts(c, title, desc)
		controls(c, control)
	})
}

// switchRow 是带开关的一行；点名字也能切换。返回这一帧有没有改。
func switchRow(c *ui.Context, title, desc string, value *bool) bool {
	return switchLine(c, title, desc, value, false)
}

func inlineSwitch(c *ui.Context, title string, value *bool, disabled bool) {
	ui.Row(c).MaxWidthPercent(100).Gap(space2).AlignItems(ui.Center).Disabled(disabled).Children(func() {
		settingsSwitch(c, value).Label(title).Shrink(0)
		if caption(c, title).MinWidth(0).Shrink(1).Cursor(ui.CursorPointer).Clicked() && !disabled {
			*value = !*value
		}
	})
}

// settingsSwitch 保留 mygo 的白色圆钮与交互，深色下加细边框以区分亮色底条。
// 描边画在圆钮内部，沿用原生位置动画，不改变尺寸。
func settingsSwitch(c *ui.Context, value *bool) ui.Element {
	sw := ui.Switch(c, value)
	if !c.Theme().Dark || c.Preferences().HighContrast {
		return sw
	}
	target := float32(0)
	if *value {
		target = 1
	}
	position := sw.Animate("knob", target, 140*time.Millisecond)
	border := c.Theme().Border.Mix(ui.RGB(255, 255, 255), 0.45)
	inset := c.Theme().Space(0.5)
	if c.Direction() == ui.RightToLeft {
		position = 1 - position
	}
	return sw.DrawOver(func(p *ui.Painter, r ui.Rect) {
		diameter := r.H - 2*inset
		knob := ui.Rect{X: r.X + inset + position*(r.W-r.H), Y: r.Y + inset, W: diameter, H: diameter}
		// Stroke 会对齐到至少一个物理像素；圆形路径保留半 DIP 的实际宽度。
		var outline ui.Path
		outline.Circle(knob.X+diameter/2, knob.Y+diameter/2, (diameter-switchKnobBorderWidth)/2)
		p.StrokePath(&outline, switchKnobBorderWidth, border)
	})
}

// switchLine 不在开关旁另写「开 / 关」：开关本身的位置和强调色已经表示状态。
func switchLine(c *ui.Context, title, desc string, value *bool, sub bool) bool {
	changed := false
	labelFn := texts
	if sub {
		labelFn = subTexts
	}
	line(c, sub).Children(func() {
		if labelFn(c, title, desc).Cursor(ui.CursorPointer).Clicked() {
			*value = !*value
			changed = true
		}
		if settingsSwitch(c, value).Label(title).Shrink(0).Changed() {
			changed = true
		}
	})
	return changed
}

// choose 是下拉框：value 存的是 ID，下拉框里显示名字。返回这一帧有没有改。
// width <= 0 时填满容器宽度。
func choose(c *ui.Context, label string, list []choice, value *string, width float32) bool {
	name := nameOf(list, *value)
	sel := settingSelect(c, &name, names(list)).Label(label).MaxWidthPercent(100).Shrink(1)
	if width > 0 {
		sel.Width(width)
	} else {
		sel.FillWidth()
	}
	if sel.Changed() {
		*value = idOf(list, name)
		return true
	}
	return false
}

// hint 是面板下面的一行说明，只写前提、限制和后果，与面板内文字左对齐。
func hint(c *ui.Context, text string) {
	ui.Text(c, text).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).LineHeight(1.5).Margin(0, rowInset).Wrap()
}

// caption 是面板内的一段说明或空状态文字。
func caption(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).LineHeight(1.5).Wrap()
}

// errorText 统一错误提示的字号、行高与颜色。
func errorText(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(textSize(c, fontCaption)).TextColor(c.Theme().Danger).LineHeight(1.5).Wrap()
}

func rowHighlight(c *ui.Context, item ui.Element, selected bool, left, right float32) {
	if !selected && !item.Hovered() && !item.FocusWithin() {
		return
	}
	palette := colors(c)
	fill := palette.cardHover
	if selected {
		fill = palette.chosen.Mix(palette.card, 0.5)
	}
	contrast := c.Preferences().HighContrast
	item.Draw(func(painter *ui.Painter, rect ui.Rect) {
		rect.X += left
		rect.Y += space1
		rect.W -= left + right
		rect.H -= 2 * space1
		if rect.W <= 0 || rect.H <= 0 {
			return
		}
		if contrast {
			painter.Stroke(rect, palette.text, controlRadius, 1)
		} else {
			painter.Fill(rect, fill, controlRadius)
		}
	})
}

// applyListRowStyle 统一可滚动列表行的留白与状态底色：
// 左侧内容对齐 rowInset（20，距底色块左缘 12），右侧叠加预留滚动条通道与内边距（16 + 12 = 28），
// 确保滚动条不压住底色块，同时行内首尾元素距底色块边缘左右对称且各留 12。
func applyListRowStyle(c *ui.Context, item ui.Element, padY, minHeight float32, selected bool) {
	item.FillWidth().Padding(padY, scrollGutter+highlightPadX, padY, rowInset).MinHeight(minHeight).Gap(space3).AlignItems(ui.Center)
	rowHighlight(c, item, selected, highlightOuterX, scrollGutter)
}

// inlineListSearchBar 在分组面板内的列表顶部放置固定搜索框和匹配计数。
func inlineListSearchBar(c *ui.Context, label, placeholder string, query *string, shown, total int) {
	ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		settingSearch(c, query).Label(label).Placeholder(placeholder).Width(240).MaxWidthPercent(100).Shrink(1)
		summary := fmt.Sprintf("共 %d 条", total)
		if strings.TrimSpace(*query) != "" {
			summary = fmt.Sprintf("匹配 %d / %d 条", shown, total)
		}
		ui.Text(c, summary).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).FontFeatures("tnum")
	})
}

// applyInlineListRowStyle 统一面板内嵌可滚动列表的行留白与滚动条预留通道：
// 右侧预留 scrollGutter + highlightPadX（28px），底色块右缘停在 scrollGutter（16px）之外，
// 确保滚动条绝不遮挡文字、按钮或悬停底色。
func applyInlineListRowStyle(c *ui.Context, item ui.Element, padY, minHeight float32, selected bool) {
	item.FillWidth().Padding(padY, scrollGutter+highlightPadX, padY, highlightPadX).MinHeight(minHeight).Gap(space3).AlignItems(ui.Center)
	rowHighlight(c, item, selected, 0, scrollGutter)
}

// inlineListDivider 是面板内嵌可滚动列表中的分隔细线，右侧同样避开 scrollGutter。
func inlineListDivider(c *ui.Context) {
	ui.Box(c).FillWidth().Padding(0, scrollGutter, 0, 0).Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(colors(c).border)
	})
}

// blockHeader 为分组面板内的复杂表单块提供与其他设置行一致的标题与说明，避免无标题块突兀悬浮。
func blockHeader(c *ui.Context, title, desc string, sub bool) {
	weight := 500
	if sub {
		weight = 400
	}
	ui.Column(c).FillWidth().Gap(space1).Children(func() {
		ui.Text(c, title).FontSize(textSize(c, fontBody)).FontWeight(weight).LineHeight(1.4).Wrap()
		if desc != "" {
			ui.Text(c, desc).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).LineHeight(1.5).Wrap()
		}
	})
}

func listText(c *ui.Context, value string) ui.Element {
	visible := preview(value)
	label := ui.Text(c, visible).SingleLine()
	if visible != value || label.Truncated() {
		label.Tooltip(value)
	}
	return label
}

func listPanel(c *ui.Context, fn func()) {
	panel(c).Margin(space2, 0, 0, 0).Padding(space1, 0).Children(fn)
}

// insetDivider 画一条左右各留 rowInset 的分隔细线，与面板内文字对齐。
// FillWidth 加左右外边距会整体右移并被面板裁掉，右侧不留白；改由外层内边距缩进。
func insetDivider(c *ui.Context) {
	ui.Box(c).FillWidth().Padding(0, rowInset).Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(colors(c).border)
	})
}

type listBatchBarOptions struct {
	shownCount, shownSelected, totalSelected int
	selectAllText, selectAllLabel            string
	clearLabel, deleteLabel                  string
	disabled                                 bool
	onToggleAll                              func(selectAll bool)
	onClear                                  func()
	onDelete                                 func()
}

// listBatchBar 统一列表顶部的批量操作栏：三态全选、已选数量、取消选择与右对齐删除选中。
func listBatchBar(c *ui.Context, inset bool, opts listBatchBarOptions) {
	p := colors(c)
	hPad := float32(0)
	if inset {
		hPad = rowInset
	}
	state := ui.CheckOff
	switch {
	case opts.shownCount > 0 && opts.shownSelected == opts.shownCount:
		state = ui.CheckOn
	case opts.shownSelected > 0:
		state = ui.CheckMixed
	}
	ui.Row(c).FillWidth().Padding(space3, hPad).Gap(space3).Wrap().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Row(c).Gap(space3).Wrap().AlignItems(ui.Center).Children(func() {
			if checkboxState(c, &state, opts.selectAllText).Label(opts.selectAllLabel).Disabled(opts.disabled || opts.shownCount == 0).Changed() {
				if opts.onToggleAll != nil {
					opts.onToggleAll(state == ui.CheckOn)
				}
			}
			if opts.totalSelected > 0 {
				ui.Text(c, fmt.Sprintf("已选 %d 条", opts.totalSelected)).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum")
				if miniAction(c, "取消选择").Label(opts.clearLabel).Disabled(opts.disabled).Clicked() && opts.onClear != nil {
					opts.onClear()
				}
			}
		})
		if miniAction(c, "删除选中").Label(opts.deleteLabel).Disabled(opts.disabled || opts.totalSelected == 0).Clicked() && opts.onDelete != nil {
			opts.onDelete()
		}
	})
}

// keyCap 画一个按键的样子（快捷键页和短语编码用）。
func keyCap(c *ui.Context, text string) ui.Element {
	p := colors(c)
	return listText(c, text).FontSize(textSize(c, fontCaption)).FontWeight(500).Padding(1, pillInset).Radius(pillRadius).
		Border(1, p.border).Background(p.subtle).SingleLine().MaxWidthPercent(100)
}

type pillTone int

const (
	pillNeutral pillTone = iota
	pillActive
	pillWarning
	pillDanger
)

func statusPill(c *ui.Context, text string, tone pillTone) ui.Element {
	p := colors(c)
	t := c.Theme()
	highContrast := c.Preferences().HighContrast
	bg, border, fg := p.subtle, p.border, p.muted
	weight := 400
	var icon *ui.SVG
	switch tone {
	case pillActive:
		bg, fg, weight, icon = p.chosen, p.text, 500, statusCheck
	case pillWarning:
		bg, border, fg, weight, icon = p.card, t.Border, p.text, 600, icons.about
	case pillDanger:
		bg, border, fg, weight = p.card, t.Danger, t.Danger, 600
	}
	if highContrast {
		bg, border, fg = p.card, p.border, p.text
	}
	label := ui.Row(c).MinHeight(max(pillHeight, textSize(c, pillHeight))).Padding(0, pillInset).Gap(space1).
		Radius(pillRadius).Background(bg).AlignItems(ui.Center).MaxWidthPercent(100)
	if highContrast || tone == pillWarning || tone == pillDanger {
		label = label.Border(1, border)
	}
	return label.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(textSize(c, 13)).TextColor(fg)
		}
		ui.Text(c, text).FontSize(textSize(c, fontCaption)).FontWeight(weight).TextColor(fg).FontFeatures("tnum").Wrap()
	})
}

// infoHint 是紧凑的 (i) 悬停与聚焦说明按钮：不铺长文在主路径，键盘与指针均可查看完整规则。
func infoHint(c *ui.Context, label, tip string) ui.Element {
	p := colors(c)
	size := max(space6, textSize(c, space6))
	button := ui.ButtonBase(c).Size(size, size).Radius(controlRadius).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
	iconColor := p.muted
	if button.Hovered() || button.FocusWithin() {
		button.Background(p.cardHover)
		iconColor = p.text
	}
	button.Children(func() {
		ui.Icon(c, icons.about).FontSize(textSize(c, 15)).TextColor(iconColor)
	})
	return button
}

// linkIconButton 是与标题同排的紧凑项目地址图标按钮：沿用 infoHint 尺寸与悬停态，点击打开对应网址。
func linkIconButton(c *ui.Context, icon *ui.SVG, label, tip string) ui.Element {
	p := colors(c)
	size := max(space6, textSize(c, space6))
	button := ui.ButtonBase(c).Size(size, size).Radius(controlRadius).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
	iconColor := p.muted
	if button.Hovered() || button.FocusWithin() {
		button.Background(p.cardHover)
		iconColor = p.text
	}
	button.Children(func() {
		ui.Icon(c, icon).FontSize(textSize(c, 15)).TextColor(iconColor)
	})
	return button
}

// onIntent 让列表行里的次要操作（如单条删除）平时隐藏，指针悬停或键盘焦点进入该行时淡入。
// 控件始终留在布局和 Tab 顺序里，键盘聚焦后行的 FocusWithin 为真，随即显示。
func onIntent(c *ui.Context, item ui.Element, fn func()) {
	target := float32(0)
	if item.Hovered() || item.FocusWithin() {
		target = 1
	}
	row := ui.Row(c).Shrink(0)
	if opacity := item.Animate("intent", target, revealDuration); opacity < 1 {
		row.Opacity(opacity)
	}
	row.Children(fn)
}

// confirmDialogBody 是统一的确认弹窗骨架：标题 17/600、正文区与右对齐操作按钮；
// 返回 0（取消或 Esc/点击遮罩关闭）、1（确认）或 -1（仍打开/未打开）。
func confirmDialogBody(c *ui.Context, open *bool, title, cancelLabel, confirmLabel string, body func()) int {
	if !*open {
		return -1
	}
	chosen := -1
	modal := ui.Modal(c, open, func() {
		ui.Column(c).Gap(space4).Width(confirmDialogWidth).MaxWidthPercent(100).Children(func() {
			ui.Text(c, title).FontSize(textSize(c, fontHeading)).FontWeight(600).LineHeight(1.4).Wrap()
			if body != nil {
				ui.Column(c).Gap(space3).FillWidth().Children(body)
			}
			ui.Row(c).FillWidth().Gap(space2).Wrap().Justify(ui.End).Margin(space1, 0, 0, 0).Children(func() {
				if actionButton(c, cancelLabel).Clicked() {
					chosen = 0
				}
				if primaryAction(c, confirmLabel).AutoFocus().Clicked() {
					chosen = 1
				}
			})
		})
	})
	if chosen >= 0 {
		*open = false
		return chosen
	}
	if modal.Dismissed() {
		return 0
	}
	return -1
}

// confirmDialog 用于带一段说明文字的二次确认弹窗，避免系统默认 AlertDialog 过窄拥挤。
func confirmDialog(c *ui.Context, open *bool, title, message, cancelLabel, confirmLabel string) int {
	return confirmDialogBody(c, open, title, cancelLabel, confirmLabel, func() {
		if message != "" {
			ui.Text(c, message).TextColor(colors(c).muted).LineHeight(1.5).Wrap()
		}
	})
}

// dialogInfoItem 在弹窗内按纯排版分组展示一条只读信息（小标题 + 次要文字，不套底色框）。
func dialogInfoItem(c *ui.Context, label, value string) {
	ui.Column(c.Key("dialog-info-" + label)).Gap(space1).FillWidth().Children(func() {
		ui.Text(c, label).FontSize(textSize(c, fontCaption)).FontWeight(600)
		ui.Text(c, value).FontSize(textSize(c, fontCaption)).TextColor(colors(c).muted).LineHeight(1.5).Wrap()
	})
}
