package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/antigravityauth"
	"github.com/yzgolden86/PivotFlow/internal/codexauth"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type r06FaultStore struct {
	storage.Store
	failCredential atomic.Bool
	failModels     atomic.Bool
}

func (s *r06FaultStore) UpdateOAuthCredential(ctx context.Context, id int64, v string) error {
	if s.failCredential.Load() {
		return errors.New("synthetic credential save unavailable")
	}
	return s.Store.UpdateOAuthCredential(ctx, id, v)
}
func (s *r06FaultStore) UpdateConfig(ctx context.Context, id int64, v *model.Config) (*model.Config, error) {
	if s.failModels.Load() {
		return nil, errors.New("synthetic model save unavailable")
	}
	return s.Store.UpdateConfig(ctx, id, v)
}
func r06Store(t *testing.T, path string) storage.Store {
	t.Helper()
	st, err := storage.CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cipher, err := credential.New([]byte(strings.Repeat("S", 32)), "r06-test")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.(interface {
		ConfigureCredentialCipher(context.Context, *credential.Cipher) error
	}).ConfigureCredentialCipher(context.Background(), cipher); err != nil {
		t.Fatal(err)
	}
	return st
}
func r06Channel(t *testing.T, st storage.Store, kind string) *model.Config {
	t.Helper()
	expiry := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	payload := fmt.Sprintf(`{"type":%q,"access_token":"r06-old-at","refresh_token":"r06-old-rt","expired":%q,"account_id":"r06-account","email":"r06@example.invalid","project_id":"r06-project","plan_type":"plus"}`, kind, expiry)
	authType := model.AuthTypeCodexOAuth
	if kind == "antigravity" {
		authType = model.AuthTypeAntigravityOAuth
	}
	cfg, err := st.CreateConfig(context.Background(), &model.Config{Name: "r06-synthetic", AuthType: authType, OAuthCredential: payload, Enabled: true, URLs: model.ChannelURLs{{URL: "http://127.0.0.1/synthetic"}}, ModelEntries: codexOAuthModelEntries("plus")})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}
