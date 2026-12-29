package main

import (
	"fmt"
	"strings"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

var presetModes = []choice{{"english", "英文"}, {"chinese", "中文"}}

func appSourceLabel(source string) string {
	switch source {
	case "window":
		return "窗口"
	case "running":
		return "运行中"
	case "start_menu":
		return "开始菜单"
	default:
		return ""
	}
}

func appOptionLabel(app AppWindow, configured bool) string {
	var tags []string
	if configured {
		tags = append(tags, "已设置")
	}
	if src := appSourceLabel(app.Source); src != "" {
		tags = append(tags, src)
	}
	prefix := ""
	if len(tags) > 0 {
		prefix = "[" + strings.Join(tags, "/") + "] "
	}
	if app.Title != "" && !strings.EqualFold(app.Title, app.App) {
		return prefix + app.App + " — " + app.Title
	}
	return prefix + app.App
}

// filterDiscoveredApps 按名称、文件名或完整路径即时过滤发现的程序列表（W02）。
func filterDiscoveredApps(apps []AppWindow, query string) []AppWindow {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return apps
	}
	out := make([]AppWindow, 0, len(apps))
	for _, app := range apps {
		if strings.Contains(strings.ToLower(app.App), q) ||
			strings.Contains(strings.ToLower(app.Title), q) ||
			strings.Contains(strings.ToLower(app.Path), q) {
			out = append(out, app)
		}
	}
	return out
}

// Vim 规则与切入程序时的语言预设独立；不要求用户启用切入自动切换。
func (s *settings) vimSection(c *ui.Context) {
	addVimApp := func() {
		if app, valid := normalizePresetApp(s.newVimApp); valid {
			found := false
			for _, existing := range s.config.VimModeApps {
				found = found || existing == app
			}
			if !found {
				s.config.VimModeApps = append(s.config.VimModeApps, app)
				s.saveConfig()
			}
			s.newVimApp = ""
		} else {
			s.notice = "请输入有效的程序名"
		}
	}
	section(c, "Vim 模式", func() {
		s.settingBlock(c, "features/Vim 程序", func() {
			subContent(c, func() {
				blockHeader(c, "Vim 程序", "在这些程序里按 Esc 自动切回英文状态", false)
				s.appPickerBar(c, &s.vimPickerOpen, &s.vimPickerQuery, &s.newVimApp, func(app string) bool {
					for _, existing := range s.config.VimModeApps {
						if existing == app {
							return true
						}
					}
					return false
				}, nil)
				ui.Row(c).FillWidth().Gap(space3).Wrap().AlignItems(ui.Center).Children(func() {
					settingInput(c, &s.newVimApp).Label("Vim 程序名").Placeholder("输入程序名，例如 code.exe 或 gvim.exe").
						Grow(1).Basis(240).MinWidth(180).MaxWidthPercent(100).Shrink(1).OnSubmit(addVimApp)
					if actionButton(c, "添加程序").Label("添加 Vim 程序").Clicked() {
						addVimApp()
					}
				})
			})
		})
		if len(s.config.VimModeApps) > 0 {
			subContent(c, func() {
				q := strings.ToLower(strings.TrimSpace(s.vimAppsQuery))
				shown := make([]int, 0, len(s.config.VimModeApps))
				for i, app := range s.config.VimModeApps {
					if q == "" || strings.Contains(strings.ToLower(app), q) {
						shown = append(shown, i)
					}
				}
				inlineListSearchBar(c, "搜索 Vim 程序", "搜索已添加的 Vim 程序", &s.vimAppsQuery, len(shown), len(s.config.VimModeApps))
				if len(shown) == 0 {
					row(c, "没有匹配的 Vim 程序", "换个关键词试试，或清空当前筛选", func() {
						if actionButton(c, "清空搜索").Clicked() {
							s.vimAppsQuery = ""
						}
					})
					return
				}
				remove := -1
				ui.List(c, len(shown), func(k int) {
					i := shown[k]
					app := s.config.VimModeApps[i]
					ui.Column(c).FillWidth().Children(func() {
						if k > 0 {
							inlineListDivider(c)
						}
						item := ui.Row(c)
						applyInlineListRowStyle(c, item, space2, subRowMin, false)
						item.Children(func() {
							ui.Column(c).Grow(1).Basis(0).MinWidth(0).Shrink(1).Gap(2).Children(func() {
								listText(c, app).FontWeight(500)
								caption(c, "Esc 切英文")
							})
							onIntent(c, item, func() {
								if miniAction(c, "移除").Label("移除 Vim 程序 " + app).Clicked() {
									remove = i
								}
							})
						})
					})
				}).MaxHeight(subRowMin * 5)
				if remove >= 0 {
					s.config.VimModeApps = append(s.config.VimModeApps[:remove], s.config.VimModeApps[remove+1:]...)
					if s.config.VimModeApps == nil {
						s.config.VimModeApps = []string{}
					}
					s.saveConfig()
				}
			})
		}
	})
	hint(c, "取消组字后，再按一次 Esc 切英文；Esc 仍交给程序；同一程序的所有窗口都生效；终端内其他程序也会受到影响")
}

