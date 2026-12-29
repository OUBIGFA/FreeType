package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/oubigfa/freetype/windows/app/internal/ui"
)

type fontFace struct {
	Name   string
	Weight int
	File   string
	Index  uint32
}

type familyFaces struct {
	Default string
	Faces   []fontFace
}

// DirectWrite supplies the installed face names. Keep unfamiliar names as the designer wrote them.
var faceLabels = map[string]struct {
	label string
	order int
}{
	"thin": {"极细", 100}, "extralight": {"特细", 200}, "light": {"细体", 300},
	"regular": {"常规", 400}, "medium": {"中等", 500}, "semibold": {"半粗", 600},
	"bold": {"粗体", 700}, "extrabold": {"加粗", 800}, "heavy": {"特粗", 900}, "black": {"黑体（Black）", 900},
}

func (f fontFace) description() (string, int) {
	key := strings.ToLower(strings.ReplaceAll(f.Name, " ", ""))
	if item, ok := faceLabels[key]; ok {
		return item.label, item.order
	}
	return f.Name, f.Weight
}

func readFamilyFaces(exe, family string) (familyFaces, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, exe, "--font-faces", family).Output()
	var catalog familyFaces
	if err != nil {
		return catalog, err
	}
	if err = json.Unmarshal(data, &catalog); err != nil {
		return catalog, err
	}
	sort.SliceStable(catalog.Faces, func(i, j int) bool {
		_, a := catalog.Faces[i].description()
		_, b := catalog.Faces[j].description()
		return a < b
	})
	return catalog, nil
}

// A family with duplicate numeric weights needs a private preview alias for the exact file.
const previewFacePrefix = "FreeType Preview/"

var previewFaces = struct {
	sync.Mutex
	loaded map[string]bool
}{loaded: make(map[string]bool)}

func registerPreviewFace(family string, f fontFace) (string, error) {
	alias := previewFacePrefix + family + "/" + f.Name
	previewFaces.Lock()
	defer previewFaces.Unlock()
	if previewFaces.loaded[alias] {
		return alias, nil
	}
	data, err := os.ReadFile(f.File)
	if err != nil {
		return "", err
	}
	if len(data) >= 12 && string(data[:4]) == "ttcf" {
		// TTC table offsets are absolute. Expose only the selected face to the preview alias.
		count := binary.BigEndian.Uint32(data[8:12])
		if f.Index >= count || uint64(count) > uint64(len(data)-12)/4 {
			return "", fmt.Errorf("字体集合缺少款式 %s", f.Name)
		}
		offset := 12 + int(f.Index)*4
		copy(data[12:16], data[offset:offset+4])
		binary.BigEndian.PutUint32(data[8:12], 1)
	}
	if err = ui.RegisterFont(data, alias); err != nil {
		return "", err
	}
	previewFaces.loaded[alias] = true
	return alias, nil
}

func (s *settings) candidateFace() (fontFace, string) {
	family := s.config.FontFamily
	if s.faceFamily != family {
		s.faceFamily, s.faces, s.faceError = family, familyFaces{}, ""
		if s.loadFaces != nil {
			s.background(func() func() {
				faces, err := s.loadFaces(family)
				return func() {
					if s.faceFamily == family {
						s.faces = faces
						if err != nil {
							s.faceError = "读取字体粗细失败"
						}
					}
				}
			})
		}
	}
	current := fontFace{Name: s.faces.Default, Weight: 400}
	for _, f := range s.faces.Faces {
		if f.Name == s.config.FontFace {
			current = f
			break
		}
		if f.Name == s.faces.Default {
			current = f
		}
	}
	if current.File == "" {
		return current, family
	}
	alias, err := registerPreviewFace(family, current)
	if err != nil {
		s.faceError = "读取预览字体失败"
		return current, family
	}
	return current, alias
}
