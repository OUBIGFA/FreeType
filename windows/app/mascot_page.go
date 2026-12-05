package main

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/oubigfa/freetype/windows/app/mascot"
)

var (
	mascotLayoutChoices = []choice{
		{"65", "65% 紧凑"},
		{"98", "98 键紧凑"},
		{"104", "104 全键盘"},
	}
	mascotSleepChoices = []choice{
		{"1", "1 分钟"},
		{"3", "3 分钟"},
		{"5", "5 分钟"},
		{"10", "10 分钟"},
		{"15", "15 分钟"},
		{"30", "30 分钟"},
		{"0", "永不睡眠"},
	}
	mascotPatternChoices = []choice{
		{"solid", "纯色"},
		{"bicolor", "双色"},
		{"tabby", "虎斑"},
		{"calico", "三花"},
	}
	mascotCaptureChoices = []choice{
		{"green", "绿幕（#00FF00）"},
		{"blue", "蓝幕（#0000FF）"},
		{"magenta", "品红幕（#FF00FF）"},
	}
	mascotLanguageChoices = []choice{
		{"auto", "跟随系统"},
		{"zh-CN", "简体中文"},
		{"zh-TW", "繁體中文"},
		{"en", "English"},
	}
)

func mascotMCPClientChoices() []choice {
	out := make([]choice, 0, len(mascot.MCPClients))
	for _, client := range mascot.MCPClients {
		out = append(out, choice{client.ID, client.Name})
	}
	return out
}

func (s *settings) mascotDir() string {
	if s.mascotDataDir != "" {
		return s.mascotDataDir
	}
	return mascot.DefaultDataDir()
}

func (s *settings) loadMascot() {
	dir := s.mascotDir()
	s.mascotSettings = mascot.LoadSettings(dir)
	s.mascotCats = mascot.LoadCustomCats(dir)
	if s.mascotMCPClient == "" {
		s.mascotMCPClient = mascot.MCPClients[0].ID
	}
	s.mascotLoaded = true
}

func (s *settings) saveMascotSettings(next mascot.Settings) {
	clean := next.Sanitized()
	s.mascotSettings = clean
	if err := mascot.SaveSettings(s.mascotDir(), clean); err != nil {
		s.notice = "保存吉祥物设置失败：" + err.Error()
		return
	}
	if s.onMascotChanged != nil {
		s.onMascotChanged(clean)
	}
}

func (s *settings) activeCustomCatIndex() int {
	for i, cat := range s.mascotCats {
		if cat.ID == s.mascotSettings.Coat {
			return i
		}
	}
	return -1
}

func (s *settings) saveCustomCat(cat mascot.CustomCat, activate bool) {
	saved, err := mascot.UpsertCustomCat(s.mascotDir(), &s.mascotCats, cat)
	if err != nil {
		s.notice = "保存自定义猫失败：" + err.Error()
		return
	}
	if activate {
		next := s.mascotSettings
		next.Coat = saved.ID
		s.saveMascotSettings(next)
	}
}

