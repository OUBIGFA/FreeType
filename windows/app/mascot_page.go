package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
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

func mascotAppearanceChoices() []choice {
	result := make([]choice, 0, len(mascot.Appearances))
	for _, appearance := range mascot.Appearances {
		if !appearance.Hidden {
			result = append(result, choice{appearance.ID, appearance.Name})
		}
	}
	return result
}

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
	if s.syncDir != "" {
		return filepath.Join(s.syncDir, "mascot")
	}
	return mascot.DefaultDataDir()
}

func (s *settings) loadMascot() {
	dir := s.mascotDir()
	s.mascotSettings = mascot.LoadSettings(dir)
	s.mascotSavedSettings = s.mascotSettings
	s.mascotCats = mascot.LoadCustomCats(dir)
	if s.mascotMCPClient == "" {
		s.mascotMCPClient = mascot.MCPClients[0].ID
	}
	s.mascotLoaded = true
}

func (s *settings) saveMascotSettings(next mascot.Settings) {
	clean, err := mascot.SaveSettingsChanges(s.mascotDir(), s.mascotSavedSettings, next.Sanitized())
	if err != nil {
		s.notice = "保存宠物设置失败：" + err.Error()
		return
	}
	s.mascotSettings = clean
	s.mascotSavedSettings = clean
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

func (s *settings) resetMascotPosition(follow bool) {
	previous := s.mascotSettings
	updated, err := mascot.UpdateSettings(s.mascotDir(), func(next *mascot.Settings) {
		if follow {
			defaults := mascot.DefaultSettings()
			next.FollowCorner, next.FollowDistance = defaults.FollowCorner, defaults.FollowDistance
			next.FollowOffsetX, next.FollowOffsetY = 0, 0
		} else {
			next.X, next.Y = nil, nil
		}
	})
	if err != nil {
		s.notice = "保存宠物位置失败：" + err.Error()
		return
	}
	s.mascotSettings, s.mascotSavedSettings = updated, updated
	if s.onMascotChanged != nil {
		s.onMascotChanged(updated)
	}
	label := "已重置宠物位置到右下角"
	if follow {
		label = "已重置跟随位置"
	}
	s.setUndo(label, func() {
		restored, undoErr := mascot.UpdateSettings(s.mascotDir(), func(next *mascot.Settings) {
			if follow {
				next.FollowCorner, next.FollowDistance = previous.FollowCorner, previous.FollowDistance
				next.FollowOffsetX, next.FollowOffsetY = previous.FollowOffsetX, previous.FollowOffsetY
			} else {
				next.X, next.Y = previous.X, previous.Y
			}
		})
		if undoErr != nil {
			s.notice = "恢复宠物位置失败：" + undoErr.Error()
			return
		}
		s.mascotSettings, s.mascotSavedSettings = restored, restored
		if s.onMascotChanged != nil {
			s.onMascotChanged(restored)
		}
		s.notice = "已恢复原宠物位置"
	})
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

	pageHeader(c, s.mascotText("宠物"), "")
	s.mascotPreviewPanel(c)

	// 基础开关与运行状态：总开关放在首行，形象与显示模式随后；从属设置用子项缩进表达。
	section(c, "", func() {
		next := s.mascotSettings
		changed := false
		settingGroup(c, func() {
			if s.settingSwitch(c, "mascot/启用宠物", false, &next.Enabled) {
				if next.Enabled {
					next.Visible = true
				}
				changed = true
			}
		}, next.Enabled || s.showSetting("mascot/显示宠物") || s.showSetting("mascot/窗口位置") || s.showSetting("mascot/跟随 FreeType 启动"), func() {
			changed = s.settingSwitch(c, "mascot/跟随 FreeType 启动", true, &next.Autostart) || changed
			changed = s.settingSwitch(c, "mascot/显示宠物", true, &next.Visible) || changed
			s.settingSubRow(c, "mascot/窗口位置", func() {
				if ui.Button(c, s.mascotText("回到右下角")).Clicked() {
					s.resetMascotPosition(false)
					next = s.mascotSettings
				}
			})
		})
		s.settingRow(c, "mascot/形象", func() {
			appearances := s.mascotChoices(mascotAppearanceChoices())
			selected := ""
			for _, appearance := range appearances {
				if appearance.ID == next.Appearance {
					selected = appearance.Name
				}
			}
			if ui.Select(c, &selected, names(appearances)).Label(s.mascotText("形象")).Placeholder(s.mascotText("选择形象")).Width(180).MaxWidthPercent(100).Shrink(1).Changed() {
				next.Appearance = idOf(appearances, selected)
				changed = true
			}
		})
		residentRightClick := next.DisplayMode != "candidate" || s.showSetting("mascot/常驻右键操作")
		following := next.DisplayMode != "resident" || s.showSetting("mascot/候选窗方位") || s.showSetting("mascot/初始距离") || s.showSetting("mascot/跟随位置") || s.showSetting("mascot/消失后等待")
		settingGroup(c, func() {
			s.settingRow(c, "mascot/显示模式", func() {
				if choose(c, s.mascotText("显示模式"), s.mascotChoices([]choice{{"resident", "常驻桌面"}, {"candidate", "随候选窗出现"}, {"both", "随候选窗出现＋常驻"}}), &next.DisplayMode, 240) {
					changed = true
				}
			})
		}, residentRightClick || following, func() {
			if residentRightClick {
				s.settingSubRow(c, "mascot/常驻右键操作", func() {
					action := 0
					switch next.RightClickAction {
					case mascot.RightClickHide:
						action = 1
					case mascot.RightClickMenu:
						action = 2
					}
					if ui.Segmented(c, &action, s.mascotText("打开设置"), s.mascotText("直接隐藏"), s.mascotText("弹出菜单")).Label(s.mascotText("常驻右键操作")).Changed() {
						next.RightClickAction = [...]string{mascot.RightClickSettings, mascot.RightClickHide, mascot.RightClickMenu}[action]
						changed = true
					}
				})
			}
			if following {
				s.settingSubRow(c, "mascot/候选窗方位", func() {
					if choose(c, s.mascotText("候选窗方位"), s.mascotChoices([]choice{{"tail", "候选窗尾部"}, {"top-left", "左上角"}, {"top-right", "右上角"}, {"bottom-left", "左下角"}, {"bottom-right", "右下角"}}), &next.FollowCorner, 160) {
						next.FollowOffsetX, next.FollowOffsetY = 0, 0
						changed = true
					}
				})
				s.settingSubRow(c, "mascot/初始距离", func() {
					gap := float64(next.FollowDistance)
					if ui.NumberInput(c, &gap, 0, 240, 1).Label(s.mascotText("初始距离")).Width(120).Changed() {
						next.FollowDistance = int(gap)
						changed = true
					}
				})
				s.settingSubRow(c, "mascot/跟随位置", func() {
					if ui.Button(c, s.mascotText("重置跟随位置")).Clicked() {
						s.resetMascotPosition(true)
						next = s.mascotSettings
					}
				})
				s.settingSubRow(c, "mascot/消失后等待", func() {
					delay := float64(next.FollowDelayMS) / 1000
					if ui.NumberInput(c, &delay, 0, 60, 0.1).Label(s.mascotText("消失后等待（秒）")).Width(120).Changed() {
						next.FollowDelayMS = int(math.Round(delay * 1000))
						changed = true
					}
				})
			}
		})
		if changed {
			s.saveMascotSettings(next)
		}

		if s.mascotStatus.Error != "" {
			// 运行故障用一块浅底色标出（docs/UI-DESIGN.md「状态与故障提示」），不再套框。
			ui.Column(c).FillWidth().Padding(space4, 0).Children(func() {
				ui.Column(c).FillWidth().Padding(space3, space4).Radius(controlRadius).Background(p.subtle).Gap(space1).Children(func() {
					ui.Text(c, s.mascotText("运行提示")).FontSize(textSize(c, fontCaption)).FontWeight(600).TextColor(c.Theme().Danger)
					caption(c, s.mascotStatus.Error)
				})
			})
		}
	})

	// 外观与毛色
	section(c, s.mascotText("外观与毛色"), func() {
		next := s.mascotSettings
		changed := false
		adjusting := false
		activeCustomIdx := s.activeCustomCatIndex()
		showEditor := activeCustomIdx >= 0 || s.showSetting("mascot/我的猫编辑")

		if next.Appearance == "7paws" {
			settingGroup(c, func() {
				s.settingBlock(c, "mascot/毛色选择", func() {
					// 面板已留出 rowInset，这里只加行距，避免标题比其他设置名多缩进一层。
					ui.Column(c).FillWidth().Padding(rowPadding, 0).Gap(space3).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(space4).Wrap().Children(func() {
							item := s.settingItem("mascot/毛色选择")
							texts(c, item.Title, item.Description)
							if ui.Button(c, s.mascotText("新建我的猫")).Clicked() {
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
								if mascotCoatChip(c, coat.ID, s.mascotText(coat.Name), coat.Fur, coat.Second, next.Coat == coat.ID) {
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
				importCoatCode := func() {
					if strings.TrimSpace(s.mascotCoatCodeDraft) == "" {
						return
					}
					cat, err := mascot.ParseCoatCode(s.mascotCoatCodeDraft)
					if err != nil {
						s.notice = err.Error()
						return
					}
					s.mascotCoatCodeDraft = ""
					s.saveCustomCat(cat, true)
					next = s.mascotSettings
					s.notice = "已导入并切换到「" + cat.Name + "」"
				}
				ui.Row(c).Gap(space2).AlignItems(ui.Center).Wrap().Children(func() {
					ui.TextInput(c, &s.mascotCoatCodeDraft).Placeholder(s.mascotText("粘贴毛色码 JSON")).Label("毛色码").Width(240).OnSubmit(importCoatCode)
					if ui.Button(c, s.mascotText("导入")).Disabled(strings.TrimSpace(s.mascotCoatCodeDraft) == "").Clicked() {
						importCoatCode()
					}
				})
			})

		}
		s.settingRow(c, "mascot/白边粗细", func() {
			ui.Row(c).Gap(space3).AlignItems(ui.Center).Children(func() {
				width := next.OutlineWidth
				slider := ui.Slider(c, &width, 0, 6).Label("白边粗细").Width(160)
				adjusting = adjusting || slider.Pressed()
				if slider.Changed() {
					next.OutlineWidth = math.Round(width*10) / 10
					changed = true
				}
				ui.Text(c, fmt.Sprintf("%.1f px", next.OutlineWidth)).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum").MinWidth(44).SingleLine()
			})
		})
		s.settingRow(c, "mascot/大小", func() {
			pct := math.Round(next.Scale * 100)
			ui.Row(c).Gap(space3).AlignItems(ui.Center).Children(func() {
				slider := ui.Slider(c, &pct, 10, 150).Label("大小").Width(160)
				adjusting = adjusting || slider.Pressed()
				if slider.Changed() {
					next.Scale = math.Round(pct) / 100
					changed = true
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(next.Scale*100)))).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum").MinWidth(44).SingleLine()
			})
		})

		s.settingRow(c, "mascot/透明度", func() {
			pct := math.Round(next.Opacity * 100)
			ui.Row(c).Gap(space3).AlignItems(ui.Center).Children(func() {
				slider := ui.Slider(c, &pct, 10, 100).Label("透明度").Width(160)
				adjusting = adjusting || slider.Pressed()
				if slider.Changed() {
					next.Opacity = math.Round(pct) / 100
					changed = true
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(next.Opacity*100)))).FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum").MinWidth(44).SingleLine()
			})
		})

		if next.Appearance == "7paws" {
			s.settingRow(c, "mascot/键盘布局", func() {
				if choose(c, s.mascotText("键盘布局"), s.mascotChoices(mascotLayoutChoices), &next.KeyboardLayout, 180) {
					changed = true
				}
			})
		}

		if adjusting {
			s.mascotSettings = next
		} else if changed || !reflect.DeepEqual(next, s.mascotSavedSettings) {
			s.saveMascotSettings(next)
		}
	})

	// 互动与行为
	if s.mascotSettings.Appearance == "7paws" {
		section(c, s.mascotText("互动与行为"), func() {
			next := s.mascotSettings
			changed := false
			changed = s.settingSwitch(c, "mascot/显示按键字母", false, &next.ShowKeyLabels) || changed
			changed = s.settingSwitch(c, "mascot/隐私模式", false, &next.PrivacyMode) || changed
			changed = s.settingSwitch(c, "mascot/鼠标在左手边", false, &next.LeftMouse) || changed
			changed = s.settingSwitch(c, "mascot/闲置自由动作", false, &next.IdleActions) || changed
			s.settingRow(c, "mascot/睡眠时间", func() {
				sleepStr := strconv.Itoa(next.SleepMinutes)
				if choose(c, s.mascotText("睡眠时间"), s.mascotChoices(mascotSleepChoices), &sleepStr, 140) {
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
	}

	// 窗口与直播
	section(c, s.mascotText("窗口与直播"), func() {
		next := s.mascotSettings
		changed := false
		changed = s.settingSwitch(c, "mascot/始终置顶", false, &next.AlwaysOnTop) || changed
		changed = s.settingSwitch(c, "mascot/锁定鼠标穿透", false, &next.ClickThroughLocked) || changed
		settingGroup(c, func() {
			changed = s.settingSwitch(c, "mascot/直播绿幕", false, &next.StreamGreenScreen) || changed
		}, next.StreamGreenScreen || s.showSetting("mascot/抠像背景"), func() {
			s.settingSubRow(c, "mascot/抠像背景", func() {
				if choose(c, s.mascotText("抠像背景"), s.mascotChoices(mascotCaptureChoices), &next.CaptureBackground, 200) {
					changed = true
				}
			})
		})
		changed = s.settingSwitch(c, "mascot/默认以管理员身份运行", false, &next.RunAsAdmin) || changed
		if !s.mascotStatus.Elevated {
			s.settingRow(c, "mascot/以管理员身份重启", func() {
				if ui.Button(c, s.mascotText("以管理员身份重启")).Disabled(!next.Enabled || s.onMascotRestartAdmin == nil).Clicked() {
					s.background(func() func() {
						err := s.onMascotRestartAdmin()
						return func() {
							if err != nil {
								s.notice = err.Error()
							} else {
								s.notice = "已请求以管理员身份重启宠物"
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
	section(c, s.mascotText("定时语音提醒"), func() {
		next := s.mascotSettings
		changed := false
		settingGroup(c, func() {
			changed = s.settingSwitch(c, "mascot/定时语音提醒", false, &next.ReminderEnabled) || changed
		}, next.ReminderEnabled ||
			s.showSetting("mascot/文字提醒") ||
			s.showSetting("mascot/提醒间隔") ||
			s.showSetting("mascot/提醒内容"), func() {
			changed = s.settingSwitch(c, "mascot/文字提醒", true, &next.ReminderTextEnabled) || changed
			s.settingSubRow(c, "mascot/提醒间隔", func() {
				interval := float64(next.ReminderIntervalMinutes)
				if ui.NumberInput(c, &interval, mascot.MinReminderMinutes, mascot.MaxReminderMinutes, 1).Label("提醒间隔").Width(120).Changed() {
					next.ReminderIntervalMinutes = int(math.Round(interval))
					changed = true
				}
			})
			s.settingSubRow(c, "mascot/提醒内容", func() {
				if ui.TextInput(c, &next.ReminderText).Placeholder(s.mascotText("例如：起来喝口水、活动一下")).Label("提醒内容").Width(280).Changed() {
					changed = true
				}
			})
		})
		if changed {
			s.saveMascotSettings(next)
		}
	})

	// AI 助手接入（MCP）
	if s.mascotSettings.Appearance == "7paws" {
		section(c, s.mascotText("AI 助手接入（MCP）"), func() {
			next := s.mascotSettings
			changed := false
			settingGroup(c, func() {
				changed = s.settingSwitch(c, "mascot/允许 AI 接入", false, &next.MCPEnabled) || changed
			}, next.MCPEnabled || s.showSetting("mascot/MCP 客户端"), func() {
				s.settingBlock(c, "mascot/MCP 客户端", func() {
					// 与其他子项共用 subRow：左侧名称和配置文件位置，右侧客户端与复制按钮。
					client := mascot.MCPClientByID(s.mascotMCPClient)
					subRow(c, s.settingItem("mascot/MCP 客户端").Title, s.mascotText("配置文件位置：")+client.Location, func() {
						choose(c, "MCP 客户端", mascotMCPClientChoices(), &s.mascotMCPClient, 200)
						if ui.Button(c, s.mascotText("复制配置")).Clicked() {
							snippet := mascot.MCPSnippet(s.mascotMCPClient, s.mascotExePath())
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
			})
			if changed {
				s.saveMascotSettings(next)
			}
		})
	}

	section(c, "", func() {
		next := s.mascotSettings
		s.settingRow(c, "mascot/语言", func() {
			if choose(c, s.mascotText("语言"), s.mascotChoices(mascotLanguageChoices), &next.Language, 180) {
				s.saveMascotSettings(next)
			}
		})
		s.settingRow(c, "general/显示托盘图标", func() {
			if ui.Button(c, s.mascotText("打开常规设置")).Clicked() {
				s.locateSetting(setting("general/显示托盘图标"))
			}
		})
		s.settingRow(c, "about/检查更新", func() {
			if ui.Button(c, s.mascotText("打开软件更新")).Clicked() {
				s.locateSetting(setting("about/检查更新"))
			}
		})
		row(c, "7paws v0.6.0 · MIT", "", func() {
			if ui.Button(c, s.mascotText("打开项目主页")).Clicked() && s.openURL != nil {
				_ = s.openURL("https://github.com/7wdn/7paws")
			}
		})
	})
}

func (s *settings) mascotCustomCatEditor(c *ui.Context, idx int) {
	p := colors(c)
	s.settingBlock(c, "mascot/我的猫编辑", func() {
		subContent(c, func() {
			if idx < 0 || idx >= len(s.mascotCats) {
				caption(c, "先点击上方「新建我的猫」或选中一只自定义猫后，即可编辑名称、花纹、异瞳色槽和斑纹")
				return
			}
			cat := s.mascotCats[idx]
			catChanged := false

			ui.Column(c).FillWidth().Gap(space4).Children(func() {
				// 名称与花纹
				ui.Row(c).FillWidth().Wrap().GapX(space4).GapY(space3).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Gap(space2).AlignItems(ui.Center).Children(func() {
						ui.Text(c, s.mascotText("名称")).FontSize(textSize(c, fontCaption)).TextColor(p.muted).SingleLine()
						if ui.TextInput(c, &cat.Name).Placeholder("我的猫").Label("自定义猫名称").Width(160).Changed() {
							catChanged = true
						}
					})
					ui.Row(c).Gap(space2).AlignItems(ui.Center).Children(func() {
						ui.Text(c, s.mascotText("花纹")).FontSize(textSize(c, fontCaption)).TextColor(p.muted).SingleLine()
						if choose(c, "自定义猫花纹", s.mascotChoices(mascotPatternChoices), &cat.Pattern, 120) {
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
								ui.Text(c, s.mascotText(slot.label)).SingleLine()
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
					if ui.Button(c, s.mascotText("从照片取色")).Disabled(s.openMascotPhoto == nil).Clicked() {
						path, err := s.openMascotPhoto()
						if err != nil {
							s.notice = "打开照片失败：" + err.Error()
						} else if path != "" {
							id := cat.ID
							s.background(func() func() {
								palette, err := mascot.ExtractColorsFromPhoto(path)
								return func() {
									if err != nil {
										s.notice = err.Error()
										return
									}
									for _, current := range s.mascotCats {
										if current.ID == id {
											current.Fur, current.Patch, current.Accent, current.Pattern = palette.Fur, palette.Patch, palette.Accent, palette.Pattern
											s.saveCustomCat(current, false)
											break
										}
									}
								}
							})
						}
					}
					if ui.Button(c, s.mascotText("复制毛色码")).Clicked() {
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
						if ui.Button(c, fmt.Sprintf(s.mascotText("清空斑纹（%d）"), len(cat.Spots))).Clicked() {
							previousSpots := append([]mascot.CatSpot(nil), cat.Spots...)
							catID := cat.ID
							cat.Spots = []mascot.CatSpot{}
							catChanged = true
							s.setUndo("已清空斑纹", func() {
								for _, existing := range s.mascotCats {
									if existing.ID == catID {
										existing.Spots = previousSpots
										s.saveCustomCat(existing, true)
										s.notice = "已恢复斑纹"
										return
									}
								}
							})
						}
					}
					if ui.Button(c, s.mascotText("删除这只猫")).Clicked() {
						s.confirmMascotDelete = true
					}
				})
				caption(c, fmt.Sprintf("斑纹：%d / %d 处（可由 AI 通过 MCP 按照片精细摆放）；照片取色仅在本机处理，不上传", len(cat.Spots), mascot.MaxSpots)).FontFeatures("tnum")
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
		removed := cat
		if _, err := mascot.DeleteCustomCat(s.mascotDir(), &s.mascotCats, cat.ID); err != nil {
			s.notice = "删除失败：" + err.Error()
			return
		}
		next := s.mascotSettings
		if next.Coat == cat.ID {
			next.Coat = "tuxedo"
		}
		s.saveMascotSettings(next)
		s.setUndo("已删除「"+removed.Name+"」", func() {
			s.saveCustomCat(removed, true)
			s.notice = "已恢复「" + removed.Name + "」"
		})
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
