package sql_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func TestR06ChannelExchangeEncryptedCASAndConflict(t *testing.T) {
	st := newTestStore(t, "channel-recovery.db").(*sqlstore.SQLStore)
	ctx := context.Background()
	cipher, _ := credential.New([]byte(strings.Repeat("E", 32)), "r06-storage")
	if err := st.ConfigureCredentialCipher(ctx, cipher); err != nil {
		t.Fatal(err)
	}
	cfg, err := st.CreateConfig(ctx, &model.Config{Name: "encrypted", AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "synthetic-old-secret", URLs: model.ChannelURLs{{URL: "http://127.0.0.1"}}, ModelEntries: []model.ModelEntry{{Model: "a"}}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	e := &model.ChannelCredentialExchange{ChannelID: cfg.ID, Generation: strings.Repeat("a", 64), AttemptID: "first", AuthType: model.AuthTypeCodexOAuth, Status: "started", PreviousCredential: cfg.OAuthCredential, AttemptedAt: time.Now().UnixMilli()}
	if ok, err := st.ClaimChannelCredentialExchange(ctx, e); err != nil || !ok {
		t.Fatalf("claim=%v err=%v", ok, err)
	}
	if ok, err := st.ClaimChannelCredentialExchange(ctx, e); err != nil || ok {
		t.Fatalf("duplicate claim=%v err=%v", ok, err)
	}
	e.Status = "pending"
	e.PendingCredential = "synthetic-new-secret"
	if err := st.SaveChannelCredentialExchangeOutcome(ctx, e); err != nil {
		t.Fatal(err)
	}
	var previous, pending string
	if err := st.QueryRowContext(ctx, `SELECT previous_ciphertext,pending_ciphertext FROM channel_credential_exchanges WHERE channel_id=?`, cfg.ID).Scan(&previous, &pending); err != nil {
		t.Fatal(err)
	}
	if !credential.IsSealed(previous) || !credential.IsSealed(pending) || strings.Contains(previous, "synthetic") || strings.Contains(pending, "synthetic") {
		t.Fatal("exchange contains unsealed token material")
	}
	restored, err := st.GetChannelCredentialExchange(ctx, cfg.ID, e.Generation)
	if err != nil || restored == nil || restored.PendingCredential != e.PendingCredential {
		t.Fatal("encrypted recovery read mismatch")
	}
	raw, _ := json.Marshal(restored)
	if string(raw) != "{}" {
		t.Fatal("private exchange leaked in JSON")
	}
	if ok, err := st.CompareAndSwapOAuthCredential(ctx, cfg.ID, model.AuthTypeCodexOAuth, "stale", e.PendingCredential); err != nil || ok {
		t.Fatal("stale credential CAS accepted")
	}
	if ok, err := st.CompareAndSwapOAuthCredential(ctx, cfg.ID, model.AuthTypeCodexOAuth, cfg.OAuthCredential, e.PendingCredential); err != nil || !ok {
		t.Fatalf("expected CAS=%v err=%v", ok, err)
	}
	if err := st.UpdateOAuthCredential(ctx, cfg.ID, "manual-secret"); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.CompareAndSwapOAuthCredential(ctx, cfg.ID, model.AuthTypeCodexOAuth, e.PendingCredential, "late-secret"); err != nil || ok {
		t.Fatal("late CAS overwrote manual identity")
	}
}
func TestR06PrivateOutcomeIsImmutableAndRejectsPlaintextTampering(t *testing.T) {
	st := newTestStore(t, "channel-immutable.db").(*sqlstore.SQLStore)
	ctx := context.Background()
	cipher, _ := credential.New([]byte(strings.Repeat("F", 32)), "r06-storage")
	if err := st.ConfigureCredentialCipher(ctx, cipher); err != nil {
		t.Fatal(err)
	}
	cfg, err := st.CreateConfig(ctx, &model.Config{Name: "immutable", AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "synthetic-previous", URLs: model.ChannelURLs{{URL: "http://127.0.0.1"}}})
	if err != nil {
		t.Fatal(err)
	}
	e := &model.ChannelCredentialExchange{ChannelID: cfg.ID, Generation: strings.Repeat("b", 64), AttemptID: "one", AuthType: model.AuthTypeCodexOAuth, PreviousCredential: cfg.OAuthCredential}
	if ok, err := st.ClaimChannelCredentialExchange(ctx, e); err != nil || !ok {
		t.Fatal(err)
	}
	e.Status = "pending"
	e.PendingCredential = "synthetic-candidate"
	if err := st.SaveChannelCredentialExchangeOutcome(ctx, e); err != nil {
		t.Fatal(err)
	}
	e.PendingCredential = "different-candidate"
	if err := st.SaveChannelCredentialExchangeOutcome(ctx, e); err == nil {
		t.Error("same attempt silently changed its already-recorded result")
	}
	if _, err := st.ExecContext(ctx, `UPDATE channel_credential_exchanges SET pending_ciphertext='plaintext-tampered' WHERE channel_id=?`, cfg.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetChannelCredentialExchange(ctx, cfg.ID, e.Generation); err == nil {
		t.Error("private recovery reader accepted plaintext injected into ciphertext field")
	}
}
func TestR06ChannelClaimRequiresCipherAndConcurrentWinner(t *testing.T) {
	st := newTestStore(t, "channel-claim.db").(*sqlstore.SQLStore)
	ctx := context.Background()
	cfg, err := st.CreateConfig(ctx, &model.Config{Name: "claim", AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "synthetic-previous", URLs: model.ChannelURLs{{URL: "http://127.0.0.1"}}})
	if err != nil {
		t.Fatal(err)
	}
	e := model.ChannelCredentialExchange{ChannelID: cfg.ID, Generation: strings.Repeat("c", 64), AttemptID: "zero", AuthType: model.AuthTypeCodexOAuth, PreviousCredential: cfg.OAuthCredential}
	if ok, err := st.ClaimChannelCredentialExchange(ctx, &e); err == nil || ok {
		t.Fatal("private recovery accepted no cipher")
	}
	cipher, _ := credential.New([]byte(strings.Repeat("G", 32)), "r06-storage")
	if err := st.ConfigureCredentialCipher(ctx, cipher); err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for index := 0; index < 8; index++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			copy := e
			if ok, err := st.ClaimChannelCredentialExchange(ctx, &copy); err != nil {
				t.Error(err)
			} else if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("claim winners=%d", wins.Load())
	}
}
func TestR06OAuthModelsCASPreservesOtherFieldsAndManualChanges(t *testing.T) {
	st := newTestStore(t, "channel-model-cas.db").(*sqlstore.SQLStore)
	ctx := context.Background()
	cfg, err := st.CreateConfig(ctx, &model.Config{Name: "model-CAS", AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "synthetic-credential", URLs: model.ChannelURLs{{URL: "http://127.0.0.1"}}, Enabled: true, Priority: 7, ModelEntries: []model.ModelEntry{{Model: "a"}}, ScheduledCheckModel: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := st.CompareAndSwapOAuthModels(ctx, cfg, []model.ModelEntry{{Model: "b"}}, ""); err != nil || !ok {
		t.Fatalf("model CAS=%v err=%v", ok, err)
	}
	got, err := st.GetConfig(ctx, cfg.ID)
	if err != nil || got.Priority != 7 || got.Name != "model-CAS" || got.ScheduledCheckModel != "" || len(got.ModelEntries) != 1 || got.ModelEntries[0].Model != "b" {
		t.Fatal("scoped model update changed unrelated fields or failed")
	}
	if ok, err := st.CompareAndSwapOAuthModels(ctx, cfg, []model.ModelEntry{{Model: "late"}}, ""); err != nil || ok {
		t.Fatal("stale model snapshot overwrote newer models")
	}
}

func TestR06PrivateRecoveryRejectsWrongKeyAndCorruptCiphertext(t *testing.T) {
	for _, kind := range []string{"wrong-key", "corrupt-envelope"} {
		t.Run(kind, func(t *testing.T) {
			st := newTestStore(t, "cipher-boundary.db").(*sqlstore.SQLStore)
			ctx := context.Background()
			cipher, _ := credential.New([]byte(strings.Repeat("L", 32)), "r06-primary")
			if err := st.ConfigureCredentialCipher(ctx, cipher); err != nil {
				t.Fatal(err)
			}
			cfg, err := st.CreateConfig(ctx, &model.Config{Name: "cipher-boundary", AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "valid-current", URLs: model.ChannelURLs{{URL: "http://127.0.0.1"}}})
			if err != nil {
				t.Fatal(err)
			}
			e := &model.ChannelCredentialExchange{ChannelID: cfg.ID, Generation: strings.Repeat("d", 64), AttemptID: "cipher-attempt", AuthType: cfg.GetAuthType(), PreviousCredential: cfg.OAuthCredential, Status: "started"}
			if ok, err := st.ClaimChannelCredentialExchange(ctx, e); err != nil || !ok {
				t.Fatal("claim failed")
			}
			e.Status = "pending"
			e.PendingCredential = "synthetic-pending"
			if err := st.SaveChannelCredentialExchangeOutcome(ctx, e); err != nil {
				t.Fatal(err)
			}
			bad := "pivotflow:v1:malformed-envelope"
			if kind == "wrong-key" {
				other, _ := credential.New([]byte(strings.Repeat("Q", 32)), "other-key")
				bad, err = other.Seal("synthetic-pending")
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := st.ExecContext(ctx, `UPDATE channel_credential_exchanges SET pending_ciphertext=? WHERE channel_id=?`, bad, cfg.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := st.GetChannelCredentialExchange(ctx, cfg.ID, e.Generation); err == nil {
				t.Fatal("private reader accepted unauthenticated recovery record")
			}
			if _, err := st.ListPendingChannelCredentialExchanges(ctx, cfg.ID); err == nil {
				t.Fatal("list reader accepted unauthenticated recovery record")
			}
			current, err := st.GetOAuthConfig(ctx, cfg.ID)
			if err != nil || current.OAuthCredential != "valid-current" {
				t.Fatal("private row corruption changed current credential")
			}
		})
	}
}
