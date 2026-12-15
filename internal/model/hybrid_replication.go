package model

type HybridHistoryEvent struct {
	Sequence      int64
	ID            string
	Lane          string
	OccurredAt    int64
	RecordCount   int
	Payload       string
	PayloadSHA256 string
}

type HybridHistoryCursor struct {
	Lane       string
	Position   int64
	OccurredAt int64
}

type HybridHistoryState struct {
	Pending  int
	Records  int
	OldestAt int64
	Cursor   HybridHistoryCursor
}
