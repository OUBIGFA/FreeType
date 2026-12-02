package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// The manifest lists expected files so a missing dictionary cannot silently clear local data.
// HasDictionaries distinguishes an empty collection from a category omitted on export.
type archiveManifest struct {
	Format          string   `json:"format"`
	Version         int      `json:"version"`
	Files           []string `json:"files"`
	HasDictionaries bool     `json:"has_dictionaries"`
}

type archiveDictionary struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

const archiveFormat = "freetype-settings-archive"

// 压缩成员需限制展开量；FreeType 自己输出的 Store 成员以实际 ZIP 字节数为界。
const maxInflatedBackup = 512 << 20

func dictMember(name string) (string, error) {
	// Dictionary names are a single Windows filename, even when reading a ZIP made elsewhere.
	if name == "" || !filepath.IsLocal(name+".txt") || strings.ContainsAny(name, "/\\:<>\"|?*") || strings.TrimRight(name, ". ") != name {
		return "", fmt.Errorf("无效词库名 %q", name)
	}
	return "dictionaries/" + name + ".txt", nil
}

func writeSettingsArchive(out io.Writer, document map[string]json.RawMessage) error {
	if string(document["format"]) != `"freetype-settings"` || string(document["version"]) != "1" {
		return fmt.Errorf("不支持的设置备份版本")
	}
	w := zip.NewWriter(out)
	m := archiveManifest{Format: archiveFormat, Version: 1, Files: []string{}}
	add := func(name string, data []byte) error {
		dst, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err == nil {
			_, err = dst.Write(data)
		}
		return err
	}
	for _, part := range backupParts {
		for _, field := range part.fields {
			raw, present := document[field]
			if !present {
				continue
			}
			switch field {
			case "dictionaries":
				var dicts []archiveDictionary
				if err := json.Unmarshal(raw, &dicts); err != nil {
					return err
				}
				m.HasDictionaries = true
				for _, d := range dicts {
					name, err := dictMember(d.Name)
					if err != nil {
						return err
					}
					if err := add(name, []byte(d.Text)); err != nil {
						return err
					}
					m.Files = append(m.Files, name)
				}
			case "main_lexicon":
				if string(raw) == "null" {
					continue
				}
				var main string
				if err := json.Unmarshal(raw, &main); err != nil {
					return err
				}
				if err := add("main-lexicon.tsv", []byte(main)); err != nil {
					return err
				}
				m.Files = append(m.Files, "main-lexicon.tsv")
			default:
				name := field + ".json"
				if err := add(name, append(raw[:len(raw):len(raw)], '\n')); err != nil {
					return err
				}
				m.Files = append(m.Files, name)
			}
		}
	}
	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := add("manifest.json", manifest); err != nil {
		return err
	}
	return w.Close()
}

// Read members in memory, never extract archive paths onto the user's filesystem.
// The server validates the assembled data with the same rules as legacy backups.
func unpackSettingsArchive(raw []byte) ([]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, err
	}
	files := make(map[string]*zip.File)
	var stored, inflated uint64
	for _, f := range z.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Method == zip.Store {
			if f.UncompressedSize64 != f.CompressedSize64 || f.UncompressedSize64 > uint64(len(raw))-stored {
				return nil, fmt.Errorf("备份文件大小无效")
			}
			stored += f.UncompressedSize64
		} else {
			if f.UncompressedSize64 > maxInflatedBackup-inflated {
				return nil, fmt.Errorf("压缩内容展开后超过 512 MiB")
			}
			inflated += f.UncompressedSize64
		}
		if files[f.Name] != nil {
			return nil, fmt.Errorf("备份中有重名文件 %q", f.Name)
		}
		files[f.Name] = f
	}
	read := func(name string) ([]byte, error) {
		f := files[name]
		if f == nil {
			return nil, fmt.Errorf("备份缺少文件或重复引用 %q", name)
		}
		delete(files, name)
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		data, err := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
		if err != nil {
			return nil, fmt.Errorf("读取 %s 失败：%w", name, err)
		}
		if uint64(len(data)) != f.UncompressedSize64 || !utf8.Valid(data) {
			return nil, fmt.Errorf("%s 不是完整的 UTF-8 文件", name)
		}
		return bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), nil
	}
	b, err := read("manifest.json")
	if err != nil {
		return nil, err
	}
	var m archiveManifest
	if err := json.Unmarshal(b, &m); err != nil || m.Format != archiveFormat || m.Version != 1 || m.Files == nil {
		return nil, fmt.Errorf("不支持的 FreeType 备份清单")
	}
	document := map[string]any{"format": "freetype-settings", "version": 1}
	dicts := []archiveDictionary{}
	for _, name := range m.Files {
		data, err := read(name)
		if err != nil {
			return nil, err
		}
		switch {
		case strings.HasPrefix(name, "dictionaries/") && strings.HasSuffix(name, ".txt"):
			stem := strings.TrimSuffix(strings.TrimPrefix(name, "dictionaries/"), ".txt")
			if _, err := dictMember(stem); err != nil || !m.HasDictionaries {
				return nil, fmt.Errorf("备份词库条目无效：%s", name)
			}
			dicts = append(dicts, archiveDictionary{Name: stem, Text: string(data)})
		case name == "main-lexicon.tsv" && m.HasDictionaries:
			document["main_lexicon"] = string(data)
		default:
			field, ok := strings.CutSuffix(name, ".json")
			valid := ok && field != "dictionaries" && field != "main_lexicon" && slices.ContainsFunc(backupParts, func(part backupCategory) bool { return slices.Contains(part.fields, field) })
			if !valid || !json.Valid(data) {
				return nil, fmt.Errorf("无效备份文件：%s", name)
			}
			document[field] = json.RawMessage(data)
		}
	}
	if len(files) != 0 {
		return nil, fmt.Errorf("备份中有清单未列出的文件")
	}
	if m.HasDictionaries {
		document["dictionaries"] = dicts
	}
	if len(document) == 2 {
		return nil, fmt.Errorf("备份没有包含数据")
	}
	return json.Marshal(document)
}
