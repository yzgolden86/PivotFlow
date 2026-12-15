package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

func catalogOverrideRequest(t *testing.T, engine *gin.Engine, method, path, body string, status int, target any) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer model-routes-admin")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)
	if response.Code != status {
		t.Fatalf("%s %s: status=%d want=%d body=%s", method, path, response.Code, status, response.Body.String())
	}
	if target != nil {
		mustUnmarshalAPIResponseData(t, response.Body.Bytes(), target)
	}
	return response
}

func TestAdminModelCatalogOverrideSavesExactVariantAndClearRestoresProjection(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	if err := util.InstallModelCatalog(&util.ModelCatalogSnapshot{Version: util.ModelCatalogSchemaVersion, FetchedAt: time.Now().UTC(), Models: []util.ModelCatalogEntry{{ID: "gpt-5.4-mini", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 4, OutputPrice: 12}}}}, "test"); err != nil {
		t.Fatal(err)
	}
	engine := modelRoutesTestEngine(t, s)
	var initial model.CatalogOverrideRecord
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog/override?model=gpt-5.4-mini", "", 200, &initial)
	if initial.Revision != 0 || initial.Model != "gpt-5.4-mini" || initial.Fields.Tools != nil {
		t.Fatalf("initial=%+v", initial)
	}
	catalogOverrideRequest(t, engine, http.MethodPut, "/admin/model-catalog/override", `{"model":"gpt-5.4-mini","expected_revision":0,"note":"verified variant","fields":{"tools":{"status":"known","value":true},"pricing":{"status":"known","kind":"token","currency":"USD","input_price":0,"output_price":0.0000001,"cache_write_price":0.2}}}`, 200, nil)
	var saved model.CatalogOverrideRecord
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog/override?model=gpt-5.4-mini", "", 200, &saved)
	if saved.Revision != 1 || saved.Fields.Tools == nil || saved.Fields.Tools.Status != model.CatalogFieldKnown || saved.Fields.Pricing == nil {
		t.Fatalf("saved=%+v", saved)
	}
	var other model.CatalogOverrideRecord
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog/override?model=gpt-5.4", "", 200, &other)
	if other.Revision != 0 || other.Fields.Tools != nil {
		t.Fatalf("variant inherited override: %+v", other)
	}
	var applied struct {
		Items []model.ModelCatalogFact `json:"items"`
	}
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog?search=gpt-5.4-mini&source=manual_override", "", 200, &applied)
	if len(applied.Items) != 1 || applied.Items[0].Override == nil || applied.Items[0].Capabilities.Tools.Status != model.CatalogFieldKnown || applied.Items[0].Pricing.CacheWritePrice == nil || *applied.Items[0].Pricing.CacheWritePrice != 0.2 {
		t.Fatalf("manual evidence did not project through source filter: %+v", applied.Items)
	}
	var zeroPrice struct {
		Total int `json:"total"`
	}
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog?search=gpt-5.4-mini&free_only=true", "", 200, &zeroPrice)
	if zeroPrice.Total != 0 {
		t.Fatal("known nonzero cache-write reference price matched zero-price filter")
	}
	catalogOverrideRequest(t, engine, http.MethodPut, "/admin/model-catalog/override", `{"model":"gpt-5.4-mini","expected_revision":1,"fields":{}}`, 200, nil)
	var cleared model.CatalogOverrideRecord
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog/override?model=gpt-5.4-mini", "", 200, &cleared)
	if cleared.Revision != 2 || cleared.Fields.Tools != nil || len(cleared.History) != 1 {
		t.Fatalf("cleared=%+v", cleared)
	}
	var catalog struct {
		Items []model.ModelCatalogFact `json:"items"`
	}
	w := catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog?search=gpt-5.4-mini", "", 200, &catalog)
	_ = w
	for _, fact := range catalog.Items {
		if fact.Model == "gpt-5.4-mini" && fact.Override != nil {
			t.Fatalf("cleared override still applied: %+v", fact.Override)
		}
	}
	var noManualSource struct {
		Total int `json:"total"`
	}
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog?search=gpt-5.4-mini&source=manual_override", "", 200, &noManualSource)
	if noManualSource.Total != 0 {
		t.Fatalf("cleared override retained manual source: %d", noManualSource.Total)
	}
}

