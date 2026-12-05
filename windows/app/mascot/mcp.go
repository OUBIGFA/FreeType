package mascot

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const mcpServerName = "7paws"

// RunMCPStdio serves the 7paws MCP JSON-RPC 2.0 protocol over stdio.
// It reads and writes cats.json and settings.json directly inside dataDir,
// so running pet and settings windows hot-reload within about a second.
func RunMCPStdio(dataDir, version string, r io.Reader, w io.Writer) error {
	if strings.TrimSpace(version) == "" {
		version = "0.6.0"
	}
	scanner := bufio.NewScanner(r)
	// Allow up to 4 MiB JSON-RPC frames for large tool calls.
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req map[string]any
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      nil,
				"error": map[string]any{
					"code":    -32700,
					"message": fmt.Sprintf("Parse error: %v", err),
				},
			})
			continue
		}
		if resp := HandleMCPRequest(dataDir, version, req); resp != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

// HandleMCPRequest handles a single parsed JSON-RPC 2.0 object, returning nil for notifications.
func HandleMCPRequest(dataDir, version string, req map[string]any) map[string]any {
	method, _ := req["method"].(string)
	id, hasID := req["id"]
	if !hasID || strings.HasPrefix(method, "notifications/") {
		return nil
	}
	params, _ := req["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}

	var (
		res     any
		errCode int
		errMsg  string
	)
	switch method {
	case "initialize":
		clientVer, _ := params["protocolVersion"].(string)
		protoVer := "2024-11-05"
		switch clientVer {
		case "2024-11-05", "2025-03-26", "2025-06-18":
			protoVer = clientVer
		}
		res = map[string]any{
			"protocolVersion": protoVer,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": mcpServerName, "version": version},
			"instructions":    "Call get_cat_schema first, then upsert_cat with the colours, pattern and spots of the user's cat (activate: true). The running desktop pet picks the change up within about a second.",
		}
	case "ping":
		res = map[string]any{}
	case "tools/list":
		res = map[string]any{"tools": mcpToolDefinitions()}
	case "tools/call":
		if settings, ok := TryLoadSettings(dataDir); !ok || !settings.MCPEnabled {
			return map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  mcpErrText("7paws MCP is disabled in FreeType Mascot settings. Ask the user to enable '允许 AI 接入（MCP）' and retry."),
			}
		}
		toolName, _ := params["name"].(string)
		args, _ := params["arguments"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		res = executeMCPTool(dataDir, toolName, args)
	default:
		errCode = -32601
		errMsg = fmt.Sprintf("Method not found: %s", method)
	}

	if errCode != 0 {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error":   map[string]any{"code": errCode, "message": errMsg},
		}
	}
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  res,
	}
}

func mcpOKText(payload any) map[string]any {
	b, _ := json.MarshalIndent(payload, "", "  ")
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(b)}},
		"isError": false,
	}
}

func mcpErrText(message string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": message}},
		"isError": true,
	}
}

