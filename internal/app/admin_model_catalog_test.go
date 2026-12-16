package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

type modelCatalogTestView struct {
	Version int `json:"version"`
	Total   int `json:"total"`
	Limit   int `json:"limit"`
	Offset  int `json:"offset"`
	Items   []struct {
		Model          string `json:"model"`
		CanonicalModel string `json:"canonical_model"`
		Provider       struct {
			Value  string `json:"value"`
			Status string `json:"status"`
		} `json:"provider"`
		Pricing struct {
			Status string `json:"status"`
		} `json:"pricing"`
	} `json:"items"`
}

func TestAdminModelCatalogRejectsUnappliedScopeAndMalformedFilters(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	g := modelRoutesTestEngine(t, s)
	for _, query := range []string{"limit=", "offset=", "token_id=", "client_protocol=", "pricing_status=free-ish", "capability=guess", "source=guess", "free_only=1", "client_protocol=openai", "limit=1&limit=2", "search=x%00"} {
		t.Run(query, func(t *testing.T) { readModelRouteAPI(t, g, "/admin/model-catalog?"+query, 400, nil) })
	}
}

func TestAdminModelCatalogScopeMatchesRouteDiagnosticsWithoutExternalRequests(t *testing.T) {
	s, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	var hits atomic.Int64
	upstream := newTestHTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	t.Cleanup(upstream.Close)
	channel := createDiagnosticChannel(t, s, "catalog-scope", 10, 1)
	changeDiagnosticConfig(t, s, channel.ID, func(cfg *model.Config) { cfg.URLs = model.ChannelURLs{{URL: upstream.URL}} })
	token := &model.AuthToken{Token: model.HashToken("catalog-token-secret"), IsActive: true, AllowedModels: []string{"another-model"}, AllowedProtocols: []string{"openai"}}
	if err := store.CreateAuthToken(context.Background(), token); err != nil {
		t.Fatal(err)
	}
	s.authService = newTestAuthService(t)
	s.authService.store = store
	if err := s.authService.ReloadAuthTokens(); err != nil {
		t.Fatal(err)
	}
	manualTools := model.CatalogOverrideField[bool]{Status: model.CatalogFieldKnown, Value: true}
	if _, err := storage.SaveModelCatalogOverride(context.Background(), store, model.CatalogOverrideRecord{Model: "gpt-route", Fields: model.CatalogOverrideFields{Tools: &manualTools}}, 0); err != nil {
		t.Fatal(err)
	}
	g := modelRoutesTestEngine(t, s)
	path := fmt.Sprintf("/admin/model-catalog?model=gpt-route&client_protocol=openai&token_id=%d", token.ID)
	w := readModelRouteAPI(t, g, path, 200, nil)
	var response struct {
		Scope *ModelRouteDiagnosticResponse `json:"scope"`
	}
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &response)
	if response.Scope == nil || response.Scope.Model != "gpt-route" || response.Scope.Token.Admission != "blocked" {
		t.Fatalf("scope was ignored: %s", w.Body.String())
	}
	if hits.Load() != 0 {
		t.Fatalf("catalog read made %d external requests", hits.Load())
	}
	for _, secret := range []string{"catalog-token-secret", token.Token, upstream.URL} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("catalog leaked %q", secret)
		}
	}
	unauth := httptest.NewRecorder()
	g.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, path, nil))
	if unauth.Code != 401 {
		t.Fatalf("unauthenticated read status=%d", unauth.Code)
	}
	stored, err := store.GetAuthToken(context.Background(), token.ID)
	if err != nil || stored.LastUsedAt != nil {
		t.Fatalf("read advanced token: %+v %v", stored, err)
	}
}

func TestAdminModelCatalogObservationIncludesRefreshTimeAndExplicitMetadata(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	var entry util.ModelCatalogEntry
	if err := json.Unmarshal([]byte(`{"id":"catalog-known","provider":"openai","tools":true,"structured_output":false,"context_tokens":128000,"input_modalities":["text","image"],"output_modalities":["text"],"pricing":{"InputPrice":0,"OutputPrice":0}}`), &entry); err != nil {
		t.Fatal(err)
	}
	fetched := time.Now().UTC()
	if err := util.InstallModelCatalog(&util.ModelCatalogSnapshot{Version: 1, FetchedAt: fetched, Models: []util.ModelCatalogEntry{entry}}, "cache"); err != nil {
		t.Fatal(err)
	}
	g := modelRoutesTestEngine(t, s)
	w := readModelRouteAPI(t, g, "/admin/model-catalog?search=catalog-known&capability=tools&free_only=true", 200, nil)
	var response struct {
		Items      []model.ModelCatalogFact `json:"items"`
		ObservedAt time.Time                `json:"observed_at"`
	}
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &response)
	if len(response.Items) != 1 || response.ObservedAt.IsZero() {
		t.Fatalf("missing fact metadata: %s", w.Body.String())
	}
	fact := response.Items[0]
	if fact.Capabilities.Tools.Status != model.CatalogFieldKnown || fact.Capabilities.StructuredOutput.Status != model.CatalogFieldUnsupported || fact.Capabilities.ContextTokens.Value != 128000 || !fact.Pricing.ObservedAt.Equal(fetched) {
		t.Fatalf("metadata dropped: %+v", fact)
	}
}