func r06Codex(t *testing.T, st storage.Store, cfg *model.Config, reply func(http.ResponseWriter, *http.Request, int32)) (*codexCredentialManager, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reply(w, r, calls.Add(1)) }))
	t.Cleanup(server.Close)
	service := codexauth.NewService(server.Client())
	service.TokenURL = server.URL
	return newCodexCredentialManager(service, st, nil, nil), calls
}
func r06SingleReply(w http.ResponseWriter, _ *http.Request, count int32) {
	w.Header().Set("Content-Type", "application/json")
	if count > 1 {
		w.WriteHeader(400)
		_, _ = w.Write([]byte(`{"error":"synthetic_single_use_already_consumed"}`))
		return
	}
	_, _ = w.Write([]byte(`{"access_token":"r06-new-at","refresh_token":"r06-new-rt","expires_in":3600}`))
}
func TestR06KnownRotationRetriesOnlyStorage(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, base, "codex")
	fault := &r06FaultStore{Store: base}
	fault.failCredential.Store(true)
	m, calls := r06Codex(t, fault, cfg, r06SingleReply)
	if _, err := m.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("unconfirmed credential write reported success")
	}
	fault.failCredential.Store(false)
	got, err := m.credential(context.Background(), cfg, false)
	if calls.Load() != 1 {
		t.Fatalf("known returned rotation exchanged again:count=%d,want1", calls.Load())
	}
	if err != nil || got == nil || got.AccessToken != "r06-new-at" {
		t.Fatal("known pending rotation did not recover")
	}
}
func TestR06UnknownResponseSurvivesNewManagerWithoutReplay(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, st, "codex")
	m, calls := r06Codex(t, st, cfg, func(w http.ResponseWriter, _ *http.Request, _ int32) {
		w.WriteHeader(502)
		_, _ = w.Write([]byte("synthetic response lost after exchange"))
	})
	if _, err := m.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("unknown exchange accepted")
	}
	next := newCodexCredentialManager(m.service, st, nil, nil)
	if _, err := next.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("unknown exchange became success")
	}
	if calls.Load() != 1 {
		t.Fatalf("unknown generation replayed by new manager:count=%d,want1", calls.Load())
	}
}
func TestR06AntigravitySavesRotationBeforeMetadataFailure(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, st, "antigravity")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			r06SingleReply(w, r, calls.Add(1))
			return
		}
		w.WriteHeader(503)
		_, _ = w.Write([]byte(`{"error":"synthetic_metadata_unavailable"}`))
	}))
	defer server.Close()
	service := antigravityauth.NewService(server.Client())
	service.ClientID = "synthetic"
	service.ClientSecret = "synthetic"
	service.TokenURL = server.URL + "/token"
	service.DailyAPIBaseURL = server.URL
	m := newAntigravityCredentialManager(service, st, nil, nil)
	_, err := m.credential(context.Background(), cfg, false)
	if err == nil {
		t.Fatal("metadata failure must be explicit")
	}
	persisted, getErr := st.GetConfig(context.Background(), cfg.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	got, parseErr := antigravityauth.ParseCredential([]byte(persisted.OAuthCredential))
	if parseErr != nil || got.RefreshToken != "r06-new-rt" {
		t.Fatal("returned rotation was lost because metadata failed before save")
	}
	if calls.Load() != 1 {
		t.Fatalf("unexpected token exchanges=%d", calls.Load())
	}
}
func TestR06LateRefreshCannotOverwriteManualReplacement(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, st, "codex")
	manual, err := codexauth.ParseCredential([]byte(cfg.OAuthCredential))
	if err != nil {
		t.Fatal(err)
	}
	manual.AccessToken = "r06-manual-at"
	manual.RefreshToken = "r06-manual-rt"
	manual.Expired = time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	payload, err := manual.JSON()
	if err != nil {
		t.Fatal(err)
	}
	m, calls := r06Codex(t, st, cfg, func(w http.ResponseWriter, r *http.Request, count int32) {
		if err := st.UpdateOAuthCredential(context.Background(), cfg.ID, payload); err != nil {
			t.Error(err)
		}
		r06SingleReply(w, r, count)
	})
	_, _ = m.credential(context.Background(), cfg, false)
	stored, err := st.GetConfig(context.Background(), cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := codexauth.ParseCredential([]byte(stored.OAuthCredential))
	if err != nil {
		t.Fatal(err)
	}
	if got.RefreshToken != "r06-manual-rt" {
		t.Fatal("late refresh overwrote manually replaced credential")
	}
	if calls.Load() != 1 {
		t.Fatalf("token calls=%d", calls.Load())
	}
}
func TestR06KnownPendingRecoversAfterActualDatabaseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r06.db")
	base := r06Store(t, path)
	cfg := r06Channel(t, base, "codex")
	fault := &r06FaultStore{Store: base}
	fault.failCredential.Store(true)
	m, calls := r06Codex(t, fault, cfg, r06SingleReply)
	if _, err := m.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("write failure accepted")
	}
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := r06Store(t, path)
	next := newCodexCredentialManager(m.service, reopened, nil, nil)
	got, err := next.credential(context.Background(), cfg, false)
	if calls.Load() != 1 {
		t.Fatalf("reopen replayed pending exchange:count=%d,want1", calls.Load())
	}
	if err != nil || got == nil || got.RefreshToken != "r06-new-rt" {
		t.Fatal("persisted pending result did not recover after reopen")
	}
}

func (s *r06FaultStore) CompareAndSwapOAuthCredential(ctx context.Context, id int64, auth, previous, next string) (bool, error) {
	if s.failCredential.Load() {
		return false, errors.New("synthetic credential save unavailable")
	}
	return s.Store.CompareAndSwapOAuthCredential(ctx, id, auth, previous, next)
}
func (s *r06FaultStore) CompareAndSwapOAuthModels(ctx context.Context, previous *model.Config, next []model.ModelEntry, scheduled string) (bool, error) {
	if s.failModels.Load() {
		return false, errors.New("synthetic model save unavailable")
	}
	return s.Store.CompareAndSwapOAuthModels(ctx, previous, next, scheduled)
}

type r06AckStore struct {
	storage.Store
	claimAck     bool
	outcomeAck   bool
	casAck       bool
	blockOutcome bool
}

