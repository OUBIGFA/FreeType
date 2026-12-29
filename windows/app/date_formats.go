package main

import (
	"fmt"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"slices"
	"strings"
)

func (s *settings) openDateFormats() {
	s.dateFormatsText = strings.Join(s.config.DateFormats, "\n")
	s.dateFormatsError, s.dateFormatsPreview = "", ""
	s.dateFormatsOpen = true
}

// The actual service validates and previews templates; the UI never runs a second formatter.
func (s *settings) submitDateFormats(save bool) {
	if s.dateFormatsBusy {
		return
	}
	text := s.dateFormatsText
	formats := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	s.dateFormatsBusy = true
	s.background(func() func() {
		response, err := s.backend.Call(Request{"op": "preview_date_formats", "formats": formats})
		if err == nil && !response.OK {
			err = fmt.Errorf("%s", response.Error)
		}
		return func() {
			s.dateFormatsBusy = false
			if text != s.dateFormatsText {
				return
			}
			if err != nil {
				s.dateFormatsError = err.Error()
				s.dateFormatsPreview = ""
				return
			}
			s.dateFormatsError = ""
			s.dateFormatsPreview = strings.Join(response.DateFormatPreview, "\n")
			if save {
				previous := slices.Clone(s.config.DateFormats)
				s.config.DateFormats = formats
				s.dateFormatsBusy = true
				s.saveConfigResult(func(err error) {
					s.dateFormatsBusy = false
					if err != nil {
						if slices.Equal(s.config.DateFormats, formats) {
							s.config.DateFormats = previous
						}
						s.dateFormatsError = "保存失败：" + err.Error()
						return
					}
					s.dateFormatsOpen = false
					s.candidateOptionsLoaded = false
					s.candidateOptionsError = ""
				})
			}
		}
	})
}

func (s *settings) dateFormatsDialog(c *ui.Context) {
	ui.Modal(c, &s.dateFormatsOpen, func() {
		ui.Column(c).Gap(space3).Width(dateFormatDialogWidth).MaxWidthPercent(100).Children(func() {
			ui.Column(c).Gap(space1).Children(func() {
				ui.Text(c, "日期格式").FontSize(textSize(c, fontHeading)).FontWeight(600).LineHeight(1.4).Wrap()
				caption(c, "每行一个格式；选用次数相同时按行顺序排列")
			})
			area := ui.TextArea(c, &s.dateFormatsText).Padding(space2, scrollGutter, space2, space3).Label("日期格式列表").Height(dateFormatEditorHeight)
			if area.Changed() && s.dateFormatsError != "" {
				s.dateFormatsError = ""
			}
			caption(c, "%Y 年　%m 月　%d 日　%H 时　%M 分　%S 秒；%-m、%-d 不补零；{星期} 显示一至日")
			if s.dateFormatsError != "" {
				errorText(c, s.dateFormatsError)
			}
			if s.dateFormatsPreview != "" {
				ui.Scroll(c).Padding(space2, scrollGutter, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(colors(c).border).Height(dateFormatPreviewHeight).FillWidth().Children(func() {
					ui.Text(c, s.dateFormatsPreview).Wrap().FontSize(textSize(c, fontCaption)).LineHeight(1.5)
				})
			}
			ui.Row(c).FillWidth().Gap(space2).Wrap().Justify(ui.End).Children(func() {
				if actionButton(c, "恢复默认格式").Disabled(s.dateFormatsBusy).Clicked() {
					s.dateFormatsText = strings.Join(defaultConfig().DateFormats, "\n")
					s.dateFormatsError, s.dateFormatsPreview = "", ""
				}
				if actionButton(c, "预览").Disabled(s.dateFormatsBusy).Clicked() {
					s.submitDateFormats(false)
				}
				if actionButton(c, "取消").Disabled(s.dateFormatsBusy).Clicked() {
					s.dateFormatsOpen = false
				}
				if primaryAction(c, "保存").Disabled(s.dateFormatsBusy).Clicked() {
					s.submitDateFormats(true)
				}
			})
		})
	})
}
