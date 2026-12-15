# CLIProxyAPI translator provenance

- Repository: `https://github.com/caidaoli/CLIProxyAPI`
- Module source path: `github.com/router-for-me/CLIProxyAPI/v7`
- Last synchronized commit: `2b9a9d23d2226efdea25d9710f217208cb52ff8b` (`fork/v8.61.0`)
- Synchronized at: `2026-08-05`

This directory contains the four-protocol conversion core only. Authentication,
configuration, routing, caches, plugins, dynamic registries, network refreshers,
Antigravity, and Interactions are intentionally excluded. PivotFlow-specific wire
adaptation lives in `internal/protocol/builtin`, not in this directory.

## Synchronized tests

The snapshot includes 44 upstream `_test.go` files from the same commit as the
production sources:

- `claude/gemini`: 2
- `claude/openai/chat-completions`: 2
- `claude/openai/responses`: 2
- `codex/claude`: 3
- `codex/gemini`: 2
- `codex/openai/chat-completions`: 2
- `codex/openai/responses`: 2
- `common`: 4
- `gemini/claude`: 2
- `gemini/openai/chat-completions`: 4
- `gemini/openai/responses`: 3
- `openai/claude`: 2
- `openai/gemini`: 2
- `openai/openai/responses`: 2
- `signature`: 6
- `util`: 4

Tests for excluded packages are not copied. Performance-only benchmarks are
also excluded: the translator-wide benchmark requires the excluded dynamic
Registry, Antigravity, and Interactions paths, while the Claude-to-Codex
benchmark measures allocation details rather than a wire contract. Upstream
`noop_optimization_test.go` files and allocation-reuse assertions are likewise
excluded because they test private implementation and memory reuse instead of
the public conversion contract. The `thinking` package keeps only the pure
conversion sources (`convert.go`, `suffix.go`, `text.go`, `types.go`); upstream's
runtime thinking application (`apply.go`, `strip.go`, `summary.go`,
`validate.go`, `errors.go`, `provider/`) and its tests stay excluded, as does
the upstream SDK translator Registry and its summary test. The OpenAI-to-OpenAI
Chat Completions no-op converter and its post-`[DONE]` tests are excluded because
PivotFlow's Registry defines same-protocol traffic as byte-for-byte passthrough and
never registers same-protocol converters.

## Local contract fixes

The snapshot is intentionally maintained in PivotFlow instead of imported as a
runtime module. PivotFlow carries protocol fixes required by its Registry contract,
including canonical Anthropic JSON/SSE non-stream responses, terminal SSE
events, cross-chunk tool arguments, reasoning/signature propagation, usage
details, and mixed Chat Completions/Responses ingress handling.

Chat-to-Responses option preservation is implemented outside this snapshot in
`internal/protocol/builtin/openai_responses_options.go`. The adapter restores
temperature, top-p, token limits, parallel tool-call preference and supported
request metadata after the fixed converter runs. It maps Chat token limits to
`max_output_tokens` and JSON-object format to `text.format`. Controls that cannot
be represented, including stop sequences, seed, multiple choices and named
participants, reject the conversion instead of disappearing. Automatic routing
uses native Chat for those requests before consulting learned URL capabilities;
that request-specific choice cannot teach a reusable protocol capability.
Explicit Responses-only routes return a conversion error when required controls
cannot be preserved. Codex OAuth applies its separate runtime restrictions above
this adapter and rejects Chat limits that its wire contract would remove.
The synchronized commit and converter sources are unchanged by this adaptation.

The local `common/anthropic_response.go` normalizer also accepts complete SSE
transcripts for non-stream requests. It requires a single message start and stop,
a nonempty stop reason, and no substantive events after the stop. Truncated SSE
must not become a successful JSON completion. Heartbeats and an optional trailing
`[DONE]` remain accepted; native JSON normalization is unchanged by this check.

The synchronized tests keep their upstream behavior coverage, with only these
documented adaptations:

- module imports point at `github.com/yzgolden86/PivotFlow/internal/protocol/cliproxy`;
- the excluded upstream SDK Registry helper calls the exported core stream
  converter directly;
- assertions follow PivotFlow's public wire contract for native non-stream JSON,
  Gemini camelCase fields, Codex top-level `instructions`, system-only prompts
  preserved as the sole user content, terminal `[DONE]`, protocol-specific
  cache-creation usage, and unsigned Anthropic thinking preserved as OpenAI
  reasoning.
