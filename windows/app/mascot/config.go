// Package mascot integrates the 7paws 3D desktop pet into FreeType as an
// opt-in, process-isolated companion that never touches the typing engine.
package mascot

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const (
	MinScale = 0.1
	MaxScale = 1.5

	BaseWidth65   = 660.0
	BaseHeight65  = 480.0
	BaseWidth98   = 650.0
	BaseHeight98  = 520.0
	BaseWidth104  = 740.0
	BaseHeight104 = 520.0

	MinReminderMinutes = 1
	MaxReminderMinutes = 1440

	RightClickSettings = "settings"
	RightClickHide     = "hide"
	RightClickMenu     = "menu"
)

// BuiltinCoat describes one of the 13 built-in 7paws cat presets.
type BuiltinCoat struct {
	ID      string
	Name    string
	Fur     string
	Second  string
	Pattern string
}

// BuiltinCoats lists every built-in coat in the same order as upstream 7paws.
var BuiltinCoats = []BuiltinCoat{
	{ID: "tuxedo", Name: "奶牛猫", Fur: "#161616", Second: "#f8f5ea", Pattern: "bicolor"},
	{ID: "orange", Name: "橘猫", Fur: "#e9973f", Second: "#fbe8c9", Pattern: "tabby"},
	{ID: "tabby", Name: "狸花猫", Fur: "#a08a6c", Second: "#4d3d2b", Pattern: "tabby"},
	{ID: "calico", Name: "三花猫", Fur: "#f8f6ef", Second: "#e9973f", Pattern: "calico"},
	{ID: "siamese", Name: "暹罗猫", Fur: "#e2d6c0", Second: "#2e2521", Pattern: "bicolor"},
	{ID: "black", Name: "黑猫", Fur: "#101010", Second: "#101010", Pattern: "solid"},
	{ID: "white", Name: "白猫", Fur: "#f8f6ef", Second: "#f8f6ef", Pattern: "solid"},
	{ID: "blue", Name: "蓝灰猫", Fur: "#8090a0", Second: "#cdd5da", Pattern: "solid"},
	{ID: "gray-white", Name: "灰白猫", Fur: "#77808b", Second: "#f8f6ef", Pattern: "bicolor"},
	{ID: "orange-white", Name: "橘白猫", Fur: "#e9973f", Second: "#fbf3e4", Pattern: "bicolor"},
	{ID: "tortie", Name: "玳瑁猫", Fur: "#24201d", Second: "#c8692c", Pattern: "calico"},
	{ID: "cream", Name: "奶油猫", Fur: "#f2dcb3", Second: "#e2bf8a", Pattern: "tabby"},
	{ID: "silver", Name: "银渐层", Fur: "#d6dadd", Second: "#f1f2f2", Pattern: "solid"},
}

// CaptureBackground describes a chroma-key backdrop color for streaming.
type CaptureBackground struct {
	Value string
	Name  string
	Color string
}

var CaptureBackgrounds = []CaptureBackground{
	{Value: "green", Name: "绿幕", Color: "#00ff00"},
	{Value: "blue", Name: "蓝幕", Color: "#0000ff"},
	{Value: "magenta", Name: "品红幕", Color: "#ff00ff"},
}

// MCPClient describes one AI tool configuration preset for stdio MCP setup.
type MCPClient struct {
	ID       string
	Name     string
	Location string
}

// MCPClients mirrors upstream 7paws's 15 supported AI clients (Qoder first).
var MCPClients = []MCPClient{
	{ID: "qoder", Name: "Qoder", Location: "~/.qoder/mcp.json"},
	{ID: "claudeCode", Name: "Claude Code", Location: ".mcp.json"},
	{ID: "cursor", Name: "Cursor", Location: ".cursor/mcp.json"},
	{ID: "codebuddy", Name: "CodeBuddy Code CLI", Location: "~/.codebuddy/.mcp.json"},
	{ID: "zcode", Name: "ZCode", Location: "Settings → MCP Servers"},
	{ID: "trae", Name: "TRAE", Location: "Settings → MCP"},
	{ID: "vscode", Name: "VS Code", Location: ".vscode/mcp.json"},
	{ID: "windsurf", Name: "Windsurf", Location: "~/.codeium/windsurf/mcp_config.json"},
	{ID: "codex", Name: "Codex", Location: "~/.codex/config.toml"},
	{ID: "deepseekHarness", Name: "DeepSeek Harness", Location: "$DSH_HOME/profiles/web/cordis.patch.yml"},
	{ID: "opencode", Name: "OpenCode", Location: "~/.config/opencode/opencode.json"},
	{ID: "pi", Name: "Pi", Location: "~/.pi/agent/mcp.json"},
	{ID: "cherryStudio", Name: "Cherry Studio", Location: "Settings → MCP Servers"},
	{ID: "workbuddy", Name: "WorkBuddy", Location: "~/.workbuddy/mcp.json"},
	{ID: "antigravity", Name: "Antigravity", Location: "~/.gemini/config/mcp_config.json"},
}

