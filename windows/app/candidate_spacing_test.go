package main

import (
	"fmt"
	"testing"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

func TestCandidateSpacingControlsSaveAndRestore(t *testing.T) {
	s, backend := newTestSettings()
	s.page = "candidates"
	view := ui.NewTester(s.view, 1000, 2400)
	view.Frame()
	if err := view.Click("紧凑"); err != nil {
		t.Fatal(err)
	}
	want := CandidateSpacing{WindowX: 4, WindowY: 4, ItemX: 3, ItemY: 1}
	if backend.config.CandidateSpacing != want {
		t.Fatalf("紧凑间距未保存：%+v", backend.config.CandidateSpacing)
	}
	s.refresh()
	if s.config.CandidateSpacing != want {
		t.Fatal("重新读取设置后间距丢失")
	}
	if err := view.Click("恢复默认间距"); err != nil {
		t.Fatal(err)
	}
	if backend.config.CandidateSpacing != defaultCandidateSpacing() {
		t.Fatal("未恢复原有间距")
	}
	saveUIFrame(t, "candidate-spacing-settings", view)
}

func TestCandidateSpacingPreviewShrinksBothLayouts(t *testing.T) {
	for _, horizontal := range []bool{true, false} {
		for _, dark := range []bool{false, true} {
			s, _ := newTestSettings()
			s.config.Horizontal = horizontal
			s.config.PageSize = 3
			view := ui.NewTester(s.candidatePreview, 900, 600)
			view.SetDark(dark)
			view.Frame()
			before, ok := view.Find("候选预览窗口")
			if !ok {
				t.Fatal("缺少候选预览")
			}
			s.config.CandidateSpacing = CandidateSpacing{WindowX: 4, WindowY: 4, ItemX: 3, ItemY: 1}
			view.Frame()
			after, ok := view.Find("候选预览窗口")
			if !ok || after.W >= before.W || after.H >= before.H {
				t.Fatalf("紧凑预览未变小：%+v -> %+v", before, after)
			}
			saveUIFrame(t, fmt.Sprintf("candidate-spacing-%t-%t", horizontal, dark), view)
		}
	}
}
