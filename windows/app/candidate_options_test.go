package main

import (
	"fmt"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"slices"
	"testing"
)

type candidateOptionsBackend struct{ *fakeBackend }

func (b candidateOptionsBackend) Call(r Request) (Response, error) {
	if r["op"] == "get_candidate_options" {
		return Response{OK: true, CandidateOptions: []CandidateOption{
			{ID: "date:%Y-%m-%d", Group: "日期", Text: "2026-12-08"},
			{ID: "time:%H:%M", Group: "时间", Text: "09:05"},
			{ID: "time:%H:%M:%S", Group: "时间", Text: "09:05:07"},
			{ID: "datetime:%Y/%m/%d %H:%M", Group: "日期和时间", Text: "2026/12/08 09:05"},
			{ID: "symbol:积分:∫", Group: "积分", Text: "∫"},
			{ID: "symbol:积分:∰", Group: "积分", Text: "∰"},
			{ID: "symbol:括号:（）", Group: "括号", Text: "（）"},
		}}, nil
	}
	return b.fakeBackend.Call(r)
}

func TestCandidateOptionsInlineSaveAndRestore(t *testing.T) {
	s, b := newTestSettings()
	s.backend = candidateOptionsBackend{b}
	s.page = "features"
	s.loadCandidateOptions()
	view := ui.NewTester(s.view, 1200, 4200)
	view.Frame()
	if err := view.Click("候选 时间 09:05:07"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.config.HiddenCandidateOptions, "time:%H:%M:%S") {
		t.Fatal("勾选未自动保存")
	}
	s.refresh()
	view.Frame()
	if !slices.Contains(s.config.HiddenCandidateOptions, "time:%H:%M:%S") {
		t.Fatal("重新读取丢失选择")
	}
	if err := view.Click("候选 时间 09:05:07"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(b.config.HiddenCandidateOptions, "time:%H:%M:%S") {
		t.Fatal("重新勾选未自动保存")
	}
	if err := view.Click("候选 日期和时间 2026/12/08 09:05"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.config.HiddenCandidateOptions, "datetime:%Y/%m/%d %H:%M") {
		t.Fatal("日期和时间组合格式未自动保存")
	}
	if err := view.Click("候选 积分 ∰"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.config.HiddenCandidateOptions, "symbol:积分:∰") {
		t.Fatal("积分候选未自动保存")
	}
	if view.HasText("选择候选") || view.HasText("选择表情") || view.HasText("保存") {
		t.Fatal("必须直接展开，不使用选择弹窗")
	}
}

func TestCandidateOptionsInlineWrapAndParentSwitch(t *testing.T) {
	for _, scale := range []float32{1, 1.5} {
		for _, dark := range []bool{false, true} {
			s, b := newTestSettings()
			s.backend = candidateOptionsBackend{b}
			s.loadCandidateOptions()
			view := ui.NewTester(func(c *ui.Context) { s.candidateOptionsControls(c, "datetime") }, 480, 620)
			view.SetDark(dark)
			view.SetPreferences(ui.Preferences{TextScale: scale})
			view.Frame()
			saveUIFrame(t, fmt.Sprintf("inline-candidates-%g-%t", scale, dark), view)
			for _, label := range []string{"候选 日期 2026-12-08", "候选 时间 09:05", "候选 时间 09:05:07", "候选 日期和时间 2026/12/08 09:05"} {
				r, ok := view.Find(label)
				if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 480 || r.Y+r.H > 620 {
					t.Errorf("%s 超出窗口 %+v", label, r)
				}
			}
		}
	}
	s, b := newTestSettings()
	s.backend = candidateOptionsBackend{b}
	s.page = "features"
	s.config.DateTime = false
	view := ui.NewTester(s.view, 1200, 4200)
	view.Frame()
	if _, ok := view.Find("候选 时间 09:05"); ok {
		t.Fatal("关闭日期时间后应收起子项")
	}
	s.config.DateTime = true
	view.Frame()
	if _, ok := view.Find("候选 时间 09:05"); !ok {
		t.Fatal("开启日期时间后应直接展开")
	}
}
