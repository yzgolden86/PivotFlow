package schema

func DefineSiteOutcomeTargetTombstonesTable() *TableBuilder {
	return NewTable("site_outcome_target_tombstones").
		Column("account_id BIGINT NOT NULL").
		Column("site_id BIGINT NOT NULL").
		Column("deleted_at BIGINT NOT NULL").
		Column("PRIMARY KEY (account_id,site_id)")
}
