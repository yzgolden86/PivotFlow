package storage

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestModelCatalogOverridePersistsRevisionHistoryAndClearTombstone(t *testing.T) {
	store, err := CreateSQLiteStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	known := model.CatalogOverrideField[bool]{Status: model.CatalogFieldKnown, Value: true}
	created, err := SaveModelCatalogOverride(ctx, store, model.CatalogOverrideRecord{
		Model: "gpt-5.4", Fields: model.CatalogOverrideFields{Tools: &known}, Note: "verified locally",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if created.Revision != 1 || len(created.History) != 0 {
		t.Fatalf("created=%+v", created)
	}
	cleared, err := SaveModelCatalogOverride(ctx, store, model.CatalogOverrideRecord{Model: "gpt-5.4"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Revision != 2 || len(cleared.History) != 1 || cleared.Fields.Tools != nil {
		t.Fatalf("cleared=%+v", cleared)
	}
	loaded, err := ReadModelCatalogOverride(ctx, store, "gpt-5.4")
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Revision != 2 || len(loaded.History) != 1 || loaded.Fields.Tools != nil {
		t.Fatalf("loaded=%+v", loaded)
	}
}

func TestModelCatalogOverrideRejectsStaleRevisionAndKeepsExactVariantsSeparate(t *testing.T) {
	store, err := CreateSQLiteStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	if _, err := SaveModelCatalogOverride(ctx, store, model.CatalogOverrideRecord{Model: "gpt-5.4-mini"}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveModelCatalogOverride(ctx, store, model.CatalogOverrideRecord{Model: "gpt-5.4-mini"}, 0); !errors.Is(err, ErrModelCatalogOverrideConflict) {
		t.Fatalf("stale revision err=%v, want conflict", err)
	}
	if _, err := SaveModelCatalogOverride(ctx, store, model.CatalogOverrideRecord{Model: "gpt-5.4"}, 0); err != nil {
		t.Fatal(err)
	}
	mini, err := ReadModelCatalogOverride(ctx, store, "gpt-5.4-mini")
	if err != nil {
		t.Fatal(err)
	}
	base, err := ReadModelCatalogOverride(ctx, store, "gpt-5.4")
	if err != nil {
		t.Fatal(err)
	}
	if mini.Revision != 1 || base.Revision != 1 || mini.Model == base.Model {
		t.Fatalf("variants were merged: mini=%+v base=%+v", mini, base)
	}
}

func TestModelCatalogOverrideRoundTripsAcrossRestart(t *testing.T) {
	path := t.TempDir() + "/catalog.db"
	store, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := SaveModelCatalogOverride(ctx, store, model.CatalogOverrideRecord{Model: "restart-model", Note: "persisted"}, 0); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()
	reopened, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	record, err := ReadModelCatalogOverride(ctx, reopened, "restart-model")
	if err != nil || record.Revision != 1 || record.Note != "persisted" {
		t.Fatalf("reopened=%+v err=%v", record, err)
	}
}

type interleavingCatalogOverrideStore struct {
	Store
	interleaved atomic.Bool
}

func (s *interleavingCatalogOverrideStore) CompareAndSwapSetting(ctx context.Context, key, expected, next string) (bool, error) {
	if s.interleaved.CompareAndSwap(false, true) {
		setting, err := s.GetSetting(ctx, key)
		if err != nil {
			return false, err
		}
		document, err := decodeModelCatalogOverrideDocument(setting.Value)
		if err != nil {
			return false, err
		}
		document.Records["other-model"] = model.CatalogOverrideRecord{Model: "other-model", Revision: 1, UpdatedAt: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC), Fields: model.CatalogOverrideFields{}}
		encoded, err := json.Marshal(document)
		if err != nil {
			return false, err
		}
		if err := s.UpdateSetting(ctx, key, string(encoded)); err != nil {
			return false, err
		}
		return false, nil
	}
	return s.Store.(settingCAS).CompareAndSwapSetting(ctx, key, expected, next)
}

func TestModelCatalogOverrideRetriesConcurrentDifferentModelWithoutLosingIt(t *testing.T) {
	base, err := CreateSQLiteStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = base.Close() })
	interleaved := &interleavingCatalogOverrideStore{Store: base}
	if _, err := SaveModelCatalogOverride(context.Background(), interleaved, model.CatalogOverrideRecord{Model: "target-model"}, 0); err != nil {
		t.Fatal(err)
	}
	for _, modelName := range []string{"target-model", "other-model"} {
		record, err := ReadModelCatalogOverride(context.Background(), base, modelName)
		if err != nil || record.Revision != 1 {
			t.Fatalf("%s record=%+v err=%v", modelName, record, err)
		}
	}
}

func TestModelCatalogOverrideRejectsDuplicateAndUnknownDocumentFields(t *testing.T) {
	for _, document := range []string{
		`{"version":1,"version":1,"records":{}}`,
		`{"version":1,"records":{},"extra":true}`,
		`{"version":1,"records":{"model":{"model":"model","revision":1,"fields":{"reasoning":{"status":"known","status":"unknown","value":false}}}}}`,
	} {
		if _, err := decodeModelCatalogOverrideDocument(document); !errors.Is(err, ErrModelCatalogOverrideDocumentInvalid) {
			t.Fatalf("document %s err=%v, want invalid", document, err)
		}
	}
}

func TestModelCatalogOverrideReturnsCommittedRecordWhenHybridCacheFails(t *testing.T) {
	primary := createTestSQLiteStore(t)
	cache := createTestSQLiteStore(t)
	hybrid := NewHybridStore(cache, primary)
	t.Cleanup(func() { _ = hybrid.Close() })
	if err := cache.Close(); err != nil {
		t.Fatal(err)
	}
	record, err := SaveModelCatalogOverride(context.Background(), hybrid, model.CatalogOverrideRecord{Model: "hybrid-model"}, 0)
	if record == nil || record.Revision != 1 || !IsConfigurationCacheDegraded(err) {
		t.Fatalf("record=%+v err=%v, want committed record and cache-degraded status", record, err)
	}
	stored, readErr := ReadModelCatalogOverride(context.Background(), hybrid, "hybrid-model")
	if readErr != nil || stored.Revision != 1 {
		t.Fatalf("authoritative stored=%+v err=%v", stored, readErr)
	}
}

type uncertainCatalogOverrideStore struct {
	Store
	attempts atomic.Int64
}

func (s *uncertainCatalogOverrideStore) CompareAndSwapSetting(ctx context.Context, key, expected, next string) (bool, error) {
	s.attempts.Add(1)
	updated, err := s.Store.(settingCAS).CompareAndSwapSetting(ctx, key, expected, next)
	if err != nil {
		return updated, err
	}
	if updated {
		return false, errors.New("synthetic confirmation lost after commit")
	}
	return false, nil
}

func TestModelCatalogOverrideDoesNotReplayUncertainCommit(t *testing.T) {
	base, err := CreateSQLiteStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = base.Close() })
	uncertain := &uncertainCatalogOverrideStore{Store: base}
	proposed := model.CatalogOverrideRecord{Model: "uncertain-outcome-model"}
	record, err := SaveModelCatalogOverride(context.Background(), uncertain, proposed, 0)
	if err == nil || record != nil {
		t.Fatalf("uncertain CAS outcome was reported as confirmed: record=%+v err=%v", record, err)
	}
	if attempts := uncertain.attempts.Load(); attempts != 1 {
		t.Fatalf("uncertain write was replayed %d times", attempts)
	}
	stored, err := ReadModelCatalogOverride(context.Background(), base, proposed.Model)
	if err != nil || stored.Revision != 1 {
		t.Fatalf("read-after-uncertainty did not find committed revision: %+v err=%v", stored, err)
	}
	if _, err := SaveModelCatalogOverride(context.Background(), uncertain, proposed, 0); !errors.Is(err, ErrModelCatalogOverrideConflict) {
		t.Fatalf("stale expected revision after uncertain commit err=%v", err)
	}
	if attempts := uncertain.attempts.Load(); attempts != 1 {
		t.Fatalf("conflicted stale draft reached CAS, attempts=%d", attempts)
	}
}
