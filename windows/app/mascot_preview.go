package main

import (
	"encoding/json"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"github.com/oubigfa/freetype/windows/app/mascot"
)

func (s *settings) syncMascotPreview(c *ui.Context) {
	if s.page != "mascot" || s.settingQuery != "" {
		if s.mascotPreview != nil {
			s.mascotPreview.Destroy()
			s.mascotPreview = nil
		}
		s.mascotPreviewState = ""
		s.mascotPreviewError = ""
		return
	}
	if !s.mascotLoaded {
		s.loadMascot()
	}
	if s.mascotPreview == nil {
		s.mascotPreview = mascot.NewNativeView(s.mascotSettings, s.mascotCats, s.mascotDir(), c.Now())
		s.mascotPreview.Preview = true
	}
	encoded, err := json.Marshal([]any{s.mascotSettings, s.mascotCats})
	if err != nil {
		s.mascotPreviewError = err.Error()
		return
	}
	key := string(encoded)
	if key != s.mascotPreviewState {
		s.mascotPreview.Apply(s.mascotSettings, s.mascotCats)
		s.mascotPreviewState = key
		s.mascotPreviewError = ""
		if s.mascotPreview.Error != nil {
			s.mascotPreviewError = s.mascotPreview.Error.Error()
		}
	}
}

func (s *settings) mascotPreviewPanel(c *ui.Context) {
	panel(c).Sticky().Top(0).Children(func() {
		ui.Column(c).FillWidth().Padding(space4, rowInset).Gap(space3).Children(func() {
			// 标题不被按钮挤成竖排：放不下时按钮整组换到下一行。
			ui.Row(c).FillWidth().GapX(space4).GapY(space3).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, s.mascotText("实时预览")).FontWeight(500).Grow(1).Shrink(0).NoWrap()
				ui.Row(c).Gap(space2).Wrap().AlignItems(ui.Center).MaxWidthPercent(100).Children(func() {
					for _, action := range []struct{ label, value string }{{"试打字", "typing"}, {"试滚轮", "mouse"}, {"试睡眠", "sleep"}, {"唤醒", "wake"}} {
						if miniAction(c, s.mascotText(action.label)).Disabled(s.mascotPreview == nil || s.mascotSettings.Appearance != "7paws").Clicked() {
							s.mascotPreview.Action(action.value, c.Now())
						}
					}
				})
			})
			// The background and model are in the same native surface from the
			// first frame. There is no child browser window to uncover an old page.
			_, windowHeight := c.Size()
			ui.Box(c).FillWidth().Height(mascotStageHeight(windowHeight) + float32(2*mascot.OutlinePadding(s.mascotSettings.OutlineWidth))).Background(colors(c).subtle).Radius(controlRadius).Clip().Children(func() {
				if s.mascotPreview != nil && s.mascotPreviewError == "" {
					s.mascotPreview.View(c)
				} else {
					caption(c, s.mascotPreviewError).Padding(space4, rowInset)
				}
			})
			if s.mascotPreviewError != "" && actionButton(c, "重新载入预览").Clicked() {
				if s.mascotPreview != nil {
					s.mascotPreview.Destroy()
				}
				s.mascotPreview = nil
				s.mascotPreviewState = ""
				s.mascotPreviewError = ""
			}
		})
	})
}

// mascotStageHeight 让吸顶预览在矮窗口中缩小：舞台最多占窗口高度的一半减去
// 按钮行与面板留白（约 96），保证滚动时下方仍有一半左右的高度显示设置项。
// 预览按舞台尺寸等比绘制形象，缩小不会裁切。
func mascotStageHeight(windowHeight float32) float32 {
	if windowHeight <= 0 {
		return mascotPreviewHeight
	}
	return min(mascotPreviewHeight, max(mascotPreviewMinHeight, windowHeight/2-2*space12))
}
