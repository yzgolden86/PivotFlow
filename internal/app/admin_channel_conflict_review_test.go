package app

import (
	"context"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestF20ChannelURLsEqualIncludesExact(t *testing.T) {
	for _, test := range []struct {
		name  string
		left  model.ChannelURLs
		right model.ChannelURLs
		want  bool
	}{
		{"equal", model.ChannelURLs{{URL: "https://example.invalid", Exact: true, Protocols: []string{"openai"}}}, model.ChannelURLs{{URL: "https://example.invalid", Exact: true, Protocols: []string{"openai"}}}, true},
		{"exact enabled", model.ChannelURLs{{URL: "https://example.invalid"}}, model.ChannelURLs{{URL: "https://example.invalid", Exact: true}}, false},
		{"exact disabled", model.ChannelURLs{{URL: "https://example.invalid", Exact: true}}, model.ChannelURLs{{URL: "https://example.invalid"}}, false},
		{"url", model.ChannelURLs{{URL: "https://first.invalid"}}, model.ChannelURLs{{URL: "https://second.invalid"}}, false},
		{"protocol", model.ChannelURLs{{URL: "https://example.invalid", Protocols: []string{"openai"}}}, model.ChannelURLs{{URL: "https://example.invalid", Protocols: []string{"anthropic"}}}, false},
		{"length", model.ChannelURLs{{URL: "https://example.invalid"}}, nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := channelURLsEqual(test.left, test.right); got != test.want {
				t.Fatalf("URL equality=%v, want %v", got, test.want)
			}
		})
	}
}

func TestF20StaleChannelConflictReportsActualFieldCategory(t *testing.T) {
	for _, test := range []struct {
		name      string
		changeURL bool
		want      []string
	}{
		{"exact URL difference", true, []string{"urls"}},
		{"same values newer revision", false, []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server, store, cleanup := setupAdminTestServer(t)
			defer cleanup()
			ctx := context.Background()
			created, err := store.CreateConfig(ctx, &model.Config{
				Name: "f20-editor", AuthType: model.AuthTypeAPIKey,
				URLs:         model.ChannelURLs{{URL: "https://review.invalid"}},
				ModelEntries: []model.ModelEntry{{Model: "model-a"}}, Enabled: true, CostMultiplier: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			const apiKey = "f20-synthetic-key"
			if err := store.CreateAPIKeysBatch(ctx, []*model.APIKey{{ChannelID: created.ID, KeyIndex: 0, APIKey: apiKey, KeyStrategy: model.KeyStrategySequential, Note: "editor note"}}); err != nil {
				t.Fatal(err)
			}
			before, err := store.GetConfig(ctx, created.ID)
			if err != nil {
				t.Fatal(err)
			}
			next := before.Clone()
			next.ExpectedRevision = before.Revision
			next.URLs[0].Exact = test.changeURL
			updated, err := store.UpdateConfig(ctx, before.ID, next)
			if err != nil {
				t.Fatal(err)
			}
			requestContext, recorder := newTestContext(t, newJSONRequest(t, http.MethodPut, "/admin/channels/1", l06ChannelPayload(before, apiKey, before.Name)))
			server.handleUpdateChannel(requestContext, before.ID)
			if recorder.Code != http.StatusConflict {
				t.Fatalf("stale save status=%d, want 409: %s", recorder.Code, recorder.Body.String())
			}
			var conflict channelConfigConflictData
			mustUnmarshalAPIResponseData(t, recorder.Body.Bytes(), &conflict)
			if !reflect.DeepEqual(conflict.ChangedFields, test.want) || conflict.CurrentRevision != updated.Revision {
				t.Fatalf("conflict=%+v, want fields=%v revision=%d", conflict, test.want, updated.Revision)
			}
			after, err := store.GetConfig(ctx, before.ID)
			if err != nil || after.Revision != updated.Revision || after.URLs[0].Exact != test.changeURL {
				t.Fatalf("stale save changed authoritative config: %+v %v", after, err)
			}
		})
	}
}

func TestF20OAuthRevisionConflictRetainsOAuthCategory(t *testing.T) {
	store := r06Store(t, filepath.Join(t.TempDir(), "oauth-conflict.db"))
	config := r06Channel(t, store, "codex")
	server := &Server{store: store}
	body := l06ChannelPayload(config, "", config.Name)
	body["auth_type"] = config.AuthType
	body["api_keys"] = []any{}
	body["expected_oauth_model_revision"] = strings.Repeat("a", 64)
	delete(body, "key_strategy")
	requestContext, recorder := newTestContext(t, newJSONRequest(t, http.MethodPut, "/admin/channels/1", body))
	server.handleUpdateChannel(requestContext, config.ID)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("OAuth revision conflict status=%d, want 409: %s", recorder.Code, recorder.Body.String())
	}
	var conflict channelConfigConflictData
	mustUnmarshalAPIResponseData(t, recorder.Body.Bytes(), &conflict)
	if !reflect.DeepEqual(conflict.ChangedFields, []string{"oauth"}) {
		t.Fatalf("OAuth conflict categories=%v, want [oauth]", conflict.ChangedFields)
	}
}
