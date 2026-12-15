package model

type BalanceDiagnosticErrorCode struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

type BalanceDiagnosticPoint struct {
	Day                    string                       `json:"day"`
	Currency               string                       `json:"currency"`
	Balance                *float64                     `json:"balance"`
	DailyDelta             *float64                     `json:"daily_delta,omitempty"`
	Accounts               int                          `json:"accounts"`
	KnownAccounts          int                          `json:"known_accounts"`
	ComparedAccounts       int                          `json:"compared_accounts"`
	StaleAccounts          int                          `json:"stale_accounts"`
	SuccessfulObservations int                          `json:"successful_observations"`
	FailedObservations     int                          `json:"failed_observations"`
	UnknownObservations    int                          `json:"unknown_observations"`
	AccountSetHash         string                       `json:"account_set_hash"`
	ObservedSetHash        string                       `json:"observed_set_hash"`
	ErrorCodes             []BalanceDiagnosticErrorCode `json:"error_codes"`
	FirstScheduledAt       int64                        `json:"first_scheduled_at,omitempty"`
	LatestScheduledAt      int64                        `json:"latest_scheduled_at,omitempty"`
	FirstCollectedAt       int64                        `json:"first_collected_at,omitempty"`
	LatestCollectedAt      int64                        `json:"latest_collected_at,omitempty"`
	ComparedAt             int64                        `json:"compared_at,omitempty"`
	OldestComparedAt       int64                        `json:"oldest_compared_at,omitempty"`
	ComparisonStatus       string                       `json:"comparison_status"`
	ChangeBasis            string                       `json:"change_basis,omitempty"`
}

type BalanceDiagnosticSchedule struct {
	Enabled        bool   `json:"enabled"`
	Time           string `json:"time"`
	Timezone       string `json:"timezone"`
	IntervalMinute int    `json:"interval_minutes"`
}

type BalanceDiagnostics struct {
	Version        string                    `json:"version"`
	GeneratedAt    int64                     `json:"generated_at"`
	BusinessDay    string                    `json:"business_day"`
	Schedule       BalanceDiagnosticSchedule `json:"schedule"`
	HistoryStatus  string                    `json:"history_status"`
	History        []BalanceDiagnosticPoint  `json:"history"`
	FieldSemantics map[string]string         `json:"field_semantics"`
}