// Settings holds all persisted mascot preferences in %APPDATA%\FreeType\mascot\settings.json.
// Field names match 7paws's camelCase JSON schema, plus Enabled/Visible for FreeType integration.
type Settings struct {
	Enabled                 bool    `json:"enabled"`
	Autostart               bool    `json:"autostart"`
	Appearance              string  `json:"appearance"`
	ImageFile               string  `json:"imageFile"`
	DisplayMode             string  `json:"displayMode"`
	FollowCorner            string  `json:"followCorner"`
	FollowDistance          int     `json:"followDistance"`
	FollowDelayMS           int     `json:"followDelayMs"`
	FollowOffsetX           int     `json:"followOffsetX"`
	FollowOffsetY           int     `json:"followOffsetY"`
	RightClickAction        string  `json:"rightClickAction"`
	Visible                 bool    `json:"visible"`
	X                       *int    `json:"x"`
	Y                       *int    `json:"y"`
	Scale                   float64 `json:"scale"`
	Opacity                 float64 `json:"opacity"`
	OutlineWidth            float64 `json:"outlineWidth"`
	AlwaysOnTop             bool    `json:"alwaysOnTop"`
	ClickThroughLocked      bool    `json:"clickThroughLocked"`
	PurrPet                 bool    `json:"purrPet"`
	PurrSleep               bool    `json:"purrSleep"`
	RunAsAdmin              bool    `json:"runAsAdmin"`
	PrivacyMode             bool    `json:"privacyMode"`
	LeftMouse               bool    `json:"leftMouse"`
	Coat                    string  `json:"coat"`
	SleepMinutes            int     `json:"sleepMinutes"`
	IdleActions             bool    `json:"idleActions"`
	ShowKeyLabels           bool    `json:"showKeyLabels"`
	KeyboardLayout          string  `json:"keyboardLayout"`
	Language                string  `json:"language"`
	CaptureBackground       string  `json:"captureBackground"`
	StreamGreenScreen       bool    `json:"streamGreenScreen"`
	MCPEnabled              bool    `json:"mcpEnabled"`
	ReminderEnabled         bool    `json:"reminderEnabled"`
	ReminderTextEnabled     bool    `json:"reminderTextEnabled"`
	ReminderText            string  `json:"reminderText"`
	ReminderIntervalMinutes int     `json:"reminderIntervalMinutes"`
}

// DefaultSettings returns the default mascot settings: disabled by default,
// with every 7paws runtime default preserved once enabled.
func DefaultSettings() Settings {
	return Settings{
		Enabled:                 false,
		Autostart:               true,
		Appearance:              "7paws",
		DisplayMode:             "resident",
		FollowCorner:            "tail",
		FollowDistance:          0,
		FollowDelayMS:           1500,
		RightClickAction:        RightClickSettings,
		Visible:                 true,
		X:                       nil,
		Y:                       nil,
		Scale:                   0.6,
		Opacity:                 1.0,
		OutlineWidth:            1.0,
		AlwaysOnTop:             true,
		ClickThroughLocked:      false,
		PurrPet:                 true,
		PurrSleep:               false,
		RunAsAdmin:              false,
		PrivacyMode:             false,
		LeftMouse:               false,
		Coat:                    "tuxedo",
		SleepMinutes:            5,
		IdleActions:             true,
		ShowKeyLabels:           true,
		KeyboardLayout:          "65",
		Language:                "auto",
		CaptureBackground:       "green",
		StreamGreenScreen:       false,
		MCPEnabled:              true,
		ReminderEnabled:         false,
		ReminderTextEnabled:     true,
		ReminderText:            "",
		ReminderIntervalMinutes: 30,
	}
}

