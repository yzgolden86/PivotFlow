package app

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

// Observe lease admission through the control service while leaving the actual
// SQL configuration transaction and credential writes unchanged.
type importCredentialLeaseProbe struct {
	storage.Store
	key       string
	attempted chan struct{}
	once      sync.Once
}

func TestCredentialImportFindsDifferentEditorCandidateOutcome(t *testing.T) {
	for _, kind := range []string{"backup", "browser-import"} {
		for _, outcome := range []string{"pending", "unknown"} {
			t.Run(kind+"/"+outcome, func(t *testing.T) {
				ctx := context.Background()
				s, _ := browserImportPlanFixture(t, model.SitePlatformSub2API)
				site, account := browserImportExistingAccount(t, s, model.SitePlatformSub2API, model.CredentialTypeAccessToken, provider.Credentials{
					AccessToken: "synthetic-stored-session-access", RefreshToken: "synthetic-stored-session-refresh", UserID: 42,
				})
				var preview *configPreview
				var err error
				if kind == "backup" {
					document, exportErr := s.buildBackupDocument(ctx, "connections")
					if exportErr != nil {
						t.Fatal(exportErr)
					}
					document.Connections.Accounts[0].Account.AutoRefresh = true
					preview, err = s.previewBackupDocument(ctx, document)
				} else {
					entry := browserImportEntryFixture()
					entry["platform"], entry["credential_type"] = model.SitePlatformSub2API, model.CredentialTypeAccessToken
					entry["credential"] = map[string]any{"access_token": "synthetic-import-repair-access", "user_id": 42}
					preview, _ = browserImportPreviewAPI(t, s, browserImportPreviewInput(entry, "verify", account.ID), http.StatusOK)
				}
				if err != nil || preview == nil || !preview.CanApply {
					t.Fatalf("synthetic preview unavailable: %v", err)
				}
				primary := s.siteControl.store
				if outcome == "pending" {
					s.siteControl.store = &lifecycleFailingCredentialStore{Store: primary, constant: true}
				}
				var exchanges atomic.Int32
				candidate := provider.Credentials{AccessToken: "synthetic-editor-session-access", RefreshToken: "synthetic-editor-session-refresh", UserID: 42}
				before, _ := s.siteControl.credentials(account)
				if refreshTokenGeneration(candidate) == refreshTokenGeneration(before) {
					t.Fatal("fixture must use a distinct editor refresh generation")
				}
				adapter := lifecycleRefreshAdapter{refresh: func(_ context.Context, request provider.AccountRequest) (provider.Credentials, error) {
					exchanges.Add(1)
					if request.Credentials.RefreshToken != candidate.RefreshToken {
						t.Error("exchange did not use the distinct editor candidate")
					}
					if outcome == "unknown" {
						return provider.Credentials{}, &provider.Error{Code: provider.CodeTimeout, Message: "synthetic candidate response lost"}
					}
					return provider.Credentials{AccessToken: "synthetic-editor-rotated-access", RefreshToken: "synthetic-editor-rotated-refresh", UserID: 42}, nil
				}}
				leaseCtx, release, err := s.siteControl.acquireCredentialLease(ctx, account.ID)
				if err != nil {
					t.Fatal(err)
				}
				// Existing-account editor preparation exchanges its candidate while
				// the database still contains the previously saved session.
				_, err = s.siteControl.exchangeCredentialPair(leaseCtx, account, site, adapter, candidate)
				release()
				if err == nil || exchanges.Load() != 1 {
					t.Fatal("expected one uncertain or uncommitted candidate exchange")
				}
				previous := s.siteControl
				defer func() { s.siteControl = previous }()
				s.siteControl = &siteControlService{store: primary, cipher: previous.cipher, registry: previous.registry, baseCtx: ctx}
				_, err = s.applyConfigPreview(ctx, preview.ID)
				if err == nil {
					t.Fatal("import ignored an unresolved different editor candidate")
				}
				stored, loadErr := primary.GetSiteAccount(ctx, account.ID)
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				saved, loadErr := s.siteControl.credentials(stored)
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				if outcome == "pending" && (saved.RefreshToken != "synthetic-editor-rotated-refresh" || !strings.Contains(err.Error(), "preview_stale")) {
					t.Fatal("durable editor candidate was not recovered before stale import rejection")
				}
				if outcome == "unknown" && saved.RefreshToken != before.RefreshToken {
					t.Fatal("import overwrote the stored session despite an uncertain candidate")
				}
				if exchanges.Load() != 1 {
					t.Fatal("candidate recovery repeated the single-use exchange")
				}
			})
		}
	}
}

