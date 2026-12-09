package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/antigravityauth"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type r06UnavailableReadStore struct{ storage.Store }

func (s *r06UnavailableReadStore) GetOAuthConfig(context.Context, int64) (*model.Config, error) {
	return nil, errors.New("synthetic backend failure with private material")
}

func TestR06RefreshAPIStatesAreActionableForBothProviders(t *testing.T) {
	for _, kind := range []string{"codex", "antigravity"} {
		for _, scenario := range []string{"unknown", "save_pending", "unavailable"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				base := r06Store(t, filepath.Join(t.TempDir(), "api.db"))
				cfg := r06Channel(t, base, kind)
				st := storage.Store(base)
				if scenario == "save_pending" {
					f := &r06FaultStore{Store: base}
					f.failCredential.Store(true)
					st = f
				}
				if scenario == "unavailable" {
					st = &r06UnavailableReadStore{Store: base}
				}
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if scenario == "unknown" {
						w.WriteHeader(502)
						return
					}
					r06SingleReply(w, r, 1)
				}))
				defer upstream.Close()
				srv := &Server{store: st}
				codex, _ := r06Codex(t, st, cfg, func(w http.ResponseWriter, r *http.Request, count int32) {
					if scenario == "unknown" {
						w.WriteHeader(502)
						return
					}
					r06SingleReply(w, r, count)
				})
				srv.codexCredentials = codex
				ag := antigravityauth.NewService(upstream.Client())
				ag.TokenURL = upstream.URL
				ag.ClientID = "synthetic"
				ag.ClientSecret = "synthetic"
				srv.antigravityCredentials = newAntigravityCredentialManager(ag, st, nil, nil)
				c, w := newTestContext(t, newRequest(http.MethodPost, "/synthetic-refresh", nil))
				c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(cfg.ID)}}
				if kind == "codex" {
					srv.HandleRefreshCodexCredential(c)
				} else {
					srv.HandleRefreshAntigravityCredential(c)
				}
				want := 503
				if scenario == "unknown" {
					want = 409
				}
				if w.Code != want {
					t.Fatalf("status=%d,want%d", w.Code, want)
				}
				var body APIResponse[struct {
					State string `json:"credential_state"`
					Saved bool   `json:"credential_saved"`
				}]
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.Success || body.Data.State != scenario || body.Data.Saved || body.Error == "" {
					t.Fatal("missing actionable unsaved state")
				}
				var decoded map[string]any
				_ = json.Unmarshal(w.Body.Bytes(), &decoded)
				if _, ok := decoded["oauth_credential"]; ok {
					t.Fatal("error disclosed a credential")
				}
			})
		}
	}
}

func TestR06RecoveryOnlyAPIWithNoPendingNeverStartsAnExchange(t *testing.T) {
	for _, kind := range []string{"codex", "antigravity"} {
		t.Run(kind, func(t *testing.T) {
			st := r06Store(t, filepath.Join(t.TempDir(), "recover-only.db"))
			cfg := r06Channel(t, st, kind)
			m, calls := r06Codex(t, st, cfg, r06SingleReply)
			srv := &Server{store: st, codexCredentials: m}
			ag := antigravityauth.NewService(m.service.Client)
			ag.TokenURL = m.service.TokenURL
			ag.DailyAPIBaseURL = m.service.TokenURL
			ag.ClientID = "synthetic"
			ag.ClientSecret = "synthetic"
			srv.antigravityCredentials = newAntigravityCredentialManager(ag, st, nil, nil)
			c, w := newTestContext(t, newRequest(http.MethodPost, "/synthetic-refresh", bytes.NewBufferString(`{"recover_only":true}`)))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(cfg.ID)}}
			if kind == "codex" {
				srv.HandleRefreshCodexCredential(c)
			} else {
				srv.HandleRefreshAntigravityCredential(c)
			}
			if calls.Load() != 0 {
				t.Fatal("storage-only recovery issued an upstream exchange")
			}
			if w.Code != 200 {
				t.Fatalf("recovery status=%d", w.Code)
			}
		})
	}
}

func TestR06RecoveryStatusReportsDurableUnknownWithoutTokens(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "status.db"))
	cfg := r06Channel(t, st, "codex")
	m, calls := r06Codex(t, st, cfg, func(w http.ResponseWriter, _ *http.Request, _ int32) { w.WriteHeader(502) })
	_, _ = m.credential(context.Background(), cfg, false)
	srv := &Server{store: st}
	handler, ok := any(srv).(interface{ HandleChannelOAuthRecovery(*gin.Context) })
	if !ok {
		t.Fatal("editor has no read-only durable recovery status entry")
	}
	c, w := newTestContext(t, newRequest(http.MethodGet, "/synthetic-recovery-status", nil))
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(cfg.ID)}}
	handler.HandleChannelOAuthRecovery(c)
	if w.Code != 200 {
		t.Fatalf("status read=%d", w.Code)
	}
	var body APIResponse[struct {
		State      string `json:"credential_state"`
		CanRefresh bool   `json:"can_refresh"`
		CanRecover bool   `json:"can_recover"`
	}]
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Success || body.Data.State != "unknown" || body.Data.CanRefresh || body.Data.CanRecover {
		t.Fatal("unknown result permitted automatic exchange/recovery")
	}
	if bytes.Contains(w.Body.Bytes(), []byte("access_token")) || bytes.Contains(w.Body.Bytes(), []byte("refresh_token")) || calls.Load() != 1 {
		t.Fatal("read-only status disclosed tokens or called upstream")
	}
}