// normalizePresetApp 让设置端和服务端使用同一种规则键：只保留文件名并忽略大小写。
func normalizePresetApp(name string) (string, bool) {
	name = strings.Trim(strings.TrimSpace(name), "\"")
	if i := strings.LastIndexAny(name, `\\/`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || strings.ContainsAny(name, "<>:\"|?*") || strings.IndexFunc(name, func(r rune) bool { return r < 0x20 }) >= 0 {
		return "", false
	}
	if !strings.HasSuffix(name, ".exe") {
		name += ".exe"
	}
	return name, true
}

func (s *settings) refreshApps() {
	s.background(func() func() {
		response, err := s.backend.Call(op("list_apps"))
		return func() {
			if err != nil {
				s.notice = "扫描程序列表失败：" + err.Error()
				return
			}
			s.apps = response.Apps
			s.notice = fmt.Sprintf("已扫描 %d 个程序（窗口、运行中与开始菜单）", len(s.apps))
		}
	})
}

// appPickerBar 渲染 W02 统一程序选择器：弹窗列表顶部固定搜索框并独立预留滚动条通道，支持按名称、EXE 或路径即时搜索。
func (s *settings) appPickerBar(c *ui.Context, open *bool, query *string, target *string, isConfigured func(string) bool, onPick func()) {
	ui.Row(c).FillWidth().Gap(space3).Wrap().AlignItems(ui.Center).Children(func() {
		options := make([]searchableOption, 0, len(s.apps))
		selectedValue := ""
		display := "从列表挑选程序"
		if normalized, valid := normalizePresetApp(*target); valid {
			selectedValue = normalized
		}
		for _, app := range s.apps {
			configured := isConfigured != nil && isConfigured(app.App)
			var tags []string
			if configured {
				tags = append(tags, "已设置")
			}
			if src := appSourceLabel(app.Source); src != "" {
				tags = append(tags, src)
			}
			detail := ""
			if app.Title != "" && !strings.EqualFold(app.Title, app.App) {
				detail = app.Title
			} else if app.Path != "" {
				detail = app.Path
			}
			opt := searchableOption{
				Value:  app.App,
				Label:  app.App,
				Detail: detail,
				Badge:  strings.Join(tags, " · "),
				Search: app.Path + " " + app.Title,
			}
			options = append(options, opt)
			if selectedValue != "" && selectedValue == app.App {
				display = appOptionLabel(app, configured)
			}
		}
		searchableSelect(
			c,
			"从列表挑选程序",
			display,
			"搜索程序",
			"搜索软件名称、EXE 或路径",
			"还没有扫描到程序，点击右侧刷新程序列表",
			open,
			query,
			options,
			selectedValue,
			360,
			func() {
				if len(s.apps) == 0 {
					s.refreshApps()
				}
			},
			func(value string) {
				*target = value
				if onPick != nil {
					onPick()
				}
			},
		).Width(280).MaxWidthPercent(100).Shrink(1)
		if actionButton(c, "刷新程序列表").Clicked() {
			s.refreshApps()
		}
	})
}

func (s *settings) savePresetRules(rules []AppPreset) {
	if rules == nil {
		rules = []AppPreset{}
	}
	s.config.AppPresetRules = rules
	s.saveConfig()
}

func (s *settings) addPreset() {
	app, ok := normalizePresetApp(s.newPresetApp)
	if !ok {
		s.presetError = "请输入有效的程序名，例如 code.exe；也可以填写程序的完整路径"
		return
	}
	mode := s.newPresetMode
	if mode != "english" && mode != "chinese" {
		mode = "english"
	}
	rules := append([]AppPreset(nil), s.config.AppPresetRules...)
	for i := range rules {
		if normalized, valid := normalizePresetApp(rules[i].App); valid && normalized == app {
			rules[i] = AppPreset{App: app, Mode: mode}
			s.presetError = ""
			s.savePresetRules(rules)
			return
		}
	}
	rules = append(rules, AppPreset{App: app, Mode: mode})
	s.presetError = ""
	s.savePresetRules(rules)
}

func (s *settings) appPresetSection(c *ui.Context) {
	section(c, "指定软件自动切换", func() {
		showSub := s.config.AppPresets || s.showSetting("features/指定软件规则") || s.showSetting("features/指定软件规则列表")
		settingGroup(c, func() {
			if s.settingSwitch(c, "features/指定软件自动切换", false, &s.config.AppPresets) {
				s.saveConfig()
			}
		}, showSub, func() {
			s.settingBlock(c, "features/指定软件规则", func() {
				subContent(c, func() {
					blockHeader(c, "添加软件规则", "其他程序和全局状态不受影响；重启后保留规则", true)
					s.appPickerBar(c, &s.presetPickerOpen, &s.presetPickerQuery, &s.newPresetApp, func(app string) bool {
						for _, rule := range s.config.AppPresetRules {
							if rule.App == app {
								return true
							}
						}
						return false
					}, func() { s.presetError = "" })
					ui.Row(c).Gap(space3).Wrap().AlignItems(ui.Center).Children(func() {
						input := settingInput(c, &s.newPresetApp).Label("指定程序").Placeholder("程序名或完整路径，例如 code.exe").Grow(1).Basis(240).MinWidth(180).MaxWidthPercent(100).Shrink(1).OnSubmit(s.addPreset)
						if input.Changed() && s.presetError != "" {
							s.presetError = ""
						}
						mode := 0
						if s.newPresetMode == "chinese" {
							mode = 1
						}
						if settingSegments(c, &mode, "切换为英文", "切换为中文").Label("切入时").Changed() {
							if mode == 0 {
								s.newPresetMode = "english"
							} else {
								s.newPresetMode = "chinese"
							}
						}
						if primaryAction(c, "添加 / 更新").Clicked() {
							s.addPreset()
						}
					})
					if s.presetError != "" {
						errorText(c, s.presetError)
					}
				})
			})
			s.settingBlock(c, "features/指定软件规则列表", func() {
				subContent(c, func() {
					if len(s.config.AppPresetRules) == 0 {
						caption(c, "还没有指定软件规则")
						return
					}
					q := strings.ToLower(strings.TrimSpace(s.presetAppsQuery))
					shown := make([]int, 0, len(s.config.AppPresetRules))
					for i, rule := range s.config.AppPresetRules {
						modeName := nameOf(presetModes, rule.Mode)
						if q == "" || strings.Contains(strings.ToLower(rule.App), q) || strings.Contains(strings.ToLower(modeName), q) {
							shown = append(shown, i)
						}
					}
					inlineListSearchBar(c, "搜索指定软件规则", "搜索程序名或中英文模式", &s.presetAppsQuery, len(shown), len(s.config.AppPresetRules))
					if len(shown) == 0 {
						row(c, "没有匹配的软件规则", "换个关键词试试，或清空当前筛选", func() {
							if actionButton(c, "清空搜索").Clicked() {
								s.presetAppsQuery = ""
							}
						})
						return
					}
					remove := -1
					change := -1
					changeMode := ""
					ui.List(c, len(shown), func(k int) {
						i := shown[k]
						rule := s.config.AppPresetRules[i]
						mode := rule.Mode
						ui.Column(c).FillWidth().Children(func() {
							if k > 0 {
								inlineListDivider(c)
							}
							item := ui.Row(c)
							applyInlineListRowStyle(c, item, space2, subRowMin, false)
							item.Children(func() {
								ui.Column(c).Grow(1).Basis(0).MinWidth(0).Shrink(1).Gap(space1).Children(func() {
									listText(c, rule.App)
								})
								if choose(c, "模式", presetModes, &mode, 130) {
									change, changeMode = i, mode
								}
								onIntent(c, item, func() {
									if miniAction(c, "删除").Label("删除 " + rule.App).Clicked() {
										remove = i
									}
								})
							})
						})
					}).MaxHeight(subRowMin * 6)
					if change >= 0 {
						rules := append([]AppPreset(nil), s.config.AppPresetRules...)
						rules[change].Mode = changeMode
						s.savePresetRules(rules)
					} else if remove >= 0 {
						rules := append([]AppPreset(nil), s.config.AppPresetRules[:remove]...)
						rules = append(rules, s.config.AppPresetRules[remove+1:]...)
						s.savePresetRules(rules)
					}
				})
			})
		})
	})
}
