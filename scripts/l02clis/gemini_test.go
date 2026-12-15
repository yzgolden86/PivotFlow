package main

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGeminiMatrixCoverage(test *testing.T) {
	cases := defaultCases()
	for _, client := range []string{"codex", "claude"} {
		for _, scenario := range []string{"text", "tool", "cancel"} {
			if client == "codex" && scenario == "tool" {
				scenario = "image-tool"
			}
			name := client + "-cross-gemini-" + scenario
			selected, err := filterCases(cases, name)
			if err != nil || len(selected) != 1 {
				test.Errorf("missing %s", name)
				continue
			}
			spec := selected[0]
			if spec.Client != client || spec.ExpectedPath != "/v1beta/models/"+spec.Model+":streamGenerateContent" ||
				spec.ExpectToolRoundtrip != strings.HasSuffix(scenario, "tool") || spec.Cancel != (scenario == "cancel") {
				test.Errorf("incorrect case: %+v", spec)
			}
		}
	}
	if _, err := filterCases(cases, "codex-native-responses-text,unknown-case"); err == nil {
		test.Fatal("unknown case silently excluded from matrix")
	}
}

func TestGeminiSyntheticStream(test *testing.T) {
	upstream, closeUpstream := newTestUpstream(test)
	defer closeUpstream()
	const path = "/v1beta/models/pf-gemini-claude-text:streamGenerateContent"
	const body = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
	for _, scenario := range []struct {
		name, query, payload string
		status               int
	}{
		{"stream", "?alt=sse", body, 200},
		{"missing_alt", "", body, 400},
		{"extra_query", "?alt=sse&wrong=true", body, 400},
		{"stream_field", "?alt=sse", `{"contents":[{}],"stream":true}`, 400},
		{"empty", "?alt=sse", `{}`, 400},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			request := httptest.NewRequest(http.MethodPost, path+scenario.query, strings.NewReader(scenario.payload))
			request.Header.Set("X-Goog-Api-Key", "synthetic-key")
			response := httptest.NewRecorder()
			upstream.ServeHTTP(response, request)
			if response.Code != scenario.status {
				test.Fatalf("status=%d want=%d", response.Code, scenario.status)
			}
			if response.Code == http.StatusOK && (!strings.Contains(response.Body.String(), `"finishReason":"STOP"`) || !strings.Contains(response.Body.String(), `"text":"PF_OK"`)) {
				test.Fatalf("invalid Gemini response: %s", response.Body)
			}
		})
	}
}

func TestGeminiToolResultPairing(test *testing.T) {
	const model = "pf-gemini-claude-tool"
	const path = "/v1beta/models/" + model + ":streamGenerateContent"
	const body = `{"contents":[{"role":"model","parts":[{"functionCall":{"name":"Bash","args":{"command":"echo PF_TOOL_OK"}}}]},{"role":"user","parts":[{"functionResponse":{"name":"Bash","response":{"result":"PF_TOOL_OK"}}}]}]}`
	for _, scenario := range []struct {
		name, payload string
		want          bool
	}{
		{"paired", body, true},
		{"error", strings.Replace(body, `"result":"PF_TOOL_OK"`, `"result":"failed"`, 1), false},
		{"wrong_name", strings.Replace(body, `"name":"Bash"`, `"name":"wrong"`, 1), false},
		{"missing_call", strings.Replace(body, `"functionCall"`, `"unused"`, 1), false},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			present, valid := checkToolOutput(path, model, []byte(scenario.payload))
			if !present || valid != scenario.want {
				test.Fatalf("tool result present=%v valid=%v want=%v", present, valid, scenario.want)
			}
		})
	}
}

func TestGeminiCodexShellToolPairing(test *testing.T) {
	const model = "pf-gemini-codex-tool"
	const path = "/v1beta/models/" + model + ":streamGenerateContent"
	args := toolArguments("exec_command")
	body := fmt.Sprintf(`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"exec_command","args":%s}}]},{"role":"user","parts":[{"functionResponse":{"name":"exec_command","response":{"result":"PF_TOOL_OK"}}}]}]}`, args)
	present, valid := checkToolOutput(path, model, []byte(body))
	if !present || !valid {
		test.Fatalf("valid Codex exec_command Gemini result rejected: present=%v valid=%v", present, valid)
	}
	wrongKey := strings.Replace(body, `"cmd":`, `"command":`, 1)
	present, valid = checkToolOutput(path, model, []byte(wrongKey))
	if !present || valid {
		test.Fatalf("wrong Codex exec_command argument accepted: present=%v valid=%v", present, valid)
	}
}

func TestGeminiImageRoundtrip(test *testing.T) {
	directory := test.TempDir()
	if err := writeImageToolFixture(directory); err != nil {
		test.Fatal(err)
	}
	imageBytes, err := os.ReadFile(filepath.Join(directory, "pf-tool.png"))
	if err != nil {
		test.Fatal(err)
	}
	const model = "pf-gemini-codex-image-tool"
	const path = "/v1beta/models/" + model + ":streamGenerateContent"
	const template = `{"contents":[{"role":"model","parts":[{"functionCall":{"id":"call_1","name":"view_image","args":{"path":"pf-tool.png"}}}]},{"role":"user","parts":[{"functionResponse":{"id":"call_1","name":"view_image","response":{"result":""}}},{"inline_data":{"mime_type":"image/png","data":"%s"}}]}]}`
	body := fmt.Sprintf(template, base64.StdEncoding.EncodeToString(imageBytes))
	for _, scenario := range []struct {
		name, payload string
		want          bool
	}{
		{"image", body, true},
		{"lost_image", strings.Replace(body, `"inline_data"`, `"unused"`, 1), false},
		{"wrong_id", strings.Replace(body, "call_1", "different", 1), false},
		{"bad_image", fmt.Sprintf(template, "d3Jvbmc="), false},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			present, valid := checkToolOutput(path, model, []byte(scenario.payload))
			if !present || valid != scenario.want {
				test.Fatalf("image present=%v valid=%v want=%v", present, valid, scenario.want)
			}
		})
	}
}
