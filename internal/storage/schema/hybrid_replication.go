package schema

func DefineHybridReplicationOutboxTable() *TableBuilder {
	return NewTable("hybrid_replication_outbox").
		Column("id INT PRIMARY KEY AUTO_INCREMENT").
		Column("event_id VARCHAR(64) NOT NULL UNIQUE").
		Column("lane VARCHAR(32) NOT NULL").
		Column("occurred_at BIGINT NOT NULL").
		Column("record_count INT NOT NULL").
		Column("payload_json LONGTEXT NOT NULL").
		Column("payload_sha256 CHAR(64) NOT NULL").
		Column("acknowledged TINYINT NOT NULL DEFAULT 0").
		Index("idx_hybrid_outbox_pending", "acknowledged, id").
		Index("idx_hybrid_outbox_oldest", "acknowledged, occurred_at").
		Index("idx_hybrid_outbox_lane", "lane, acknowledged, id")
}

func DefineHybridReplicationCursorsTable() *TableBuilder {
	return NewTable("hybrid_replication_cursors").
		Column("lane VARCHAR(32) PRIMARY KEY").
		Column("position BIGINT NOT NULL").
		Column("occurred_at BIGINT NOT NULL")
}

func DefineHybridReplicationReceiptsTable() *TableBuilder {
	return NewTable("hybrid_replication_receipts").
		Column("event_id VARCHAR(64) PRIMARY KEY").
		Column("payload_sha256 CHAR(64) NOT NULL").
		Column("claim_token CHAR(32) NOT NULL").
		Column("applied_at BIGINT NOT NULL")
}

func DefineHybridChannelTombstonesTable() *TableBuilder {
	return NewTable("hybrid_channel_tombstones").
		Column("channel_id BIGINT PRIMARY KEY").
		Column("generation BIGINT NOT NULL DEFAULT 1").
		Column("last_config_revision BIGINT NOT NULL DEFAULT 0").
		Column("deleted TINYINT NOT NULL DEFAULT 1")
}
