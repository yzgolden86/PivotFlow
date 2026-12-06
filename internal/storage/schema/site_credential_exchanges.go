package schema

// No expiry sweep: an unknown single-use outcome must survive process restarts.
func DefineSiteCredentialExchangesTable() *TableBuilder {
	return NewTable("site_credential_exchanges").
		Column("site_account_id INT NOT NULL").
		Column("generation VARCHAR(64) NOT NULL").
		Column("attempt_id VARCHAR(128) NOT NULL").
		Column("status VARCHAR(16) NOT NULL").
		Column("previous_ciphertext TEXT NOT NULL").
		Column("pending_ciphertext TEXT NOT NULL").
		Column("credential_type VARCHAR(32) NOT NULL").
		Column("key_version VARCHAR(64) NOT NULL").
		Column("error_code VARCHAR(64) NOT NULL DEFAULT ''").
		Column("attempted_at BIGINT NOT NULL").
		Column("retry_after BIGINT NOT NULL DEFAULT 0").
		Column("PRIMARY KEY (site_account_id, generation)")
}
