package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestL01NativeQuotaReadsExactJSONFieldWithoutExtraRequests(t *testing.T) {
	for _, testCase := range []struct {
		name, fields string
		want         *int64
	}{
		{name: "zero", fields: `"quota":0,"used_quota":123`, want: l01QuotaNumber(0)},
		{name: "remaining", fields: `"quota":1234567,"used_quota":7654321`, want: l01QuotaNumber(1234567)},
		{name: "negative", fields: `"quota":-37`, want: l01QuotaNumber(-37)},
		{name: "safe_max", fields: `"quota":9007199254740991`, want: l01QuotaNumber(9007199254740991)},
		{name: "safe_min", fields: `"quota":-9007199254740991`, want: l01QuotaNumber(-9007199254740991)},
		{name: "missing", fields: `"balance":9`},
		{name: "null", fields: `"quota":null`},
		{name: "string", fields: `"quota":"12345"`},
		{name: "fraction", fields: `"quota":1.5`},
		{name: "rounded_fraction", fields: `"quota":9007199254740990.5`},
		{name: "exponent", fields: `"quota":1e3`},
		{name: "out_of_range", fields: `"quota":9007199254740993`},
		{name: "negative_out_of_range", fields: `"quota":-9007199254740993`},
		{name: "boolean", fields: `"quota":false`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var requests atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				requests.Add(1)
				if request.Method != http.MethodGet || request.URL.Path != "/api/user/self" {
					t.Errorf("unexpected request: %s %s", request.Method, request.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"success":true,"data":{"id":7,%s}}`, testCase.fields)
			}))
			defer upstream.Close()
			snapshot, err := NewNewAPI(ClientFactory{AllowPrivate: true}).RefreshAccount(context.Background(), AccountRequest{BaseURL: upstream.URL, Credentials: Credentials{AccessToken: "synthetic-access", UserID: 7}})
			if err != nil || requests.Load() != 1 {
				t.Fatalf("refresh: requests=%d err=%v", requests.Load(), err)
			}
			encoded, err := json.Marshal(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				NativeQuota *struct {
					Quantity int64  `json:"quantity"`
					Unit     string `json:"unit"`
					Source   string `json:"source"`
					Protocol string `json:"protocol"`
				}
			}
			if err := json.Unmarshal(encoded, &result); err != nil {
				t.Fatal(err)
			}
			if testCase.want == nil {
				if result.NativeQuota != nil {
					t.Fatalf("unsupported token invented fact: %+v", result.NativeQuota)
				}
				return
			}
			fact := result.NativeQuota
			if fact == nil || fact.Quantity != *testCase.want || fact.Unit != "quota" || fact.Source != "api_user_self.quota" || fact.Protocol != "newapi_self_quota_v1" {
				t.Fatalf("exact native field lost: %+v, want %d", fact, *testCase.want)
			}
		})
	}
}

func l01QuotaNumber(value int64) *int64 { return &value }

func TestL01NativeQuotaDoesNotExtendUnverifiedAnyRouterSemantics(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		_, _ = fmt.Fprint(w, `{"success":true,"data":{"id":7,"quota":500000}}`)
	}))
	defer upstream.Close()
	snapshot, err := NewAnyRouter(ClientFactory{AllowPrivate: true}).RefreshAccount(context.Background(), AccountRequest{BaseURL: upstream.URL, Credentials: Credentials{AccessToken: "synthetic-access", UserID: 7}})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if value := fields["NativeQuota"]; len(value) > 0 && string(value) != "null" {
		t.Fatalf("unverified adapter inherited native quota: %s", value)
	}
}
