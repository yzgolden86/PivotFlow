package sql_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestR05AdminStateCASAndSessionGeneration(t *testing.T) {
	store := newTestStore(t, "admin-state.db")
	ctx := context.Background()
	if _, exists, err := store.GetAdminSessionState(ctx); err != nil || exists {
		t.Fatalf("initial state exists=%v err=%v", exists, err)
	}
	state := model.AdminSessionState{Generation: strings.Repeat("a", 64), PasswordHash: "synthetic-verifier"}
	if ok, err := store.CompareAndSwapAdminSessionState(ctx, "", state); err != nil || !ok {
		t.Fatalf("initial CAS ok=%v err=%v", ok, err)
	}
	stale := model.AdminSessionState{Generation: strings.Repeat("b", 64), PasswordHash: "replacement-verifier"}
	if ok, err := store.CompareAndSwapAdminSessionState(ctx, "", stale); err != nil || ok {
		t.Fatalf("duplicate initialize ok=%v err=%v", ok, err)
	}
	if ok, err := store.CompareAndSwapAdminSessionState(ctx, "stale-generation", stale); err != nil || ok {
		t.Fatalf("stale CAS ok=%v err=%v", ok, err)
	}
	if ok, err := store.CompareAndSwapAdminSessionState(ctx, state.Generation, stale); err != nil || !ok {
		t.Fatalf("current CAS ok=%v err=%v", ok, err)
	}
	got, exists, err := store.GetAdminSessionState(ctx)
	if err != nil || !exists || got != stale {
		t.Fatalf("CAS state mismatch exists=%v err=%v", exists, err)
	}
	session := model.WebSession{Role: model.WebRoleAdmin, AdminGeneration: stale.Generation, ExpiresAt: time.Now().Add(time.Hour)}
	if err := store.CreateWebSession(ctx, "synthetic-admin-session", session); err != nil {
		t.Fatal(err)
	}
	restored, exists, err := store.GetWebSession(ctx, "synthetic-admin-session")
	if err != nil || !exists || restored.AdminGeneration != stale.Generation {
		t.Fatalf("generation not persisted exists=%v err=%v", exists, err)
	}
	loaded, err := store.LoadWebSessions(ctx)
	if err != nil || loaded[model.HashToken("synthetic-admin-session")].AdminGeneration != stale.Generation {
		t.Fatalf("loaded generation mismatch err=%v", err)
	}
	for _, value := range []any{state, session} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), state.Generation) || strings.Contains(string(raw), stale.Generation) || strings.Contains(string(raw), state.PasswordHash) {
			t.Fatal("public JSON exposed private admin state")
		}
	}
}

func TestR05AdminStateConcurrentCASHasOneWinner(t *testing.T) {
	store := newTestStore(t, "admin-cas.db")
	ctx := context.Background()
	old := model.AdminSessionState{Generation: strings.Repeat("a", 64), PasswordHash: "same-verifier"}
	if ok, err := store.CompareAndSwapAdminSessionState(ctx, "", old); err != nil || !ok {
		t.Fatal("initialize CAS")
	}
	const writers = 8
	var wg sync.WaitGroup
	results := make(chan bool, writers)
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			candidate := old
			candidate.Generation = strings.Repeat(string(rune('b'+index)), 64)
			ok, err := store.CompareAndSwapAdminSessionState(ctx, old.Generation, candidate)
			results <- ok
			errs <- err
		}(i)
	}
	wg.Wait()
	close(results)
	close(errs)
	wins := 0
	for ok := range results {
		if ok {
			wins++
		}
	}
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatalf("concurrent successful CAS=%d, want1", wins)
	}
}