func TestAdminModelCatalogListsFactsWithPaginationAndSearch(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	if err := util.InstallModelCatalog(&util.ModelCatalogSnapshot{
		Version:   util.ModelCatalogSchemaVersion,
		FetchedAt: time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
		Models: []util.ModelCatalogEntry{
			{ID: "gpt-5", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 2}},
			{ID: "claude-4", Provider: "anthropic", Pricing: util.ModelPricing{InputPrice: 3, OutputPrice: 15}},
		},
	}, "test"); err != nil {
		t.Fatal(err)
	}

	g := modelRoutesTestEngine(t, s)
	readModelRouteAPI(t, g, "/admin/model-catalog?limit=1&offset=1", http.StatusOK, nil)
	w := readModelRouteAPI(t, g, "/admin/model-catalog?search=claude", http.StatusOK, nil)
	var response modelCatalogTestView
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &response)
	if response.Version != 1 || response.Total != 1 || len(response.Items) != 1 || response.Items[0].Model != "claude-4" {
		t.Fatalf("unexpected catalog response: %+v", response)
	}
}

func TestAdminModelCatalogServesEmbeddedEntriesWithoutRemoteSnapshot(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)

	g := modelRoutesTestEngine(t, s)
	w := readModelRouteAPI(t, g, "/admin/model-catalog?limit=5&source=builtin", http.StatusOK, nil)
	var response struct {
		Total         int                      `json:"total"`
		CatalogSource string                   `json:"catalog_source"`
		Items         []model.ModelCatalogFact `json:"items"`
	}
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &response)
	if response.Total == 0 || len(response.Items) == 0 || response.CatalogSource != util.ModelCatalogEmbeddedSource {
		t.Fatalf("embedded catalog fallback = %+v", response)
	}
	for _, fact := range response.Items {
		if fact.Pricing.Status != model.CatalogFieldKnown {
			t.Fatalf("embedded model %q lost pricing: %+v", fact.Model, fact.Pricing)
		}
		if len(fact.Sources) == 0 || fact.Sources[0].Source != util.ModelCatalogEmbeddedSource {
			t.Fatalf("embedded model %q has wrong sources: %+v", fact.Model, fact.Sources)
		}
	}
}

func TestAdminModelCatalogTreatsCachedSnapshotAsModelsDevEvidence(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	if err := util.InstallModelCatalog(&util.ModelCatalogSnapshot{
		Version:   util.ModelCatalogSchemaVersion,
		FetchedAt: time.Now().UTC(),
		Models: []util.ModelCatalogEntry{
			{ID: "cached-source-model", Provider: "openai", Pricing: util.ModelPricing{InputPrice: 1, OutputPrice: 2}},
		},
	}, "cache"); err != nil {
		t.Fatal(err)
	}

	g := modelRoutesTestEngine(t, s)
	w := readModelRouteAPI(t, g, "/admin/model-catalog?search=cached-source-model&source=models.dev", http.StatusOK, nil)
	var response struct {
		Total         int                      `json:"total"`
		CatalogSource string                   `json:"catalog_source"`
		Items         []model.ModelCatalogFact `json:"items"`
	}
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &response)
	if response.Total != 1 || len(response.Items) != 1 || response.CatalogSource != "cache" {
		t.Fatalf("cached catalog response = %+v", response)
	}
	if len(response.Items[0].Sources) == 0 || response.Items[0].Sources[0].Source != "models.dev" {
		t.Fatalf("cached catalog evidence = %+v", response.Items[0].Sources)
	}
}

func TestAdminModelCatalogReportsUnknownPriceForConfiguredOnlyModel(t *testing.T) {
	s, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	channel := &model.Config{Name: "catalog-observed", Enabled: true, URLs: model.ChannelURLs{{URL: "https://catalog.example"}}, ModelEntries: []model.ModelEntry{{Model: "local-only"}}}
	if _, err := store.CreateConfig(context.Background(), channel); err != nil {
		t.Fatal(err)
	}

	g := modelRoutesTestEngine(t, s)
	w := readModelRouteAPI(t, g, "/admin/model-catalog?search=local-only", http.StatusOK, nil)
	var response modelCatalogTestView
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &response)
	if response.Total != 1 || response.Items[0].Pricing.Status != string(model.CatalogFieldUnknown) {
		t.Fatalf("configured-only model was not unknown-priced: %+v", response)
	}
}

