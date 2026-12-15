package util

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

type l02ResetFixture struct {
	Name   string              `json:"name"`
	Now    string              `json:"now"`
	Body   json.RawMessage     `json:"body"`
	Target string              `json:"target"`
	Until  string              `json:"until"`
	Reason string              `json:"reason"`
	Status int                 `json:"status"`
	Header map[string][]string `json:"headers"`
}

func l02ReadResetFixtures(t *testing.T, group string) []l02ResetFixture {
	t.Helper()
	contents, err := os.ReadFile("testdata/l02-reset-contracts.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtureGroups map[string]json.RawMessage
	if err := json.Unmarshal(contents, &fixtureGroups); err != nil {
		t.Fatal(err)
	}
	var fixtures []l02ResetFixture
	if err := json.Unmarshal(fixtureGroups[group], &fixtures); err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Fatalf("fixture group %q has no cases", group)
	}
	return fixtures
}

func l02AssertResetClassification(t *testing.T, fixture l02ResetFixture) {
	t.Helper()
	nowText := fixture.Now
	if nowText == "" {
		nowText = "2026-12-11T00:00:00Z"
	}
	now, err := time.Parse(time.RFC3339Nano, nowText)
	if err != nil {
		t.Fatal(err)
	}
	status := fixture.Status
	if status == 0 {
		status = 429
	}
	got := classifyHTTPResponseWithMetaAt(status, fixture.Header, fixture.Body, now)
	if got.HasChannelCooldownUntil {
		t.Fatalf("reset must not impose a channel deadline: %+v", got)
	}
	if got.Level != ErrorLevelKey {
		t.Fatalf("Level=%v, want conservative key classification", got.Level)
	}
	if fixture.Target == "none" {
		if got.HasKeyCooldownUntil || got.HasModelCooldownUntil || got.PreventKeyFallback {
			t.Fatalf("invalid or absent reset must keep ordinary backoff: %+v", got)
		}
		return
	}
	want, err := time.Parse(time.RFC3339Nano, fixture.Until)
	if err != nil {
		t.Fatal(err)
	}
	var until time.Time
	var reason string
	switch fixture.Target {
	case "model":
		if !got.HasModelCooldownUntil || got.HasKeyCooldownUntil || !got.ModelScoped {
			t.Fatalf("want only a fixed model deadline: %+v", got)
		}
		until, reason = got.ModelCooldownUntil, got.ModelCooldownReason
	case "key":
		if !got.HasKeyCooldownUntil || got.HasModelCooldownUntil {
			t.Fatalf("want only a fixed key deadline: %+v", got)
		}
		until, reason = got.KeyCooldownUntil, got.KeyCooldownReason
	default:
		t.Fatalf("unknown fixture target %q", fixture.Target)
	}
	if !until.Equal(want) || reason != fixture.Reason {
		t.Fatalf("deadline=%s reason=%q, want %s %q; classification=%+v", until.Format(time.RFC3339Nano), reason, fixture.Until, fixture.Reason, got)
	}
	if !until.After(now) || until.After(now.Add(time.Hour)) {
		t.Fatalf("untrusted precise reset escaped (now, now+1h]: %s", until.Format(time.RFC3339Nano))
	}
}

func TestL02RelativeResetContracts(t *testing.T) {
	for _, fixture := range l02ReadResetFixtures(t, "relative") {
		t.Run(fixture.Name, func(t *testing.T) {
			l02AssertResetClassification(t, fixture)
		})
	}
}

func TestL02HeaderResetContracts(t *testing.T) {
	for _, fixture := range l02ReadResetFixtures(t, "headers") {
		t.Run(fixture.Name, func(t *testing.T) {
			l02AssertResetClassification(t, fixture)
			got := classifyHTTPResponseWithMetaAt(429, fixture.Header, nil, time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC))
			if fixture.Target == "model" && !got.PreventKeyFallback {
				t.Fatalf("explicit rate reset must block futile sibling-key fallback: %+v", got)
			}
		})
	}
}
