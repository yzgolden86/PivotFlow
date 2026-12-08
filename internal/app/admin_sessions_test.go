package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

func r05AuthService(t *testing.T, credential string, store storage.Store) *AuthService {
	t.Helper()
	limiter := util.NewLoginRateLimiter()
	t.Cleanup(limiter.Stop)
	svc := NewAuthService(credential, limiter, store)
	t.Cleanup(svc.Close)
	return svc
}

func r05Login(t *testing.T, svc *AuthService, mode model.WebRole, credential string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	body := map[string]any{"mode": mode}
	if mode == model.WebRoleAdmin {
		body["password"] = credential
	} else {
		body["token"] = credential
	}
	req := newJSONRequest(t, http.MethodPost, "/login", body)
	req.RemoteAddr = "127.0.0.1:1234"
	c, w := newTestContext(t, req)
	svc.HandleLogin(c)
	var response struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("login response JSON: %v", err)
	}
	return w, response.Data.Token
}

func r05SQLite(t *testing.T, path string) storage.Store {
	t.Helper()
	store, err := storage.CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestR05PasswordChangeRevokesAcrossActualDatabaseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	store := r05SQLite(t, path)
	first := r05AuthService(t, "before-change", store)
	response, token := r05Login(t, first, model.WebRoleAdmin, "before-change")
	if response.Code != 200 || token == "" {
		t.Fatalf("initial login status=%d", response.Code)
	}
	first.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := r05SQLite(t, path)
	second := r05AuthService(t, "after-change", reopened)
	if got := runWebAuthMiddleware(t, second.RequireAdminAuth(), token).Code; got != 401 {
		t.Fatalf("old administrator bearer restored after password change and DB reopen: status=%d, want401", got)
	}
	if w, _ := r05Login(t, second, model.WebRoleAdmin, "before-change"); w.Code != 401 {
		t.Fatalf("old credential status=%d", w.Code)
	}
	if w, newToken := r05Login(t, second, model.WebRoleAdmin, "after-change"); w.Code != 200 || newToken == "" {
		t.Fatalf("new credential status=%d", w.Code)
	}
}

func TestR05SamePasswordPreservesConfirmedSessionAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	store := r05SQLite(t, path)
	first := r05AuthService(t, "unchanged", store)
	w, token := r05Login(t, first, model.WebRoleAdmin, "unchanged")
	if w.Code != 200 || token == "" {
		t.Fatalf("initial login status=%d", w.Code)
	}
	first.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	second := r05AuthService(t, "unchanged", r05SQLite(t, path))
	if got := runWebAuthMiddleware(t, second.RequireAdminAuth(), token).Code; got != 200 {
		t.Fatalf("same credential restart status=%d, want200", got)
	}
}

type r05DeleteFailureStore struct {
	storage.Store
	fail bool
}

func (s *r05DeleteFailureStore) DeleteWebSession(ctx context.Context, token string) error {
	if s.fail {
		return errors.New("synthetic delete write failure")
	}
	return s.Store.DeleteWebSession(ctx, token)
}

func TestR05LogoutFailureIsRetryableAndConfirmedRetryStaysRevoked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	base := r05SQLite(t, path)
	fault := &r05DeleteFailureStore{Store: base, fail: true}
	svc := r05AuthService(t, "logout-check", fault)
	w, token := r05Login(t, svc, model.WebRoleAdmin, "logout-check")
	if w.Code != 200 || token == "" {
		t.Fatalf("login status=%d", w.Code)
	}
	logout := func() *httptest.ResponseRecorder {
		req := newRequest(http.MethodPost, "/logout", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		c, w := newTestContext(t, req)
		svc.HandleLogout(c)
		return w
	}
	if w := logout(); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("failed durable logout status=%d, want503; body=%s", w.Code, w.Body.String())
	}
	if !svc.isValidToken(token) {
		t.Fatal("unconfirmed logout discarded current retryable session")
	}
	fault.fail = false
	if w := logout(); w.Code != 200 {
		t.Fatalf("retry status=%d", w.Code)
	}
	if svc.isValidToken(token) {
		t.Fatal("confirmed logout still authorized in memory")
	}
	if w := logout(); w.Code != 200 {
		t.Fatalf("idempotent logout status=%d", w.Code)
	}
	svc.Close()
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	restored := r05AuthService(t, "logout-check", r05SQLite(t, path))
	if got := runWebAuthMiddleware(t, restored.RequireAdminAuth(), token).Code; got != 401 {
		t.Fatalf("confirmed logout resurrected: status=%d", got)
	}
}

