package main

import "github.com/oubigfa/freetype/windows/app/internal/ui"

// Keep unfinished custom addresses out of the saved configuration and requests.
func (s *settings) updateNetworkSection(c *ui.Context) {
	if !s.proxyEditing {
		s.proxySelection, s.customProxyDraft = s.config.UpdateProxy, s.config.CustomUpdateProxy
	}
	section(c, "网络", func() {
		settingGroup(c, func() {
			s.settingRow(c, "general/更新与下载代理", func() {
				if choose(c, "更新与下载代理", updateProxyChoices, &s.proxySelection, 200) {
					s.proxyEditing, s.proxyError = true, ""
					if s.proxySelection != "custom" {
						s.saveUpdateProxy()
					}
				}
			})
		}, s.proxySelection == "custom" || s.showSetting("general/自定义代理前缀"), func() {
			s.settingSubRow(c, "general/自定义代理前缀", func() {
				saveCustom := func() {
					s.proxySelection = "custom"
					s.saveUpdateProxy()
				}
				if settingInput(c, &s.customProxyDraft).Label("自定义代理前缀").Placeholder("https://镜像地址/").Width(260).MaxWidthPercent(100).OnSubmit(saveCustom).Changed() {
					s.proxyEditing, s.proxyError = true, ""
				}
				if actionButton(c, "保存代理").Clicked() {
					saveCustom()
				}
			})
		})
	})
	if s.proxyError != "" {
		errorText(c, s.proxyError).Margin(0, rowInset)
	}
}

func (s *settings) saveUpdateProxy() {
	custom := s.customProxyDraft
	if s.proxySelection == "custom" {
		var err error
		custom, err = normalizeUpdateProxy(custom)
		if err != nil {
			s.proxyError = err.Error()
			return
		}
	}
	previous, previousCustom := s.config.UpdateProxy, s.config.CustomUpdateProxy
	s.config.UpdateProxy, s.config.CustomUpdateProxy = s.proxySelection, custom
	s.proxyEditing = true
	nextRevision := s.configRevision + 1
	s.saveConfigResult(func(err error) {
		if s.configRevision != nextRevision {
			return
		}
		if err != nil {
			s.config.UpdateProxy, s.config.CustomUpdateProxy = previous, previousCustom
			s.proxyError = "代理保存失败：" + err.Error()
			return
		}
		s.proxyEditing, s.proxyError = false, ""
	})
}
