package model

import (
	"encoding/json"
	"testing"
)

func TestL01NativeQuotaLegacyOutcomeBytesAndHashRemainStable(t *testing.T) {
	const legacy = `{"id":"legacy","kind":"balance","site_id":1,"site_account_id":2,"occurred_at":2000,"local_day":"2026-12-09","balance":77.25,"currency":"CNY"}`
	var event SiteOutcome
	if err := json.Unmarshal([]byte(legacy), &event); err != nil {
		t.Fatal(err)
	}
	payload, hash, err := event.Payload()
	if err != nil || string(payload) != legacy || hash != "87caf64ee957eafa902f59adf24facaceb596c576b618fd2f603e638beb9825d" {
		t.Fatalf("old receipt identity changed: %s %s %v", payload, hash, err)
	}
}

func TestL01NativeQuotaOutcomeRejectsUntrustedFactsAndFailedObservations(t *testing.T) {
	for _, testCase := range []struct {
		name, fact string
		failed     bool
	}{
		{name: "unit", fact: `{"quantity":0,"unit":"USD","source":"api_user_self.quota","protocol":"newapi_self_quota_v1"}`},
		{name: "source", fact: `{"quantity":0,"unit":"quota","source":"private body","protocol":"newapi_self_quota_v1"}`},
		{name: "protocol", fact: `{"quantity":0,"unit":"quota","source":"api_user_self.quota","protocol":"other"}`},
		{name: "precision", fact: `{"quantity":9007199254740992,"unit":"quota","source":"api_user_self.quota","protocol":"newapi_self_quota_v1"}`},
		{name: "failed", failed: true, fact: `{"quantity":0,"unit":"quota","source":"api_user_self.quota","protocol":"newapi_self_quota_v1"}`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			status := "success"
			if testCase.failed {
				status = "failed"
			}
			payload := `{"id":"native","kind":"refresh","site_id":1,"site_account_id":2,"occurred_at":2000,"local_day":"2026-12-09","refresh":{"status":"` + status + `","account_status":"healthy"},"native_quota":` + testCase.fact + `}`
			var event SiteOutcome
			if err := json.Unmarshal([]byte(payload), &event); err != nil {
				t.Fatal(err)
			}
			if _, _, err := event.Payload(); err == nil {
				t.Fatal("invalid native quota accepted into durable outcome")
			}
		})
	}
}
