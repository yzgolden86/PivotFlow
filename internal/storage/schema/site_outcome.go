package schema

// Receipts deliberately outlive account/history deletion and restored journals.
func DefineSiteOutcomeReceiptsTable() *TableBuilder {
	return NewTable("site_outcome_receipts").
		Column("id VARCHAR(191) PRIMARY KEY").
		Column("event_hash CHAR(64) NOT NULL").
		Column("claim_token CHAR(32) NOT NULL").
		Column("site_account_id BIGINT NOT NULL").
		Column("occurred_at BIGINT NOT NULL").
		Column("applied_at BIGINT NOT NULL")
}

// Decisions have no cascade: a deleted history does not erase the audit source.
func DefineSiteCheckinDecisionsTable() *TableBuilder {
	return NewTable("site_checkin_decisions").
		Column("attempt_id BIGINT NOT NULL").
		Column("attempt_no INT NOT NULL").
		Column("site_account_id BIGINT NOT NULL").
		Column("local_day VARCHAR(10) NOT NULL").
		Column("source VARCHAR(32) NOT NULL").
		Column("decided_at BIGINT NOT NULL").
		Column("PRIMARY KEY (attempt_id,attempt_no)")
}