func (s *r06AckStore) ClaimChannelCredentialExchange(ctx context.Context, e *model.ChannelCredentialExchange) (bool, error) {
	changed, err := s.Store.ClaimChannelCredentialExchange(ctx, e)
	if err == nil && changed && s.claimAck {
		return false, errors.New("synthetic claim acknowledgement lost")
	}
	return changed, err
}
func (s *r06AckStore) SaveChannelCredentialExchangeOutcome(ctx context.Context, e *model.ChannelCredentialExchange) error {
	if s.blockOutcome {
		return errors.New("synthetic outcome storage unavailable")
	}
	err := s.Store.SaveChannelCredentialExchangeOutcome(ctx, e)
	if err == nil && s.outcomeAck {
		return errors.New("synthetic outcome acknowledgement lost")
	}
	return err
}
func (s *r06AckStore) CompareAndSwapOAuthCredential(ctx context.Context, id int64, auth, previous, next string) (bool, error) {
	changed, err := s.Store.CompareAndSwapOAuthCredential(ctx, id, auth, previous, next)
	if err == nil && changed && s.casAck {
		return false, errors.New("synthetic commit acknowledgement lost")
	}
	return changed, err
}
func TestR06AcknowledgedClaimRequiredBeforeHTTP(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, base, "codex")
	fault := &r06AckStore{Store: base, claimAck: true}
	m, calls := r06Codex(t, fault, cfg, r06SingleReply)
	if _, err := m.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("unknown claim accepted")
	}
	if calls.Load() != 0 {
		t.Fatal("HTTP sent after unacknowledged claim")
	}
	next := newCodexCredentialManager(m.service, base, nil, nil)
	if _, err := next.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("claim was unsafely reclaimed")
	}
	if calls.Load() != 0 {
		t.Fatal("new manager replayed unacknowledged claim")
	}
}
func TestR06LostOutcomeAndCASAcknowledgementsReadBack(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, base, "codex")
	fault := &r06AckStore{Store: base, outcomeAck: true, casAck: true}
	m, calls := r06Codex(t, fault, cfg, r06SingleReply)
	got, err := m.credential(context.Background(), cfg, false)
	if err != nil || got == nil || got.RefreshToken != "r06-new-rt" {
		t.Fatalf("committed outcome not independently confirmed:%v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("lost acknowledgement caused repeated exchange")
	}
}
func TestR06ReturnedRotationSurvivesClientCancellation(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, base, "codex")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m, calls := r06Codex(t, base, cfg, func(w http.ResponseWriter, r *http.Request, count int32) { cancel(); r06SingleReply(w, r, count) })
	_, _ = m.credential(ctx, cfg, false)
	got, err := base.GetConfig(context.Background(), cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	value, _ := codexauth.ParseCredential([]byte(got.OAuthCredential))
	if value.RefreshToken != "r06-new-rt" {
		t.Fatal("canceled client discarded known returned rotation")
	}
	if calls.Load() != 1 {
		t.Fatal("cancellation replayed HTTP")
	}
}
func TestR06TwoManagersOneExchangeAndNewIdentityIsAuthoritative(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, base, "codex")
	entered := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	m, calls := r06Codex(t, base, cfg, func(w http.ResponseWriter, r *http.Request, count int32) {
		if count == 1 {
			close(entered)
			<-release
		}
		r06SingleReply(w, r, count)
	})
	done := make(chan error, 1)
	go func() { _, err := m.credential(context.Background(), cfg, false); done <- err }()
	<-entered
	other := newCodexCredentialManager(m.service, base, nil, nil)
	if _, err := other.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("second manager accepted an unfinished exchange")
	}
	release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := other.credential(context.Background(), cfg, false)
	if err != nil || got.AccessToken != "r06-new-at" {
		t.Fatal("new manager trusted stale channel snapshot")
	}
	if calls.Load() != 1 {
		t.Fatal("two managers exchanged same generation")
	}
}
func TestR06OutcomeWriteFailureRetainsKnownPairButRestartBlocksReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r06.db")
	base := r06Store(t, path)
	cfg := r06Channel(t, base, "codex")
	fault := &r06AckStore{Store: base, blockOutcome: true}
	m, calls := r06Codex(t, fault, cfg, r06SingleReply)
	if _, err := m.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("unknown persistent write reported saved")
	}
	fault.blockOutcome = false
	got, err := m.credential(context.Background(), cfg, false)
	if err != nil || got.RefreshToken != "r06-new-rt" || calls.Load() != 1 {
		t.Fatal("memory-known pair was not storage-only retried")
	}
}
func TestR06CodexAncillaryFailureDoesNotLoseCredentialOrReexchange(t *testing.T) {
	base := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, base, "codex")
	fault := &r06FaultStore{Store: base}
	fault.failModels.Store(true)
	freeID := codexTestIDTokenForPlan(t, "r06@example.invalid", "r06-account", "free")
	m, calls := r06Codex(t, fault, cfg, func(w http.ResponseWriter, r *http.Request, count int32) {
		if count > 1 {
			r06SingleReply(w, r, count)
			return
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"r06-new-at","refresh_token":"r06-new-rt","expires_in":3600,"id_token":%q}`, freeID)
	})
	_, err := m.credential(context.Background(), cfg, false)
	var state *channelCredentialError
	if !errors.As(err, &state) || !state.Saved {
		t.Fatalf("missing saved-credential ancillary classification:%v", err)
	}
	current, _ := base.GetConfig(context.Background(), cfg.ID)
	value, _ := codexauth.ParseCredential([]byte(current.OAuthCredential))
	if value.RefreshToken != "r06-new-rt" {
		t.Fatal("ancillary error lost persisted credential")
	}
	fault.failModels.Store(false)
	got, err := m.credential(context.Background(), cfg, false)
	if err != nil || got == nil || calls.Load() != 1 {
		t.Fatal("ancillary recovery exchanged credential again")
	}
	current, _ = base.GetConfig(context.Background(), cfg.ID)
	if current.SupportsModel("gpt-5.4") {
		t.Fatal("ancillary recovery did not reconcile plan models")
	}
}

func TestR06UnknownRefreshTokenCannotBeReplayedByEditingExpiry(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, st, "codex")
	m, calls := r06Codex(t, st, cfg, func(w http.ResponseWriter, _ *http.Request, _ int32) { w.WriteHeader(502) })
	if _, err := m.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("unknown accepted")
	}
	current, _ := codexauth.ParseCredential([]byte(cfg.OAuthCredential))
	current.Expired = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	payload, _ := current.JSON()
	if err := st.UpdateOAuthCredential(context.Background(), cfg.ID, payload); err != nil {
		t.Fatal(err)
	}
	next := newCodexCredentialManager(m.service, st, nil, nil)
	_, _ = next.credential(context.Background(), cfg, false)
	if calls.Load() != 1 {
		t.Fatalf("editing expiry replayed unresolved refresh token:count=%d,want1", calls.Load())
	}
}
func TestR06ConfirmedNonrotatingRefreshTokenCanRenewAgain(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, st, "codex")
	m, calls := r06Codex(t, st, cfg, func(w http.ResponseWriter, _ *http.Request, count int32) {
		_, _ = fmt.Fprintf(w, `{"access_token":"r06-confirmed-at-%d","expires_in":3600}`, count)
	})
	for index := int32(1); index <= 2; index++ {
		got, err := m.credential(context.Background(), cfg, true)
		if err != nil || got == nil || got.AccessToken != fmt.Sprintf("r06-confirmed-at-%d", index) {
			t.Fatalf("confirmed nonrotating renewal%d: %v", index, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("confirmed renewal count=%d,want2", calls.Load())
	}
}

func TestR06RefreshAPIReportsUnknownWithoutLeakingTokens(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, st, "codex")
	m, calls := r06Codex(t, st, cfg, func(w http.ResponseWriter, _ *http.Request, _ int32) { w.WriteHeader(502) })
	server := &Server{store: st, codexCredentials: m}
	req := newRequest(http.MethodPost, fmt.Sprintf("/admin/channels/%d/codex-credential/refresh", cfg.ID), nil)
	c, w := newTestContext(t, req)
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(cfg.ID)}}
	server.HandleRefreshCodexCredential(c)
	if w.Code != 409 {
		t.Fatalf("unknown exchange status=%d,want409", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"credential_state":"unknown"`) || strings.Contains(body, "r06-old") || strings.Contains(body, "r06-new") {
		t.Fatal("unknown response missing safe actionable state or leaked credential")
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected exchange count")
	}
}
func TestR06CanceledBeforeClaimDoesNotSendHTTP(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, st, "codex")
	m, calls := r06Codex(t, st, cfg, r06SingleReply)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.credential(ctx, cfg, false); err == nil {
		t.Fatal("canceled start succeeded")
	}
	if calls.Load() != 0 {
		t.Fatal("canceled start sent HTTP")
	}
}
func TestR06LostAllOutcomeWritesThenRestartNeverReplays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r06.db")
	base := r06Store(t, path)
	cfg := r06Channel(t, base, "codex")
	fault := &r06AckStore{Store: base, blockOutcome: true}
	m, calls := r06Codex(t, fault, cfg, r06SingleReply)
	if _, err := m.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("unsaved outcome reported success")
	}
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := r06Store(t, path)
	next := newCodexCredentialManager(m.service, reopened, nil, nil)
	if _, err := next.credential(context.Background(), cfg, false); err == nil {
		t.Fatal("restart invented saved result")
	}
	if calls.Load() != 1 {
		t.Fatal("restart re-exchanged an unknown result")
	}
}
func TestR06AntigravityMetadata401NeverExchangesAgain(t *testing.T) {
	st := r06Store(t, filepath.Join(t.TempDir(), "r06.db"))
	cfg := r06Channel(t, st, "antigravity")
	var calls atomic.Int32
	serviceServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			r06SingleReply(w, r, calls.Add(1))
			return
		}
		w.WriteHeader(401)
	}))
	defer serviceServer.Close()
	svc := antigravityauth.NewService(serviceServer.Client())
	svc.TokenURL = serviceServer.URL + "/token"
	svc.DailyAPIBaseURL = serviceServer.URL
	svc.ClientID = "synthetic"
	svc.ClientSecret = "synthetic"
	m := newAntigravityCredentialManager(svc, st, nil, nil)
	for range 2 {
		if _, err := m.credential(context.Background(), cfg, false); err == nil {
			t.Fatal("metadata401 silently accepted")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("metadata path hid additional refresh exchange:count=%d", calls.Load())
	}
}
