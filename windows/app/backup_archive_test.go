package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Exercise the settings export through an isolated real service, with four independently editable files.
func TestRealSettingsArchiveAndSingleDictionaryReplacement(t *testing.T) {
	client, _ := isolatedService(t)
	root := t.TempDir()
	profile := os.Getenv("FREETYPE_DATA_DIR")
	dir := filepath.Join(profile, "dicts")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	names := []string{"药典", "化学", "地方名", "设备"}
	var words strings.Builder
	for i := 0; words.Len() < 5_000_000; i++ {
		fmt.Fprintf(&words, "测试%d\tce'shi\t1000\n", i)
	}
	original := words.String()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte(original), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := newSettings(client, "0.0.1")
	s.syncDir = root
	s.inline = true
	path := filepath.Join(root, "备份.zip")

	input, err := newPipeClient()
	if err != nil {
		t.Fatal(err)
	}
	defer input.close()
	if _, err = input.Call(op("hello", "session", true, "app", "notepad.exe")); err != nil {
		t.Fatal(err)
	}
	cycle := func() []time.Duration {
		var samples []time.Duration
		for _, r := range "nihao " {
			start := time.Now()
			_, err := input.Call(op("key", "key", map[string]any{"keysym": int(r), "modifiers": 0, "test": false}))
			if err != nil {
				t.Fatal(err)
			}
			samples = append(samples, time.Since(start))
		}
		return samples
	}
	var baseline, busy []time.Duration
	for i := 0; i < 12; i++ {
		baseline = append(baseline, cycle()...)
	}
	done := make(chan error, 1)
	go func() { _, err := s.exportSettingsBackup(path, []string{"dictionaries"}, ""); done <- err }()
exporting:
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			break exporting
		default:
			busy = append(busy, cycle()...)
		}
	}
	p95 := func(s []time.Duration) time.Duration { slices.Sort(s); return s[(len(s)-1)*95/100] }
	if len(busy) == 0 {
		t.Fatal("导出期间没有采到按键")
	}
	normal, underLoad := p95(baseline), p95(busy)
	t.Logf("4 × %d bytes. Key latency P95 idle %v (%d keys), exporting %v (%d keys)", len(original), normal, len(baseline), underLoad, len(busy))
	if underLoad > max(20*time.Millisecond, 3*normal) {
		t.Fatalf("导出期间按键延迟过高：%s", underLoad)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != len(names)+1 {
		t.Fatalf("应有四份词表和一份清单，实际 %d", len(z.File))
	}
	for _, f := range z.File {
		if f.Method != zip.Store {
			t.Fatal("备份应不压缩", f.Name)
		}
		if f.Name == "manifest.json" {
			continue
		}
		stem := strings.TrimSuffix(strings.TrimPrefix(f.Name, "dictionaries/"), ".txt")
		if !slices.Contains(names, stem) {
			t.Fatal("未知词库", f.Name)
		}
		reader, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || string(b) != original {
			t.Fatal("词库内容有变化", f.Name, err)
		}
	}
	call := func(req Request) Response {
		r, err := client.Call(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	edited := filepath.Join(root, "新版药品.txt")
	call(op("export_dictionary", "name", names[0], "path", edited))
	if out, err := os.ReadFile(edited); err != nil || string(out) != original {
		t.Fatal("单库导出失真", err)
	}
	if err := os.WriteFile(edited, []byte("新药\txin'yao\t900\n错误\t?\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = client.Call(op("replace_dictionary", "name", names[0], "path", edited)); err == nil {
		t.Fatal("有错行时不应替换原库")
	}
	old, err := os.ReadFile(filepath.Join(dir, names[0]+".txt"))
	if err != nil || string(old) != original {
		t.Fatal("失败时没有保留原库")
	}
	if err := os.WriteFile(edited, []byte("新药\txin'yao\t900\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r := call(op("replace_dictionary", "name", names[0], "path", edited))
	if r.Report == nil || r.Report.Added != 1 {
		t.Fatal("替换结果不正确", r)
	}
	current, err := os.ReadFile(filepath.Join(dir, names[0]+".txt"))
	if err != nil || !bytes.Contains(current, []byte("新药\txin'yao\t900")) || bytes.Contains(current, []byte("测试")) {
		t.Fatal("替换没有应用")
	}
	for _, name := range names[1:] {
		b, err := os.ReadFile(filepath.Join(dir, name+".txt"))
		if err != nil || string(b) != original {
			t.Fatal("替换影响了其他词库", name)
		}
	}
	// 用同一份备份走真实服务的校验和恢复。
	s.inspectSettingsBackupFile(path, "")()
	if !s.confirmRestore || !strings.Contains(s.restoreSummary, "4 份词库") {
		t.Fatalf("备份无法恢复：%s %s", s.notice, s.restoreSummary)
	}
	s.importSettingsBackup(path)
	// 等待恢复触发的同步登记完成，再关闭隔离服务。
	call(op("export_settings", "path", filepath.Join(root, "drained.json"), "parts", []string{}))
	if !strings.HasPrefix(s.notice, "已导入备份") {
		t.Fatal(s.notice)
	}
	for _, name := range names {
		b, err := os.ReadFile(filepath.Join(dir, name+".txt"))
		if err != nil || string(b) != original {
			t.Fatal("整包恢复未还原词表", name, err)
		}
	}
}

func TestArchiveRejectsIncompleteOrAmbiguousContents(t *testing.T) {
	for _, tc := range []struct {
		name            string
		listed, members []string
	}{
		{"缺失词库", []string{"dictionaries/药典.txt"}, nil},
		{"重复词库", []string{"dictionaries/药典.txt"}, []string{"dictionaries/药典.txt", "dictionaries/药典.txt"}},
		{"未登记文件", nil, []string{"dictionaries/药典.txt"}},
		{"路径无效", []string{"dictionaries/../药典.txt"}, []string{"dictionaries/../药典.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var raw bytes.Buffer
			w := zip.NewWriter(&raw)
			m := archiveManifest{Format: archiveFormat, Version: 1, HasDictionaries: true, Files: append([]string{}, tc.listed...)}
			dst, err := w.Create("manifest.json")
			if err != nil {
				t.Fatal(err)
			}
			if err = json.NewEncoder(dst).Encode(m); err != nil {
				t.Fatal(err)
			}
			for _, name := range tc.members {
				if _, err = w.Create(name); err != nil {
					t.Fatal(err)
				}
			}
			if err = w.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err = unpackSettingsArchive(raw.Bytes()); err == nil {
				t.Fatal("应拒绝无效备份")
			}
		})
	}
}
