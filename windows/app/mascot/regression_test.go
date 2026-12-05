package mascot

import (
	"encoding/json"
	"strings"
	"testing"
)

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