func TestAdminModelCatalogRejectsInvalidProtocolAndMissingToken(t *testing.T) {
	s, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	g := modelRoutesTestEngine(t, s)
	readModelRouteAPI(t, g, "/admin/model-catalog?client_protocol=not-a-protocol", http.StatusBadRequest, nil)
	readModelRouteAPI(t, g, "/admin/model-catalog?token_id=999999", http.StatusNotFound, nil)
}

func TestAdminModelCatalogReadsWithoutOpeningCredentials(t *testing.T) {
	s, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	ctx := context.Background()
	db := store.(*sqlstore.SQLStore)
	channel := createDiagnosticChannel(t, s, "metadata-only", 10, 1)
	oauth, err := store.CreateConfig(ctx, &model.Config{Name: "unreadable-unrelated-oauth", AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "synthetic-catalog-secret", URLs: model.ChannelURLs{{URL: "https://synthetic.invalid"}}, ModelEntries: []model.ModelEntry{{Model: "other-model"}}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var oauthRaw, keyRaw string
	if err := db.QueryRowContext(ctx, `SELECT oauth_credential FROM channels WHERE id=?`, oauth.ID).Scan(&oauthRaw); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT api_key FROM api_keys WHERE channel_id=?`, channel.ID).Scan(&keyRaw); err != nil {
		t.Fatal(err)
	}
	corrupt := func(raw string) string {
		start := strings.LastIndex(raw, ".") + 1
		replacement := "A"
		if raw[start] == 'A' {
			replacement = "B"
		}
		return raw[:start] + replacement + raw[start+1:]
	}
	if _, err := db.ExecContext(ctx, `UPDATE channels SET oauth_credential=? WHERE id=?`, corrupt(oauthRaw), oauth.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE api_keys SET api_key=? WHERE channel_id=?`, corrupt(keyRaw), channel.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListConfigs(ctx); err == nil {
		t.Fatal("fixture must fail when opening encrypted OAuth credentials")
	}
	if _, err := store.GetAllAPIKeys(ctx); err == nil {
		t.Fatal("fixture must fail when opening encrypted API keys")
	}
	metadata, err := store.ListConfigMetadata(ctx)
	if err != nil || len(metadata) != 2 {
		t.Fatalf("read config metadata: %+v %v", metadata, err)
	}
	for _, cfg := range metadata {
		if cfg.OAuthCredential != "" {
			t.Fatal("credential material entered metadata projection")
		}
	}
	keyMetadata, err := store.GetAllAPIKeyMetadata(ctx)
	if err != nil || len(keyMetadata[channel.ID]) != 1 || keyMetadata[channel.ID][0].APIKey != "" {
		t.Fatalf("read API key metadata: %+v %v", keyMetadata, err)
	}
	g := modelRoutesTestEngine(t, s)
	readModelRouteAPI(t, g, "/admin/model-catalog?search=gpt-route", 200, nil)
	readModelRouteAPI(t, g, "/admin/model-catalog?model=gpt-route&client_protocol=openai", 200, nil)
}

func TestAdminModelCatalogMetadataDiagnosticsMatchAliasWildcardAndCachedKeyScope(t *testing.T) {
	s, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	ctx := context.Background()
	primary := createDiagnosticChannel(t, s, "catalog-primary", 20, 1)
	mapped := createDiagnosticChannel(t, s, "catalog-mapped", 10, 1)
	wildcard := createDiagnosticChannel(t, s, "catalog-wildcard", 5, 1)
	changeDiagnosticConfig(t, s, mapped.ID, func(cfg *model.Config) { cfg.ModelEntries = []model.ModelEntry{{Model: "vendor/gpt-route"}} })
	changeDiagnosticConfig(t, s, wildcard.ID, func(cfg *model.Config) { cfg.ModelEntries = []model.ModelEntry{{Model: "*"}} })
	s.modelAliases = newModelAliasRegistry([]model.ModelAliasGroup{{Canonical: "gpt-route", Aliases: []string{"vendor/gpt-route"}, Enabled: true}})
	s.channelCache = storage.NewChannelCache(store, time.Hour)
	if _, err := s.getEnabledChannelsSnapshotByModel(ctx, "*"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.getAPIKeys(ctx, primary.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateAPIKeyMetadata(ctx, primary.ID, map[int]model.APIKey{0: {AllowedModels: []string{"other"}}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gpt-route", "vendor/gpt-route", "wildcard-only-model"} {
		t.Run(name, func(t *testing.T) {
			existing, err := s.buildRouteDiagnostics(ctx, 0, name, "openai", 0)
			if err != nil {
				t.Fatal(err)
			}
			catalog, err := s.buildModelCatalogDiagnostics(ctx, name, "openai", 0)
			if err != nil {
				t.Fatal(err)
			}
			if catalog.Policy.CandidateCount != existing.Policy.CandidateCount || catalog.Policy.PoolMode != existing.Policy.PoolMode || len(catalog.Related) != len(existing.Related) {
				t.Fatalf("catalog changed route selection: catalog=%+v existing=%+v", catalog.Policy, existing.Policy)
			}
			for index, channel := range catalog.Related {
				reference := existing.Related[index]
				if channel.ChannelID != reference.ChannelID || channel.Candidate != reference.Candidate || channel.ModelEligibleKeyCount != reference.ModelEligibleKeyCount || channel.Attemptable != reference.Attemptable {
					t.Fatalf("catalog changed channel/key observation: catalog=%+v existing=%+v", channel, reference)
				}
			}
		})
	}
}

func TestAdminModelCatalogServesModelsForLegacyMillisecondSiteProjection(t *testing.T) {
	s, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	util.RestoreEmbeddedModelCatalog()
	t.Cleanup(util.RestoreEmbeddedModelCatalog)
	if err := util.InstallModelCatalog(&util.ModelCatalogSnapshot{
		Version:   util.ModelCatalogSchemaVersion,
		FetchedAt: time.Now().UTC(),
		Models: []util.ModelCatalogEntry{{
			ID:       "legacy-ms-model",
			Provider: "openai",
			Pricing:  util.ModelPricing{InputPrice: 1, OutputPrice: 2},
		}},
	}, "test"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	site, err := store.CreateSite(ctx, &model.Site{
		Name:     "catalog-legacy-ms-site",
		Platform: model.SitePlatformNewAPIFamily,
		BaseURL:  "https://catalog-legacy-ms.example.com",
		Enabled:  true,
		Timezone: "Asia/Shanghai",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	account, err := store.CreateSiteAccount(ctx, &model.SiteAccount{
		SiteID:          site.ID,
		Label:           "account",
		CredentialType:  model.CredentialTypeAPIKey,
		Enabled:         true,
		Status:          model.SiteAccountStatusHealthy,
		BalanceCurrency: "USD",
	})
	if err != nil {
		t.Fatalf("create site account: %v", err)
	}
	projection, err := store.UpsertSiteProjection(ctx, model.SiteProjectionInput{
		SiteAccountID: account.ID,
		ProjectionKey: "key:legacy-ms",
		Name:          "catalog-legacy-ms-channel",
		BaseURL:       site.BaseURL,
		Protocols:     []string{"openai"},
		Models:        []string{"legacy-ms-model"},
		APIKey:        "sk-catalog-legacy-ms",
		Enabled:       true,
		Force:         true,
	})
	if err != nil {
		t.Fatalf("create projection: %v", err)
	}
	const observedUnix = int64(1700000123)
	sqlStore, ok := store.(*sqlstore.SQLStore)
	if !ok {
		t.Fatalf("unexpected store type %T", store)
	}
	if _, err := sqlStore.ExecContext(ctx, "UPDATE channels SET created_at=?, updated_at=? WHERE id=?",
		observedUnix*1000, observedUnix*1000, projection.Channel.ID); err != nil {
		t.Fatalf("write legacy millisecond timestamps: %v", err)
	}

	g := modelRoutesTestEngine(t, s)
	w := readModelRouteAPI(t, g, "/admin/model-catalog?limit=24&offset=0", http.StatusOK, nil)
	if w.Body.Len() == 0 {
		t.Fatal("model catalog returned an empty body")
	}
	var response struct {
		Total int `json:"total"`
		Items []struct {
			Model   string `json:"model"`
			Sources []struct {
				Source     string    `json:"source"`
				ObservedAt time.Time `json:"observed_at"`
			} `json:"sources"`
		} `json:"items"`
	}
	mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &response)
	if response.Total == 0 || len(response.Items) != 1 || response.Items[0].Model != "legacy-ms-model" {
		t.Fatalf("unexpected catalog response: %s", w.Body.String())
	}
	wantObserved := time.Unix(observedUnix, 0).UTC()
	foundChannelSource := false
	for _, source := range response.Items[0].Sources {
		if source.Source != "channel_configuration" {
			continue
		}
		foundChannelSource = true
		if !source.ObservedAt.Equal(wantObserved) {
			t.Fatalf("channel_configuration observed_at=%s, want %s", source.ObservedAt, wantObserved)
		}
	}
	if !foundChannelSource {
		t.Fatalf("channel_configuration source missing: %s", w.Body.String())
	}
}
