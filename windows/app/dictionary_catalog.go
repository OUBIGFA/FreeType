package main

import (
	"fmt"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"slices"
	"strings"
)

const dictionaryPageSize = 50

// 查询使用版本号丢弃较早的应答，搜索或切换来源时不显示上一次的结果。
func (s *settings) queryDictionary(offset int) {
	s.dictionarySequence++
	sequence, name, query := s.dictionarySequence, s.dictionaryName, s.dictionaryQuery
	s.dictionaryBusy = true
	s.dictionaryPage = nil
	s.background(func() func() {
		response, err := s.backend.Call(op("query_dictionary", "name", name, "query", query, "offset", offset, "limit", dictionaryPageSize))
		return func() {
			if s.dictionarySequence != sequence {
				return
			}
			s.dictionaryBusy = false
			if err != nil {
				s.notice = "读取词条失败：" + err.Error()
				return
			}
			s.dictionaryPage = response.DictionaryPage
			s.dictionarySelected = map[string]bool{}
		}
	})
}

func (s *settings) changeDictionary(dict Dictionary, name string, enabled bool, description string) {
	s.dictionaryBusy = true
	previous := slices.Clone(s.dicts)
	for i := range s.dicts {
		if s.dicts[i].Name == dict.Name {
			s.dicts[i].Name = strings.TrimSpace(name)
			s.dicts[i].Enabled = enabled
			s.dicts[i].Description = description
			break
		}
	}
	s.background(func() func() {
		response, err := s.backend.Call(op("update_dictionary", "name", dict.Name, "new_name", strings.TrimSpace(name), "enabled", enabled, "description", description))
		return func() {
			s.dictionaryBusy = false
			if err != nil {
				s.dicts = previous
				s.notice = "保存词库失败：" + err.Error()
				return
			}
			s.dicts = response.Dictionaries
			s.notice = "词库设置已保存"
			if s.dictionaryName == dict.Name {
				s.dictionaryName, s.dictionaryRename = strings.TrimSpace(name), strings.TrimSpace(name)
				s.queryDictionary(0)
			}
		}
	})
}

func dictionaryEntryKey(entry DictionaryEntry) string { return entry.Pinyin + "\t" + entry.Word }