// Sanitized clamps and normalizes every field so corrupted JSON cannot break the renderer.
func (s Settings) Sanitized() Settings {
	knownAppearance := false
	for _, appearance := range Appearances {
		if appearance.ID == s.Appearance {
			knownAppearance = true
			break
		}
	}
	if !knownAppearance {
		s.Appearance = "7paws"
	}
	if s.DisplayMode != "candidate" && s.DisplayMode != "both" {
		s.DisplayMode = "resident"
	}
	switch s.RightClickAction {
	case RightClickSettings, RightClickHide, RightClickMenu:
	default:
		s.RightClickAction = RightClickSettings
	}
	switch s.FollowCorner {
	case "tail", "top-left", "top-right", "bottom-left", "bottom-right":
	default:
		s.FollowCorner = "tail"
	}
	s.FollowDistance = clampInt(s.FollowDistance, 0, 240)
	s.FollowDelayMS = clampInt(s.FollowDelayMS, 0, 60000)
	s.FollowOffsetX = clampInt(s.FollowOffsetX, -4096, 4096)
	s.FollowOffsetY = clampInt(s.FollowOffsetY, -4096, 4096)
	if math.IsNaN(s.Scale) || math.IsInf(s.Scale, 0) {
		s.Scale = 0.6
	}
	s.Scale = math.Max(MinScale, math.Min(MaxScale, s.Scale))

	if math.IsNaN(s.Opacity) || math.IsInf(s.Opacity, 0) {
		s.Opacity = 1.0
	}
	s.Opacity = math.Max(0.1, math.Min(1.0, s.Opacity))
	s.OutlineWidth = clampFloat(s.OutlineWidth, 0, 6, 1)
	reminder := []rune(strings.TrimSpace(s.ReminderText))
	s.ReminderText = string(reminder[:min(120, len(reminder))])

	switch s.KeyboardLayout {
	case "65", "98", "104":
	default:
		s.KeyboardLayout = "65"
	}

	switch s.Language {
	case "auto", "en", "zh-CN", "zh-TW":
	default:
		s.Language = "auto"
	}

	switch s.CaptureBackground {
	case "green", "blue", "magenta":
	default:
		s.CaptureBackground = "green"
	}

	if s.SleepMinutes < 0 {
		s.SleepMinutes = 0
	} else if s.SleepMinutes > 120 {
		s.SleepMinutes = 120
	}

	if s.ReminderIntervalMinutes < MinReminderMinutes {
		s.ReminderIntervalMinutes = MinReminderMinutes
	} else if s.ReminderIntervalMinutes > MaxReminderMinutes {
		s.ReminderIntervalMinutes = MaxReminderMinutes
	}

	s.Coat = strings.TrimSpace(s.Coat)
	if s.Coat == "" {
		s.Coat = "tuxedo"
	}
	return s
}

// BaseDimensions returns the unscaled logical dimensions for the active keyboard layout.
func BaseDimensions(layout string) (float64, float64) {
	switch layout {
	case "104":
		return BaseWidth104, BaseHeight104
	case "98":
		return BaseWidth98, BaseHeight98
	default:
		return BaseWidth65, BaseHeight65
	}
}

// WindowDimensions returns the rounded logical width and height for a layout and scale.
func WindowDimensions(layout string, scale float64) (int, int) {
	clamped := math.Max(MinScale, math.Min(MaxScale, scale))
	w, h := BaseDimensions(layout)
	return int(math.Round(w * clamped)), int(math.Round(h * clamped))
}

func OutlinePadding(width float64) int {
	if width <= 0 {
		return 0
	}
	return int(math.Ceil(width)) + 2
}

func DisplayDimensions(settings Settings) (int, int) {
	width, height := WindowDimensions(settings.KeyboardLayout, settings.Scale)
	padding := OutlinePadding(settings.OutlineWidth)
	return width + 2*padding, height + 2*padding
}

// DefaultDataDir returns %APPDATA%\FreeType\mascot (or FREETYPE_MASCOT_DIR when set for tests).
func DefaultDataDir() string {
	if override := strings.TrimSpace(os.Getenv("FREETYPE_MASCOT_DIR")); override != "" {
		return override
	}
	if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
		return filepath.Join(appData, "FreeType", "mascot")
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "FreeType", "mascot")
	}
	return filepath.Join(".", "mascot")
}

