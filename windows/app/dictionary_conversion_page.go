package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

func (s *settings) openDictionaryConversion(learningOnly bool) {
	s.conversionOpen = true
	if s.conversionBusy {
		return
	}
	s.conversionSource, s.conversionInput, s.conversionOutput = "personal", "self", "self"
	s.conversionLearning, s.conversionMain = true, false
	s.conversionMessage, s.conversionPath = "", ""
	s.conversionNames = map[string]bool{}
	for _, d := range s.dicts {
		s.conversionNames[d.Name] = !learningOnly
	}
}

func (s *settings) dictionaryConversionSection(c *ui.Context) {
	section(c, "导出与转换", func() {
		s.settingRow(c, "dicts/词库导出与转换", func() {
			if actionButton(c, "词库导出与转换").Clicked() {
				s.openDictionaryConversion(false)
			}
		})
	})
}

func dictionaryFormatChoices(formats []dictionaryFormat) []choice {
	choices := make([]choice, 0, len(formats))
	for _, f := range formats {
		choices = append(choices, choice{f.ID, f.Name})
	}
	return choices
}

func (s *settings) dictionaryConversionDialog(c *ui.Context) {
	ui.Modal(c, &s.conversionOpen, func() {
		ui.Column(c).Width(dictionaryConversionWidth).MaxWidthPercent(100).Gap(space4).Children(func() {
			ui.Text(c, "词库导出与转换").FontSize(textSize(c, fontHeading)).FontWeight(600).LineHeight(1.4).Wrap()
			ui.Scroll(c).Padding(0, scrollGutter, 0, 0).FillWidth().Height(dictionaryConversionBodyHeight).Children(func() {
				ui.Column(c).FillWidth().Gap(space3).Disabled(s.conversionBusy).Children(func() {
					ui.Field(c, "词库来源", func() {
						choose(c, "词库来源", []choice{{"personal", "FreeType 个人词库"}, {"file", "外部词库文件"}}, &s.conversionSource, 0)
					}).FillWidth()
					if s.conversionSource == "personal" {
						checkbox(c, &s.conversionLearning, "学到的词").Label("导出学到的词")
						if s.config.Lexicon != "" {
							checkbox(c, &s.conversionMain, "自定义主词库")
						}
						for _, d := range s.dicts {
							selected := s.conversionNames[d.Name]
							label := d.Name
							if !d.Enabled {
								label += "（已停用）"
							}
							if checkbox(c, &selected, label).Changed() {
								s.conversionNames[d.Name] = selected
							}
						}
						caption(c, "相同词语和完整读音合并；保留不同读音；重复词频取较大值")
					} else {
						ui.Field(c, "来源格式", func() {
							choose(c, "来源格式", dictionaryFormatChoices(dictionaryFormats.Import), &s.conversionInput, 0)
						}).FillWidth()
						ui.Row(c).FillWidth().Gap(space3).Wrap().AlignItems(ui.Center).Children(func() {
							if actionButton(c, "选择词库文件").Disabled(s.openFile == nil).Clicked() {
								s.background(func() func() {
									path := s.openFile("选择要转换的词库")
									return func() {
										if path != "" {
											s.conversionPath = path
										}
									}
								})
							}
							if s.conversionPath != "" {
								caption(c, filepath.Base(s.conversionPath)).Grow(1).MinWidth(0)
							}
						})
						if s.conversionInput == "self" {
							caption(c, "通用词表：UTF-8 文本，每行词语、编码、整数词频三列，用制表符分隔")
						}
					}
					ui.Field(c, "目标格式", func() {
						choose(c, "目标格式", dictionaryFormatChoices(dictionaryFormats.Export), &s.conversionOutput, 0)
					}).FillWidth()
					caption(c, "目标输入法须支持所选格式；候选排序、词频和编码可能不同；完整学习记录请用一键备份")
					caption(c, "英文和混输编码可能不被目标格式接受；可另选通用词表保留原编码")
					if s.conversionOutput == "rime" {
						caption(c, "Rime 词库需添加到输入方案并重新部署；文件名使用英文字母、数字、短横线或下划线")
					}
				})
			})
			if s.conversionMessage != "" {
				statusColor := colors(c).muted
				if s.conversionFailed {
					statusColor = c.Theme().Danger
				}
				// 较长的路径或组件报错只滚动结果区域，不把操作按钮推出窗口。
				ui.Scroll(c).Padding(0, scrollGutter, 0, 0).FillWidth().Height(space4 * 4).Children(func() {
					ui.Text(c, s.conversionMessage).Wrap().FontSize(textSize(c, fontCaption)).TextColor(statusColor)
				})
			}
			ui.Row(c).FillWidth().Gap(space2).Wrap().Justify(ui.End).Margin(space1, 0, 0, 0).Children(func() {
				if s.conversionBusy {
					ui.Text(c, "正在转换").FontSize(textSize(c, fontCaption))
					if actionButton(c, "取消转换").Clicked() && s.conversionCancel != nil {
						s.conversionCancel()
					}
				} else {
					if actionButton(c, "关闭").Label("关闭词库转换").Clicked() {
						s.conversionOpen = false
					}
					if primaryAction(c, "转换并导出").Disabled(s.saveFile == nil).Clicked() {
						s.startDictionaryConversion()
					}
				}
			})
		})
	})
}