func (s *settings) mascotPage(c *ui.Context) {
	if !s.mascotLoaded {
		s.loadMascot()
	}
	p := colors(c)

	pageHeader(c, "吉祥物", "独立进程运行，不经过输入法引擎，不影响打字；默认关闭")

	// 基础开关与运行状态
	section(c, "", func() {
		next := s.mascotSettings
		changed := false
		settingGroup(c, func() {
			if s.settingSwitch(c, "mascot/启用吉祥物", false, &next.Enabled) {
				if next.Enabled {
					next.Visible = true
				}
				changed = true
			}
		}, next.Enabled || s.showSetting("mascot/显示吉祥物") || s.showSetting("mascot/窗口位置"), func() {
			ui.Column(c).FillWidth().Children(func() {
				if s.settingSwitch(c, "mascot/显示吉祥物", true, &next.Visible) {
					changed = true
				}
				s.settingSubRow(c, "mascot/窗口位置", func() {
					if ui.Button(c, "回到右下角").Clicked() {
						next.X = nil
						next.Y = nil
						changed = true
						s.notice = "已重置吉祥物位置到右下角"
					}
				})
			})
		})
		if changed {
			s.saveMascotSettings(next)
		}

		if s.mascotStatus.Error != "" {
			insetDivider(c)
			ui.Column(c).FillWidth().Padding(space3, rowInset).Children(func() {
				ui.Column(c).FillWidth().Padding(space3, space4).Radius(controlRadius).Background(p.subtle).Gap(space1).Children(func() {
					ui.Text(c, "运行提示").FontSize(textSize(c, fontCaption)).FontWeight(600).TextColor(c.Theme().Danger)
					ui.Text(c, s.mascotStatus.Error).FontSize(textSize(c, fontCaption)).TextColor(p.muted).LineHeight(1.5).Wrap()
				})
			})
		}
	})

	// 外观与毛色
	section(c, "外观与毛色", func() {
		next := s.mascotSettings
		changed := false
		activeCustomIdx := s.activeCustomCatIndex()
		showEditor := activeCustomIdx >= 0 || s.showSetting("mascot/我的猫编辑")

		settingGroup(c, func() {
			s.settingBlock(c, "mascot/毛色选择", func() {
				ui.Column(c).FillWidth().Padding(space4, rowInset).Gap(space3).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(space3).Wrap().Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(space1).Children(func() {
							ui.Text(c, setting("mascot/毛色选择").Title).FontWeight(500).SingleLine()
							ui.Text(c, setting("mascot/毛色选择").Description).FontSize(textSize(c, fontCaption)).TextColor(p.muted).LineHeight(1.5).Wrap()
						})
						if ui.Button(c, "新建我的猫").Clicked() {
							cat := mascot.DefaultCustomCat()
							cat.Name = fmt.Sprintf("我的猫 %d", len(s.mascotCats)+1)
							s.saveCustomCat(cat, true)
							next = s.mascotSettings
							activeCustomIdx = s.activeCustomCatIndex()
							showEditor = activeCustomIdx >= 0
						}
					})
					ui.Row(c).FillWidth().Wrap().GapX(space2).GapY(space2).AlignItems(ui.Center).Children(func() {
						for _, coat := range mascot.BuiltinCoats {
							if mascotCoatChip(c, coat.ID, coat.Name, coat.Fur, coat.Second, next.Coat == coat.ID) {
								next.Coat = coat.ID
								changed = true
							}
						}
						for _, cat := range s.mascotCats {
							second := cat.Patch
							if cat.Pattern == "solid" {
								second = cat.Fur
							} else if cat.Pattern == "calico" {
								second = cat.Accent
							}
							if mascotCoatChip(c, cat.ID, cat.Name, cat.Fur, second, next.Coat == cat.ID) {
								next.Coat = cat.ID
								changed = true
							}
						}
					})
				})
			})
		}, showEditor, func() {
			s.mascotCustomCatEditor(c, activeCustomIdx)
		})

		s.settingRow(c, "mascot/导入毛色码", func() {
			ui.Row(c).Gap(space2).AlignItems(ui.Center).Wrap().Children(func() {
				ui.TextInput(c, &s.mascotCoatCodeDraft).Placeholder("粘贴毛色码 JSON").Label("毛色码").Width(240)
				if ui.Button(c, "导入").Disabled(strings.TrimSpace(s.mascotCoatCodeDraft) == "").Clicked() {
					cat, err := mascot.ParseCoatCode(s.mascotCoatCodeDraft)
					if err != nil {
						s.notice = err.Error()
					} else {
						s.mascotCoatCodeDraft = ""
						s.saveCustomCat(cat, true)
						next = s.mascotSettings
						s.notice = "已导入并切换到「" + cat.Name + "」"
					}
				}
			})
		})

		s.settingRow(c, "mascot/大小", func() {
			pct := math.Round(next.Scale * 100)
			ui.Row(c).Gap(space3).AlignItems(ui.Center).Children(func() {
				if ui.Slider(c, &pct, 10, 150).Label("大小").Width(160).Changed() {
					next.Scale = math.Round(pct) / 100
					changed = true
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(next.Scale*100)))).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum").MinWidth(44).SingleLine()
			})
		})

		s.settingRow(c, "mascot/透明度", func() {
			pct := math.Round(next.Opacity * 100)
			ui.Row(c).Gap(space3).AlignItems(ui.Center).Children(func() {
				if ui.Slider(c, &pct, 10, 100).Label("透明度").Width(160).Changed() {
					next.Opacity = math.Round(pct) / 100
					changed = true
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(next.Opacity*100)))).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum").MinWidth(44).SingleLine()
			})
		})

		s.settingRow(c, "mascot/键盘布局", func() {
			if choose(c, "键盘布局", mascotLayoutChoices, &next.KeyboardLayout, 180) {
				changed = true
			}
		})

		if changed {
			s.saveMascotSettings(next)
		}
	})

	// 互动与行为
	section(c, "互动与行为", func() {
		next := s.mascotSettings
		changed := false
		changed = s.settingSwitch(c, "mascot/显示按键字母", false, &next.ShowKeyLabels) || changed
		changed = s.settingSwitch(c, "mascot/隐私模式", false, &next.PrivacyMode) || changed
		changed = s.settingSwitch(c, "mascot/鼠标在左手边", false, &next.LeftMouse) || changed
		changed = s.settingSwitch(c, "mascot/闲置自由动作", false, &next.IdleActions) || changed
		s.settingRow(c, "mascot/睡眠时间", func() {
			sleepStr := strconv.Itoa(next.SleepMinutes)
			if choose(c, "睡眠时间", mascotSleepChoices, &sleepStr, 140) {
				if v, err := strconv.Atoi(sleepStr); err == nil {
					next.SleepMinutes = v
					changed = true
				}
			}
		})
		changed = s.settingSwitch(c, "mascot/按住呼噜声", false, &next.PurrPet) || changed
		changed = s.settingSwitch(c, "mascot/自动睡眠呼噜声", false, &next.PurrSleep) || changed
		if changed {
			s.saveMascotSettings(next)
		}
	})

	// 窗口与直播
	section(c, "窗口与直播", func() {
		next := s.mascotSettings
		changed := false
		changed = s.settingSwitch(c, "mascot/始终置顶", false, &next.AlwaysOnTop) || changed
		changed = s.settingSwitch(c, "mascot/锁定鼠标穿透", false, &next.ClickThroughLocked) || changed
		settingGroup(c, func() {
			changed = s.settingSwitch(c, "mascot/直播绿幕", false, &next.StreamGreenScreen) || changed
		}, next.StreamGreenScreen || s.showSetting("mascot/抠像背景"), func() {
			s.settingSubRow(c, "mascot/抠像背景", func() {
				if choose(c, "抠像背景", mascotCaptureChoices, &next.CaptureBackground, 200) {
					changed = true
				}
			})
		})
		changed = s.settingSwitch(c, "mascot/默认以管理员身份运行", false, &next.RunAsAdmin) || changed
		if !s.mascotStatus.Elevated {
			s.settingRow(c, "mascot/以管理员身份重启", func() {
				if ui.Button(c, "以管理员身份重启").Disabled(!next.Enabled || s.onMascotRestartAdmin == nil).Clicked() {
					s.background(func() func() {
						err := s.onMascotRestartAdmin()
						return func() {
							if err != nil {
								s.notice = err.Error()
							} else {
								s.notice = "已请求以管理员身份重启吉祥物"
							}
						}
					})
				}
			})
		}
		if changed {
			s.saveMascotSettings(next)
		}
	})

	// 定时语音提醒
	section(c, "定时语音提醒", func() {
		next := s.mascotSettings
		changed := false
		settingGroup(c, func() {
			changed = s.settingSwitch(c, "mascot/定时语音提醒", false, &next.ReminderEnabled) || changed
		}, next.ReminderEnabled ||
			s.showSetting("mascot/文字提醒") ||
			s.showSetting("mascot/提醒间隔") ||
			s.showSetting("mascot/提醒内容") ||
			s.showSetting("mascot/提醒语音语言"), func() {
			ui.Column(c).FillWidth().Children(func() {
				changed = s.settingSwitch(c, "mascot/文字提醒", true, &next.ReminderTextEnabled) || changed
				s.settingSubRow(c, "mascot/提醒间隔", func() {
					interval := float64(next.ReminderIntervalMinutes)
					if ui.NumberInput(c, &interval, mascot.MinReminderMinutes, mascot.MaxReminderMinutes, 1).Label("提醒间隔").Width(120).Changed() {
						next.ReminderIntervalMinutes = int(math.Round(interval))
						changed = true
					}
				})
				s.settingSubRow(c, "mascot/提醒内容", func() {
					if ui.TextInput(c, &next.ReminderText).Placeholder("例如：起来喝口水、活动一下").Label("提醒内容").Width(280).Changed() {
						changed = true
					}
				})
				s.settingSubRow(c, "mascot/提醒语音语言", func() {
					if choose(c, "提醒语音语言", mascotLanguageChoices, &next.Language, 160) {
						changed = true
					}
				})
			})
		})
		if changed {
			s.saveMascotSettings(next)
		}
	})

	// AI 助手接入（MCP）
	section(c, "AI 助手接入（MCP）", func() {
		next := s.mascotSettings
		changed := false
		settingGroup(c, func() {
			changed = s.settingSwitch(c, "mascot/允许 AI 接入", false, &next.MCPEnabled) || changed
		}, next.MCPEnabled || s.showSetting("mascot/MCP 客户端"), func() {
			s.settingBlock(c, "mascot/MCP 客户端", func() {
				subContent(c, func() {
					client := mascot.MCPClientByID(s.mascotMCPClient)
					exePath := s.mascotExePath()
					ui.Column(c).FillWidth().Gap(space3).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(space3).Wrap().Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(space1).Children(func() {
								ui.Text(c, setting("mascot/MCP 客户端").Title).SingleLine()
								ui.Text(c, "配置文件位置："+client.Location).FontSize(textSize(c, fontCaption)).TextColor(p.muted).LineHeight(1.5).Wrap()
							})
							ui.Row(c).Gap(space2).AlignItems(ui.Center).Wrap().Children(func() {
								choose(c, "MCP 客户端", mascotMCPClientChoices(), &s.mascotMCPClient, 200)
								if ui.Button(c, "复制配置").Clicked() {
									snippet := mascot.MCPSnippet(s.mascotMCPClient, exePath)
									if s.copyText != nil {
										if err := s.copyText(snippet); err != nil {
											s.notice = "复制失败：" + err.Error()
										} else {
											s.notice = "已复制 " + client.Name + " 的 MCP 配置"
										}
									} else {
										s.notice = "已生成 " + client.Name + " 的 MCP 配置"
									}
								}
							})
						})
						ui.Text(c, "命令："+exePath+" --mascot-mcp；支持 get_cat_schema、list_cats、upsert_cat、switch_cat、delete_cat，修改约 1 秒内热更新").FontSize(textSize(c, fontCaption)).TextColor(p.muted).LineHeight(1.5).Wrap()
					})
				})
			})
		})
		if changed {
			s.saveMascotSettings(next)
		}
	})

	hint(c, "基于开源项目 7wdn/7paws（MIT）与 Three.js（MIT）；右键小猫可随时打开本页")
}

