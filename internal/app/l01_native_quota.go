package app

import (
	"context"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

type accountNativeAsset struct {
	State      string `json:"state"`
	Quantity   *int64 `json:"quantity,omitempty"`
	Unit       string `json:"unit,omitempty"`
	Source     string `json:"source,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
	ObservedAt int64  `json:"observed_at,omitempty"`
	CheckedAt  int64  `json:"checked_at,omitempty"`
}

type accountCheckinReset struct {
	State         string `json:"state"`
	Source        string `json:"source"`
	LocalTimezone string `json:"local_timezone"`
}

func (s *siteControlService) accountNativeAsset(ctx context.Context, account *model.SiteAccount, now time.Time) accountNativeAsset {
	asset := accountNativeAsset{State: "unknown"}
	record, err := s.store.GetSiteAccountNativeQuota(ctx, account.ID)
	if err != nil {
		asset.State = "unavailable"
		return asset
	}
	if record == nil {
		return asset
	}
	asset.CheckedAt = record.CheckedAt
	if record.Fact == nil {
		return asset
	}
	fact := record.Fact
	if fact.Validate() != nil || record.ObservedAt <= 0 || record.CheckedAt < record.ObservedAt {
		return accountNativeAsset{State: "unavailable"}
	}
	quantity := fact.Quantity
	asset.Quantity, asset.Unit, asset.Source, asset.Protocol = &quantity, fact.Unit, fact.Source, fact.Protocol
	asset.ObservedAt, asset.State = record.ObservedAt, "current"
	if record.CheckedAt > record.ObservedAt || record.ObservedAt > now.UnixMilli() || now.Sub(time.UnixMilli(record.ObservedAt)) >= 24*time.Hour {
		asset.State = "stale"
	}
	return asset
}

func localAccountCheckinReset(account *model.SiteAccount, site *model.Site) accountCheckinReset {
	timezone := strings.TrimSpace(account.Timezone)
	if timezone == "" {
		timezone = strings.TrimSpace(site.Timezone)
	}
	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		timezone = "UTC+08:00 (配置无效，使用回退时区)"
	}
	return accountCheckinReset{State: "unknown", Source: "unknown", LocalTimezone: timezone}
}
