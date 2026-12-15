package app

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"

	"github.com/gin-gonic/gin"
)

func l06ChannelPayload(cfg *model.Config, apiKey, name string) map[string]any {
	return map[string]any{
		"name":                        name,
		"auth_type":                   model.AuthTypeAPIKey,
		"urls":                        cfg.URLs,
		"priority":                    cfg.Priority,
		"rpm_limit":                   cfg.RPMLimit,
		"max_concurrency":             cfg.MaxConcurrency,
		"models":                      cfg.ModelEntries,
		"api_keys":                    []map[string]any{{"api_key": apiKey, "note": "editor note"}},
		"key_strategy":                model.KeyStrategySequential,
		"enabled":                     cfg.Enabled,
		"scheduled_check_enabled":     false,
		"scheduled_check_model":       "",
		"daily_cost_limit":            cfg.DailyCostLimit,
		"cost_multiplier":             cfg.CostMultiplier,
		"protocol_transform_mode":     cfg.GetProtocolTransformMode(),
		"retry_other_keys_on_failure": cfg.RetryOtherKeysOnFailure,
		"expected_revision":           cfg.Revision,
	}
}

func TestL06ChannelEditorStaleSaveReturnsConflictWithoutOverwritingKeys(t *testing.T) {
	server, store, cleanup := setupAdminTestServer(t)
	defer cleanup()

	ctx := context.Background()
	created, err := store.CreateConfig(ctx, &model.Config{
		Name:           "l06-editor",
		URLs:           model.ChannelURLs{{URL: "https://example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Enabled:        true,
		AuthType:       model.AuthTypeAPIKey,
		CostMultiplier: 1,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	const originalKey = "sk-l06-original"
	if err := store.CreateAPIKeysBatch(ctx, []*model.APIKey{{
		ChannelID:   created.ID,
		KeyIndex:    0,
		APIKey:      originalKey,
		Note:        "initial",
		KeyStrategy: model.KeyStrategySequential,
	}}); err != nil {
		t.Fatalf("CreateAPIKeysBatch: %v", err)
	}
	snapshot, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig snapshot: %v", err)
	}

	first := snapshot.Clone()
	first.Name = "first editor"
	first.ExpectedRevision = snapshot.Revision
	firstUpdated, err := store.UpdateConfig(ctx, created.ID, first)
	if err != nil {
		t.Fatalf("first editor update: %v", err)
	}

	staleBody := l06ChannelPayload(snapshot, "sk-l06-stale", "stale editor")
	c, w := newTestContext(t, newJSONRequest(t, http.MethodPut, "/admin/channels/1", staleBody))
	server.handleUpdateChannel(c, created.ID)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale save status=%d, want %d body=%s", w.Code, http.StatusConflict, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "sk-l06-original") || strings.Contains(w.Body.String(), "sk-l06-stale") {
		t.Fatalf("conflict response leaked an API key: %s", w.Body.String())
	}
	var conflict channelConfigConflictData
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &conflict)
	if conflict.CurrentRevision != firstUpdated.Revision {
		t.Fatalf("conflict current_revision=%d, want %d", conflict.CurrentRevision, firstUpdated.Revision)
	}
	if !containsString(conflict.ChangedFields, "name") || !containsString(conflict.ChangedFields, "keys") {
		t.Fatalf("conflict changed_fields=%v, want name and keys", conflict.ChangedFields)
	}

	after, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig after conflict: %v", err)
	}
	if after.Name != first.Name || after.Revision != firstUpdated.Revision {
		t.Fatalf("stale save changed channel name/revision: got %q/%d, want %q/%d", after.Name, after.Revision, first.Name, firstUpdated.Revision)
	}
	keys, err := store.GetAPIKeys(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetAPIKeys after conflict: %v", err)
	}
	if len(keys) != 1 || keys[0].APIKey != originalKey || keys[0].Note != "initial" {
		t.Fatalf("stale save changed keys: %+v", keys)
	}
}