- Codex-to-OpenAI Chat Completions maps cache-write usage to
  `prompt_tokens_details.cached_creation_tokens` in both streaming and
  non-streaming responses, and does not expose Codex encrypted reasoning
  carriers; readable reasoning summaries remain available as `reasoning_content`.
- Gemini-to-Responses requests (`ConvertGeminiRequestToCodex`) keep the caller's
  `stream` flag and explicitly request `reasoning.summary=auto`, because the
  upstream runtime summary applier is excluded from this snapshot.
- Responses-to-Gemini requests (`ConvertOpenAIResponsesRequestToGemini`) do not
  inject Responses `stream`, `reasoning`, or `include` controls into Gemini JSON.
- OpenAI Chat Completions-to-Responses streaming synthesizes a terminal choice
  when `[DONE]` arrives without `finish_reason`, so item-level done events are
  emitted before `response.completed`; upstream `fork/v8.61.0` emits only the
  completed response in that case.
- OpenAI Chat Completions-to-Codex maps `web_search_options` to a Responses
  `web_search` tool while preserving its search context and user location.
- Claude-to-Codex keeps top-level system text in `instructions`, supports the
  broader PivotFlow URL/file/redacted-thinking input shapes, and omits an empty
  `input` array for instructions-only requests. It preserves the caller's `stream`
  argument so API-key Responses upstreams can return native non-stream JSON;
  Codex OAuth's forced streaming remains a separate proxy transport contract.
- Claude-to-Gemini preserves an absent adaptive effort and performs the
  excluded runtime `ApplyThinking` level normalization inline: exact target
  levels are retained, unsupported valid levels are clamped to the nearest
  declared level (lower wins ties), and Antigravity level-suffixed Gemini model
  names resolve capabilities through their base model.
- Claude Responses native non-stream JSON keeps PivotFlow request-field echoing,
  cache-creation and reasoning usage details, and the same marked
  redacted-thinking carrier used by the synchronized SSE path.
- Gemini Responses `[DONE]` finalization is upstream behavior as of
  `fork/v8.57.0`; the previously documented local divergence was adopted
  upstream.
- Gemini signature sanitization keeps upstream signature ownership and parallel
  function-call semantics without importing its runtime debug logger.
- Gemini schema cleanup retains the fixed upstream name-map classification for
  `properties`, `patternProperties`, `dependentSchemas`, `$defs`, and `definitions`.
  A schema under an author-chosen property named `properties` must still be
  cleaned, while keyword-shaped author parameter names remain present. Local
  regression tests cover the public cleaners and all three request protocols
  translated to Gemini; this restores behavior omitted from the local snapshot.

- Responses-to-Gemini function outputs preserve structured array blocks. An
  `input_image` with a base64 image data URL becomes a separate inline data
  part immediately after its matching function response, in the same order as
  Claude tool images. `TestResponsesGeminiToolOutputParts` covers the local
  contract from the fixed Codex image-tool replay on 2026-12-15.

## Updating from CLIProxyAPI

Run this procedure through the repository skill: use `$sync-cliproxy-core` in
Codex or `/sync-cliproxy-core` in Claude Code. Both entry points resolve to the
canonical skill under `.agents/skills/sync-cliproxy-core`.

1. Fetch the PivotFlow CLIProxyAPI fork and choose one immutable commit or tag.
2. Diff both production sources and the synchronized test files listed above
   against the commit above. Source and tests must always come from the same commit.
3. Copy the changed pure conversion files and matching tests only; do not add a
   Go module import, `replace`, authentication, configuration, routing, caches,
   plugins, SDK registries, or network update code.
4. Keep Antigravity, Interactions, and tests for uncopied packages excluded.
5. Resolve the diff against the documented local wire contract instead of
   overwriting it, then update the commit and date above.
6. Run `go test -tags sonic ./internal/protocol/cliproxy/...`,
   `go test -tags sonic ./internal/protocol`, and the repository verification
   commands from `CLAUDE.md`.

The upstream core tests prove the snapshot was synchronized without losing its
conversion behavior. The Registry boundary tests remain PivotFlow's compatibility
authority. A future upstream sync is incomplete if either layer fails or any of
the 12 request, non-stream response, or stream response directions regress.