func executeMCPTool(dataDir, name string, args map[string]any) map[string]any {
	switch name {
	case "list_cats":
		settings := LoadSettings(dataDir)
		custom := LoadCustomCats(dataDir)
		builtin := make([]map[string]string, 0, len(BuiltinCoats))
		for _, c := range BuiltinCoats {
			builtin = append(builtin, map[string]string{"id": c.ID, "name": c.Name})
		}
		return mcpOKText(map[string]any{
			"activeCatId": settings.Coat,
			"storagePath": CatsPath(dataDir),
			"builtin":     builtin,
			"custom":      custom,
		})
	case "get_cat_schema":
		return mcpOKText(mcpCatSchemaGuide())
	case "upsert_cat":
		rawCat, ok := args["cat"]
		if !ok {
			return mcpErrText("Missing required 'cat' object argument.")
		}
		rawBytes, err := json.Marshal(rawCat)
		if err != nil {
			return mcpErrText(fmt.Sprintf("Invalid cat JSON: %v", err))
		}
		var cat CustomCat
		if err := json.Unmarshal(rawBytes, &cat); err != nil {
			return mcpErrText(fmt.Sprintf("Invalid cat JSON: %v", err))
		}
		list := LoadCustomCats(dataDir)
		if strings.TrimSpace(cat.ID) == "" {
			cat.ID = UniqueCatID(cat.Name, list)
		}
		saved, err := UpsertCustomCat(dataDir, &list, cat)
		if err != nil {
			return mcpErrText(fmt.Sprintf("Failed to save custom cat: %v", err))
		}
		activate := true
		if v, ok := args["activate"].(bool); ok {
			activate = v
		}
		if activate {
			if _, err := UpdateSettings(dataDir, func(settings *Settings) { settings.Coat = saved.ID; settings.Appearance = "7paws" }); err != nil {
				return mcpErrText(fmt.Sprintf("Saved cat but failed to activate: %v", err))
			}
		}
		return mcpOKText(map[string]any{
			"status":    "saved",
			"activated": activate,
			"cat":       saved,
		})
	case "switch_cat":
		rawID, ok := args["id"].(string)
		if !ok || strings.TrimSpace(rawID) == "" {
			return mcpErrText("Missing required 'id' string argument.")
		}
		id := SanitizeCatID(rawID)
		custom := LoadCustomCats(dataDir)
		known := knownCatIDs(custom)
		found := false
		for _, k := range known {
			if k == id {
				found = true
				break
			}
		}
		if !found {
			return mcpErrText(fmt.Sprintf("Cat '%s' not found. Available ids: %v", id, known))
		}
		if _, err := UpdateSettings(dataDir, func(settings *Settings) { settings.Coat = id; settings.Appearance = "7paws" }); err != nil {
			return mcpErrText(fmt.Sprintf("Failed to switch cat: %v", err))
		}
		return mcpOKText(map[string]any{"status": "switched", "activeCatId": id})
	case "delete_cat":
		rawID, ok := args["id"].(string)
		if !ok || strings.TrimSpace(rawID) == "" {
			return mcpErrText("Missing required 'id' string argument.")
		}
		id := SanitizeCatID(rawID)
		if IsBuiltinCoat(id) {
			return mcpErrText(fmt.Sprintf("'%s' is a built-in cat and cannot be deleted.", id))
		}
		list := LoadCustomCats(dataDir)
		removed, err := DeleteCustomCat(dataDir, &list, id)
		if err != nil {
			return mcpErrText(fmt.Sprintf("Failed to delete cat: %v", err))
		}
		if !removed {
			return mcpErrText(fmt.Sprintf("No custom cat with id '%s'.", id))
		}
		settings, err := UpdateSettings(dataDir, func(settings *Settings) {
			if settings.Coat == id {
				settings.Coat = "tuxedo"
			}
		})
		if err != nil {
			return mcpErrText(fmt.Sprintf("Deleted cat but failed to switch: %v", err))
		}
		return mcpOKText(map[string]any{"status": "deleted", "id": id, "activeCatId": settings.Coat})
	default:
		return mcpErrText(fmt.Sprintf("Unknown tool: %s", name))
	}
}

func knownCatIDs(custom []CustomCat) []string {
	ids := make([]string, 0, len(BuiltinCoats)+len(custom))
	for _, c := range BuiltinCoats {
		ids = append(ids, c.ID)
	}
	for _, c := range custom {
		ids = append(ids, c.ID)
	}
	return ids
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_cats",
			"description": "List built-in and custom 7paws desktop-pet cats and show which one is active.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		},
		{
			"name":        "get_cat_schema",
			"description": "Get the custom cat schema: colour slot meanings, the four patterns, the spot (marking) coordinate system with ready-to-use templates, and a full example cat. Read this before creating a cat.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		},
		{
			"name":        "upsert_cat",
			"description": "Create or replace a named custom cat (fur colours, pattern, unique markings) from a photo or description; the running pet hot-reloads within about a second.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"cat"},
				"properties": map[string]any{
					"cat": map[string]any{
						"type":     "object",
						"required": []string{"id", "fur"},
						"properties": map[string]any{
							"id":      map[string]any{"type": "string", "description": "Unique lowercase slug, e.g. 'my-orange-tabby'"},
							"name":    map[string]any{"type": "string", "description": "Display name, e.g. '我家大橘'"},
							"fur":     map[string]any{"type": "string", "description": "Main coat hex, e.g. '#e9973f'"},
							"patch":   map[string]any{"type": "string", "description": "Second colour hex: tuxedo/bicolor patches, tabby belly, calico patch A"},
							"accent":  map[string]any{"type": "string", "description": "Third colour hex used by calico patches and tail"},
							"eye":     map[string]any{"type": "string", "description": "Iris hex, e.g. '#5c8a3a'"},
							"eye2":    map[string]any{"type": "string", "description": "Second iris hex for heterochromia; defaults to eye"},
							"pattern": map[string]any{"type": "string", "enum": []string{"solid", "bicolor", "tabby", "calico"}},
							"spots": map[string]any{
								"type":        "array",
								"maxItems":    MaxSpots,
								"description": "Unique markings drawn on the fur texture (see get_cat_schema)",
								"items": map[string]any{
									"type":     "object",
									"required": []string{"part", "x", "y", "rx", "ry", "color"},
									"properties": map[string]any{
										"part":     map[string]any{"type": "string", "enum": []string{"head", "body"}},
										"x":        map[string]any{"type": "number", "minimum": 0, "maximum": 1},
										"y":        map[string]any{"type": "number", "minimum": 0, "maximum": 1},
										"rx":       map[string]any{"type": "number", "minimum": 0.005, "maximum": 0.6},
										"ry":       map[string]any{"type": "number", "minimum": 0.005, "maximum": 0.6},
										"rotation": map[string]any{"type": "number", "description": "Degrees, default 0"},
										"color":    map[string]any{"type": "string"},
										"opacity":  map[string]any{"type": "number", "minimum": 0, "maximum": 1, "default": 1},
									},
								},
							},
						},
					},
					"activate": map[string]any{"type": "boolean", "default": true, "description": "Switch the live pet to this cat (default: true)"},
				},
			},
		},
		{
			"name":        "switch_cat",
			"description": "Switch the active desktop pet to a cat id (built-in or custom).",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string"},
				},
			},
		},
		{
			"name":        "delete_cat",
			"description": "Delete a custom cat by id. Built-in cats cannot be deleted; the pet falls back to tuxedo if the deleted cat was active.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"id"},
				"properties": map[string]any{
					"id": map[string]any{"type": "string"},
				},
			},
		},
	}
}

