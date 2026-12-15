package app

import (
	"reflect"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
)

func TestProtocolCandidatesForURLAutoOpenAIChatPrefersResponsesForAutomaticURL(t *testing.T) {
	entry := model.ChannelURL{URL: "https://automatic.example.com"}

	got, declared := protocolCandidatesForURL(
		entry,
		model.ProtocolTransformModeAuto,
		protocol.OpenAI,
		protocol.RequestFamilyChatCompletions,
		nil,
	)

	if declared {
		t.Fatal("automatic URL must remain eligible for capability learning")
	}
	if len(got) < 2 || got[0] != protocol.Codex || got[1] != protocol.OpenAI {
		t.Fatalf("automatic OpenAI Chat candidates=%v, want Responses then Chat", got)
	}
}

func TestProtocolCandidatesForURLAutoRespectsExplicitOpenAIURL(t *testing.T) {
	entry := model.ChannelURL{
		URL:       "https://declared.example.com",
		Protocols: []string{string(protocol.OpenAI), string(protocol.Codex)},
	}

	got, declared := protocolCandidatesForURL(
		entry,
		model.ProtocolTransformModeAuto,
		protocol.OpenAI,
		protocol.RequestFamilyChatCompletions,
		nil,
	)

	if !declared {
		t.Fatal("declared URL must not be treated as automatically detected")
	}
	if want := []protocol.Protocol{protocol.OpenAI}; !reflect.DeepEqual(got, want) {
		t.Fatalf("declared OpenAI Chat candidates=%v, want %v", got, want)
	}
}

func TestProtocolCandidatesForURLAutoLeavesAnthropicClientOrderUnchanged(t *testing.T) {
	entry := model.ChannelURL{URL: "https://automatic.example.com"}

	got, _ := protocolCandidatesForURL(
		entry,
		model.ProtocolTransformModeAuto,
		protocol.Anthropic,
		protocol.RequestFamilyMessages,
		nil,
	)

	if len(got) == 0 || got[0] != protocol.Anthropic {
		t.Fatalf("Anthropic client candidates=%v, want Anthropic first", got)
	}
}

func TestExplicitProtocolFallbackHintRejectsReverseRecommendation(t *testing.T) {
	body := []byte(`{"error":{"message":"Chat 接口已停用 /v1/chat/completions，请使用 /v1/responses"}}`)
	if explicitProtocolFallbackHint(body, "/v1/responses") {
		t.Fatal("a recommendation for the current endpoint must not disable it")
	}
}

func TestExplicitProtocolFallbackHintRequiresCurrentEndpointBeforeAlternative(t *testing.T) {
	for _, body := range [][]byte{
		[]byte(`{"error":{"message":"/v1/responses is disabled; please use /v1/chat/completions"}}`),
		[]byte(`{"error":"本站已停用 /v1/responses 接口，请改用 /v1/chat/completions"}`),
	} {
		if !explicitProtocolFallbackHint(body, "/v1/responses") {
			t.Fatalf("explicit current endpoint rejection should advertise the safe alternative: %s", body)
		}
	}
}

func TestExplicitProtocolFallbackHintRejectsCurrentEndpointThatIsExplicitlySupported(t *testing.T) {
	body := []byte(`{"error":{"message":"/v1/responses is supported; the legacy route is unavailable; please use /v1/chat/completions"}}`)
	if explicitProtocolFallbackHint(body, "/v1/responses") {
		t.Fatal("an unavailable alternative must not mark the supported current endpoint as disabled")
	}
}

func TestExplicitProtocolFallbackHintDoesNotTreatUnavailableAsAvailable(t *testing.T) {
	body := []byte(`{"error":"/v1/responses 不可用，请改用 /v1/chat/completions"}`)
	if !explicitProtocolFallbackHint(body, "/v1/responses") {
		t.Fatal("the Chinese unavailable wording must recommend the safe alternative")
	}
}

func TestExplicitProtocolFallbackHintDistinguishesChineseAvailabilityPolarity(t *testing.T) {
	t.Run("affirmative current endpoint", func(t *testing.T) {
		body := []byte(`{"error":"/v1/responses 接口仍可用；旧接口不可用，请改用 /v1/chat/completions"}`)
		if explicitProtocolFallbackHint(body, "/v1/responses") {
			t.Fatal("an affirmative current endpoint must not be disabled because an older route is unavailable")
		}
	})

	for _, wording := range []string{"尚不可用", "暂不可用"} {
		t.Run(wording, func(t *testing.T) {
			body := []byte(`{"error":"/v1/responses 接口` + wording + `，请改用 /v1/chat/completions"}`)
			if !explicitProtocolFallbackHint(body, "/v1/responses") {
				t.Fatalf("%q must remain a negated capability and advertise the safe alternative", wording)
			}
		})
	}
}

func TestExplicitProtocolFallbackHintRejectsNegatedEnglishUnavailability(t *testing.T) {
	for _, body := range [][]byte{
		[]byte(`{"error":"The /v1/responses endpoint is not disabled; please use /v1/chat/completions"}`),
		[]byte(`{"error":"The /v1/responses endpoint is not currently disabled; please use /v1/chat/completions"}`),
		[]byte(`{"error":"The /v1/responses endpoint has not been disabled; please use /v1/chat/completions"}`),
		[]byte(`{"error":"The /v1/responses endpoint hasn't been disabled; please use /v1/chat/completions"}`),
		[]byte(`{"error":"The /v1/responses endpoint is not unavailable; please use /v1/chat/completions"}`),
		[]byte(`{"error":"/v1/responses 并非不可用，请改用 /v1/chat/completions"}`),
	} {
		if explicitProtocolFallbackHint(body, "/v1/responses") {
			t.Fatalf("a negated English unavailability claim must not trigger fallback: %s", body)
		}
	}
}

func TestExplicitProtocolFallbackHintRecognizesChinesePendingUnavailability(t *testing.T) {
	for _, wording := range []string{"尚未可用", "尚未受支持"} {
		t.Run(wording, func(t *testing.T) {
			body := []byte(`{"error":"/v1/responses ` + wording + `，请改用 /v1/chat/completions"}`)
			if !explicitProtocolFallbackHint(body, "/v1/responses") {
				t.Fatalf("%q must advertise the safe alternative", wording)
			}
		})
	}
}
