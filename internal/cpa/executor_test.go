package cpa

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wenbaolu6666-design/cpa-plugin-qwenwork/internal/pluginabi"
	"github.com/wenbaolu6666-design/cpa-plugin-qwenwork/internal/pluginapi"
)

func TestExecuteNormalizesResponseModel(t *testing.T) {
	requestModels := make(chan string, 1)
	server := newQwenWorkExecutorTestServer(t, false, requestModels)
	defer server.Close()

	plugin := NewPlugin(nil)
	defer plugin.cancel()
	storage := []byte(fmt.Sprintf(`{"token":%q,"origin":%q}`, "execute-"+t.Name(), server.URL))
	raw := marshalQwenWorkTest(t, pluginapi.ExecutorRequest{
		Model:        "qwenwork/flash",
		AuthProvider: ProviderID,
		Payload:      []byte(`{"model":"qwenwork/flash","messages":[{"role":"user","content":"test"}]}`),
		StorageJSON:  storage,
	})
	result, err := plugin.handleExecute(raw)
	if err != nil {
		t.Fatalf("handleExecute: %v", err)
	}
	response, ok := result.(pluginapi.ExecutorResponse)
	if !ok {
		t.Fatalf("expected ExecutorResponse, got %T", result)
	}
	var payload struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(response.Payload, &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload.Model != "flash" {
		t.Fatalf("response model = %q, want flash", payload.Model)
	}
	if len(payload.Choices) != 1 || payload.Choices[0].Message.Content != "OK" {
		t.Fatalf("response content changed: %s", response.Payload)
	}
	if got := <-requestModels; got != "flash" {
		t.Fatalf("upstream request model = %q, want flash", got)
	}
}

func TestExecuteStreamNormalizesResponseModel(t *testing.T) {
	requestModels := make(chan string, 1)
	server := newQwenWorkExecutorTestServer(t, true, requestModels)
	defer server.Close()

	type callback struct {
		method  string
		payload []byte
		err     string
	}
	callbacks := make(chan callback, 16)
	plugin := NewPlugin(func(method string, data []byte) ([]byte, error) {
		var value struct {
			Payload []byte `json:"payload"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, err
		}
		callbacks <- callback{method: method, payload: value.Payload, err: value.Error}
		return []byte(`{"ok":true}`), nil
	})
	defer plugin.cancel()
	storage := []byte(fmt.Sprintf(`{"token":%q,"origin":%q}`, "stream-"+t.Name(), server.URL))
	raw := marshalQwenWorkTest(t, rpcExecutorRequest{
		ExecutorRequest: pluginapi.ExecutorRequest{
			Model:        "qwenwork/flash",
			AuthProvider: ProviderID,
			Payload:      []byte(`{"model":"qwenwork/flash","messages":[{"role":"user","content":"test"}]}`),
			StorageJSON:  storage,
		},
		StreamID: "stream-1",
	})
	if _, err := plugin.handleExecuteStream(raw); err != nil {
		t.Fatalf("handleExecuteStream: %v", err)
	}

	var stream bytes.Buffer
	closed := false
	timeout := time.After(3 * time.Second)
	for !closed {
		select {
		case item := <-callbacks:
			switch item.method {
			case pluginabi.MethodHostStreamEmit:
				stream.Write(item.payload)
			case pluginabi.MethodHostStreamClose:
				if item.err != "" {
					t.Fatalf("stream closed with error: %s", item.err)
				}
				closed = true
			}
		case <-timeout:
			t.Fatal("timed out waiting for stream close")
		}
	}
	got := stream.String()
	if strings.Contains(got, `"model":"qwenwork/`) || !strings.Contains(got, `"model":"flash"`) {
		t.Fatalf("stream response model was not normalized: %q", got)
	}
	if !strings.Contains(got, "data: [DONE]") {
		t.Fatalf("stream terminal event was not preserved: %q", got)
	}
	if gotModel := <-requestModels; gotModel != "flash" {
		t.Fatalf("upstream request model = %q, want flash", gotModel)
	}
}

func newQwenWorkExecutorTestServer(t *testing.T, stream bool, requestModels chan<- string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/desktop-sessions":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "session-token",
				"base_url":      "http://" + r.Host,
				"expires_at_ms": time.Now().Add(time.Hour).UnixMilli(),
			})
		case "/v1/chat/completions":
			var body struct {
				Model string `json:"model"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode upstream request: %v", err)
			}
			requestModels <- body.Model
			if stream {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"model\":\"qwenwork/flash\",\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\r\n\r\n")
				fmt.Fprint(w, "data: {\"model\":\"qwenwork/flash\",\"choices\":[],\"usage\":{\"prompt_tokens\":10}}\n\n")
				fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"chatcmpl-test","object":"chat.completion","model":"qwenwork/flash","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func marshalQwenWorkTest(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
