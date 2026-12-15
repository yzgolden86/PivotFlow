package schema

func DefineSiteAccountNativeQuotasTable() *TableBuilder {
	return NewTable("site_account_native_quotas").
		Column("site_account_id BIGINT PRIMARY KEY").
		Column("quantity BIGINT").
		Column("unit VARCHAR(16) NOT NULL DEFAULT ''").
		Column("source VARCHAR(64) NOT NULL DEFAULT ''").
		Column("protocol VARCHAR(64) NOT NULL DEFAULT ''").
		Column("observed_at BIGINT NOT NULL DEFAULT 0").
		Column("checked_at BIGINT NOT NULL DEFAULT 0")
}