// SettingsPath returns the settings.json path inside dataDir.
func SettingsPath(dataDir string) string {
	return filepath.Join(dataDir, "settings.json")
}

// LoadSettings reads settings.json from dataDir, falling back to DefaultSettings.
func LoadSettings(dataDir string) Settings {
	s, ok := TryLoadSettings(dataDir)
	if !ok {
		return DefaultSettings()
	}
	return s
}

// TryLoadSettings returns (settings, false) only when the file exists but cannot be parsed.
func TryLoadSettings(dataDir string) (Settings, bool) {
	path := SettingsPath(dataDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultSettings(), true
		}
		return Settings{}, false
	}
	settings := DefaultSettings()
	if err := json.Unmarshal(data, &settings); err != nil {
		return Settings{}, false
	}
	return settings.Sanitized(), true
}

// SaveSettings atomically writes settings.json inside dataDir.
func SaveSettings(dataDir string, settings Settings) error {
	return withStoreLock(dataDir, func() error { return saveSettings(dataDir, settings) })
}

func saveSettings(dataDir string, settings Settings) error {
	clean := settings.Sanitized()
	data, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(SettingsPath(dataDir), data)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// IsBuiltinCoat reports whether id is one of the 13 built-in coats.
func IsBuiltinCoat(id string) bool {
	for _, c := range BuiltinCoats {
		if c.ID == id {
			return true
		}
	}
	return false
}

// IsHexColor reports whether s is a valid #RRGGBB color.
func IsHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		ch := s[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return false
		}
	}
	return true
}

// NormalizeHexColor lowercases a valid #RRGGBB string, or returns fallback.
func NormalizeHexColor(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if IsHexColor(trimmed) {
		return strings.ToLower(trimmed)
	}
	return fallback
}

// MCPClientByID returns the client descriptor matching id, defaulting to Qoder.
func MCPClientByID(id string) MCPClient {
	for _, client := range MCPClients {
		if client.ID == id {
			return client
		}
	}
	return MCPClients[0]
}

// MCPSnippet builds the paste-ready MCP configuration snippet for clientID using exePath.
func MCPSnippet(clientID, exePath string) string {
	command := strings.TrimSpace(exePath)
	if command == "" {
		command = "FreeType.exe"
	}
	args := []string{"--mascot-mcp"}
	marshal := func(v any) string {
		b, _ := json.MarshalIndent(v, "", "  ")
		return string(b)
	}
	switch clientID {
	case "vscode":
		return marshal(map[string]any{
			"servers": map[string]any{
				"7paws": map[string]any{
					"type":    "stdio",
					"command": command,
					"args":    args,
				},
			},
		})
	case "cherryStudio":
		return marshal(map[string]any{
			"mcpServers": map[string]any{
				"7paws": map[string]any{
					"name":        "7paws",
					"description": "",
					"baseUrl":     "",
					"command":     command,
					"args":        args,
					"isActive":    true,
					"type":        "stdio",
				},
			},
		})
	case "codex":
		cmdJSON, _ := json.Marshal(command)
		return strings.Join([]string{
			"[mcp_servers.7paws]",
			fmt.Sprintf("command = %s", string(cmdJSON)),
			`args = ["--mascot-mcp"]`,
		}, "\n")
	case "deepseekHarness":
		cmdJSON, _ := json.Marshal(command)
		return strings.Join([]string{
			"- insert:",
			"    - id: mcp-7paws",
			"      name: '@deepseek-ai/dsh-mcp-client'",
			"      config:",
			"        serverName: 7paws",
			"        transport: stdio",
			fmt.Sprintf("        command: %s", string(cmdJSON)),
			`        args: ["--mascot-mcp"]`,
		}, "\n")
	case "opencode":
		return marshal(map[string]any{
			"mcp": map[string]any{
				"7paws": map[string]any{
					"type":    "local",
					"command": []string{command, "--mascot-mcp"},
				},
			},
		})
	default:
		return marshal(map[string]any{
			"mcpServers": map[string]any{
				"7paws": map[string]any{
					"command": command,
					"args":    args,
				},
			},
		})
	}
}
