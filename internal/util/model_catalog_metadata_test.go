package util_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/util"
)

func TestModelCatalogMetadataRetainsExplicitCapabilitiesAndUnknowns(t *testing.T) {
	raw := validModelsDevFixture(t, "openai", "catalog-evidence", map[string]any{
		"family": "catalog-family", "tool_call": true, "structured_output": false,
		"reasoning": false, "limit": map[string]any{"context": 128000, "output": 8192},
		"modalities": map[string]any{"input": []string{"text", "image"}, "output": []string{"text"}},
	})
	snapshot, err := util.ParseModelsDevCatalog(bytes.NewReader(raw), "", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	entry, found := snapshot.Model("catalog-evidence")
	if !found {
		t.Fatal("metadata fixture missing")
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"family": "catalog-family", "tools": true, "structured_output": false, "reasoning": false, "context_tokens": float64(128000), "max_output_tokens": float64(8192)} {
		if fields[key] != want {
			t.Errorf("%s=%v, want %v", key, fields[key], want)
		}
	}
	if modalities, ok := fields["input_modalities"].([]any); !ok || len(modalities) != 2 || modalities[1] != "image" {
		t.Errorf("input modalities lost: %s", encoded)
	}
	unknown, _ := snapshot.Model("anthropic-model")
	unknownJSON, _ := json.Marshal(unknown)
	var missing map[string]any
	_ = json.Unmarshal(unknownJSON, &missing)
	if missing["tools"] != nil || missing["reasoning"] != nil || missing["context_tokens"] != nil {
		t.Fatalf("omitted metadata became known: %s", unknownJSON)
	}
}

func TestModelCatalogMetadataReadDoesNotMutateInstalledSnapshot(t *testing.T) {
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	raw := validModelsDevFixture(t, "openai", "immutable-fact", map[string]any{
		"reasoning": true, "modalities": map[string]any{"input": []string{"image"}, "output": []string{"text"}},
	})
	snapshot, err := util.ParseModelsDevCatalog(bytes.NewReader(raw), "", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := util.InstallModelCatalog(snapshot, "models.dev"); err != nil {
		t.Fatal(err)
	}
	entries := util.CurrentModelCatalogEntries()
	encoded, _ := json.Marshal(entries)
	for index := range entries {
		entries[index].Provider = "mutated"
		entries[index].OutputModalities[0] = "mutated"
	}
	again, _ := json.Marshal(util.CurrentModelCatalogEntries())
	if string(encoded) != string(again) {
		t.Fatal("returned entries alias installed snapshot")
	}
}