func (s *settings) startDictionaryConversion() {
	if s.conversionBusy || s.saveFile == nil {
		return
	}
	var names []string
	for name, selected := range s.conversionNames {
		if selected {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	personal := s.conversionSource == "personal"
	if personal && len(names) == 0 && !s.conversionLearning && !s.conversionMain {
		s.conversionMessage, s.conversionFailed = "请至少选择一项词库来源", true
		return
	}
	if !personal && s.conversionPath == "" {
		s.conversionMessage, s.conversionFailed = "请选择要转换的词库文件", true
		return
	}
	outputFormat, inputFormat, input := s.conversionOutput, s.conversionInput, s.conversionPath
	learning, main := s.conversionLearning, s.conversionMain
	format, ok := findDictionaryFormat(dictionaryFormats.Export, outputFormat)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.conversionCancel, s.conversionBusy = cancel, true
	s.conversionMessage, s.conversionFailed = "", false
	s.background(func() func() {
		defer cancel()
		var report dictionaryConversionReport
		var merged int
		err := func() error {
			output := s.saveFile("导出词库", "freetype_export"+format.Extension)
			if output == "" {
				return context.Canceled
			}
			if personal {
				scratch, err := os.MkdirTemp("", "freetype-conversion-")
				if err != nil {
					return err
				}
				defer os.RemoveAll(scratch)
				input, inputFormat = filepath.Join(scratch, "words.tsv"), "self"
				response, err := s.backend.Call(op("export_dictionary_words", "path", input, "dictionaries", names, "learning", learning, "main_lexicon", main))
				if err != nil {
					return err
				}
				if !response.OK {
					return errors.New(response.Error)
				}
				if response.Report != nil {
					merged = response.Report.Skipped
				}
				report, err = convertDictionaryFile(ctx, s.resources, input, inputFormat, outputFormat, output)
				return err
			}
			var err error
			report, err = convertDictionaryFile(ctx, s.resources, input, inputFormat, outputFormat, output)
			return err
		}()
		return func() {
			s.conversionBusy, s.conversionCancel = false, nil
			if errors.Is(err, context.Canceled) {
				s.conversionMessage, s.conversionFailed = "已取消转换", false
				return
			}
			if err != nil {
				s.conversionMessage, s.conversionFailed = "导出失败："+err.Error(), true
				return
			}
			s.conversionMessage = fmt.Sprintf("已导出 %d 条", report.Exported)
			if merged > 0 {
				s.conversionMessage += fmt.Sprintf("；合并 %d 条重复词条", merged)
			}
			if report.Imported > report.Exported || report.Filtered > 0 {
				s.conversionMessage += fmt.Sprintf("；读取 %d 条，过滤或未导出 %d 条；可选通用词表保留原内容", report.Imported, max(report.Filtered, report.Imported-report.Exported))
			}
			s.conversionFailed = false
			if !s.conversionOpen {
				s.notice = s.conversionMessage
			}
		}
	})
}