func (s *settings) deleteSelectedDictionaryEntries() {
	if s.dictionaryPage == nil {
		return
	}
	name := s.dictionaryName
	var entries []DictionaryEntry
	for _, entry := range s.dictionaryPage.Entries {
		if s.dictionarySelected[dictionaryEntryKey(entry)] {
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return
	}
	s.dictionaryBusy = true
	s.background(func() func() {
		_, err := s.backend.Call(op("delete_dictionary_entries", "name", name, "entries", entries))
		list, listErr := s.backend.Call(op("list_dictionaries"))
		return func() {
			s.dictionaryBusy = false
			if err != nil {
				s.notice = "删除词条失败：" + err.Error()
				return
			}
			s.notice = fmt.Sprintf("已删除 %d 条选中词条", len(entries))
			if listErr == nil {
				s.dicts = list.Dictionaries
			} else {
				s.notice += "；刷新列表失败：" + listErr.Error()
			}
			if name == s.dictionaryName {
				s.queryDictionary(0)
			}
		}
	})
}

// 文件可以改名；操作目标始终是当前选择的词库。
func (s *settings) transferDictionary(name string, replace bool) {
	s.dictionaryBusy = true
	s.background(func() func() {
		var path, action string
		if replace {
			path, action = s.openFile("选择替换「"+name+"」的词表"), "replace_dictionary"
		} else {
			path, action = s.saveFile("导出「"+name+"」", name+".txt"), "export_dictionary"
		}
		if path == "" {
			return func() { s.dictionaryBusy = false }
		}
		resp, err := s.backend.Call(op(action, "name", name, "path", path))
		return func() {
			s.dictionaryBusy = false
			if err != nil {
				s.notice = "词库操作失败：" + err.Error()
				return
			}
			if replace {
				s.notice, _ = describe(resp.Report, "已替换「"+name+"」")
				if resp.Report != nil {
					for i := range s.dicts {
						if s.dicts[i].Name == name {
							s.dicts[i].Entries = resp.Report.Added
						}
					}
				}
				if s.dictionaryName == name {
					s.queryDictionary(0)
				}
			} else {
				s.notice, _ = describe(resp.Report, "已导出「"+name+"」")
			}
		}
	})
}

func (s *settings) dictionaryBrowser(c *ui.Context) {
	p := colors(c)
	selectedCount := 0
	if page := s.dictionaryPage; page != nil {
		for _, entry := range page.Entries {
			if s.dictionarySelected[dictionaryEntryKey(entry)] {
				selectedCount++
			}
		}
	}
	ui.Column(c).Gap(space3).Margin(space6, 0, 0, 0).Children(func() {
		sectionTitle(c, "浏览导入词库")
		panel(c).Padding(space1, 0).Children(func() {
			s.settingPanelBlock(c, "dicts/词库词条", func() {
				if s.dictionaryName == "" {
					ui.Column(c).FillWidth().Padding(0, rowInset).Children(func() {
						row(c, "未选择词库", "在上方点击已导入词库的「浏览」查看词条", nil)
					})
					return
				}
				page := s.dictionaryPage
				ui.Column(c).FillWidth().Children(func() {
					// 词库名称与说明编辑区
					ui.Column(c).FillWidth().Padding(space4, rowInset).Gap(space3).Children(func() {
						ui.Row(c).FillWidth().Gap(space3).Wrap().AlignItems(ui.End).Children(func() {
							ui.Field(c, "词库名称", func() {
								settingInput(c, &s.dictionaryRename).Label("词库名称").FillWidth()
							}).Width(200).MaxWidthPercent(100)
							ui.Field(c, "词库说明", func() {
								settingInput(c, &s.dictionaryDescription).Label("词库说明").Placeholder("说明用途或来源，最多 500 字").FillWidth()
							}).Grow(1).Basis(220).MinWidth(180)
							if actionButton(c, "保存名称与说明").Disabled(s.dictionaryBusy || page == nil).Clicked() {
								s.changeDictionary(page.Dictionary, s.dictionaryRename, page.Dictionary.Enabled, s.dictionaryDescription)
							}
						})
						ui.Row(c).Gap(space3).Wrap().Children(func() {
							if actionButton(c, "导出词表").Disabled(s.dictionaryBusy || page == nil).Clicked() {
								s.transferDictionary(s.dictionaryName, false)
							}
							if actionButton(c, "从文件替换").Disabled(s.dictionaryBusy || page == nil).Clicked() {
								s.confirmDictionaryReplace = true
							}
							if actionButton(c, "收起浏览").Disabled(s.dictionaryBusy).Clicked() {
								s.dictionaryName = ""
								s.dictionaryPage = nil
								s.dictionaryQuery = ""
								s.dictionarySelected = map[string]bool{}
							}
						})
						if page != nil && page.Dictionary.Source != "" {
							caption(c, "导入来源："+page.Dictionary.Source)
						}
					})
					insetDivider(c)
					// 搜索、翻页与批量操作区
					hasEntries := page != nil && len(page.Entries) > 0
					searchBottom := space4
					if hasEntries {
						searchBottom = space1
					}
					ui.Column(c).FillWidth().Padding(space4, rowInset, searchBottom, rowInset).Gap(space3).Children(func() {
						ui.Row(c).FillWidth().Gap(space3).Wrap().AlignItems(ui.Center).Children(func() {
							if settingSearch(c, &s.dictionaryQuery).Label("搜索词库词条").Placeholder("搜索词语或拼音").
								Grow(1).Basis(220).MinWidth(180).MaxWidthPercent(100).Changed() {
								s.queryDictionary(0)
							}
							if page != nil {
								totalPages := max(1, (page.Total+dictionaryPageSize-1)/dictionaryPageSize)
								currentPage := page.Offset/dictionaryPageSize + 1
								ui.Row(c).Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
									ui.Text(c, fmt.Sprintf("共 %d 条 · 第 %d / %d 页", page.Total, currentPage, totalPages)).
										FontSize(textSize(c, fontCaption)).TextColor(p.muted).FontFeatures("tnum")
									if actionButton(c, "上一页").Label("词库上一页").Disabled(s.dictionaryBusy || page.Offset == 0).Clicked() {
										s.queryDictionary(max(0, page.Offset-dictionaryPageSize))
									}
									if actionButton(c, "下一页").Label("词库下一页").Disabled(s.dictionaryBusy || page.Offset+len(page.Entries) >= page.Total).Clicked() {
										s.queryDictionary(page.Offset + dictionaryPageSize)
									}
								})
							}
						})
					})
					if hasEntries {
						listBatchBar(c, true, listBatchBarOptions{
							shownCount:     len(page.Entries),
							shownSelected:  selectedCount,
							totalSelected:  selectedCount,
							selectAllText:  "本页全选",
							selectAllLabel: "本页全选",
							clearLabel:     "取消选择词库词条",
							deleteLabel:    "删除选中词库词条",
							disabled:       s.dictionaryBusy,
							onToggleAll: func(selectAll bool) {
								for _, entry := range page.Entries {
									key := dictionaryEntryKey(entry)
									if selectAll {
										s.dictionarySelected[key] = true
									} else {
										delete(s.dictionarySelected, key)
									}
								}
							},
							onClear:  func() { s.dictionarySelected = map[string]bool{} },
							onDelete: func() { s.confirmDictionaryDelete = true },
						})
					}
					insetDivider(c)
					// 词条列表或状态提示
					if page == nil {
						ui.Column(c).FillWidth().Padding(0, rowInset).Children(func() {
							if s.dictionaryBusy {
								row(c, "正在读取词条", "", nil)
							} else {
								row(c, "词条尚未载入", "读取失败或尚未完成，可点击重试", func() {
									if actionButton(c, "重试读取词条").Clicked() {
										s.queryDictionary(0)
									}
								})
							}
						})
						return
					}
					if len(page.Entries) == 0 {
						title := "这份词库里没有词条"
						if strings.TrimSpace(s.dictionaryQuery) != "" {
							title = "没有匹配的词条"
						}
						ui.Column(c).FillWidth().Padding(0, rowInset).Children(func() {
							row(c, title, "", nil)
						})
						return
					}
					ui.List(c, len(page.Entries), func(i int) {
						entry := page.Entries[i]
						key := dictionaryEntryKey(entry)
						checked := s.dictionarySelected[key]
						ui.Column(c).FillWidth().Children(func() {
							if i > 0 {
								insetDivider(c)
							}
							item := ui.Row(c)
							applyListRowStyle(c, item, space2, 48, checked)
							item.Children(func() {
								if checkbox(c, &checked, "").Label("选择 " + entry.Word + " " + entry.Pinyin).Disabled(s.dictionaryBusy).Changed() {
									s.dictionarySelected[key] = checked
								}
								content := ui.Row(c).Grow(1).Basis(0).MinWidth(0).Gap(space3).AlignItems(ui.Center)
								if !s.dictionaryBusy {
									content.Cursor(ui.CursorPointer)
								}
								content.Children(func() {
									listText(c, entry.Word).FontWeight(500).Width(132)
									listText(c, entry.Pinyin).Grow(1).Basis(0).MinWidth(0).TextColor(p.muted)
									ui.Textf(c, "权重 %d", entry.Weight).FontSize(textSize(c, fontCaption)).TextColor(p.muted).MinWidth(textSize(c, 84)).SingleLine().Shrink(0).TextAlign(ui.End).FontFeatures("tnum")
								})
								if !s.dictionaryBusy && content.Clicked() {
									s.dictionarySelected[key] = !checked
								}
							})
						})
					}).MaxHeight(380)
				})
			})
		})
	})
	if confirmDialog(c, &s.confirmDictionaryReplace, "替换「"+s.dictionaryName+"」的词条", "选择编辑后的文本词表；原库中未列出的词条将被移除", "取消", "选择文件并替换") == 1 {
		s.transferDictionary(s.dictionaryName, true)
	}
	if confirmDialog(c, &s.confirmDictionaryDelete, "删除选中词条", fmt.Sprintf("从当前导入词库删除选中的 %d 条词条；其他来源和个人词不变；可用备份恢复", selectedCount), "取消", "删除") == 1 {
		s.deleteSelectedDictionaryEntries()
	}
}
