package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

// 常用语独立于快捷短语：没有编码，只从 v + 空格的工具栏中选择。
func (s *settings) commonPage(c *ui.Context) {
	hint(c, "常用语无需编码；启用工具栏后，打开工具栏并选择「常用语」")
	if s.loaded && !s.config.Toolbar {
		section(c, "", func() {
			row(c, "工具栏当前已关闭", "开启 v + 空格工具栏后才能调出常用语", func() {
				if actionButton(c, "立即开启").Clicked() {
					s.config.Toolbar = true
					s.saveConfig()
					s.setUndo("已开启 v + 空格工具栏", func() {
						s.config.Toolbar = false
						s.saveConfig()
					})
				}
			})
		})
	}
	section(c, "添加", func() {
		s.settingBlock(c, "common/添加常用语", func() {
			ui.Column(c).Padding(space4, 0).Gap(space4).Children(func() {
				ui.Column(c).Children(func() {
					area := ui.TextArea(c, &s.newCommon).Padding(space2, scrollGutter, space2, space3).Label("常用语内容").Placeholder("输入常用语，支持多行；Ctrl + Enter 添加").Height(80).OnTextKey(func(key ui.TextKey) bool {
						if key.Mods == ui.Cmd && key.Key == ui.KeyEnter {
							s.addCommonPhrase()
							return true
						}
						return false
					})
					if area.Changed() && s.commonError != "" {
						s.commonError = ""
					}
				})
				if s.commonError != "" {
					errorText(c, s.commonError)
				}
				if standaloneAction(c, "添加常用语").AlignSelf(ui.Start).Disabled(s.commonBusy || s.commonRevision == 0).Clicked() {
					s.addCommonPhrase()
				}
			})
		})
	})
	section(c, "批量导入、导出", func() {
		s.settingRow(c, "common/导入或导出", func() {
			inlineSwitch(c, "替换现有常用语", &s.replaceCommon, s.commonBusy)
			if actionButton(c, "导入").Disabled(s.commonBusy).Clicked() {
				s.importCommonPhrases()
			}
			if actionButton(c, "导出").Clicked() {
				s.export("export_common_phrases", "导出常用语", "FreeType 常用语.json")
			}
		})
	})
	s.commonReport.view(c)
	var shown []int
	query := strings.ToLower(strings.TrimSpace(s.commonQuery))
	for i, text := range s.common {
		if query == "" || strings.Contains(strings.ToLower(text), query) {
			shown = append(shown, i)
		}
	}
	headerTitle := fmt.Sprintf("常用语 %d 条", len(s.common))
	if query != "" {
		headerTitle = fmt.Sprintf("常用语 %d / %d 条", len(shown), len(s.common))
	}
	listHeader(c, headerTitle, func() {
		settingSearch(c, &s.commonQuery).Label("搜索常用语").Placeholder("搜索常用语").Width(240).MaxWidthPercent(100).Shrink(1)
	})
	listPanel(c, func() {
		s.settingPanelBlock(c, "common/全部常用语", func() {
			if len(shown) == 0 {
				title := "没有常用语"
				desc := "在上方添加内容，或导入已有文件"
				var action func()
				if query != "" {
					title = "没有匹配的常用语"
					desc = "换个关键词试试，或清空当前筛选"
					action = func() {
						if actionButton(c, "清空搜索").Clicked() {
							s.commonQuery = ""
						}
					}
				}
				ui.Column(c).FillWidth().Padding(0, rowInset).Children(func() {
					row(c, title, desc, action)
				})
				return
			}
			remove := -1
			ui.List(c, len(shown), func(k int) {
				i := shown[k]
				ui.Column(c).FillWidth().Children(func() {
					if k > 0 {
						insetDivider(c)
					}
					item := ui.Row(c)
					applyListRowStyle(c, item, space2, phraseRow, false)
					item.Children(func() {
						listText(c, s.common[i]).Grow(1).Basis(0).MinWidth(0).Shrink(1)
						onIntent(c, item, func() {
							if miniAction(c, "删除").Label(fmt.Sprintf("删除常用语 %d", i+1)).Disabled(s.commonBusy).Clicked() {
								remove = i
							}
						})
					})
				})
			}).MaxHeight(phraseRow * maxPhraseRows)
			if remove >= 0 {
				removed := s.common[remove]
				index := remove
				phrases := append(append([]string(nil), s.common[:remove]...), s.common[remove+1:]...)
				s.saveCommonPhrases(phrases, func() {
					s.setUndo("已删除常用语", func() {
						pos := min(index, len(s.common))
						restored := make([]string, 0, len(s.common)+1)
						restored = append(restored, s.common[:pos]...)
						restored = append(restored, removed)
						restored = append(restored, s.common[pos:]...)
						s.saveCommonPhrases(restored, func() { s.notice = "已恢复常用语" })
					})
				})
			}
		})
	})
}

func (s *settings) saveCommonPhrases(phrases []string, done func()) {
	if s.commonBusy || s.commonRevision == 0 {
		return
	}
	s.commonBusy = true
	// 协议中的列表必须是 []；删掉最后一条时不能发送 JSON null。
	if phrases == nil {
		phrases = []string{}
	}
	previous := slices.Clone(s.common)
	s.common = phrases
	s.background(func() func() {
		_, err := s.backend.Call(op("set_common_phrases", "phrases", phrases))
		if err != nil {
			return func() {
				s.commonBusy = false
				s.common = previous
				s.notice = "保存失败：" + err.Error()
			}
		}
		return func() {
			s.commonBusy = false
			s.common = phrases
			s.commonRevision++
			done()
		}
	})
}

func (s *settings) addCommonPhrase() {
	if s.commonBusy || s.commonRevision == 0 {
		return
	}
	input := s.newCommon
	text := strings.ReplaceAll(input, "\r\n", "\n")
	if strings.TrimSpace(text) == "" || strings.ContainsRune(text, '\x00') {
		s.commonError = "常用语不能为空，也不能包含空字符"
		return
	}
	for _, existing := range s.common {
		if existing == text {
			s.commonError = "这条常用语已经存在"
			return
		}
	}
	s.commonError = ""
	phrases := append(append([]string(nil), s.common...), text)
	s.saveCommonPhrases(phrases, func() {
		if s.newCommon == input {
			s.newCommon = ""
		}
		s.notice = "已添加常用语"
	})
}

func (s *settings) importCommonPhrases() {
	if s.commonBusy {
		return
	}
	s.commonBusy = true
	replace := s.replaceCommon
	s.background(func() func() {
		path := s.openFile("导入常用语")
		if path == "" {
			return func() { s.commonBusy = false }
		}
		response, err := s.backend.Call(op("import_common_phrases", "path", path, "replace", replace))
		if err != nil {
			return func() {
				s.commonBusy = false
				s.commonReport.message, s.commonReport.errors = "导入失败："+err.Error(), nil
			}
		}
		list, err := s.backend.Call(op("list_common_phrases"))
		return func() {
			s.commonBusy = false
			if err != nil {
				s.commonReport.message, s.commonReport.errors = "导入完成，但刷新失败："+err.Error(), nil
				return
			}
			s.common = list.CommonPhrases
			s.commonRevision++
			s.commonReport.message, s.commonReport.errors = describe(response.Report, "常用语新增")
		}
	})
}
