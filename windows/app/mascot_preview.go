package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/oubigfa/freetype/windows/app/mascot"
)

func (s *settings) syncMascotPreview(c *ui.Context) {
	if s.page != "mascot" || s.settingQuery != "" {
		if s.mascotPreview != nil {
			s.mascotPreview.Destroy()
			s.mascotPreview = nil
			s.mascotPreviewState = ""
			s.mascotPreviewBackground = ""
			s.mascotPreviewReady = false
			s.mascotPreviewPresented = false
			s.mascotPreviewError = ""
		}
		return
	}
	if s.mascotPreviewWindow == nil {
		return
	}
	if !s.mascotLoaded {
		s.loadMascot()
	}
	background := colors(c).subtle
	backgroundCSS := fmt.Sprintf("#%02x%02x%02x", background.R, background.G, background.B)
	if s.mascotPreview == nil && s.mascotPreviewError == "" {
		view, err := s.mascotPreviewWindow.NewWebView(mygo.WebViewOptions{
			URL: "about:blank", BackgroundColor: backgroundCSS, ScrollToContainer: true,
			Page: mygo.PageOptions{DevTools: mygo.DevToolsDisabled},
		})
		if err != nil {
			s.mascotPreviewError = "无法打开预览：" + err.Error()
			return
		}
		s.mascotPreview = view
		s.mascotPreviewBackground = backgroundCSS
		view.Page().OnDOMReady(func() {
			if view.Page().URL() != "mygo://localhost/preview.html" {
				return
			}
			s.apply(func() {
				if s.mascotPreview == view {
					s.mascotPreviewReady = true
					s.mascotPreviewState = ""
				}
			})
		})
		view.Page().LoadHTML(mascot.PreviewHTML(backgroundCSS), "mygo://localhost/preview.html")
	}
	if s.mascotPreview != nil && s.mascotPreviewBackground != backgroundCSS {
		if err := s.mascotPreview.SetBackgroundColor(backgroundCSS); err != nil {
			s.mascotPreviewError = "无法更新预览背景：" + err.Error()
			return
		}
		s.mascotPreviewBackground = backgroundCSS
	}
	if s.mascotPreview == nil || !s.mascotPreviewReady {
		return
	}
	encoded, err := json.Marshal([]any{s.mascotSettings, s.mascotCats})
	stateKey := backgroundCSS + string(encoded)
	if err != nil || stateKey == s.mascotPreviewState {
		return
	}
	s.mascotPreviewState = stateKey
	s.mascotPreviewError = ""
	s.mascotPreviewVersion++
	if s.mascotSettings.Appearance == "image" {
		source, err := mascot.ImageSource(s.mascotDir(), s.mascotSettings.ImageFile)
		if err != nil {
			s.mascotPreviewError = err.Error()
			return
		}
		encoded, _ = json.Marshal([]any{struct {
			mascot.Settings
			ImageSource string `json:"imageSource"`
		}{s.mascotSettings, source}, s.mascotCats})
	}
	view, version := s.mascotPreview, s.mascotPreviewVersion
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := view.Page().EvalContext(ctx, fmt.Sprintf(`new Promise((resolve, reject) => {
const started = Date.now(), version = %d;
if ((window.mascotPreviewShellVersion || 0) < version) {
  window.mascotPreviewShellVersion = version;
  document.documentElement.style.setProperty('--preview-background', %q);
}
const apply = () => {
  if (window.mascotPreview) {
    if ((window.mascotPreviewVersion || 0) < version) {
      window.mascotPreviewVersion = version;
      window.mascotPreview.update(...%s);
    }
    requestAnimationFrame(() => requestAnimationFrame(() => resolve(true)));
  } else if (Date.now() - started > 15000) reject(new Error(document.querySelector('#error')?.textContent || '预览加载超时'));
  else setTimeout(apply, 40);
}; apply(); })`, version, backgroundCSS, encoded))
		if !view.IsDestroyed() {
			s.apply(func() {
				if s.mascotPreview == view && s.mascotPreviewVersion == version {
					if err != nil {
						s.mascotPreviewError = "预览加载失败：" + err.Error()
					} else {
						s.mascotPreviewPresented = true
					}
				}
			})
		}
	}()
}

func (s *settings) mascotPreviewPanel(c *ui.Context) {
	panel(c).Sticky().Top(0).Children(func() {
		ui.Column(c).FillWidth().Padding(space4, rowInset).Gap(space3).Children(func() {
			ui.Row(c).FillWidth().Gap(space2).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, s.mascotText("实时预览")).Grow(1).FontWeight(500)
				for _, action := range []struct{ label, value string }{{"试打字", "typing"}, {"试滚轮", "mouse"}, {"试睡眠", "sleep"}, {"唤醒", "wake"}} {
					if ui.Button(c, s.mascotText(action.label)).Disabled(!s.mascotPreviewPresented || s.mascotSettings.Appearance != "7paws").Clicked() {
						view, value := s.mascotPreview, action.value
						go func() { _, _ = view.Page().Eval(`window.mascotPreview?.action("` + value + `")`) }()
					}
				}
			})
			ui.Box(c).FillWidth().Height(mascotPreviewHeight + float32(2*mascot.OutlinePadding(s.mascotSettings.OutlineWidth))).Background(colors(c).subtle).Radius(controlRadius).Clip().Children(func() {
				if s.mascotPreview != nil && s.mascotPreviewError == "" {
					ui.WebView(c, s.mascotPreview).Fill().Children(func() {
						if !s.mascotPreviewPresented {
							ui.Box(c).Fill().Background(colors(c).subtle)
						}
					})
				} else {
					text := s.mascotPreviewError
					if text == "" {
						text = "正在载入预览"
					}
					caption(c, text)
				}
			})
			if s.mascotPreviewError != "" && ui.Button(c, "重新载入预览").Clicked() {
				if s.mascotPreview != nil {
					s.mascotPreview.Destroy()
				}
				s.mascotPreview = nil
				s.mascotPreviewReady = false
				s.mascotPreviewPresented = false
				s.mascotPreviewError = ""
				s.mascotPreviewState = ""
			}
		})
	})
}
