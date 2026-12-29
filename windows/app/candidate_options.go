package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

type CandidateOption struct {
	ID    string `json:"id"`
	Group string `json:"group"`
	Text  string `json:"text"`
}

// 只在首次展开或自定义日期格式改变后读取示例；每次勾选走设置页原有自动保存。
func (s *settings) loadCandidateOptions() {
	if s.candidateOptionsBusy || s.candidateOptionsError != "" ||
		(s.candidateOptionsLoaded && slices.Equal(s.candidateOptionsFormats, s.config.DateFormats)) {
		return
	}
	formats := slices.Clone(s.config.DateFormats)
	s.candidateOptionsBusy = true
	s.background(func() func() {
		response, err := s.backend.Call(op("get_candidate_options"))
		if err == nil && !response.OK {
			err = fmt.Errorf("%s", response.Error)
		}
		return func() {
			s.candidateOptionsBusy = false
			if !slices.Equal(formats, s.config.DateFormats) {
				return
			}
			if err != nil {
				s.candidateOptionsError = err.Error()
				return
			}
			s.candidateOptions, s.candidateOptionsFormats = response.CandidateOptions, formats
			s.candidateOptionsLoaded = true
		}
	})
}

func (s *settings) setCandidateOption(id string, enabled bool) {
	if enabled {
		s.config.HiddenCandidateOptions = slices.DeleteFunc(s.config.HiddenCandidateOptions, func(v string) bool { return v == id })
	} else if !slices.Contains(s.config.HiddenCandidateOptions, id) {
		s.config.HiddenCandidateOptions = append(s.config.HiddenCandidateOptions, id)
	}
}

// 同模糊音：直接在开关下展示按触发词分组的复选框，不另开弹窗。
func (s *settings) candidateOptionsControls(c *ui.Context, kind string) bool {
	changed := false
	subContent(c, func() {
		if s.candidateOptionsError != "" {
			errorText(c, s.candidateOptionsError)
			if actionButton(c, "重新读取候选").Clicked() {
				s.candidateOptionsError = ""
				s.loadCandidateOptions()
			}
			return
		}
		if !s.candidateOptionsLoaded {
			caption(c, "正在读取候选")
			return
		}
		groups := []string{}
		for _, option := range s.candidateOptions {
			if (kind == "symbol") != strings.HasPrefix(option.ID, "symbol:") {
				continue
			}
			if !slices.Contains(groups, option.Group) {
				groups = append(groups, option.Group)
			}
		}
		for _, group := range groups {
			ui.Text(c, group).FontSize(textSize(c, fontBody)).TextColor(colors(c).muted)
			ui.Row(c).FillWidth().Wrap().GapX(space4).GapY(space3).Children(func() {
				for _, option := range s.candidateOptions {
					if option.Group != group {
						continue
					}
					enabled := !slices.Contains(s.config.HiddenCandidateOptions, option.ID)
					width := max(candidateDateOptionWidth, textSize(c, candidateDateOptionWidth))
					if kind == "symbol" {
						width = max(candidateSymbolOptionWidth, textSize(c, candidateSymbolOptionWidth))
					}
					ui.Row(c.Key(option.ID)).Width(width).MaxWidthPercent(100).Gap(space2).AlignItems(ui.Start).Children(func() {
						if checkbox(c, &enabled, "").Label("候选 " + group + " " + option.Text).Changed() {
							s.setCandidateOption(option.ID, enabled)
							changed = true
						}
						if ui.Text(c, option.Text).Wrap().Grow(1).Clicked() {
							s.setCandidateOption(option.ID, !enabled)
							changed = true
						}
					})
				}
			})
		}
	})
	return changed
}