func TestAdminModelCatalogOverrideRejectsStaleRevisionAndStrictMalformedJSON(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	engine := modelRoutesTestEngine(t, s)
	body := `{"model":"exact-model","expected_revision":0,"fields":{"reasoning":{"status":"known","value":true}}}`
	catalogOverrideRequest(t, engine, http.MethodPut, "/admin/model-catalog/override", body, 200, nil)
	catalogOverrideRequest(t, engine, http.MethodPut, "/admin/model-catalog/override", body, 409, nil)
	for _, invalid := range []string{
		`{"model":"x","model":"y","expected_revision":0,"fields":{}}`,
		`{"model":"x","expected_revision":0,"fields":{},"extra":true}`,
		`{"model":"x","expected_revision":0,"fields":{"tools":{"status":"unknown","status":"known","value":true}}}`,
		`{"model":"x","expected_revision":0,"fields":{"tools":{"status":"unknown"}}}`,
		`{"model":"x","expected_revision":0,"fields":{"tools":{"status":"unknown","value":null}}}`,
		`{"model":"x","expected_revision":0,"fields":{"pricing":{"status":"known","kind":"token","currency":"USD","input_price":0,"output_price":0,"tiers":[{"max_input_tokens":100}]}}}`,
	} {
		catalogOverrideRequest(t, engine, http.MethodPut, "/admin/model-catalog/override", invalid, 400, nil)
	}
	catalogOverrideRequest(t, engine, http.MethodPut, "/admin/model-catalog/override", strings.Repeat("x", 33*1024), 400, nil)
	if strings.Contains(body, "secret") {
		t.Fatal("test fixture unexpectedly contains credentials")
	}
}

func TestAdminModelCatalogOverrideOnlyAdminAndNoGenericSettingsMutation(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	engine := modelRoutesTestEngine(t, s)
	unauthenticated := httptest.NewRecorder()
	engine.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/admin/model-catalog/override?model=x", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated read status=%d body=%s", unauthenticated.Code, unauthenticated.Body.String())
	}
	body := `{"model":"protected-model","expected_revision":0,"fields":{"tools":{"status":"known","value":true}}}`
	catalogOverrideRequest(t, engine, http.MethodPut, "/admin/model-catalog/override", body, 200, nil)
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/settings/model_catalog_overrides", "", 404, nil)
	catalogOverrideRequest(t, engine, http.MethodPut, "/admin/settings/model_catalog_overrides", `{"value":"{}"}`, 404, nil)
	catalogOverrideRequest(t, engine, http.MethodPost, "/admin/settings/model_catalog_overrides/reset", "", 404, nil)
	catalogOverrideRequest(t, engine, http.MethodPost, "/admin/settings/batch", `{"model_catalog_overrides":"{}"}`, 400, nil)
	stored, err := storage.ReadModelCatalogOverride(context.Background(), s.store, "protected-model")
	if err != nil || stored.Revision != 1 || stored.Fields.Tools == nil {
		t.Fatalf("dedicated override changed through generic API: %+v err=%v", stored, err)
	}
}

func TestAdminModelCatalogOverrideGetAndCatalogManualOnlyIdentity(t *testing.T) {
	s, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	tools := model.CatalogOverrideField[bool]{Status: model.CatalogFieldKnown, Value: true}
	if _, err := storage.SaveModelCatalogOverride(context.Background(), store, model.CatalogOverrideRecord{
		Model: "manual-only-model", Fields: model.CatalogOverrideFields{Tools: &tools},
	}, 0); err != nil {
		t.Fatal(err)
	}
	engine := modelRoutesTestEngine(t, s)
	var response struct {
		Version int `json:"version"`
		model.CatalogOverrideRecord
	}
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog/override?model=manual-only-model", "", 200, &response)
	if response.Version != 1 || response.Revision != 1 || response.Model != "manual-only-model" || response.History == nil {
		t.Fatalf("override contract is incomplete: %+v", response)
	}
	var catalog struct {
		Items []model.ModelCatalogFact `json:"items"`
	}
	catalogOverrideRequest(t, engine, http.MethodGet, "/admin/model-catalog?search=manual-only-model&source=manual_override", "", 200, &catalog)
	if len(catalog.Items) != 1 || catalog.Items[0].ConfiguredChannels != 0 || catalog.Items[0].EnabledChannels != 0 || catalog.Items[0].Capabilities.Tools.Status != model.CatalogFieldKnown {
		t.Fatalf("manual-only fact missing or implied a route: %+v", catalog.Items)
	}
}
