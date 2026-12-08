package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"golang.org/x/crypto/bcrypt"
)

// publishAdminGeneration rejects every session whose generation was not the
// acknowledged durable state. Empty is the fail-closed unavailable state.
func (s *AuthService) publishAdminGeneration(generation string) {
	s.tokensMux.Lock()
	defer s.tokensMux.Unlock()
	s.adminGeneration = generation
	for key, session := range s.validTokens {
		if session.Role == model.WebRoleAdmin && (generation == "" || session.AdminGeneration != generation) {
			delete(s.validTokens, key)
		}
	}
}

// Caller owns adminSessionMu; the plaintext configured credential is transient.
func (s *AuthService) ensureAdminSessionState(credential string) error {
	for attempt := 0; attempt < 4; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		current, exists, err := s.store.GetAdminSessionState(ctx)
		cancel()
		if err != nil {
			s.publishAdminGeneration("")
			return fmt.Errorf("read administrator state: %w", err)
		}
		if exists {
			if len(current.Generation) != 64 {
				s.publishAdminGeneration("")
				return errors.New("invalid administrator generation")
			}
			err = bcrypt.CompareHashAndPassword([]byte(current.PasswordHash), []byte(credential))
			if err == nil {
				s.publishAdminGeneration(current.Generation)
				return nil
			}
			if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
				s.publishAdminGeneration("")
				return errors.New("invalid administrator verifier")
			}
		}
		generation, err := s.generateToken()
		if err != nil {
			s.publishAdminGeneration("")
			return err
		}
		candidate := model.AdminSessionState{Generation: generation, PasswordHash: string(s.passwordHash)}
		ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
		changed, err := s.store.CompareAndSwapAdminSessionState(ctx, current.Generation, candidate)
		cancel()
		if err != nil {
			if !s.confirmAdminSessionState(candidate) {
				s.publishAdminGeneration("")
				return errors.New("administrator state commit unconfirmed")
			}
			changed = true
		}
		if changed {
			s.publishAdminGeneration(generation)
			return nil
		}
	}
	s.publishAdminGeneration("")
	return errors.New("administrator state changed concurrently")
}

func (s *AuthService) confirmAdminSessionState(expected model.AdminSessionState) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	current, exists, err := s.store.GetAdminSessionState(ctx)
	return err == nil && exists && current == expected
}

// HandleRevokeAdminSessions revokes the current administrator too. A request
// admitted just before a different revocation must revalidate inside the lock.
func (s *AuthService) HandleRevokeAdminSessions(c *gin.Context) {
	if !s.allowWebSessionAction(c) {
		return
	}
	s.adminSessionMu.Lock()
	defer s.adminSessionMu.Unlock()
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	session, valid := s.webSession(token)
	if !ok || !valid || session.Role != model.WebRoleAdmin {
		RespondErrorMsg(c, http.StatusUnauthorized, "当前管理员会话已失效，请重新登录")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	state, exists, err := s.store.GetAdminSessionState(ctx)
	cancel()
	if err != nil || !exists {
		RespondErrorMsg(c, http.StatusServiceUnavailable, "全部退出未完成：管理员会话状态暂不可用")
		return
	}
	if state.Generation != session.AdminGeneration {
		s.publishAdminGeneration("")
		RespondErrorMsg(c, http.StatusUnauthorized, "管理员会话状态已改变，请重新登录")
		return
	}
	next, err := s.generateToken()
	if err != nil {
		RespondErrorMsg(c, http.StatusServiceUnavailable, "全部退出未完成，请重试")
		return
	}
	previousState := state
	state.Generation = next
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	changed, err := s.store.CompareAndSwapAdminSessionState(ctx, previousState.Generation, state)
	cancel()
	if err != nil || !changed {
		ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
		current, exists, readErr := s.store.GetAdminSessionState(ctx)
		cancel()
		if readErr == nil && exists && current == state {
			// The write committed, including when its acknowledgement was lost.
		} else if readErr == nil && exists && current == previousState {
			// Durable unchanged state is a known failure. Keep the caller able
			// to retry instead of turning a transient write failure into lockout.
			RespondErrorMsg(c, http.StatusServiceUnavailable, "全部退出未完成：未能保存撤销结果，请重试")
			return
		} else {
			s.publishAdminGeneration("")
			RespondErrorMsg(c, http.StatusServiceUnavailable, "全部退出结果未确认，请重新登录核对")
			return
		}
	}
	s.publishAdminGeneration(next)
	RespondJSON(c, http.StatusOK, gin.H{"message": "已退出所有管理员会话", "revoked": true})
}

// normalizedWebOrigin accepts an Origin, never a navigation URL or credentials.
// Explicit default ports compare equal; no forwarding headers enter this value.
func normalizedWebOrigin(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed == nil || parsed.User != nil || parsed.Opaque != "" || parsed.ForceQuery || parsed.RawQuery != "" || strings.ContainsAny(raw, "?#") || parsed.Path != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || strings.TrimSpace(raw) != raw || strings.HasSuffix(parsed.Host, ":") {
		return "", errors.New("invalid web origin")
	}
	port := parsed.Port()
	if port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", errors.New("invalid web origin port")
		}
	}
	host := strings.ToLower(parsed.Host)
	if parsed.Scheme == "https" && port == "443" {
		host = strings.TrimSuffix(host, ":443")
	}
	if parsed.Scheme == "http" && port == "80" {
		host = strings.TrimSuffix(host, ":80")
	}
	return parsed.Scheme + "://" + host, nil
}

// Explicit Bearer clients without browser headers remain supported. The optional
// public origin is validated once at construction and overrides request inference.
func (s *AuthService) allowWebSessionAction(c *gin.Context) bool {
	if s.publicOriginInvalid {
		RespondErrorMsg(c, http.StatusServiceUnavailable, "浏览器会话来源配置无效，请检查 PIVOTFLOW_PUBLIC_ORIGIN 并重启")
		return false
	}
	site := c.GetHeader("Sec-Fetch-Site")
	origin := c.GetHeader("Origin")
	reject := func() bool {
		RespondErrorMsg(c, http.StatusForbidden, "只允许从当前站点操作浏览器会话")
		return false
	}
	if site != "" && site != "same-origin" {
		return reject()
	}
	if origin == "" {
		return true
	}
	normalized, err := normalizedWebOrigin(origin)
	if err != nil {
		return reject()
	}
	if s.publicOrigin != "" {
		if normalized != s.publicOrigin {
			return reject()
		}
		return true
	}
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	expected, err := normalizedWebOrigin(scheme + "://" + c.Request.Host)
	if err != nil {
		return reject()
	}
	if normalized == expected {
		return true
	}
	// Existing direct deployments can rely on the browser's same-origin metadata
	// when TLS terminates at a proxy that preserves the original Host.
	if site == "same-origin" {
		parsed, _ := url.Parse(normalized)
		requestOrigin, _ := url.Parse(expected)
		if parsed.Host == requestOrigin.Host {
			return true
		}
	}
	return reject()
}
