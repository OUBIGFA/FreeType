package mascot

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestFollowDelayMigrationAndBounds(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(SettingsPath(dir), []byte(`{"enabled":true,"displayMode":"both"}`), 0600); err != nil {
		t.Fatal(err)
	}
	settings := LoadSettings(dir)
	if settings.FollowDelayMS != 1500 {
		t.Fatalf("old settings must gain the default wait: %d", settings.FollowDelayMS)
	}
	if settings.FollowCorner != "tail" || settings.FollowDistance != 0 {
		t.Fatal("missing follow settings must use the new tail default")
	}
	for _, value := range []int{-1, 0, 2700, 60000, 60001} {
		settings.FollowDelayMS = value
		if err := SaveSettings(dir, settings); err != nil {
			t.Fatal(err)
		}
		if loaded := LoadSettings(dir); loaded.FollowDelayMS != max(0, min(60000, value)) {
			t.Errorf("wait did not survive sanitization and save: %d -> %d", value, loaded.FollowDelayMS)
		}
	}
}

func TestSavedFollowChoiceSurvivesNewDefault(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(SettingsPath(dir), []byte(`{"followCorner":"top-right","followDistance":12,"followOffsetX":37,"followOffsetY":-21}`), 0600); err != nil {
		t.Fatal(err)
	}
	settings := LoadSettings(dir)
	if settings.FollowCorner != "top-right" || settings.FollowDistance != 12 || settings.FollowOffsetX != 37 || settings.FollowOffsetY != -21 {
		t.Fatal("explicit saved positions must survive the new default")
	}
}

func TestOutlineDisplayDimensionsPreserveContentSize(t *testing.T) {
	for _, layout := range []string{"65", "98", "104"} {
		for _, scale := range []float64{0.1, 0.6, 1.5} {
			settings := DefaultSettings()
			settings.KeyboardLayout, settings.Scale = layout, scale
			contentWidth, contentHeight := WindowDimensions(layout, scale)
			for _, test := range []struct {
				width   float64
				padding int
			}{{0, 0}, {0.1, 3}, {1, 3}, {3.1, 6}, {6, 8}} {
				settings.OutlineWidth = test.width
				width, height := DisplayDimensions(settings)
				if width-2*test.padding != contentWidth || height-2*test.padding != contentHeight {
					t.Errorf("layout %s scale %v outline %v changed content dimensions", layout, scale, test.width)
				}
			}
		}
	}
}

func TestMissingCatIDsCreateSeparateCats(t *testing.T) {
	dir := t.TempDir()
	list := []CustomCat{}
	for count := 0; count < 2; count++ {
		var cat CustomCat
		if err := json.Unmarshal([]byte(`{"name":"a very long name for a cat","fur":"#112233"}`), &cat); err != nil {
			t.Fatal(err)
		}
		if _, err := UpsertCustomCat(dir, &list, cat); err != nil {
			t.Fatal(err)
		}
	}
	if len(LoadCustomCats(dir)) != 2 {
		t.Fatal("creating a cat without an id overwrote the previous cat")
	}
	long := strings.Repeat("a", 32)
	list = []CustomCat{{ID: long}}
	id := UniqueCatID(long, list)
	if SanitizeCatID(id) != id || id == long {
		t.Fatalf("generated ID does not survive saving: %q", id)
	}
}

func TestSettingsChangesPreserveOtherProcesses(t *testing.T) {
	dir := t.TempDir()
	original := DefaultSettings()
	if err := SaveSettings(dir, original); err != nil {
		t.Fatal(err)
	}
	_, err := UpdateSettings(dir, func(current *Settings) { current.Coat = "orange" })
	if err != nil {
		t.Fatal(err)
	}
	next := original
	next.OutlineWidth = 3.5
	saved, err := SaveSettingsChanges(dir, original, next)
	if err != nil || saved.Coat != "orange" || saved.OutlineWidth != 3.5 {
		t.Fatalf("lost an external edit: %+v %v", saved, err)
	}
	first, second := []CustomCat{}, []CustomCat{}
	if _, err := UpsertCustomCat(dir, &first, CustomCat{ID: "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := UpsertCustomCat(dir, &second, CustomCat{ID: "second"}); err != nil {
		t.Fatal(err)
	}
	if len(LoadCustomCats(dir)) != 2 {
		t.Fatal("stale editor lost a cat created by MCP")
	}
}
