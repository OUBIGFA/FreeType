package main

import (
	"context"
	"fmt"
	"github.com/oubigfa/freetype/windows/app/internal/ui"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDictionaryConversionDialogAndPersonalExport(t *testing.T) {
	s, b := newTestSettings()
	s.dicts = []Dictionary{{Name: "专业词", Entries: 2, Enabled: true}, {Name: "停用词库", Entries: 1, Enabled: false}}
	s.backend = conversionBackend{b}
	output := filepath.Join(t.TempDir(), "个人词表.tsv")
	s.saveFile = func(_, _ string) string { return output }
	view := open(t, s, "词库")
	if err := view.Click("词库导出与转换"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("学到的词") || !view.HasText("专业词") {
		t.Fatal("来源选择缺失")
	}
	if err := view.Click("转换并导出"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(output)
	if err != nil || !strings.Contains(string(content), "个人词") {
		t.Fatalf("个人词未导出：%s %v", content, err)
	}
	if !strings.Contains(s.conversionMessage, "已导出 1 条") {
		t.Fatal(s.conversionMessage)
	}
	for _, size := range [][2]int{{1000, 720}, {780, 540}} {
		s.openDictionaryConversion(false)
		tt := ui.NewTester(s.view, size[0], size[1])
		tt.Frame()
		button, ok := tt.Find("转换并导出")
		if !ok {
			t.Fatal("小窗口缺少导出按钮")
		}
		if button.Y < 0 || button.Y+button.H > float32(size[1]) {
			t.Fatalf("导出按钮越界：%+v", button)
		}
		if dir := os.Getenv("FREETYPE_SNAPSHOT_DIR"); dir != "" {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			file, err := os.Create(filepath.Join(dir, fmt.Sprintf("dictionary-conversion-%d.png", size[0])))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(file, tt.Image()); err != nil {
				t.Fatal(err)
			}
			file.Close()
		}
	}
	for _, dark := range []bool{false, true} {
		s.openDictionaryConversion(false)
		s.conversionSource = "file"
		s.conversionMessage = "导出失败：" + strings.Repeat("文件路径无法写入；", 30)
		s.conversionFailed = true
		tt := ui.NewTester(s.view, 780, 540)
		tt.SetDark(dark)
		tt.SetPreferences(ui.Preferences{TextScale: 1.5})
		tt.Frame()
		button, ok := tt.Find("转换并导出")
		if !ok || button.Y < 0 || button.Y+button.H > 540 {
			t.Fatalf("放大文字或长错误导致按钮越界：%+v", button)
		}
		if dir := os.Getenv("FREETYPE_SNAPSHOT_DIR"); dir != "" {
			saveUIFrame(t, fmt.Sprintf("dictionary-conversion-large-dark-%v", dark), tt)
		}
	}
}

type conversionBackend struct{ *fakeBackend }

func (b conversionBackend) Call(request Request) (Response, error) {
	if request["op"] == "export_dictionary_words" {
		err := os.WriteFile(request["path"].(string), []byte("个人词\tge ren ci\t3000\n"), 0600)
		return Response{OK: err == nil, Report: &ImportReport{Added: 1}}, err
	}
	return b.fakeBackend.Call(request)
}

func TestDictionaryConversionPreservesSourceAndOldOutputOnFailure(t *testing.T) {
	dir := t.TempDir()
	input, output := filepath.Join(dir, "输入 词库.tsv"), filepath.Join(dir, "结果.tsv")
	original := "重庆\tchong qing\t5000\n重行\tzhong hang\t10\nGitHub\tgithub\t50\n"
	if err := os.WriteFile(input, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(output, []byte("旧文件"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := convertDictionaryFile(context.Background(), dir, input, "self", "bad-format", output); err == nil {
		t.Fatal("未知格式应失败")
	}
	if b, _ := os.ReadFile(output); string(b) != "旧文件" {
		t.Fatal("失败覆盖了旧文件")
	}
	if _, err := convertDictionaryFile(context.Background(), dir, input, "self", "self", input); err == nil {
		t.Fatal("不能覆盖输入文件")
	}
	report, err := convertDictionaryFile(context.Background(), dir, input, "self", "self", output)
	if err != nil {
		t.Fatal(err)
	}
	if report.Exported != 3 {
		t.Fatalf("导出条数 %d", report.Exported)
	}
	if b, _ := os.ReadFile(output); string(b) != original {
		t.Fatalf("通用词表丢失内容：%s", b)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := convertDictionaryFile(cancelled, dir, input, "self", "self", output); err == nil {
		t.Fatal("已取消的操作不能写文件")
	}
	wide := "词库\tci ku\t4000000000\n"
	if err := os.WriteFile(input, []byte(wide), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := convertDictionaryFile(context.Background(), dir, input, "self", "self", output); err != nil {
		t.Fatal("通用词表应保留原权重", err)
	}
	if _, err := convertDictionaryFile(context.Background(), dir, input, "self", "sgpy", output); err == nil {
		t.Fatal("超出转换器整数范围的词频不能默默变成零")
	}
}

func TestDictionaryConversionRealFormatsAndPolyphonicReadings(t *testing.T) {
	resources := os.Getenv("FREETYPE_TEST_CONVERTER_RESOURCES")
	if resources == "" {
		t.Skip("真实转换矩阵由构建脚本提供固定引擎与独立运行时")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "输入 词库.tsv")
	if err := os.WriteFile(input, []byte("重庆\tchong qing\t5000\n银行\tyin hang\t100\n重行\tzhong hang\t10\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, format := range dictionaryFormats.Export {
		t.Run(format.ID, func(t *testing.T) {
			output := filepath.Join(dir, "freetype_export"+format.Extension)
			report, err := convertDictionaryFile(context.Background(), resources, input, "self", format.ID, output)
			if err != nil {
				t.Fatal(err)
			}
			if report.Exported <= 0 {
				t.Fatal("生成文件为空")
			}
			content, err := os.ReadFile(output)
			if err != nil || len(content) == 0 {
				t.Fatalf("无有效输出：%v", err)
			}
			if format.ID == "rime" && (!strings.Contains(string(content), "name: freetype_export") || !strings.Contains(string(content), "重庆\tchong qing\t5000")) {
				t.Fatalf("Rime 描述或多音字有误：%s", content)
			}
		})
	}
	for _, format := range []string{"scel", "sgpy", "qqpy", "win10mspyss", "rime"} {
		f, _ := findDictionaryFormat(dictionaryFormats.Export, format)
		output := filepath.Join(dir, "roundtrip"+f.Extension)
		if _, err := convertDictionaryFile(context.Background(), resources, input, "self", format, output); err != nil {
			t.Fatal(err)
		}
		back := filepath.Join(dir, "back-"+format+".tsv")
		if _, err := convertDictionaryFile(context.Background(), resources, output, format, "self", back); err != nil {
			t.Fatal(err)
		}
		content, _ := os.ReadFile(back)
		for _, want := range []string{"重庆\tchong qing\t", "银行\tyin hang\t", "重行\tzhong hang\t"} {
			if !strings.Contains(string(content), want) {
				t.Fatalf("%s 往返改变了完整读音：%s", format, content)
			}
		}
	}
	// A real parser failure must not replace a previously exported dictionary.
	broken, existing := filepath.Join(dir, "broken.scel"), filepath.Join(dir, "keep.tsv")
	if err := os.WriteFile(broken, []byte("not a scel file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("previous export"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := convertDictionaryFile(context.Background(), resources, broken, "scel", "self", existing); err == nil {
		t.Fatal("损坏的真实输入应失败")
	}
	if content, _ := os.ReadFile(existing); string(content) != "previous export" {
		t.Fatal("转换器失败破坏了原文件")
	}
}