func (s *settings) mascotCustomCatEditor(c *ui.Context, idx int) {
	p := colors(c)
	s.settingBlock(c, "mascot/我的猫编辑", func() {
		subContent(c, func() {
			if idx < 0 || idx >= len(s.mascotCats) {
				ui.Text(c, "先点击上方「新建我的猫」或选中一只自定义猫后，即可编辑名称、花纹、异瞳色槽和斑纹").FontSize(textSize(c, fontCaption)).TextColor(p.muted).LineHeight(1.5).Wrap()
				return
			}
			cat := s.mascotCats[idx]
			catChanged := false

			ui.Column(c).FillWidth().Gap(space4).Children(func() {
				// 名称与花纹
				ui.Row(c).FillWidth().Wrap().GapX(space4).GapY(space3).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Gap(space2).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "名称").FontSize(textSize(c, fontCaption)).TextColor(p.muted).SingleLine()
						if ui.TextInput(c, &cat.Name).Placeholder("我的猫").Label("自定义猫名称").Width(160).Changed() {
							catChanged = true
						}
					})
					ui.Row(c).Gap(space2).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "花纹").FontSize(textSize(c, fontCaption)).TextColor(p.muted).SingleLine()
						if choose(c, "自定义猫花纹", mascotPatternChoices, &cat.Pattern, 120) {
							catChanged = true
						}
					})
				})

				// 5 个色槽（含异瞳 eye2）
				type catColorSlot struct {
					label, fallback string
					field           *string
				}
				slots := []catColorSlot{
					{"主毛色", "#151515", &cat.Fur},
					{"斑块色", "#f8f6ef", &cat.Patch},
					{"点缀色", "#e9973f", &cat.Accent},
					{"左眼", "#e2b93b", &cat.Eye},
					{"右眼（异瞳）", cat.Eye, &cat.Eye2},
				}
				ui.Row(c).FillWidth().Wrap().GapX(space6).GapY(space3).Children(func() {
					for _, slot := range slots {
						col := parseSkinColor(*slot.field, slot.fallback)
						ui.Row(c).Key("mascot-slot-" + slot.label).AlignItems(ui.Center).Gap(space3).MinWidth(max(176, textSize(c, 176))).MaxWidthPercent(100).Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(0).Children(func() {
								ui.Text(c, slot.label).SingleLine()
								ui.Text(c, strings.ToUpper(formatHexRGB(col))).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum").SingleLine()
							})
							if ui.ColorWell(c, &col).Label(slot.label).Changed() {
								col.A = 255
								*slot.field = formatHexRGB(col)
								catChanged = true
							}
						})
					}
				})

				// 照片取色、斑纹管理、毛色码复制与删除
				ui.Row(c).FillWidth().Wrap().GapX(space2).GapY(space2).AlignItems(ui.Center).Children(func() {
					if ui.Button(c, "从照片取色").Disabled(s.openMascotPhoto == nil).Clicked() {
						path, err := s.openMascotPhoto()
						if err != nil {
							s.notice = "打开照片失败：" + err.Error()
						} else if path != "" {
							palette, err := mascot.ExtractColorsFromPhoto(path)
							if err != nil {
								s.notice = err.Error()
							} else {
								cat.Fur = palette.Fur
								cat.Patch = palette.Patch
								cat.Accent = palette.Accent
								cat.Pattern = palette.Pattern
								catChanged = true
								s.notice = "已从本地照片提取毛色与花纹"
							}
						}
					}
					if ui.Button(c, "复制毛色码").Clicked() {
						code := mascot.ExportCoatCode(cat)
						if s.copyText != nil {
							if err := s.copyText(code); err != nil {
								s.notice = "复制毛色码失败：" + err.Error()
							} else {
								s.notice = "已复制「" + cat.Name + "」的毛色码"
							}
						} else {
							s.notice = "已生成毛色码"
						}
					}
					if len(cat.Spots) > 0 {
						if ui.Button(c, fmt.Sprintf("清空斑纹（%d）", len(cat.Spots))).Clicked() {
							cat.Spots = []mascot.CatSpot{}
							catChanged = true
						}
					}
					if ui.Button(c, "删除这只猫").Clicked() {
						s.confirmMascotDelete = true
					}
				})
				ui.Text(c, fmt.Sprintf("斑纹：%d / %d 处（可由 AI 通过 MCP 按照片精细摆放）；照片取色仅在本机处理，不上传", len(cat.Spots), mascot.MaxSpots)).
					FontSize(textSize(c, fontCaption)).TextColor(p.muted).LineHeight(1.5).Wrap()
			})

			if catChanged {
				s.saveCustomCat(cat, true)
			}
		})
	})
}