type r05CreateFailureStore struct{ storage.Store }

func (s r05CreateFailureStore) CreateWebSession(context.Context, string, model.WebSession) error {
	return errors.New("synthetic session write failure")
}

func TestR05LoginWriteFailureDoesNotIssueAuthorizedSession(t *testing.T) {
	svc := r05AuthService(t, "login-check", r05CreateFailureStore{r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))})
	response, token := r05Login(t, svc, model.WebRoleAdmin, "login-check")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("failed persistent login status=%d, want503", response.Code)
	}
	if token != "" {
		t.Fatal("failed persistent login exposed a session bearer")
	}
	svc.tokensMux.RLock()
	count := len(svc.validTokens)
	svc.tokensMux.RUnlock()
	if count != 0 {
		t.Fatalf("failed login published %d in-memory authorizations", count)
	}
}

func TestR05RevokeAllRoutePersistsAndKeepsTokenSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	store := r05SQLite(t, path)
	plainAPI := "sk-r05-isolated-self-service"
	api := &model.AuthToken{Token: model.HashToken(plainAPI), Description: "synthetic self-service", IsActive: true}
	if err := store.CreateAuthToken(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	svc := r05AuthService(t, "all-exit", store)
	_, one := r05Login(t, svc, model.WebRoleAdmin, "all-exit")
	_, two := r05Login(t, svc, model.WebRoleAdmin, "all-exit")
	w, self := r05Login(t, svc, model.WebRoleAPIToken, plainAPI)
	if w.Code != 200 {
		t.Fatalf("token login status=%d", w.Code)
	}
	srv := &Server{authService: svc}
	router := gin.New()
	srv.SetupRoutes(router)
	req := newRequest(http.MethodPost, "/admin/sessions/revoke-all", nil)
	req.Header.Set("Authorization", "Bearer "+one)
	out := serveHTTP(t, router, req)
	if out.Code != 200 {
		t.Fatalf("revoke-all status=%d, want200; body=%s", out.Code, out.Body.String())
	}
	for _, token := range []string{one, two} {
		if got := runWebAuthMiddleware(t, svc.RequireAdminAuth(), token).Code; got != 401 {
			t.Fatalf("old admin status=%d", got)
		}
	}
	if got := runWebAuthMiddleware(t, svc.RequireWebAuth(), self).Code; got != 200 {
		t.Fatalf("unrelated Token session status=%d", got)
	}
	svc.Close()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	restored := r05AuthService(t, "all-exit", r05SQLite(t, path))
	for _, token := range []string{one, two} {
		if got := runWebAuthMiddleware(t, restored.RequireAdminAuth(), token).Code; got != 401 {
			t.Fatalf("revoked admin resurrected: status=%d", got)
		}
	}
	if got := runWebAuthMiddleware(t, restored.RequireWebAuth(), self).Code; got != 200 {
		t.Fatalf("Token session not restored: status=%d", got)
	}
}

