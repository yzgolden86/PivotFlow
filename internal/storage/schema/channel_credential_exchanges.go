package schema

func DefineChannelCredentialExchangesTable() *TableBuilder {
	return NewTable("channel_credential_exchanges").
		Column("channel_id INT NOT NULL").
		Column("generation VARCHAR(64) NOT NULL").
		Column("attempt_id VARCHAR(128) NOT NULL").
		Column("auth_type VARCHAR(32) NOT NULL").
		Column("status VARCHAR(16) NOT NULL").
		Column("previous_ciphertext TEXT NOT NULL").
		Column("pending_ciphertext TEXT NOT NULL").
		Column("attempted_at BIGINT NOT NULL").
		Column("PRIMARY KEY (channel_id, generation)")
}