func (s *settings) mascotDeleteDialog(c *ui.Context) {
	idx := s.activeCustomCatIndex()
	if idx < 0 {
		s.confirmMascotDelete = false
		return
	}
	cat := s.mascotCats[idx]
	if confirmDialog(c, &s.confirmMascotDelete, "删除自定义猫", "确定删除「"+cat.Name+"」吗；删除后将切回默认奶牛猫", "取消", "删除") == 1 {
		if _, err := mascot.DeleteCustomCat(s.mascotDir(), &s.mascotCats, cat.ID); err != nil {
			s.notice = "删除失败：" + err.Error()
			return
		}
		next := s.mascotSettings
		if next.Coat == cat.ID {
			next.Coat = "tuxedo"
		}
		s.saveMascotSettings(next)
		s.notice = "已删除「" + cat.Name + "」"
	}
}

func (s *settings) mascotExePath() string {
	if s.mascotCommandPath != "" {
		return s.mascotCommandPath
	}
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		return "FreeType.exe"
	}
	return exe
}

func mascotCoatChip(c *ui.Context, id, name, furHex, secondHex string, active bool) bool {
	p := colors(c)
	fur := parseSkinColor(furHex, "#161616")
	second := parseSkinColor(secondHex, furHex)
	chip := ui.ButtonBase(c).Key("mascot-coat-"+id).MinHeight(max(space8, textSize(c, space8))).Padding(space1, space3).Gap(space2).
		Radius(controlRadius).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("毛色：" + name)
	chipBorder := p.border
	if active {
		chipBorder = c.Theme().Focus
		if c.Preferences().HighContrast {
			chipBorder = p.border
		}
		chip.Background(p.chosen).Border(1, chipBorder)
	} else {
		if chip.Hovered() {
			chip.Background(p.cardHover)
		} else {
			chip.Background(p.card)
		}
		chip.Border(1, chipBorder)
	}
	chip.Children(func() {
		ui.Row(c).Width(20).Height(14).Padding(2, 2).Gap(1).Radius(4).AlignItems(ui.Center).
			Background(fur).Border(1, p.border).Children(func() {
			ui.Row(c).Width(7).Height(8).Radius(2).Background(fur)
			ui.Row(c).Width(7).Height(8).Radius(2).Background(second)
		})
		label := ui.Text(c, name).FontSize(textSize(c, fontCaption)).SingleLine()
		if active {
			label.FontWeight(600)
		}
	})
	return chip.Clicked()
}
