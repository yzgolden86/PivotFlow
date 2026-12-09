package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

// Recovery responses expose only an allowlisted state, never upstream errors or
// either credential payload. The authenticated success editor contract is kept.
func (s *Server) respondChannelCredentialFailure(c *gin.Context, err error) {
	state := channelCredentialFailure("unavailable")
	var known *channelCredentialError
	if errors.As(err, &known) {
		switch known.Kind {
		case "unknown", "save_pending", "conflict", "metadata_pending", "unavailable":
			state = channelCredentialFailure(known.Kind)
		}
	}
	status := http.StatusServiceUnavailable
	if state.Kind == "unknown" || state.Kind == "conflict" {
		status = http.StatusConflict
	}
	if state.Saved {
		s.InvalidateChannelListCache()
	}
	RespondErrorWithData(c, status, state.Error(), gin.H{
		"credential_state": state.Kind,
		"credential_saved": state.Saved,
	})
}

func channelCredentialRecoveryRequest(c *gin.Context) (bool, bool) {
	if c.Request.Body == nil || c.Request.Body == http.NoBody {
		return false, true
	}
	var request struct {
		RecoverOnly bool `json:"recover_only"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		if errors.Is(err, io.EOF) {
			return false, true
		}
		RespondErrorMsg(c, http.StatusBadRequest, "invalid credential recovery request")
		return false, false
	}
	if decoder.Decode(new(any)) != io.EOF {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid credential recovery request")
		return false, false
	}
	return request.RecoverOnly, true
}

// HandleChannelOAuthRecovery reads the primary and private exchange state only.
// Opening or reloading the editor never initiates a credential exchange.
func (s *Server) HandleChannelOAuthRecovery(c *gin.Context) {
	id, err := ParseInt64Param(c, "id")
	if err != nil || id <= 0 {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid channel id")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	cfg, err := s.store.GetOAuthConfig(ctx, id)
	if err != nil || cfg == nil {
		s.respondChannelCredentialFailure(c, channelCredentialFailure("unavailable"))
		return
	}
	auth := cfg.GetAuthType()
	if auth != model.AuthTypeCodexOAuth && auth != model.AuthTypeAntigravityOAuth {
		s.respondChannelCredentialFailure(c, channelCredentialFailure("conflict"))
		return
	}
	generation, err := channelCredentialGeneration(auth, cfg.OAuthCredential)
	if err != nil {
		s.respondChannelCredentialFailure(c, channelCredentialFailure("unavailable"))
		return
	}
	snapshot, err := channelCredentialSnapshot(auth, cfg.OAuthCredential)
	if err != nil {
		s.respondChannelCredentialFailure(c, channelCredentialFailure("unavailable"))
		return
	}
	records, err := s.store.ListPendingChannelCredentialExchanges(ctx, id)
	if err != nil {
		s.respondChannelCredentialFailure(c, channelCredentialFailure("unavailable"))
		return
	}
	var memory *model.ChannelCredentialExchange
	if auth == model.AuthTypeCodexOAuth && s.codexCredentials != nil {
		memory = s.codexCredentials.recovery.memoryCandidate(id)
	} else if auth == model.AuthTypeAntigravityOAuth && s.antigravityCredentials != nil {
		memory = s.antigravityCredentials.recovery.memoryCandidate(id)
	}
	if memory != nil && memory.AuthType == auth {
		candidate, _ := channelCredentialSnapshot(auth, memory.PendingCredential)
		if memory.PreviousCredential == cfg.OAuthCredential || candidate == snapshot {
			if err := validateChannelCredentialExchange(memory); err != nil {
				s.respondChannelCredentialFailure(c, err)
				return
			}
			durable, readErr := s.store.GetChannelCredentialExchange(ctx, id, memory.Generation)
			if readErr != nil || durable == nil {
				s.respondChannelCredentialFailure(c, channelCredentialFailure("unavailable"))
				return
			}
			if durable.AttemptID == memory.AttemptID && durable.AuthType == memory.AuthType && durable.PreviousCredential == memory.PreviousCredential && (durable.PendingCredential == "" || durable.PendingCredential == memory.PendingCredential) {
				if durable.Status == "started" || durable.Status == "pending" || durable.Status == "saved" {
					found := false
					for _, record := range records {
						if record.Generation == memory.Generation && record.AttemptID == memory.AttemptID {
							found = true
							break
						}
					}
					if !found {
						records = append(records, memory)
					}
				}
			}
		}
	}
	state := "ready"
	saved := true
	matches := 0
	for _, record := range records {
		candidate, _ := channelCredentialSnapshot(record.AuthType, record.PendingCredential)
		if record.AuthType != auth {
			continue
		}
		if record.PreviousCredential == cfg.OAuthCredential || candidate == snapshot {
			if err := validateChannelCredentialExchange(record); err != nil {
				s.respondChannelCredentialFailure(c, err)
				return
			}
			matches++
			state = "save_pending"
			saved = false
			if candidate == snapshot {
				state = "metadata_pending"
				saved = true
			}
		} else if record.Generation == generation {
			state = "conflict"
			saved = false
		}
	}
	if matches > 1 {
		state = "unknown"
		saved = false
	}
	if state == "ready" {
		record, err := s.store.GetChannelCredentialExchange(ctx, id, generation)
		if err != nil {
			s.respondChannelCredentialFailure(c, channelCredentialFailure("unavailable"))
			return
		}
		if record != nil {
			candidate, _ := channelCredentialSnapshot(auth, record.PendingCredential)
			if record.Status != "complete" || candidate != snapshot {
				state = "unknown"
				saved = false
			}
		}
	}
	message := "当前凭证已存于主库，可以按需刷新。"
	if state != "ready" {
		message = channelCredentialFailure(state).Error()
	}
	RespondJSON(c, http.StatusOK, gin.H{"credential_state": state, "credential_saved": saved, "can_refresh": state == "ready", "can_recover": state == "save_pending" || state == "metadata_pending", "message": message})
}
