package mascot

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
)

func TestDefaultSettingsAndSanitization(t *testing.T) {
	def := DefaultSettings()
	if def.Enabled {
		t.Fatal("mascot must be disabled by default")
	}
	if !def.Visible || def.Coat != "tuxedo" || def.KeyboardLayout != "65" || def.Scale != 0.6 || def.Opacity != 1.0 {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	if !def.PurrPet || def.PurrSleep || !def.AlwaysOnTop || !def.MCPEnabled || def.ReminderEnabled || !def.ReminderTextEnabled || def.ReminderIntervalMinutes != 30 {
		t.Fatalf("unexpected toggle defaults: %+v", def)
	}

	dir := t.TempDir()
	dirty := def
	dirty.Scale = 9.9
	dirty.Opacity = -0.5
	dirty.KeyboardLayout = "unknown"
	dirty.Language = "fr"
	dirty.CaptureBackground = "yellow"
	dirty.SleepMinutes = 999
	dirty.ReminderIntervalMinutes = 99999
	dirty.Coat = "   "
	if err := SaveSettings(dir, dirty); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	loaded := LoadSettings(dir)
	if loaded.Scale != MaxScale || loaded.Opacity != 0.1 || loaded.KeyboardLayout != "65" || loaded.Language != "auto" || loaded.CaptureBackground != "green" || loaded.SleepMinutes != 120 || loaded.ReminderIntervalMinutes != MaxReminderMinutes || loaded.Coat != "tuxedo" {
		t.Fatalf("sanitization mismatch: %+v", loaded)
	}
}

func TestCustomCatsCRUDAndCoatCode(t *testing.T) {
	dir := t.TempDir()
	list := LoadCustomCats(dir)
	if len(list) != 0 {
		t.Fatalf("expected empty custom cats, got %d", len(list))
	}

	// Built-in id collision gets suffixed; eye2 omitted falls back to eye; >24 spots truncated.
	spots := make([]CatSpot, 30)
	for i := range spots {
		spots[i] = CatSpot{Part: "head", X: 0.25, Y: 0.7, RX: 0.05, RY: 0.05, Color: "#112233", Opacity: 1}
	}
	saved, err := UpsertCustomCat(dir, &list, CustomCat{
		ID:      "tuxedo",
		Name:    "小花",
		Fur:     "#E9973F",
		Patch:   "#FBE8C9",
		Accent:  "#1D1C1A",
		Eye:     "#5C8A3A",
		Eye2:    "",
		Pattern: "calico",
		Spots:   spots,
	})
	if err != nil {
		t.Fatalf("UpsertCustomCat: %v", err)
	}
	if saved.ID != "tuxedo-custom" {
		t.Fatalf("expected tuxedo-custom, got %q", saved.ID)
	}
	if saved.Eye2 != "#5c8a3a" || len(saved.Spots) != MaxSpots {
		t.Fatalf("expected eye2 fallback and %d spots, got eye2=%q spots=%d", MaxSpots, saved.Eye2, len(saved.Spots))
	}

	// Heterochromia round-trips via coat code.
	saved.Eye2 = "#4488ee"
	code := ExportCoatCode(saved)
	parsed, err := ParseCoatCode(code)
	if err != nil {
		t.Fatalf("ParseCoatCode: %v", err)
	}
	if parsed.Name != "小花" || parsed.Eye != "#5c8a3a" || parsed.Eye2 != "#4488ee" || parsed.Pattern != "calico" || len(parsed.Spots) != MaxSpots {
		t.Fatalf("coat code round-trip mismatch: %+v", parsed)
	}
	if _, err := ParseCoatCode("not json"); err == nil {
		t.Fatal("expected error for invalid coat code")
	}

	reloaded := LoadCustomCats(dir)
	if len(reloaded) != 1 || reloaded[0].ID != saved.ID {
		t.Fatalf("reloaded cats mismatch: %+v", reloaded)
	}
	removed, err := DeleteCustomCat(dir, &reloaded, saved.ID)
	if err != nil || !removed || len(reloaded) != 0 {
		t.Fatalf("DeleteCustomCat failed: removed=%v err=%v len=%d", removed, err, len(reloaded))
	}
}

func TestExtractColorsFromImage(t *testing.T) {
	makeBands := func(cols ...color.RGBA) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 120, 120))
		for y := 0; y < 120; y++ {
			band := cols[(y*len(cols))/120]
			for x := 0; x < 120; x++ {
				img.SetRGBA(x, y, band)
			}
		}
		return img
	}

	solid, err := ExtractColorsFromImage(makeBands(color.RGBA{233, 151, 63, 255}))
	if err != nil || solid.Pattern != "solid" || solid.Fur != "#e9973f" {
		t.Fatalf("solid extraction failed: %+v err=%v", solid, err)
	}

	bicolor, err := ExtractColorsFromImage(makeBands(color.RGBA{20, 20, 20, 255}, color.RGBA{248, 246, 239, 255}))
	if err != nil || bicolor.Pattern != "bicolor" {
		t.Fatalf("bicolor extraction failed: %+v err=%v", bicolor, err)
	}

	calico, err := ExtractColorsFromImage(makeBands(
		color.RGBA{248, 246, 239, 255},
		color.RGBA{233, 151, 63, 255},
		color.RGBA{20, 20, 20, 255},
	))
	if err != nil || calico.Pattern != "calico" {
		t.Fatalf("calico extraction failed: %+v err=%v", calico, err)
	}
}