func TestCredentialImportCannotReplaceAnUnresolvedConsumedGeneration(t *testing.T) {
	for _, kind := range []string{"backup", "browser-import"} {
		for _, outcome := range []string{"pending", "unknown"} {
			t.Run(kind+"/"+outcome, func(t *testing.T) {
				ctx := context.Background()
				s, _ := browserImportPlanFixture(t, model.SitePlatformSub2API)
				site, account := browserImportExistingAccount(t, s, model.SitePlatformSub2API, model.CredentialTypeAccessToken, provider.Credentials{
					AccessToken: "synthetic-old-import-access", RefreshToken: "synthetic-old-import-refresh", UserID: 42,
				})
				var preview *configPreview
				var err error
				if kind == "backup" {
					document, exportErr := s.buildBackupDocument(ctx, "connections")
					if exportErr != nil {
						t.Fatal(exportErr)
					}
					document.Connections.Accounts[0].Account.AutoRefresh = true
					preview, err = s.previewBackupDocument(ctx, document)
				} else {
					entry := browserImportEntryFixture()
					entry["platform"], entry["credential_type"] = model.SitePlatformSub2API, model.CredentialTypeAccessToken
					entry["credential"] = map[string]any{"access_token": "synthetic-repair-import-access", "user_id": 42}
					preview, _ = browserImportPreviewAPI(t, s, browserImportPreviewInput(entry, "verify", account.ID), http.StatusOK)
				}
				if err != nil || preview == nil || !preview.CanApply {
					t.Fatalf("synthetic preview unavailable: %v", err)
				}
				primary := s.siteControl.store
				if outcome == "pending" {
					s.siteControl.store = &lifecycleFailingCredentialStore{Store: primary, constant: true}
				}
				adapter := lifecycleRefreshAdapter{refresh: func(context.Context, provider.AccountRequest) (provider.Credentials, error) {
					if outcome == "unknown" {
						return provider.Credentials{}, &provider.Error{Code: provider.CodeTimeout, Message: "synthetic refresh response lost"}
					}
					return provider.Credentials{AccessToken: "synthetic-durable-import-access", RefreshToken: "synthetic-durable-import-refresh", UserID: 42}, nil
				}}
				before, _ := s.siteControl.credentials(account)
				if _, err = s.siteControl.refreshExpiredCredentials(ctx, account, site, adapter, before); err == nil {
					t.Fatal("expected synthetic failed or uncertain persistence")
				}
				// Simulate the next importer on another instance: no memory copy of
				// the returned pair is available, only the primary's durable state.
				s.siteControl.store = primary
				s.siteControl.pendingCredentials.Clear()
				_, err = s.applyConfigPreview(ctx, preview.ID)
				if err == nil {
					t.Fatal("import overwrote a pending or outcome-unknown consumed generation")
				}
				stored, loadErr := primary.GetSiteAccount(ctx, account.ID)
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				saved, loadErr := s.siteControl.credentials(stored)
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				if outcome == "pending" && (saved.RefreshToken != "synthetic-durable-import-refresh" || !strings.Contains(err.Error(), "preview_stale")) {
					t.Fatal("pending pair was not recovered before rejecting the stale preview")
				}
				if outcome == "unknown" && saved.RefreshToken != before.RefreshToken {
					t.Fatal("unknown consumed generation was replaced by the frozen import")
				}
			})
		}
	}
}

