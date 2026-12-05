package mascot

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const MaxSpots = 24

// CatSpot represents one ellipse marking painted onto the head or body fur texture.
type CatSpot struct {
	Part     string  `json:"part"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	RX       float64 `json:"rx"`
	RY       float64 `json:"ry"`
	Rotation float64 `json:"rotation"`
	Color    string  `json:"color"`
	Opacity  float64 `json:"opacity"`
}

// DefaultCatSpot returns upstream 7paws's default spot values.
func DefaultCatSpot() CatSpot {
	return CatSpot{
		Part:     "body",
		X:        0.5,
		Y:        0.5,
		RX:       0.08,
		RY:       0.08,
		Rotation: 0,
		Color:    "#ffffff",
		Opacity:  1.0,
	}
}

// Normalize clamps every field of a spot into the valid texture range.
func (s *CatSpot) Normalize() {
	if s.Part != "head" {
		s.Part = "body"
	}
	s.X = clampFloat(s.X, 0, 1, 0.5)
	s.Y = clampFloat(s.Y, 0, 1, 0.5)
	s.RX = clampFloat(s.RX, 0.005, 0.6, 0.08)
	s.RY = clampFloat(s.RY, 0.005, 0.6, 0.08)
	if math.IsNaN(s.Rotation) || math.IsInf(s.Rotation, 0) {
		s.Rotation = 0
	} else {
		s.Rotation = math.Mod(s.Rotation, 360)
		if s.Rotation < 0 {
			s.Rotation += 360
		}
	}
	s.Color = NormalizeHexColor(s.Color, "#ffffff")
	s.Opacity = clampFloat(s.Opacity, 0, 1, 1.0)
}

func clampFloat(value, lo, hi, fallback float64) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fallback
	}
	if value < lo {
		return lo
	}
	if value > hi {
		return hi
	}
	return value
}

// UnmarshalJSON applies DefaultCatSpot for omitted fields such as opacity.
func (s *CatSpot) UnmarshalJSON(data []byte) error {
	type alias CatSpot
	aux := alias(DefaultCatSpot())
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*s = CatSpot(aux)
	s.Normalize()
	return nil
}

// CustomCat holds a user-created or MCP-created custom cat definition.
type CustomCat struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Fur     string    `json:"fur"`
	Patch   string    `json:"patch"`
	Accent  string    `json:"accent"`
	Eye     string    `json:"eye"`
	Eye2    string    `json:"eye2"`
	Pattern string    `json:"pattern"`
	Spots   []CatSpot `json:"spots"`
}

// DefaultCustomCat returns the default palette for a newly created custom cat.
func DefaultCustomCat() CustomCat {
	return CustomCat{
		ID:      "",
		Name:    "我的猫",
		Fur:     "#151515",
		Patch:   "#f8f6ef",
		Accent:  "#e9973f",
		Eye:     "#e2b93b",
		Eye2:    "#e2b93b",
		Pattern: "bicolor",
		Spots:   []CatSpot{},
	}
}

// UnmarshalJSON fills omitted fields with defaults (including eye2 -> eye fallback).
func (c *CustomCat) UnmarshalJSON(data []byte) error {
	type alias CustomCat
	aux := alias(DefaultCustomCat())
	aux.Eye2 = ""
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*c = CustomCat(aux)
	c.Normalize()
	if strings.TrimSpace(aux.ID) == "" {
		c.ID = ""
	}
	return nil
}

// SanitizeCatID normalizes a cat identifier to a 1..32-char lowercase ASCII slug.
func SanitizeCatID(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	trimmed := strings.Trim(b.String(), "-")
	runes := []rune(trimmed)
	if len(runes) > 32 {
		runes = runes[:32]
	}
	out := string(runes)
	if out == "" {
		return "my-cat"
	}
	return out
}

// Normalize validates and clamps all fields of a CustomCat.
func (c *CustomCat) Normalize() {
	fallback := DefaultCustomCat()
	c.ID = SanitizeCatID(c.ID)
	name := strings.TrimSpace(c.Name)
	if name == "" {
		c.Name = fallback.Name
	} else {
		runes := []rune(name)
		if len(runes) > 16 {
			runes = runes[:16]
		}
		c.Name = string(runes)
	}
	c.Fur = NormalizeHexColor(c.Fur, fallback.Fur)
	c.Patch = NormalizeHexColor(c.Patch, fallback.Patch)
	c.Accent = NormalizeHexColor(c.Accent, fallback.Accent)
	c.Eye = NormalizeHexColor(c.Eye, fallback.Eye)
	c.Eye2 = NormalizeHexColor(c.Eye2, c.Eye)
	switch c.Pattern {
	case "solid", "bicolor", "tabby", "calico":
	default:
		c.Pattern = fallback.Pattern
	}
	if len(c.Spots) > MaxSpots {
		c.Spots = c.Spots[:MaxSpots]
	}
	if c.Spots == nil {
		c.Spots = []CatSpot{}
	}
	for i := range c.Spots {
		c.Spots[i].Normalize()
	}
}

// CatsPath returns the cats.json path inside dataDir.
func CatsPath(dataDir string) string {
	return filepath.Join(dataDir, "cats.json")
}

// LoadCustomCats reads cats.json from dataDir, returning an empty slice if missing or unreadable.
func LoadCustomCats(dataDir string) []CustomCat {
	cats, ok := TryLoadCustomCats(dataDir)
	if !ok {
		return []CustomCat{}
	}
	return cats
}

// TryLoadCustomCats returns (nil, false) when cats.json exists but cannot be parsed.
func TryLoadCustomCats(dataDir string) ([]CustomCat, bool) {
	path := CatsPath(dataDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []CustomCat{}, true
		}
		return nil, false
	}
	var parsed []CustomCat
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, false
	}
	seen := make(map[string]struct{}, len(parsed))
	out := make([]CustomCat, 0, len(parsed))
	for _, cat := range parsed {
		cat.Normalize()
		if IsBuiltinCoat(cat.ID) {
			continue
		}
		if _, dup := seen[cat.ID]; dup {
			continue
		}
		seen[cat.ID] = struct{}{}
		out = append(out, cat)
	}
	return out, true
}

// SaveCustomCats atomically persists cats.json inside dataDir.
func SaveCustomCats(dataDir string, cats []CustomCat) error {
	if cats == nil {
		cats = []CustomCat{}
	}
	data, err := json.MarshalIndent(cats, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(CatsPath(dataDir), data)
}

// UniqueCatID generates a unique slug that does not collide with built-in or existing custom cats.
func UniqueCatID(base string, existing []CustomCat) string {
	slug := SanitizeCatID(base)
	free := func(candidate string) bool {
		if IsBuiltinCoat(candidate) {
			return false
		}
		for _, c := range existing {
			if c.ID == candidate {
				return false
			}
		}
		return true
	}
	if free(slug) {
		return slug
	}
	for n := 2; ; n++ {
		suffix := fmt.Sprintf("-%d", n)
		candidate := slug[:min(len(slug), 32-len(suffix))] + suffix
		if free(candidate) {
			return candidate
		}
	}
}

// UpsertCustomCat inserts or replaces a custom cat and writes cats.json.
func UpsertCustomCat(dataDir string, list *[]CustomCat, cat CustomCat) (CustomCat, error) {
	var saved CustomCat
	err := withStoreLock(dataDir, func() error {
		current, ok := TryLoadCustomCats(dataDir)
		if !ok {
			return fmt.Errorf("自定义猫无法读取；原文件已保留")
		}
		var err error
		saved, err = upsertCustomCat(dataDir, &current, cat)
		if err == nil {
			*list = current
		}
		return err
	})
	return saved, err
}

func upsertCustomCat(dataDir string, list *[]CustomCat, cat CustomCat) (CustomCat, error) {
	if strings.TrimSpace(cat.ID) == "" {
		cat.ID = UniqueCatID(cat.Name, *list)
	}
	cat.Normalize()
	if IsBuiltinCoat(cat.ID) {
		cat.ID = UniqueCatID(cat.ID+"-custom", *list)
	}
	next := append([]CustomCat(nil), (*list)...)
	replaced := false
	for i := range next {
		if next[i].ID == cat.ID {
			next[i] = cat
			replaced = true
			break
		}
	}
	if !replaced {
		next = append(next, cat)
	}
	if err := SaveCustomCats(dataDir, next); err != nil {
		return CustomCat{}, err
	}
	*list = next
	return cat, nil
}

// DeleteCustomCat removes a custom cat by id and writes cats.json.
func DeleteCustomCat(dataDir string, list *[]CustomCat, id string) (bool, error) {
	var removed bool
	err := withStoreLock(dataDir, func() error {
		current, ok := TryLoadCustomCats(dataDir)
		if !ok {
			return fmt.Errorf("自定义猫无法读取；原文件已保留")
		}
		var err error
		removed, err = deleteCustomCat(dataDir, &current, id)
		if err == nil {
			*list = current
		}
		return err
	})
	return removed, err
}

func deleteCustomCat(dataDir string, list *[]CustomCat, id string) (bool, error) {
	id = SanitizeCatID(id)
	idx := -1
	for i, c := range *list {
		if c.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}
	next := append(append([]CustomCat(nil), (*list)[:idx]...), (*list)[idx+1:]...)
	if err := SaveCustomCats(dataDir, next); err != nil {
		return false, err
	}
	*list = next
	return true, nil
}

// ExportCoatCode encodes a custom cat into the shareable 7paws JSON coat code.
func ExportCoatCode(cat CustomCat) string {
	cat.Normalize()
	payload := struct {
		Name    string    `json:"name"`
		Fur     string    `json:"fur"`
		Patch   string    `json:"patch"`
		Accent  string    `json:"accent"`
		Eye     string    `json:"eye"`
		Eye2    string    `json:"eye2"`
		Pattern string    `json:"pattern"`
		Spots   []CatSpot `json:"spots,omitempty"`
	}{
		Name:    cat.Name,
		Fur:     cat.Fur,
		Patch:   cat.Patch,
		Accent:  cat.Accent,
		Eye:     cat.Eye,
		Eye2:    cat.Eye2,
		Pattern: cat.Pattern,
		Spots:   cat.Spots,
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

// ParseCoatCode parses a shared 7paws JSON coat code into a new CustomCat ready for saving.
func ParseCoatCode(raw string) (CustomCat, error) {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &parsed); err != nil || parsed == nil {
		return CustomCat{}, fmt.Errorf("毛色码格式无效")
	}
	cat := DefaultCustomCat()
	cat.Name = "导入的猫"
	cat.Eye2 = ""
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &cat); err != nil {
		return CustomCat{}, fmt.Errorf("毛色码格式无效")
	}
	cat.ID = ""
	return cat, nil
}
