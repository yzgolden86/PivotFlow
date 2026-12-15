package model

import (
	"math"
	"testing"
	"time"
)

func TestR08ChannelCostEventDeterministic(t *testing.T) {
	occurredAt := time.UnixMilli(1_767_000_000_123).UTC()
	first := NewChannelCostEvent(42, "2026-12-10", 1.25, "req-1", 2, occurredAt)
	second := NewChannelCostEvent(42, "2026-12-10", 1.25, "req-1", 2, occurredAt)

	if first.ID == "" || first.PayloadHash == "" {
		t.Fatalf("constructor left identity fields empty: %+v", first)
	}
	if first.ID != second.ID {
		t.Fatalf("event ID is not deterministic: %q vs %q", first.ID, second.ID)
	}
	if first.PayloadHash != second.PayloadHash {
		t.Fatalf("payload hash is not deterministic: %q vs %q", first.PayloadHash, second.PayloadHash)
	}

	changedAmount := NewChannelCostEvent(42, "2026-12-10", 2.5, "req-1", 2, occurredAt)
	changedDay := NewChannelCostEvent(42, "2026-12-11", 1.25, "req-1", 2, occurredAt)
	changedAttempt := NewChannelCostEvent(42, "2026-12-10", 1.25, "req-1", 3, occurredAt)
	if first.ID != changedAmount.ID {
		t.Fatal("amount must not affect event identity")
	}
	if first.PayloadHash == changedAmount.PayloadHash {
		t.Fatal("amount must affect payload hash")
	}
	if first.ID == changedDay.ID {
		t.Fatal("day bucket must affect event identity")
	}
	if first.ID == changedAttempt.ID {
		t.Fatal("attempt number must affect event identity")
	}

	changedTime := NewChannelCostEvent(42, "2026-12-10", 1.25, "req-1", 2, occurredAt.Add(time.Millisecond))
	if first.PayloadHash == changedTime.PayloadHash {
		t.Fatal("occurred_at must affect payload hash")
	}
}

func TestR08ChannelCostEventValidate(t *testing.T) {
	valid := NewChannelCostEvent(42, "2026-12-10", 1.25, "req-1", 2, time.UnixMilli(1_767_000_000_123).UTC())
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid event rejected: %v", err)
	}

	nan := valid
	nan.AmountUSD = math.NaN()
	inf := valid
	inf.AmountUSD = math.Inf(1)
	negative := valid
	negative.AmountUSD = -0.01
	cases := []struct {
		name  string
		event ChannelCostEvent
	}{
		{name: "empty id", event: func() ChannelCostEvent { event := valid; event.ID = ""; return event }()},
		{name: "zero channel", event: func() ChannelCostEvent { event := valid; event.ChannelID = 0; return event }()},
		{name: "empty day bucket", event: func() ChannelCostEvent { event := valid; event.DayBucket = ""; return event }()},
		{name: "empty request id", event: func() ChannelCostEvent { event := valid; event.RequestID = ""; return event }()},
		{name: "non usd", event: func() ChannelCostEvent { event := valid; event.Currency = "CNY"; return event }()},
		{name: "nan amount", event: nan},
		{name: "infinite amount", event: inf},
		{name: "negative amount", event: negative},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := testCase.event.Validate(); err == nil {
				t.Fatal("invalid event accepted")
			}
		})
	}
}
