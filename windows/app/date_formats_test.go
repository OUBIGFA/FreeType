package main

import (
	"fmt"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type dateBackend struct {
	*fakeBackend
	invalid bool
}

func TestDateFormatsDialogSmallWindowAndLargeText(t *testing.T) {
	for _, scale := range []float32{1, 1.5} {
		for _, dark := range []bool{false, true} {
			s, _ := newTestSettings()
			s.page = "features"
			s.openDateFormats()
			s.dateFormatsPreview = "2026年12月1日\n2026-12-01\n2026/12/01\n2026.12.01\n20261201\n12月1日\n2026年12月1日 星期二"
			view := ui.NewTester(s.view, 780, 540)
			view.SetDark(dark)
			view.SetPreferences(ui.Preferences{TextScale: scale})
			view.Frame()
			saveUIFrame(t, fmt.Sprintf("date-formats-small-%g-%t", scale, dark), view)
			for _, label := range []string{"日期格式列表", "预览", "保存", "取消"} {
				rect, ok := view.Find(label)
				if !ok || rect.X < 0 || rect.Y < 0 || rect.X+rect.W > 780 || rect.Y+rect.H > 540 {
					t.Errorf("%g %t %s outside window: %+v", scale, dark, label, rect)
				}
			}
		}
	}
}

func (b dateBackend) Call(r Request) (Response, error) {
	if r["op"] == "preview_date_formats" {
		if b.invalid {
			return Response{OK: false, Error: "第 1 行：日期格式无效"}, nil
		}
		return Response{OK: true, DateFormatPreview: []string{"01/12/2026", "2026年12月1日"}}, nil
	}
	return b.fakeBackend.Call(r)
}

func TestDateFormatsEditorKeepsDraftOnValidationAndSaveFailures(t *testing.T) {
	s, b := newTestSettings()
	before := append([]string(nil), s.config.DateFormats...)
	s.backend = dateBackend{b, true}
	s.openDateFormats()
	s.dateFormatsText = "%Q"
	s.submitDateFormats(true)
	if !s.dateFormatsOpen || s.dateFormatsError == "" || !reflect.DeepEqual(s.config.DateFormats, before) {
		t.Fatal("invalid draft must stay open without changing settings")
	}
	s.backend = dateBackend{b, false}
	s.dateFormatsText = "%d/%m/%Y\n%Y年%-m月%-d日"
	b.failRequest = "set_config"
	s.submitDateFormats(true)
	if !s.dateFormatsOpen || s.dateFormatsError == "" || !reflect.DeepEqual(s.config.DateFormats, before) {
		t.Fatal("save failure must preserve draft and confirmed settings")
	}
	b.failRequest = ""
	s.submitDateFormats(true)
	if s.dateFormatsOpen || !reflect.DeepEqual(b.config.DateFormats, []string{"%d/%m/%Y", "%Y年%-m月%-d日"}) {
		t.Fatalf("formats not saved: %+v", b.config.DateFormats)
	}
}

func TestDateFormatsEditorPreviewAndSnapshot(t *testing.T) {
	s, b := newTestSettings()
	s.backend = dateBackend{b, false}
	s.page = "features"
	s.openDateFormats()
	s.submitDateFormats(false)
	view := ui.NewTester(s.view, 1000, 760)
	view.Frame()
	if !view.HasText("01/12/2026\n2026年12月1日") {
		t.Fatal("service preview missing")
	}
	if directory := os.Getenv("FREETYPE_SNAPSHOT_DIR"); directory != "" {
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		file, err := os.Create(filepath.Join(directory, "date-formats.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := png.Encode(file, view.Image()); err != nil {
			t.Fatal(err)
		}
	}
	if err := view.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if s.dateFormatsOpen {
		t.Fatal("cancel did not close editor")
	}
}
