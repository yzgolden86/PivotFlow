package app

import (
	"context"
	"slices"
	"sync"

	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

// Import transactions take the same account leases as live credential writers
// before reading their final fingerprint. Never wait for these leases inside a
// SQL transaction: the active rotation may need that database to save its pair.
func (s *Server) acquireImportCredentialLeases(ctx context.Context, accountIDs []int64) (context.Context, func(), error) {
	ids := append([]int64(nil), accountIDs...)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	var releases []func()
	var once sync.Once
	release := func() {
		once.Do(func() {
			for i := len(releases) - 1; i >= 0; i-- {
				releases[i]()
			}
		})
	}
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if s.siteControl == nil {
			release()
			return nil, nil, previewFailure("", "credential_locked")
		}
		next, finish, err := s.siteControl.acquireCredentialLease(ctx, id)
		if err != nil {
			release()
			return nil, nil, previewFailure("", "request_failed")
		}
		ctx = next
		releases = append(releases, finish)
	}
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if err := s.siteControl.prepareCredentialReplacement(ctx, id); err != nil {
			release()
			if provider.ErrorCode(err) == provider.CodeExpired {
				return nil, nil, previewFailure("", "expired")
			}
			return nil, nil, previewFailure("", "request_failed")
		}
	}
	return ctx, release, nil
}