func TestKeymapCoverage(t *testing.T) {
	cases := []struct {
		vk, scan uint32
		ext      bool
		want     string
		left     bool
	}{
		{0x41, 0x1E, false, "KeyA", true},
		{0x4C, 0x26, false, "KeyL", false},
		{0x0D, 0x1C, false, "Enter", false},
		{0x0D, 0x1C, true, "NumpadEnter", false},
		{0x11, 0x1D, false, "ControlLeft", true},
		{0x11, 0x1D, true, "ControlRight", false},
		{0x13, 0x45, false, "Pause", false},
		{0x26, 0x48, true, "ArrowUp", false},
		{0x68, 0x48, false, "Numpad8", false},
	}
	for _, tc := range cases {
		got := CodeForWindows(tc.vk, tc.scan, tc.ext)
		if got != tc.want {
			t.Errorf("CodeForWindows(0x%X, 0x%X, %v) = %q, want %q", tc.vk, tc.scan, tc.ext, got, tc.want)
		}
		if IsLeftHand(got) != tc.left {
			t.Errorf("IsLeftHand(%q) = %v, want %v", got, IsLeftHand(got), tc.left)
		}
	}
}

func TestMCPStdioFullWorkflowAndDisableGuard(t *testing.T) {
	dir := t.TempDir()
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_cat_schema","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"upsert_cat","arguments":{"cat":{"id":"mochi","name":"麻薯","fur":"#f8f6ef","patch":"#e9973f","eye":"#5aa9c9","eye2":"#e2b93b","pattern":"bicolor","spots":[{"part":"head","x":0.25,"y":0.74,"rx":0.05,"ry":0.08,"color":"#3c3634"}]},"activate":true}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_cats","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"switch_cat","arguments":{"id":"orange"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"delete_cat","arguments":{"id":"tuxedo"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"delete_cat","arguments":{"id":"mochi"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := RunMCPStdio(dir, "0.6.0", strings.NewReader(input), &out); err != nil {
		t.Fatalf("RunMCPStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 8 {
		t.Fatalf("expected 8 JSON-RPC responses (notification ignored), got %d:\n%s", len(lines), out.String())
	}

	parse := func(idx int) map[string]any {
		var m map[string]any
		if err := json.Unmarshal([]byte(lines[idx]), &m); err != nil {
			t.Fatalf("line %d invalid JSON: %v", idx, err)
		}
		return m
	}
	initRes := parse(0)["result"].(map[string]any)
	if initRes["protocolVersion"] != "2025-03-26" {
		t.Fatalf("unexpected protocolVersion: %v", initRes["protocolVersion"])
	}
	toolsRes := parse(1)["result"].(map[string]any)["tools"].([]any)
	if len(toolsRes) != 5 {
		t.Fatalf("expected 5 MCP tools, got %d", len(toolsRes))
	}
	upsertRes := parse(3)["result"].(map[string]any)
	if upsertRes["isError"] != false {
		t.Fatalf("upsert_cat failed: %v", upsertRes)
	}
	deleteBuiltinRes := parse(6)["result"].(map[string]any)
	if deleteBuiltinRes["isError"] != true {
		t.Fatalf("deleting built-in cat must return isError=true: %v", deleteBuiltinRes)
	}
	deleteCustomRes := parse(7)["result"].(map[string]any)
	if deleteCustomRes["isError"] != false {
		t.Fatalf("delete_cat failed: %v", deleteCustomRes)
	}
	if got := LoadSettings(dir).Coat; got != "orange" {
		t.Fatalf("expected active coat orange, got %q", got)
	}

	// Disabling MCP blocks tools/call without mutating files.
	s := LoadSettings(dir)
	s.MCPEnabled = false
	if err := SaveSettings(dir, s); err != nil {
		t.Fatal(err)
	}
	resp := HandleMCPRequest(dir, "0.6.0", map[string]any{
		"jsonrpc": "2.0",
		"id":      9,
		"method":  "tools/call",
		"params":  map[string]any{"name": "list_cats", "arguments": map[string]any{}},
	})
	res := resp["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("expected disabled MCP guard error, got %v", res)
	}
}

func TestMCPSnippetsAndNativeAssets(t *testing.T) {
	if len(MCPClients) != 15 || MCPClients[0].ID != "qoder" {
		t.Fatalf("expected 15 MCP clients with qoder first, got %d (%+v)", len(MCPClients), MCPClients[0])
	}
	exe := `C:\Program Files\FreeType\FreeType.exe`
	for _, client := range MCPClients {
		snippet := MCPSnippet(client.ID, exe)
		if !strings.Contains(snippet, "--mascot-mcp") || !strings.Contains(snippet, "FreeType.exe") {
			t.Errorf("snippet for %s missing command/arg: %s", client.ID, snippet)
		}
	}

	sound, err := audio.DecodeSound(purringAudio)
	if err != nil || sound.Duration() <= 0 {
		t.Fatalf("native audio did not decode: %v", err)
	}
	if len(nativePresets.Coats) != 13 {
		t.Fatal("native coat presets missing")
	}
	// Verify DefaultDataDir honors FREETYPE_MASCOT_DIR override.
	customDir := filepath.Join(t.TempDir(), "custom-mascot")
	t.Setenv("FREETYPE_MASCOT_DIR", customDir)
	if got := DefaultDataDir(); got != customDir {
		t.Fatalf("DefaultDataDir() = %q, want %q", got, customDir)
	}
	if _, err := os.Stat(SettingsPath(customDir)); !os.IsNotExist(err) {
		t.Fatalf("DefaultDataDir should not create files eagerly")
	}
}

func TestRightClickActionDefaultsSanitizeAndBehavior(t *testing.T) {
	defaults := DefaultSettings()
	if defaults.RightClickAction != RightClickSettings {
		t.Fatalf("default RightClickAction = %q, want %q", defaults.RightClickAction, RightClickSettings)
	}
	dirty := defaults
	dirty.RightClickAction = "invalid"
	if got := dirty.Sanitized().RightClickAction; got != RightClickSettings {
		t.Fatalf("Sanitized unknown RightClickAction = %q, want %q", got, RightClickSettings)
	}

	for _, lang := range []struct {
		code, wantSettings, wantHide string
	}{
		{"zh-CN", "设置", "隐藏"},
		{"zh-TW", "設定", "隱藏"},
		{"en", "Settings", "Hide"},
	} {
		gotSettings, gotHide := mascotPopupLabels(lang.code)
		if gotSettings != lang.wantSettings || gotHide != lang.wantHide {
			t.Errorf("mascotPopupLabels(%q) = (%q, %q), want (%q, %q)", lang.code, gotSettings, gotHide, lang.wantSettings, lang.wantHide)
		}
	}

	dir := t.TempDir()
	s := DefaultSettings()
	s.Enabled = true
	s.DisplayMode = "resident"
	s.Language = "zh-CN"
	if err := SaveSettings(dir, s); err != nil {
		t.Fatal(err)
	}

	host := newMascotHost(dir)
	host.isVisible.Store(true)
	var opened, shutDown int
	openedCh := make(chan struct{}, 4)
	shutDownCh := make(chan struct{}, 4)
	host.onOpenSettings = func() {
		opened++
		openedCh <- struct{}{}
	}
	host.onShutdown = func() {
		shutDown++
		shutDownCh <- struct{}{}
	}

	// Default "settings": right-click opens settings directly without closing.
	host.HandleRightClick()
	if opened != 1 || shutDown != 0 || !LoadSettings(dir).Enabled {
		t.Fatalf("settings mode failed: opened=%d shutDown=%d enabled=%v", opened, shutDown, LoadSettings(dir).Enabled)
	}

	// Following candidate: right-click must be ignored in all actions.
	host.following.Store(true)
	host.mu.Lock()
	host.settings.RightClickAction = RightClickHide
	host.mu.Unlock()
	host.HandleRightClick()
	if !LoadSettings(dir).Enabled || shutDown != 0 {
		t.Fatal("right-click must be ignored while following candidate")
	}
	host.following.Store(false)

	// Candidate-only mode is never resident.
	host.mu.Lock()
	host.settings.DisplayMode = "candidate"
	host.mu.Unlock()
	host.HandleRightClick()
	if !LoadSettings(dir).Enabled || shutDown != 0 {
		t.Fatal("candidate-only mode must not treat mascot as resident")
	}

	// Resident "hide": persists Enabled=false and triggers shutdown.
	host.mu.Lock()
	host.settings.DisplayMode = "resident"
	host.settings.RightClickAction = RightClickHide
	host.mu.Unlock()
	host.HandleRightClick()
	select {
	case <-shutDownCh:
	case <-time.After(2 * time.Second):
		t.Fatal("hide mode did not shut down mascot")
	}
	if LoadSettings(dir).Enabled {
		t.Fatal("hide mode must persist Enabled=false")
	}

	// Resident "menu": builds 设置 and 隐藏 items and invokes both actions cleanly.
	s.Enabled = true
	s.RightClickAction = RightClickMenu
	if err := SaveSettings(dir, s); err != nil {
		t.Fatal(err)
	}
	host = newMascotHost(dir)
	host.isVisible.Store(true)
	host.onOpenSettings = func() { openedCh <- struct{}{} }
	host.onShutdown = func() { shutDownCh <- struct{}{} }
	items := host.contextMenu().Items()
	if len(items) != 2 || items[0].Label != "设置" || items[1].Label != "隐藏" {
		t.Fatalf("unexpected context menu items: %+v", items)
	}
	items[0].Click(items[0], nil)
	select {
	case <-openedCh:
	case <-time.After(time.Second):
		t.Fatal("menu 设置 item did not open settings")
	}
	items[1].Click(items[1], nil)
	select {
	case <-shutDownCh:
	case <-time.After(2 * time.Second):
		t.Fatal("menu 隐藏 item did not close mascot")
	}
	if LoadSettings(dir).Enabled {
		t.Fatal("menu 隐藏 item must persist Enabled=false")
	}
}