func (p *importCredentialLeaseProbe) AcquireSiteTaskLease(ctx context.Context, key, owner string, now, until int64) (bool, error) {
	acquired, err := p.Store.AcquireSiteTaskLease(ctx, key, owner, now, until)
	if key == p.key {
		p.once.Do(func() { close(p.attempted) })
	}
	return acquired, err
}

func TestCredentialImportWaitsForRotationBeforeRecheckingPreview(t *testing.T) {
	for _, kind := range []string{"backup", "browser-import"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			var s *Server
			var account *model.SiteAccount
			var preview *configPreview
			var err error
			if kind == "backup" {
				s = backupPreviewServer(t)
				document := previewDocument()
				if _, err = s.importBackupDocument(ctx, document); err != nil {
					t.Fatal(err)
				}
				accounts, loadErr := s.store.ListSiteAccounts(ctx, 0, false)
				if loadErr != nil || len(accounts) != 1 {
					t.Fatal("synthetic backup account unavailable")
				}
				account = accounts[0]
				document.Connections.Accounts[0].Account.AutoRefresh = !account.AutoRefresh
				preview, err = s.previewBackupDocument(ctx, document)
			} else {
				s, _ = browserImportPlanFixture(t, model.SitePlatformSub2API)
				_, account = browserImportExistingAccount(t, s, model.SitePlatformSub2API, model.CredentialTypeAccessToken, provider.Credentials{
					AccessToken: "synthetic-import-old-access", RefreshToken: "synthetic-import-old-refresh", UserID: 42,
				})
				entry := browserImportEntryFixture()
				entry["platform"], entry["credential_type"] = model.SitePlatformSub2API, model.CredentialTypeAccessToken
				entry["credential"] = map[string]any{"access_token": "synthetic-import-repair-access", "user_id": 42}
				preview, _ = browserImportPreviewAPI(t, s, browserImportPreviewInput(entry, "verify", account.ID), http.StatusOK)
			}
			if err != nil || preview == nil || !preview.CanApply {
				t.Fatalf("synthetic preview unavailable: %v", err)
			}

			// Hold the same durable lease used during the exchange-to-save window.
			rotationCtx, release, err := s.siteControl.acquireCredentialLease(ctx, account.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			probe := &importCredentialLeaseProbe{Store: s.siteControl.store, key: fmt.Sprintf("site:account:%d:credential", account.ID), attempted: make(chan struct{})}
			s.siteControl.store = probe
			done := make(chan error, 1)
			go func() {
				_, applyErr := s.applyConfigPreview(ctx, preview.ID)
				done <- applyErr
			}()
			select {
			case <-probe.attempted:
			case applyErr := <-done:
				t.Fatalf("import bypassed in-flight credential rotation; apply error=%v", applyErr)
			case <-time.After(5 * time.Second):
				t.Fatal("import did not attempt credential coordination")
			}
			select {
			case <-done:
				t.Fatal("import completed while another owner held the credential lease")
			default:
			}

			newPair := provider.Credentials{APIKey: "synthetic-import-rotated-key", AccessToken: "synthetic-import-rotated-access", RefreshToken: "synthetic-import-rotated-refresh", UserID: 42}
			if err = s.siteControl.persistCredentials(rotationCtx, account, newPair); err != nil {
				t.Fatal("could not preserve successful synthetic rotation")
			}
			release()
			select {
			case applyErr := <-done:
				if applyErr == nil || !strings.Contains(applyErr.Error(), "preview_stale") {
					t.Fatalf("import did not recheck its snapshot after the rotation: %v", applyErr)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("import remained blocked after rotation completed")
			}
			stored, err := s.store.GetSiteAccount(ctx, account.ID)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := s.siteControl.credentials(stored)
			if err != nil || saved.RefreshToken != newPair.RefreshToken || saved.AccessToken != newPair.AccessToken || stored.AutoRefresh != account.AutoRefresh {
				t.Fatal("stale import replaced the rotated pair or applied unconfirmed metadata")
			}
		})
	}
}
