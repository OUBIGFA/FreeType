package main

import (
	"encoding/json"
	"github.com/egoist/mygo/ui"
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
			ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, s.mascotText("实时预览")).Grow(1).FontWeight(500)
				for _, action := range []struct{ label, value string }{{"试打字", "typing"}, {"试滚轮", "mouse"}, {"试睡眠", "sleep"}, {"唤醒", "wake"}} {
					if ui.Button(c, s.mascotText(action.label)).Disabled(s.mascotPreview == nil || s.mascotSettings.Appearance != "7paws").Clicked() {
						s.mascotPreview.Action(action.value, c.Now())
					}
				}
			})
			// The background and model are in the same native surface from the
			// first frame. There is no child browser window to uncover an old page.
			ui.Box(c).FillWidth().Height(mascotPreviewHeight + float32(2*mascot.OutlinePadding(s.mascotSettings.OutlineWidth))).Background(colors(c).subtle).Radius(controlRadius).Clip().Children(func() {
				if s.mascotPreview != nil && s.mascotPreviewError == "" {
					s.mascotPreview.View(c)
				} else {
					caption(c, s.mascotPreviewError)
				}
			})
			if s.mascotPreviewError != "" && ui.Button(c, "重新载入预览").Clicked() {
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
