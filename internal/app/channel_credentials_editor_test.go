package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func TestR06StaleOAuthModelRevisionRejectsWholeEditorWrite(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "stale-editor.db"))
	cfg := r06Channel(t, st, "codex")
	// Simulate an editor still holding its old one-model scope while the saved
	// credential lifecycle has expanded the authoritative model catalogue.
	body, _ := json.Marshal(gin.H{"name": "stale editor must not change name", "auth_type": model.AuthTypeCodexOAuth, "urls": cfg.URLs, "models": cfg.ModelEntries[:1], "api_keys": []any{}, "enabled": true, "cost_multiplier": 1, "expected_oauth_model_revision": strings.Repeat("a", 64)})
	srv := &Server{store: st}
	c, w := newTestContext(t, newRequest(http.MethodPut, "/synthetic-channel", bytes.NewReader(body)))
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(cfg.ID)}}
	srv.handleUpdateChannel(c, cfg.ID)
	if w.Code != 409 {
		t.Fatalf("stale OAuth model guard status=%d,want409", w.Code)
	}
	latest, err := st.GetOAuthConfig(context.Background(), cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if latest.Name != cfg.Name || len(latest.ModelEntries) != len(cfg.ModelEntries) {
		t.Fatal("stale OAuth editor partly committed before returning conflict")
	}
}

type r06StaleEditorStore struct {
	storage.Store
	old *model.Config
}

func (s *r06StaleEditorStore) GetConfig(context.Context, int64) (*model.Config, error) {
	return s.old.Clone(), nil
}
func TestR06OAuthEditorReadsAuthoritativeModelSnapshot(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "primary-editor.db"))
	cfg := r06Channel(t, st, "codex")
	latest := cfg.Clone()
	latest.Name = "authoritative editor name"
	latest.ModelEntries = cfg.ModelEntries[:1]
	if _, err := st.UpdateConfig(context.Background(), cfg.ID, latest); err != nil {
		t.Fatal(err)
	}
	cache := NewStatsCache(st)
	t.Cleanup(cache.Close)
	srv := &Server{store: &r06StaleEditorStore{Store: st, old: cfg}, statsCache: cache}
	c, w := newTestContext(t, newRequest(http.MethodGet, "/synthetic-editor", nil))
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(cfg.ID)}}
	srv.HandleChannelEditor(c)
	if w.Code != 200 {
		t.Fatalf("editor read status=%d", w.Code)
	}
	var body APIResponse[struct {
		Channel struct {
			Name   string             `json:"name"`
			Models []model.ModelEntry `json:"models"`
		} `json:"channel"`
		Revision string `json:"oauth_model_revision"`
	}]
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Channel.Name != "authoritative editor name" || len(body.Data.Channel.Models) != 1 {
		t.Fatal("OAuth editor used stale ordinary replica data")
	}
	if len(body.Data.Revision) != 64 {
		t.Fatal("OAuth editor omitted model revision needed to guard stale saves")
	}
}