func TestL06ChannelEditorCurrentRevisionSaveRebuildsKeysAtomically(t *testing.T) {
	server, store, cleanup := setupAdminTestServer(t)
	defer cleanup()

	ctx := context.Background()
	created, err := store.CreateConfig(ctx, &model.Config{
		Name:           "l06-current",
		URLs:           model.ChannelURLs{{URL: "https://example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Enabled:        true,
		AuthType:       model.AuthTypeAPIKey,
		CostMultiplier: 1,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}
	if err := store.CreateAPIKeysBatch(ctx, []*model.APIKey{{
		ChannelID:   created.ID,
		KeyIndex:    0,
		APIKey:      "sk-l06-test-before",
		Note:        "before",
		KeyStrategy: model.KeyStrategySequential,
	}}); err != nil {
		t.Fatalf("CreateAPIKeysBatch: %v", err)
	}
	snapshot, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig snapshot: %v", err)
	}

	body := l06ChannelPayload(snapshot, "sk-l06-test-after", "current editor")
	c, w := newTestContext(t, newJSONRequest(t, http.MethodPut, "/admin/channels/1", body))
	server.handleUpdateChannel(c, created.ID)
	if w.Code != http.StatusOK {
		t.Fatalf("current save status=%d, want %d body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	after, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig after save: %v", err)
	}
	if after.Name != "current editor" || after.Revision <= snapshot.Revision {
		t.Fatalf("saved channel=%q revision=%d, want current editor and revision > %d", after.Name, after.Revision, snapshot.Revision)
	}
	keys, err := store.GetAPIKeys(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetAPIKeys after save: %v", err)
	}
	if len(keys) != 1 || keys[0].APIKey != "sk-l06-test-after" {
		t.Fatalf("saved keys=%+v, want rebuilt key", keys)
	}
}

func TestL06SettingRevisionsRejectStaleSingleAndBatchWrites(t *testing.T) {
	server, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	server.configService = NewConfigService(store)
	if err := server.configService.LoadDefaults(context.Background()); err != nil {
		t.Fatalf("LoadDefaults: %v", err)
	}

	auto, err := store.GetSetting(context.Background(), "auto_refresh_interval_seconds")
	if err != nil {
		t.Fatalf("GetSetting auto refresh: %v", err)
	}
	aliases, err := store.GetSetting(context.Background(), "model_alias_groups")
	if err != nil {
		t.Fatalf("GetSetting aliases: %v", err)
	}
	staleRevision := settingRevision(auto.Key, auto.Value)

	if err := store.UpdateSetting(context.Background(), auto.Key, "9"); err != nil {
		t.Fatalf("advance setting: %v", err)
	}
	c, w := newTestContext(t, newJSONRequest(t, http.MethodPut, "/admin/settings/auto_refresh_interval_seconds", map[string]string{
		"value":             "12",
		"expected_revision": staleRevision,
	}))
	c.Params = gin.Params{{Key: "key", Value: auto.Key}}
	server.AdminUpdateSetting(c)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale single setting status=%d, want %d body=%s", w.Code, http.StatusConflict, w.Body.String())
	}
	var singleConflict settingRevisionConflictData
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &singleConflict)
	if singleConflict.CurrentRevisions[auto.Key] == "" || singleConflict.CurrentRevisions[auto.Key] == staleRevision {
		t.Fatalf("single conflict current_revisions=%v, want a fresh revision", singleConflict.CurrentRevisions)
	}
	if strings.Contains(w.Body.String(), `"9"`) || strings.Contains(w.Body.String(), `"12"`) {
		t.Fatalf("single conflict response leaked setting values: %s", w.Body.String())
	}

	aliasesRevision := settingRevision(aliases.Key, aliases.Value)
	batchBody := map[string]any{
		"values": map[string]string{
			auto.Key:    "7",
			aliases.Key: `[{"canonical":"l06-model","aliases":["upstream-l06"],"enabled":true}]`,
		},
		"expected_revisions": map[string]string{
			auto.Key:    staleRevision,
			aliases.Key: aliasesRevision,
		},
	}
	c, w = newTestContext(t, newJSONRequest(t, http.MethodPost, "/admin/settings/batch", batchBody))
	server.AdminBatchUpdateSettings(c)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale batch status=%d, want %d body=%s", w.Code, http.StatusConflict, w.Body.String())
	}
	var batchConflict settingRevisionConflictData
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &batchConflict)
	if !containsString(batchConflict.ChangedKeys, auto.Key) || containsString(batchConflict.ChangedKeys, aliases.Key) {
		t.Fatalf("batch changed_keys=%v, want only %s", batchConflict.ChangedKeys, auto.Key)
	}
	if strings.Contains(w.Body.String(), "upstream-l06") || strings.Contains(w.Body.String(), `"7"`) {
		t.Fatalf("batch conflict response leaked setting values: %s", w.Body.String())
	}
	afterAliases, err := store.GetSetting(context.Background(), aliases.Key)
	if err != nil {
		t.Fatalf("GetSetting aliases after conflict: %v", err)
	}
	if afterAliases.Value != aliases.Value {
		t.Fatalf("stale batch partially wrote aliases: got %q, want %q", afterAliases.Value, aliases.Value)
	}
	afterAuto, err := store.GetSetting(context.Background(), auto.Key)
	if err != nil {
		t.Fatalf("GetSetting auto after conflict: %v", err)
	}
	if afterAuto.Value != "9" {
		t.Fatalf("stale batch changed auto refresh: got %q, want 9", afterAuto.Value)
	}

	currentRevision := settingRevision(afterAuto.Key, afterAuto.Value)
	c, w = newTestContext(t, newJSONRequest(t, http.MethodPost, "/admin/settings/batch", map[string]any{
		"values":             map[string]string{auto.Key: "11"},
		"expected_revisions": map[string]string{auto.Key: currentRevision},
	}))
	server.AdminBatchUpdateSettings(c)
	if w.Code != http.StatusOK {
		t.Fatalf("versioned batch status=%d, want %d body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	success := mustParseAPIResponse[map[string]any](t, w.Body.Bytes())
	revisions, ok := success.Data["revisions"].(map[string]any)
	if !ok || revisions[auto.Key] != settingRevision(auto.Key, "11") {
		t.Fatalf("versioned batch revisions=%v, want current revision for %s", success.Data["revisions"], auto.Key)
	}
	afterSuccess, err := store.GetSetting(context.Background(), auto.Key)
	if err != nil {
		t.Fatalf("GetSetting auto after success: %v", err)
	}
	if afterSuccess.Value != "11" {
		t.Fatalf("versioned batch value=%q, want 11", afterSuccess.Value)
	}

	staleResetRevision := settingRevision(afterSuccess.Key, afterSuccess.Value)
	if err := store.UpdateSetting(context.Background(), auto.Key, "13"); err != nil {
		t.Fatalf("advance reset fixture: %v", err)
	}
	c, w = newTestContext(t, newJSONRequest(t, http.MethodPost, "/admin/settings/auto_refresh_interval_seconds/reset", map[string]string{
		"expected_revision": staleResetRevision,
	}))
	c.Params = gin.Params{{Key: "key", Value: auto.Key}}
	server.AdminResetSetting(c)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale reset status=%d, want %d body=%s", w.Code, http.StatusConflict, w.Body.String())
	}
	afterStaleReset, err := store.GetSetting(context.Background(), auto.Key)
	if err != nil || afterStaleReset.Value != "13" {
		t.Fatalf("stale reset changed value: %+v err=%v", afterStaleReset, err)
	}
	currentResetRevision := settingRevision(afterStaleReset.Key, afterStaleReset.Value)
	c, w = newTestContext(t, newJSONRequest(t, http.MethodPost, "/admin/settings/auto_refresh_interval_seconds/reset", map[string]string{
		"expected_revision": currentResetRevision,
	}))
	c.Params = gin.Params{{Key: "key", Value: auto.Key}}
	server.AdminResetSetting(c)
	if w.Code != http.StatusOK {
		t.Fatalf("current reset status=%d, want %d body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	afterReset, err := store.GetSetting(context.Background(), auto.Key)
	if err != nil || afterReset.Value != auto.DefaultValue {
		t.Fatalf("current reset value=%+v err=%v, want default %q", afterReset, err, auto.DefaultValue)
	}
}

func TestL06ChannelChangedFieldCategoriesIncludeRequestPolicy(t *testing.T) {
	existing := &model.Config{}
	next := existing.Clone()
	next.CustomRequestRules = &model.CustomRequestRules{Headers: []model.CustomHeaderRule{{
		Action: model.RuleActionRemove,
		Name:   "X-Synthetic-Debug",
	}}}
	next.CooldownDetectionRules = &model.CooldownDetectionRules{Rules: []model.CooldownDetectionRule{{
		StatusCodes:     []int{429},
		CooldownSeconds: 30,
	}}}
	if fields := channelEditorChangedFieldCategories(existing, next, channelKeyEditorPlan{}); !containsString(fields, "policy") {
		t.Fatalf("changed fields=%v, want policy for request and cooldown rules", fields)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