func TestR05CrossOriginLoginIsRejected(t *testing.T) {
	svc := r05AuthService(t, "origin-check", r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db")))
	for _, origin := range []string{"https://untrusted.invalid", "null"} {
		req := newJSONRequest(t, http.MethodPost, "http://localhost/login", map[string]string{"mode": "admin", "password": "origin-check"})
		req.Header.Set("Origin", origin)
		c, w := newTestContext(t, req)
		svc.HandleLogin(c)
		if w.Code != 403 {
			t.Errorf("untrusted origin %s status=%d, want403", origin, w.Code)
		}
	}
}

func r05Revoke(t *testing.T, svc *AuthService, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := newRequest(http.MethodPost, "/admin/sessions/revoke-all", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	c, w := newTestContext(t, req)
	svc.HandleRevokeAdminSessions(c)
	return w
}

func TestR05LegacyAdminInvalidButTokenOwnerRestores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	store := r05SQLite(t, path)
	api := &model.AuthToken{Token: model.HashToken("synthetic-r05-api"), IsActive: true}
	if err := store.CreateAuthToken(context.Background(), api); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		token string
		role  model.WebRole
		id    int64
	}{{"legacy-admin", model.WebRoleAdmin, 0}, {"legacy-token", model.WebRoleAPIToken, api.ID}} {
		if err := store.CreateWebSession(context.Background(), item.token, model.WebSession{Role: item.role, AuthTokenID: item.id, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	svc := r05AuthService(t, "migration-check", store)
	if svc.isValidToken("legacy-admin") {
		t.Fatal("unbound legacy administrator restored")
	}
	if !svc.isValidToken("legacy-token") {
		t.Fatal("legacy Token identity should remain usable")
	}
	if got := r05Revoke(t, svc, "legacy-token").Code; got != 401 {
		t.Fatalf("Token identity may not revoke admins: status=%d", got)
	}
}

func TestR05PasswordChangedBackDoesNotReviveEarlierGeneration(t *testing.T) {
	store := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	first := r05AuthService(t, "credential-a", store)
	_, one := r05Login(t, first, model.WebRoleAdmin, "credential-a")
	first.Close()
	second := r05AuthService(t, "credential-b", store)
	_, two := r05Login(t, second, model.WebRoleAdmin, "credential-b")
	second.Close()
	third := r05AuthService(t, "credential-a", store)
	if third.isValidToken(one) || third.isValidToken(two) {
		t.Fatal("credential rollback revived a previous generation")
	}
	if w, token := r05Login(t, third, model.WebRoleAdmin, "credential-a"); w.Code != 200 || token == "" {
		t.Fatalf("fresh login status=%d", w.Code)
	}
}

type r05StateFaultStore struct {
	storage.Store
	failRead          bool
	failCAS           bool
	lostCASAck        bool
	hideCommitOutcome bool
}

func (s *r05StateFaultStore) GetAdminSessionState(ctx context.Context) (model.AdminSessionState, bool, error) {
	if s.failRead {
		return model.AdminSessionState{}, false, errors.New("synthetic state read failure")
	}
	return s.Store.GetAdminSessionState(ctx)
}
func (s *r05StateFaultStore) CompareAndSwapAdminSessionState(ctx context.Context, expected string, state model.AdminSessionState) (bool, error) {
	if s.failCAS {
		return false, errors.New("synthetic state write failure")
	}
	changed, err := s.Store.CompareAndSwapAdminSessionState(ctx, expected, state)
	if s.lostCASAck && err == nil && changed {
		if s.hideCommitOutcome {
			s.failRead = true
		}
		return false, errors.New("synthetic committed response lost")
	}
	return changed, err
}

func TestR05InitialStateReadFailureFailsClosedAndLoginRecovers(t *testing.T) {
	base := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	first := r05AuthService(t, "read-check", base)
	_, old := r05Login(t, first, model.WebRoleAdmin, "read-check")
	first.Close()
	fault := &r05StateFaultStore{Store: base, failRead: true}
	second := r05AuthService(t, "read-check", fault)
	if second.isValidToken(old) {
		t.Fatal("unknown administrator state restored old permission")
	}
	if w, token := r05Login(t, second, model.WebRoleAdmin, "read-check"); w.Code != 503 || token != "" {
		t.Fatalf("unknown state login status=%d", w.Code)
	}
	fault.failRead = false
	if w, token := r05Login(t, second, model.WebRoleAdmin, "read-check"); w.Code != 200 || !second.isValidToken(token) {
		t.Fatalf("recovered login status=%d", w.Code)
	}
}

func TestR05StateCreationAndRevocationLostAckConfirmDurably(t *testing.T) {
	base := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	fault := &r05StateFaultStore{Store: base, lostCASAck: true}
	svc := r05AuthService(t, "ack-check", fault)
	if w, token := r05Login(t, svc, model.WebRoleAdmin, "ack-check"); w.Code != 200 || token == "" {
		t.Fatalf("confirmed startup commit login status=%d", w.Code)
	} else {
		if response := r05Revoke(t, svc, token); response.Code != 200 {
			t.Fatalf("confirmed revocation commit status=%d", response.Code)
		}
		svc.Close()
		restored := r05AuthService(t, "ack-check", base)
		if restored.isValidToken(token) {
			t.Fatal("confirmed lost-ack revocation resurrected")
		}
	}
}

func TestR05FailedRevokeWithConfirmedUnchangedStateAllowsExplicitRetry(t *testing.T) {
	base := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	fault := &r05StateFaultStore{Store: base}
	svc := r05AuthService(t, "retry-check", fault)
	_, token := r05Login(t, svc, model.WebRoleAdmin, "retry-check")
	fault.failCAS = true
	if got := r05Revoke(t, svc, token).Code; got != 503 {
		t.Fatalf("failed revoke status=%d", got)
	}
	if !svc.isValidToken(token) {
		t.Fatal("confirmed unchanged state lost retryable administrator session")
	}
	fault.failCAS = false
	if got := r05Revoke(t, svc, token).Code; got != 200 {
		t.Fatalf("explicit retry status=%d", got)
	}
	if svc.isValidToken(token) {
		t.Fatal("confirmed retry retained old administrator")
	}
}

type r05DeleteAckStore struct{ storage.Store }

func (s r05DeleteAckStore) DeleteWebSession(ctx context.Context, token string) error {
	if err := s.Store.DeleteWebSession(ctx, token); err != nil {
		return err
	}
	return errors.New("synthetic delete committed response lost")
}
func TestR05LogoutCommittedDeleteLostAckCanBeConfirmed(t *testing.T) {
	base := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	svc := r05AuthService(t, "delete-ack", r05DeleteAckStore{base})
	_, token := r05Login(t, svc, model.WebRoleAdmin, "delete-ack")
	req := newRequest(http.MethodPost, "/logout", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	c, w := newTestContext(t, req)
	svc.HandleLogout(c)
	if w.Code != 200 || svc.isValidToken(token) {
		t.Fatalf("confirmed durable delete status=%d", w.Code)
	}
	svc.Close()
	restored := r05AuthService(t, "delete-ack", base)
	if restored.isValidToken(token) {
		t.Fatal("confirmed deleted session restored")
	}
}

type r05SlowCreateStore struct {
	storage.Store
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *r05SlowCreateStore) CreateWebSession(ctx context.Context, token string, session model.WebSession) error {
	if session.Role == model.WebRoleAdmin {
		s.once.Do(func() { close(s.entered); <-s.release })
	}
	return s.Store.CreateWebSession(ctx, token, session)
}
func TestR05SlowLoginCannotResurrectAfterConcurrentRevokeAll(t *testing.T) {
	base := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	svc := r05AuthService(t, "concurrent-check", base)
	_, current := r05Login(t, svc, model.WebRoleAdmin, "concurrent-check")
	slow := &r05SlowCreateStore{Store: base, entered: make(chan struct{}), release: make(chan struct{})}
	svc.store = slow
	type result struct {
		status int
		token  string
	}
	logged := make(chan result, 1)
	revoked := make(chan int, 1)
	go func() {
		w, token := r05Login(t, svc, model.WebRoleAdmin, "concurrent-check")
		logged <- result{w.Code, token}
	}()
	select {
	case <-slow.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("login did not reach actual session write")
	}
	go func() { revoked <- r05Revoke(t, svc, current).Code }()
	select {
	case got := <-revoked:
		t.Fatalf("revoke raced ahead of blocked login: status=%d", got)
	case <-time.After(30 * time.Millisecond):
	}
	close(slow.release)
	login := <-logged
	if login.status != 200 || login.token == "" {
		t.Fatalf("blocked login status=%d", login.status)
	}
	if got := <-revoked; got != 200 {
		t.Fatalf("serialized revoke status=%d", got)
	}
	if svc.isValidToken(current) || svc.isValidToken(login.token) {
		t.Fatal("old or late login retained permission after revoke")
	}
	svc.Close()
	restored := r05AuthService(t, "concurrent-check", base)
	if restored.isValidToken(current) || restored.isValidToken(login.token) {
		t.Fatal("concurrent old login restored after restart")
	}
}

func TestR05LateAdmittedRevokeCannotRotateNewGeneration(t *testing.T) {
	base := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	svc := r05AuthService(t, "late-revoke", base)
	_, old := r05Login(t, svc, model.WebRoleAdmin, "late-revoke")
	if r05Revoke(t, svc, old).Code != 200 {
		t.Fatal("initial revoke")
	}
	_, current := r05Login(t, svc, model.WebRoleAdmin, "late-revoke")
	before, _, err := base.GetAdminSessionState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := r05Revoke(t, svc, old).Code; got != 401 {
		t.Fatalf("old admitted request status=%d", got)
	}
	after, _, err := base.GetAdminSessionState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if before != after || !svc.isValidToken(current) {
		t.Fatal("old admitted request altered current generation")
	}
}

func TestR05WebActionOriginsAndExplicitClientCompatibility(t *testing.T) {
	svc := r05AuthService(t, "source-check", r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db")))
	cases := []struct {
		name, origin, site, forwarded string
		want                          int
	}{
		{name: "explicit client", want: 200},
		{name: "same origin", origin: "http://localhost", site: "same-origin", want: 200},
		{name: "TLS proxy preserves browser metadata", origin: "https://localhost", site: "same-origin", want: 200},
		{name: "cross site metadata", origin: "http://localhost", site: "cross-site", want: 403},
		{name: "same site is insufficient", origin: "http://localhost", site: "same-site", want: 403},
		{name: "cross origin host", origin: "https://attacker.invalid", site: "same-origin", want: 403},
		{name: "null origin", origin: "null", want: 403},
		{name: "origin path", origin: "http://localhost/path", want: 403},
		{name: "origin userinfo", origin: "http://user@localhost", want: 403},
		{name: "scheme without same-origin metadata", origin: "https://localhost", want: 403},
		{name: "untrusted Forwarded cannot select origin", origin: "https://attacker.invalid", forwarded: "host=attacker.invalid;proto=https", want: 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := newJSONRequest(t, http.MethodPost, "http://localhost/login", map[string]string{"mode": "admin", "password": "source-check"})
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.site != "" {
				req.Header.Set("Sec-Fetch-Site", tc.site)
			}
			if tc.forwarded != "" {
				req.Header.Set("Forwarded", tc.forwarded)
				req.Header.Set("X-Forwarded-Host", "attacker.invalid")
			}
			c, w := newTestContext(t, req)
			svc.HandleLogin(c)
			if w.Code != tc.want {
				t.Fatalf("source status=%d, want%d", w.Code, tc.want)
			}
		})
	}
	req := newJSONRequest(t, http.MethodPost, "http://localhost/login", map[string]string{"mode": "admin", "password": "source-check"})
	req.Header.Set("Content-Type", "text/plain")
	c, w := newTestContext(t, req)
	svc.HandleLogin(c)
	if w.Code != 415 {
		t.Fatalf("non-JSON login status=%d", w.Code)
	}
}

func TestR05CancelledClientDoesNotUndoConfirmedRevocation(t *testing.T) {
	base := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	svc := r05AuthService(t, "cancel-check", base)
	_, token := r05Login(t, svc, model.WebRoleAdmin, "cancel-check")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := newRequest(http.MethodPost, "/admin/sessions/revoke-all", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+token)
	c, w := newTestContext(t, req)
	svc.HandleRevokeAdminSessions(c)
	if w.Code != 200 || svc.isValidToken(token) {
		t.Fatalf("cancelled client left uncommitted revocation: status=%d", w.Code)
	}
	svc.Close()
	restored := r05AuthService(t, "cancel-check", base)
	if restored.isValidToken(token) {
		t.Fatal("cancelled client resurrected confirmed revocation")
	}
}

func TestR05UnconfirmableCommittedRevokeFailsClosedAndRecoversWithLogin(t *testing.T) {
	base := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	fault := &r05StateFaultStore{Store: base}
	svc := r05AuthService(t, "unknown-check", fault)
	_, old := r05Login(t, svc, model.WebRoleAdmin, "unknown-check")
	fault.lostCASAck = true
	fault.hideCommitOutcome = true
	if got := r05Revoke(t, svc, old).Code; got != 503 {
		t.Fatalf("unknown outcome status=%d, want503", got)
	}
	if svc.isValidToken(old) {
		t.Fatal("unconfirmed generation accepted an old administrator")
	}
	if w, _ := r05Login(t, svc, model.WebRoleAdmin, "unknown-check"); w.Code != 503 {
		t.Fatalf("unreadable state login status=%d", w.Code)
	}
	fault.failRead = false
	fault.hideCommitOutcome = false
	fault.lostCASAck = false
	if w, current := r05Login(t, svc, model.WebRoleAdmin, "unknown-check"); w.Code != 200 || !svc.isValidToken(current) {
		t.Fatalf("recovered confirmed login status=%d", w.Code)
	}
	if svc.isValidToken(old) {
		t.Fatal("read recovery revived a superseded old session")
	}
	svc.Close()
	restored := r05AuthService(t, "unknown-check", base)
	if restored.isValidToken(old) {
		t.Fatal("unknown committed revocation resurrected after restart")
	}
}

func TestR05CrossOriginLogoutAndRevokeCannotChangeDurableState(t *testing.T) {
	store := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	svc := r05AuthService(t, "mutation-source", store)
	_, token := r05Login(t, svc, model.WebRoleAdmin, "mutation-source")
	before, _, err := store.GetAdminSessionState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/logout", "/admin/sessions/revoke-all"} {
		req := newRequest(http.MethodPost, "http://localhost"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Origin", "https://attacker.invalid")
		c, w := newTestContext(t, req)
		if path == "/logout" {
			svc.HandleLogout(c)
		} else {
			svc.HandleRevokeAdminSessions(c)
		}
		if w.Code != 403 {
			t.Fatalf("cross-origin action %s status=%d", path, w.Code)
		}
		current, exists, err := store.GetAdminSessionState(context.Background())
		if err != nil || !exists || current != before || !svc.isValidToken(token) {
			t.Fatal("rejected action changed administrator state")
		}
		if _, exists, err := store.GetWebSession(context.Background(), token); err != nil || !exists {
			t.Fatal("rejected action deleted persisted session")
		}
	}
}

func TestR05ConfiguredPublicOriginAcceptsHTTPSProxyWithoutFetchMetadata(t *testing.T) {
	for _, publicOrigin := range []string{"https://console.example", "https://console.example:443"} {
		t.Run(publicOrigin, func(t *testing.T) {
			t.Setenv("PIVOTFLOW_PUBLIC_ORIGIN", publicOrigin)
			store := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
			svc := r05AuthService(t, "public-source", store)
			login := newJSONRequest(t, http.MethodPost, "http://console.example/login", map[string]string{"mode": "admin", "password": "public-source"})
			login.Header.Set("Origin", "https://console.example")
			c, w := newTestContext(t, login)
			svc.HandleLogin(c)
			if w.Code != 200 {
				t.Fatalf("trusted HTTPS public origin through HTTP proxy without Fetch Metadata status=%d, want200", w.Code)
			}
			var result struct {
				Token string `json:"token"`
			}
			mustUnmarshalAPIResponseData(t, w.Body.Bytes(), &result)
			for _, path := range []string{"/logout", "/admin/sessions/revoke-all"} {
				req := newRequest(http.MethodPost, "http://console.example"+path, nil)
				req.Header.Set("Authorization", "Bearer "+result.Token)
				req.Header.Set("Origin", "https://attacker.invalid")
				req.Header.Set("Forwarded", "proto=https;host=console.example")
				c, w := newTestContext(t, req)
				if path == "/logout" {
					svc.HandleLogout(c)
				} else {
					svc.HandleRevokeAdminSessions(c)
				}
				if w.Code != 403 {
					t.Fatalf("untrusted origin with forged forwarding status=%d", w.Code)
				}
			}
			req := newRequest(http.MethodPost, "http://console.example/admin/sessions/revoke-all", nil)
			req.Header.Set("Authorization", "Bearer "+result.Token)
			req.Header.Set("Origin", "https://console.example")
			c, w = newTestContext(t, req)
			svc.HandleRevokeAdminSessions(c)
			if w.Code != 200 {
				t.Fatalf("legitimate HTTPS revocation status=%d, want200", w.Code)
			}
		})
	}
}

func TestR05InvalidPublicOriginConfigurationFailsClearly(t *testing.T) {
	for _, origin := range []string{"null", "https://user@console.example", "https://console.example/path", "https://console.example?query=1", "ftp://console.example", "https://console.example?", "https://console.example#", "https://console.example:99999", "https://console.example:"} {
		t.Run(origin, func(t *testing.T) {
			t.Setenv("PIVOTFLOW_PUBLIC_ORIGIN", origin)
			svc := r05AuthService(t, "invalid-source", r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db")))
			w, token := r05Login(t, svc, model.WebRoleAdmin, "invalid-source")
			if w.Code != 503 || token != "" {
				t.Fatalf("invalid configured public origin accepted login: status=%d", w.Code)
			}
		})
	}
}

func TestR05PublicOriginIsImmutableAndCannotBeOverriddenByMetadata(t *testing.T) {
	t.Setenv("PIVOTFLOW_PUBLIC_ORIGIN", "https://console.example")
	store := r05SQLite(t, filepath.Join(t.TempDir(), "sessions.db"))
	svc := r05AuthService(t, "immutable-source", store)
	_, token := r05Login(t, svc, model.WebRoleAdmin, "immutable-source")
	t.Setenv("PIVOTFLOW_PUBLIC_ORIGIN", "https://attacker.invalid")
	for _, origin := range []string{"https://attacker.invalid", "http://console.example", "https://console.example:8443", "null"} {
		req := newRequest(http.MethodPost, "http://console.example/logout", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Forwarded", "proto=https;host=console.example")
		c, w := newTestContext(t, req)
		svc.HandleLogout(c)
		if w.Code != 403 || !svc.isValidToken(token) {
			t.Fatalf("origin override %q status=%d, must403 and preserve session", origin, w.Code)
		}
	}
	req := newRequest(http.MethodPost, "http://internal-proxy/logout", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Origin", "https://CONSOLE.example:443")
	c, w := newTestContext(t, req)
	svc.HandleLogout(c)
	if w.Code != 200 || svc.isValidToken(token) {
		t.Fatalf("original configured origin not preserved:status=%d", w.Code)
	}
}
