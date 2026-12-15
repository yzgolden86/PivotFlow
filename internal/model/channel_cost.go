package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
)

// ChannelCostEvent is one immutable daily channel cost observation. Its
// identity excludes the amount so a replay cannot create a second charge.
type ChannelCostEvent struct {
	ID            string    `json:"id"`
	ChannelID     int64     `json:"channel_id"`
	DayBucket     string    `json:"day_bucket"`
	Currency      string    `json:"currency"`
	AmountUSD     float64   `json:"amount_usd"`
	RequestID     string    `json:"request_id"`
	AttemptNumber int       `json:"attempt_number"`
	PayloadHash   string    `json:"payload_hash"`
	OccurredAt    time.Time `json:"occurred_at"`
}

// NewChannelCostEvent derives a stable ID from the request generation and a
// payload hash from every semantic field except ID and PayloadHash.
func NewChannelCostEvent(channelID int64, dayBucket string, amountUSD float64, requestID string, attemptNumber int, occurredAt time.Time) ChannelCostEvent {
	event := ChannelCostEvent{
		ChannelID:     channelID,
		DayBucket:     dayBucket,
		Currency:      "USD",
		AmountUSD:     amountUSD,
		RequestID:     requestID,
		AttemptNumber: attemptNumber,
		OccurredAt:    occurredAt.UTC(),
	}
	identity := strconv.FormatInt(channelID, 10) + "\x00" + dayBucket + "\x00" + requestID + "\x00" + strconv.Itoa(attemptNumber)
	event.ID = hashChannelCostPart(identity)
	event.PayloadHash = hashChannelCostPart(fmt.Sprintf(
		"%d\x00%s\x00%s\x00%.17g\x00%s\x00%d\x00%d",
		channelID,
		dayBucket,
		event.Currency,
		amountUSD,
		requestID,
		attemptNumber,
		event.OccurredAt.UnixMilli(),
	))
	return event
}

func hashChannelCostPart(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (e ChannelCostEvent) Validate() error {
	if e.ID == "" {
		return errors.New("channel cost event id is required")
	}
	if e.ChannelID <= 0 {
		return errors.New("channel cost event channel_id must be positive")
	}
	if e.DayBucket == "" {
		return errors.New("channel cost event day_bucket is required")
	}
	if e.RequestID == "" {
		return errors.New("channel cost event request_id is required")
	}
	if e.Currency != "USD" {
		return errors.New("channel cost event currency must be USD")
	}
	if math.IsNaN(e.AmountUSD) || math.IsInf(e.AmountUSD, 0) || e.AmountUSD < 0 {
		return errors.New("channel cost event amount_usd must be finite and nonnegative")
	}
	return nil
}