func mcpCatSchemaGuide() map[string]any {
	return map[string]any{
		"description": "7paws custom cat schema. Pass a cat object to upsert_cat to create or replace a named desktop-pet cat. The pet renders a stylised low-poly model, so colours plus a pattern plus spots are the levers that make it look like the user's own cat.",
		"colours": map[string]string{
			"fur":    "Main coat colour. Outline, whiskers and the eye-closed line are derived from it automatically.",
			"patch":  "Second colour. bicolor: patches (tuxedo bib/socks look). tabby: belly/muzzle tone. calico: first patch colour.",
			"accent": "Third colour, only used by calico (second patch colour, also the tail).",
			"eye":    "Iris colour.",
			"eye2":   "Optional second iris colour (heterochromia); omit or repeat eye for matching eyes.",
		},
		"patterns": map[string]string{
			"solid":   "One colour; patch is ignored.",
			"bicolor": "Fur base with patch-coloured markings (tuxedo-like).",
			"tabby":   "Fur base with darker stripes derived from fur; patch is the lighter belly tone.",
			"calico":  "Fur base with patch and accent blobs on body and head; tail takes accent.",
		},
		"spots": map[string]any{
			"note": "Up to 24 ellipse markings painted onto the body/head fur texture. This is how unique per-cat markings are expressed (paws/legs and tail do not support spots yet).",
			"coordinates": map[string]string{
				"part":     "'head' or 'body'",
				"x":        "0..1 texture u. 0.25 faces the viewer (face/chest centre), 0.75 is the back. Values wrap around.",
				"y":        "0..1 texture v: 0 bottom, 1 top.",
				"rx":       "0.005..0.6 horizontal radius as a fraction of the texture.",
				"ry":       "0.005..0.6 vertical radius.",
				"rotation": "degrees",
				"color":    "hex colour",
				"opacity":  "0..1, default 1",
			},
			"templates": []map[string]any{
				{"part": "head", "x": 0.25, "y": 0.74, "rx": 0.045, "ry": 0.09, "rotation": 0, "color": "#b85d19", "opacity": 0.9, "hint": "forehead stripe / M marking centre"},
				{"part": "head", "x": 0.125, "y": 0.58, "rx": 0.07, "ry": 0.09, "rotation": 0, "color": "#3c3634", "opacity": 1, "hint": "left-eye patch"},
				{"part": "head", "x": 0.375, "y": 0.58, "rx": 0.07, "ry": 0.09, "rotation": 0, "color": "#3c3634", "opacity": 1, "hint": "right-eye patch"},
				{"part": "body", "x": 0.25, "y": 0.42, "rx": 0.11, "ry": 0.16, "rotation": 0, "color": "#f8f6ef", "opacity": 1, "hint": "white chest bib"},
				{"part": "body", "x": 0.75, "y": 0.55, "rx": 0.15, "ry": 0.2, "rotation": 0, "color": "#c26a1f", "opacity": 1, "hint": "back patch"},
			},
			"tuning": "Coordinates are approximate; ask the user how the markings look and nudge x/y/rx/ry accordingly.",
		},
		"example": map[string]any{
			"id":      "my-orange-tabby",
			"name":    "我家大橘",
			"fur":     "#e9973f",
			"patch":   "#fbe8c9",
			"accent":  "#c26a1f",
			"eye":     "#5c8a3a",
			"pattern": "tabby",
			"spots": []map[string]any{
				{"part": "head", "x": 0.25, "y": 0.74, "rx": 0.045, "ry": 0.09, "rotation": 0, "color": "#b85d19", "opacity": 0.9},
				{"part": "body", "x": 0.25, "y": 0.42, "rx": 0.11, "ry": 0.16, "rotation": 0, "color": "#f8f6ef", "opacity": 1},
			},
		},
		"workflow": "Look at the user's cat photo, pick fur/patch/accent/eye colours, choose the closest pattern, add spots for signature markings, then call upsert_cat with activate: true. If the app is not running the change applies on next launch.",
	}
}
