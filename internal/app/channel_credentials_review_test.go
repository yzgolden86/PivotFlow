package app

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/codexauth"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func TestR06IndependentStaleMemoryAfterOtherManagerRecovered(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "stale-memory.db"))
	cfg := r06Channel(t, base, "codex")
	fault := &r06FaultStore{Store: base}
	fault.failCredential.Store(true)
	first, calls := r06Codex(t, fault, cfg, r06SingleReply)
	if _, err := first.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("fixture did not leave pending")
	}
	other := newCodexCredentialManager(first.service, base, nil, nil)
	if _, err := other.recoverCredential(context.Background(), cfg); err != nil {
		t.Fatalf("second manager recovery: %v", err)
	}
	fault.failCredential.Store(false)
	for i := 0; i < 2; i++ {
		got, err := first.recoverCredential(context.Background(), cfg)
		if err != nil || got == nil {
			t.Errorf("recovered durable result remains rejected on retry %d: %v", i+1, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected upstream replay")
	}
}

func TestR06IndependentStatusKeepsMemoryKnownResultRecoverable(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "known-memory.db"))
	cfg := r06Channel(t, base, "codex")
	fault := &r06AckStore{Store: base, blockOutcome: true}
	m, calls := r06Codex(t, fault, cfg, r06SingleReply)
	if _, err := m.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("fixture did not retain memory candidate")
	}
	srv := &Server{store: fault, codexCredentials: m}
	c, w := newTestContext(t, newRequest(http.MethodGet, "/synthetic-status", nil))
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(cfg.ID)}}
	srv.HandleChannelOAuthRecovery(c)
	if !strings.Contains(w.Body.String(), `"can_recover":true`) || !strings.Contains(w.Body.String(), `"credential_state":"save_pending"`) {
		t.Errorf("known result hidden from recovery entry: status=%d body=%s", w.Code, w.Body.String())
	}
	fault.blockOutcome = false
	if _, err := m.recoverCredential(context.Background(), cfg); err != nil {
		t.Fatalf("known candidate actually was recoverable: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected replay")
	}
}

