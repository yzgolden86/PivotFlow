package model

// SiteCredentialExchange is private durable recovery state, never an API DTO.
// Generation hashes the single-use refresh token; all token material is sealed.
type SiteCredentialExchange struct {
	AccountID          int64  `json:"-"`
	Generation         string `json:"-"`
	AttemptID          string `json:"-"`
	Status             string `json:"-"`
	PreviousCiphertext string `json:"-"`
	PendingCiphertext  string `json:"-"`
	CredentialType     string `json:"-"`
	KeyVersion         string `json:"-"`
	ErrorCode          string `json:"-"`
	AttemptedAt        int64  `json:"-"`
	RetryAfter         int64  `json:"-"`
}
