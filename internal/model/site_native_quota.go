package model

import "errors"

type SiteNativeQuota struct {
	Quantity int64  `json:"quantity"`
	Unit     string `json:"unit"`
	Source   string `json:"source"`
	Protocol string `json:"protocol"`
}

func (q SiteNativeQuota) Validate() error {
	if q.Quantity < -9007199254740991 || q.Quantity > 9007199254740991 || q.Unit != "quota" || q.Source != "api_user_self.quota" || q.Protocol != "newapi_self_quota_v1" {
		return errors.New("invalid native quota fact")
	}
	return nil
}

type SiteAccountNativeQuota struct {
	Fact       *SiteNativeQuota
	ObservedAt int64
	CheckedAt  int64
}