func TestR06IndependentInvalidPendingCannotReplaceCurrentCredential(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "invalid-pending.db"))
	cfg := r06Channel(t, base, "codex")
	generation, err := channelCredentialGeneration(cfg.GetAuthType(), cfg.OAuthCredential)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := codexauth.ParseCredential([]byte(cfg.OAuthCredential))
	if err != nil {
		t.Fatal(err)
	}
	candidate.Expired = "invalid-expiry"
	// JSON encoding is intentionally direct: a sealed but invalid recovery record.
	payload := strings.Replace(cfg.OAuthCredential, candidate.Expired, candidate.Expired, 1)
	old, _ := codexauth.ParseCredential([]byte(cfg.OAuthCredential))
	payload = strings.Replace(payload, old.Expired, candidate.Expired, 1)
	e := &model.ChannelCredentialExchange{ChannelID: cfg.ID, Generation: generation, AttemptID: "invalid-record", AuthType: cfg.GetAuthType(), Status: "started", PreviousCredential: cfg.OAuthCredential}
	if ok, err := base.ClaimChannelCredentialExchange(context.Background(), e); err != nil || !ok {
		t.Fatalf("fixture claim %v %v", ok, err)
	}
	e.Status = "pending"
	e.PendingCredential = payload
	if err := base.SaveChannelCredentialExchangeOutcome(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	m, calls := r06Codex(t, base, cfg, r06SingleReply)
	if _, err := m.recoverCredential(context.Background(), cfg); err == nil {
		t.Error("invalid pending accepted")
	}
	after, err := base.GetOAuthConfig(context.Background(), cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.OAuthCredential != cfg.OAuthCredential {
		t.Error("invalid pending overwrote the previously valid current credential before provider validation")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid pending called upstream")
	}
}

func TestR06IndependentSlowRefreshPreservesManualModelIntent(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "manual-model.db"))
	cfg := r06Channel(t, base, "codex")
	freeID := codexTestIDTokenForPlan(t, "r06@example.invalid", "r06-account", "free")
	selected := codexOAuthModelEntries("free")[:1]
	m, calls := r06Codex(t, base, cfg, func(w http.ResponseWriter, r *http.Request, count int32) {
		manual, err := base.GetOAuthConfig(context.Background(), cfg.ID)
		if err != nil {
			t.Error(err)
			return
		}
		manual.ModelEntries = selected
		if _, err = base.UpdateConfig(context.Background(), cfg.ID, manual); err != nil {
			t.Error(err)
			return
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"review-new-access","refresh_token":"review-new-refresh","expires_in":3600,"id_token":%q}`, freeID)
	})
	if _, err := m.credential(context.Background(), cfg, false); err != nil {
		t.Fatal(err)
	}
	after, err := base.GetOAuthConfig(context.Background(), cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.ModelEntries) != len(selected) || after.ModelEntries[0] != selected[0] {
		t.Errorf("manual one-model intent overwritten after slow refresh: got %d models, want %d", len(after.ModelEntries), len(selected))
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected replay")
	}
}

type r06IndependentHeldPendingStore struct {
	storage.Store
	entered chan struct{}
	release chan struct{}
}

func (s *r06IndependentHeldPendingStore) ListPendingChannelCredentialExchanges(ctx context.Context, id int64) ([]*model.ChannelCredentialExchange, error) {
	records, err := s.Store.ListPendingChannelCredentialExchanges(ctx, id)
	close(s.entered)
	<-s.release
	return records, err
}
func TestR06IndependentTwoManagersRecoverSameKnownCandidate(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "two-recovery.db"))
	cfg := r06Channel(t, base, "codex")
	fault := &r06FaultStore{Store: base}
	fault.failCredential.Store(true)
	origin, calls := r06Codex(t, fault, cfg, r06SingleReply)
	if _, err := origin.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("fixture did not leave pending")
	}
	hold := &r06IndependentHeldPendingStore{Store: base, entered: make(chan struct{}), release: make(chan struct{})}
	delayed := newCodexCredentialManager(origin.service, hold, nil, nil)
	done := make(chan error, 1)
	go func() { _, err := delayed.recoverCredential(context.Background(), cfg); done <- err }()
	<-hold.entered
	other := newCodexCredentialManager(origin.service, base, nil, nil)
	_, otherErr := other.recoverCredential(context.Background(), cfg)
	close(hold.release)
	delayedErr := <-done
	if otherErr != nil {
		t.Fatal(otherErr)
	}
	if delayedErr != nil {
		t.Errorf("second recovery rejected same candidate after first completed: %v", delayedErr)
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected exchange replay")
	}
}
func TestR06IndependentLateAttemptCannotRewriteNextAttempt(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "late-attempt.db"))
	cfg := r06Channel(t, base, "codex")
	generation, _ := channelCredentialGeneration(cfg.GetAuthType(), cfg.OAuthCredential)
	e := &model.ChannelCredentialExchange{ChannelID: cfg.ID, Generation: generation, AttemptID: "one", AuthType: cfg.GetAuthType(), PreviousCredential: cfg.OAuthCredential, Status: "started"}
	if ok, err := base.ClaimChannelCredentialExchange(context.Background(), e); err != nil || !ok {
		t.Fatalf("claim %v %v", ok, err)
	}
	value, _ := codexauth.ParseCredential([]byte(cfg.OAuthCredential))
	value.AccessToken = "review-confirmed-access"
	value.Expired = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	e.PendingCredential, _ = value.JSON()
	e.Status = "pending"
	if err := base.SaveChannelCredentialExchangeOutcome(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if ok, err := base.CompareAndSwapOAuthCredential(context.Background(), cfg.ID, cfg.GetAuthType(), cfg.OAuthCredential, e.PendingCredential); err != nil || !ok {
		t.Fatalf("publish %v %v", ok, err)
	}
	for _, stage := range []string{"saved", "complete"} {
		e.Status = stage
		if err := base.SaveChannelCredentialExchangeOutcome(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	next := *e
	next.AttemptID = "two"
	next.PreviousCredential = e.PendingCredential
	next.PendingCredential = ""
	next.Status = "started"
	if ok, err := base.ClaimChannelCredentialExchange(context.Background(), &next); err != nil || !ok {
		t.Fatalf("nonrotating next attempt %v %v", ok, err)
	}
	if err := base.SaveChannelCredentialExchangeOutcome(context.Background(), e); err == nil {
		t.Fatal("late old complete rewrote new attempt")
	}
	current, err := base.GetChannelCredentialExchange(context.Background(), cfg.ID, generation)
	if err != nil || current.AttemptID != "two" || current.Status != "started" {
		t.Fatalf("new attempt corrupted: %v", err)
	}
}

func TestR06CustomModelsDoNotExpandWhenPlanRemovesTheirLastAllowedModel(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "manual-none-allowed.db"))
	cfg := r06Channel(t, base, "codex")
	cfg.ModelEntries = []model.ModelEntry{{Model: "gpt-5.4", RedirectModel: "gpt-5.4", Disabled: false}}
	if _, err := base.UpdateConfig(context.Background(), cfg.ID, cfg); err != nil {
		t.Fatal(err)
	}
	freeID := codexTestIDTokenForPlan(t, "r06@example.invalid", "r06-account", "free")
	m, calls := r06Codex(t, base, cfg, func(w http.ResponseWriter, _ *http.Request, _ int32) {
		_, _ = fmt.Fprintf(w, `{"access_token":"review-model-access","refresh_token":"review-model-refresh","expires_in":3600,"id_token":%q}`, freeID)
	})
	if _, err := m.credential(context.Background(), cfg, false); err != nil {
		t.Fatal(err)
	}
	current, err := base.GetOAuthConfig(context.Background(), cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(current.ModelEntries) != 0 {
		t.Fatal("plan change expanded an intentionally restricted channel to unrelated models")
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected upstream replay")
	}
}

func TestR06OldMemoryCannotBlockANewerAcknowledgedNonrotatingAttempt(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "stale-memory-new-attempt.db"))
	cfg := r06Channel(t, base, "codex")
	fault := &r06FaultStore{Store: base}
	fault.failCredential.Store(true)
	origin, calls := r06Codex(t, fault, cfg, func(w http.ResponseWriter, _ *http.Request, count int32) {
		_, _ = fmt.Fprintf(w, `{"access_token":"synthetic-nonrotating-%d","expires_in":3600}`, count)
	})
	if _, err := origin.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("expected blocked CAS")
	}
	other := newCodexCredentialManager(origin.service, base, nil, nil)
	if _, err := other.recoverCredential(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := other.credential(context.Background(), cfg, true); err != nil {
		t.Fatal(err)
	}
	fault.failCredential.Store(false)
	got, err := origin.recoverCredential(context.Background(), cfg)
	if err != nil || got == nil || got.AccessToken != "synthetic-nonrotating-2" {
		t.Fatalf("stale memory hid newer acknowledged attempt:%v", err)
	}
	if calls.Load() != 2 {
		t.Fatal("stale memory caused unwanted exchange")
	}
}
