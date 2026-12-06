package storage

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestSiteCredentialExchangeDurableClaimAndOutcome(t *testing.T) {
	store, id := dailyBalanceTestStore(t)
	ctx := context.Background()
	account, _ := store.GetSiteAccount(ctx, id)
	now := time.Now().UnixMilli()
	v := &model.SiteCredentialExchange{AccountID: id, Generation: "synthetic-generation", AttemptID: "synthetic-owner-a", PreviousCiphertext: account.CredentialCiphertext, CredentialType: account.CredentialType, KeyVersion: account.CredentialKeyVersion, AttemptedAt: now}
	if claimed, err := store.ClaimSiteCredentialExchange(ctx, v); err != nil || !claimed {
		t.Fatal("initial generation was not durably claimed")
	}
	other := *v
	other.AttemptID = "synthetic-owner-b"
	if claimed, err := store.ClaimSiteCredentialExchange(ctx, &other); err != nil || claimed {
		t.Fatal("another owner reclaimed an uncertain exchange")
	}
	other.Status = "unknown"
	if err := store.SaveSiteCredentialExchangeOutcome(ctx, &other); err == nil {
		t.Fatal("a different attempt overwrote the exchange outcome")
	}
	v.Status, v.PendingCiphertext = "pending", "synthetic-encrypted-pending"
	if err := store.SaveSiteCredentialExchangeOutcome(ctx, v); err != nil {
		t.Fatal("could not save encrypted pending pair")
	}
	if err := store.SaveSiteCredentialExchangeOutcome(ctx, v); err != nil {
		t.Fatal("repeated identical outcome was not idempotent")
	}
	saved, err := store.GetSiteCredentialExchange(ctx, id, v.Generation)
	if err != nil || saved == nil || saved.PendingCiphertext != v.PendingCiphertext || saved.PreviousCiphertext != v.PreviousCiphertext {
		t.Fatal("durable pending recovery fields were lost")
	}
	if claimed, err := store.ClaimSiteCredentialExchange(ctx, &other); err != nil || claimed {
		t.Fatal("pending generation was replayable")
	}
}

func TestSiteCredentialExchangeRejectedBackoffAndStaleGeneration(t *testing.T) {
	store, id := dailyBalanceTestStore(t)
	ctx := context.Background()
	account, _ := store.GetSiteAccount(ctx, id)
	now := time.Now().UnixMilli()
	v := &model.SiteCredentialExchange{AccountID: id, Generation: "synthetic-generation", AttemptID: "synthetic-owner-a", PreviousCiphertext: account.CredentialCiphertext, CredentialType: account.CredentialType, KeyVersion: account.CredentialKeyVersion, AttemptedAt: now}
	if claimed, err := store.ClaimSiteCredentialExchange(ctx, v); err != nil || !claimed {
		t.Fatal("could not prepare rejected fixture")
	}
	v.Status, v.RetryAfter, v.ErrorCode = "rejected", now+300000, "provider_rate_limited"
	if err := store.SaveSiteCredentialExchangeOutcome(ctx, v); err != nil {
		t.Fatal("could not persist explicit rejection")
	}
	v.AttemptID = "synthetic-owner-b"
	if claimed, err := store.ClaimSiteCredentialExchange(ctx, v); err != nil || claimed {
		t.Fatal("rate-limited generation bypassed cooldown")
	}
	v.AttemptedAt = now + 300001
	if claimed, err := store.ClaimSiteCredentialExchange(ctx, v); err != nil || !claimed {
		t.Fatal("explicit rejection did not become eligible after cooldown")
	}
	stale := *v
	stale.Generation, stale.PreviousCiphertext = "synthetic-stale-generation", "synthetic-stale-ciphertext"
	if claimed, err := store.ClaimSiteCredentialExchange(ctx, &stale); err != nil || claimed {
		t.Fatal("stale ciphertext was allowed to start an exchange")
	}
	if err := store.DeleteSiteAccount(ctx, id); err != nil {
		t.Fatal("could not prepare deleted account")
	}
	v.Generation = "synthetic-deleted-generation"
	if claimed, err := store.ClaimSiteCredentialExchange(ctx, v); err != nil || claimed {
		t.Fatal("deleted account was allowed to start an exchange")
	}
}

func TestSiteCredentialExchangeFindsUnresolvedByCurrentPriorCiphertext(t *testing.T) {
	store, id := dailyBalanceTestStore(t)
	ctx := context.Background()
	account, _ := store.GetSiteAccount(ctx, id)
	lookup, ok := any(store).(interface {
		ListUnresolvedSiteCredentialExchanges(context.Context, int64, string) ([]*model.SiteCredentialExchange, error)
	})
	if !ok {
		t.Fatal("storage cannot discover unresolved editor candidates by prior ciphertext")
	}
	for i, status := range []string{"started", "unknown", "pending", "rejected"} {
		v := &model.SiteCredentialExchange{AccountID: id, Generation: "synthetic-candidate-" + strconv.Itoa(i), AttemptID: "synthetic-owner", PreviousCiphertext: account.CredentialCiphertext, CredentialType: account.CredentialType, KeyVersion: account.CredentialKeyVersion, AttemptedAt: time.Now().UnixMilli()}
		if claimed, err := store.ClaimSiteCredentialExchange(ctx, v); err != nil || !claimed {
			t.Fatal("could not claim synthetic candidate")
		}
		if status != "started" {
			v.Status, v.PendingCiphertext = status, "synthetic-pending-ciphertext"
			if err := store.SaveSiteCredentialExchangeOutcome(ctx, v); err != nil {
				t.Fatal("could not persist synthetic candidate outcome")
			}
		}
	}
	found, err := lookup.ListUnresolvedSiteCredentialExchanges(ctx, id, account.CredentialCiphertext)
	if err != nil || len(found) != 3 {
		t.Fatal("lookup did not return started, unknown and pending candidates independently of refresh hash")
	}
	seen := map[string]bool{}
	for _, v := range found {
		if v.AccountID != id || v.PreviousCiphertext != account.CredentialCiphertext || v.Status == "rejected" {
			t.Fatal("lookup mixed a different account, prior generation or safely rejected outcome")
		}
		seen[v.Status] = true
	}
	if !seen["started"] || !seen["unknown"] || !seen["pending"] {
		t.Fatal("lookup lost an unresolved status")
	}
	if other, err := lookup.ListUnresolvedSiteCredentialExchanges(ctx, id+1, account.CredentialCiphertext); err != nil || len(other) != 0 {
		t.Fatal("lookup crossed an account boundary")
	}
	if other, err := lookup.ListUnresolvedSiteCredentialExchanges(ctx, id, "synthetic-unrelated-prior"); err != nil || len(other) != 0 {
		t.Fatal("lookup crossed a prior-ciphertext boundary")
	}
	if written, err := store.CompareAndSwapSiteAccountCredential(ctx, id, account.CredentialCiphertext, account.CredentialType, "synthetic-intentionally-newer-ciphertext", account.CredentialKeyVersion); err != nil || !written {
		t.Fatal("could not install an intentionally newer credential")
	}
	if old, err := lookup.ListUnresolvedSiteCredentialExchanges(ctx, id, account.CredentialCiphertext); err != nil || len(old) != 0 {
		t.Fatal("historical candidates remained recoverable over an intentionally newer installed credential")
	}
}
