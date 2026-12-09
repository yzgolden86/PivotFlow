package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// ChannelCredentialIdentity ignores mutable display metadata. Renewal claims
// bind the refresh token; publication/readback also binds access token + expiry.
func ChannelCredentialIdentity(authType, payload string, refreshOnly bool) (string, error) {
	var v struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Expiry  string `json:"expired"`
	}
	if err := json.Unmarshal([]byte(payload), &v); err != nil || v.Access == "" || v.Refresh == "" || v.Expiry == "" {
		return "", errors.New("invalid OAuth credential identity")
	}
	values := []string{authType, v.Refresh}
	if !refreshOnly {
		values = append(values, v.Access, v.Expiry)
	}
	raw, _ := json.Marshal(values)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// ChannelCredentialExchange is private durable recovery state. Payloads are
// plaintext only inside the store boundary; SQL persistence seals both values.
type ChannelCredentialExchange struct {
	ChannelID          int64  `json:"-"`
	Generation         string `json:"-"`
	AttemptID          string `json:"-"`
	AuthType           string `json:"-"`
	Status             string `json:"-"`
	PreviousCredential string `json:"-"`
	PendingCredential  string `json:"-"`
	AttemptedAt        int64  `json:"-"`
}
