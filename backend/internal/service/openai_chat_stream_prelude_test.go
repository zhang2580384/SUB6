//go:build unit

package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Decode exactly one JSON value per dispatched SSE event. A trailing newline
// ends a line; an empty line is needed to dispatch even the [DONE] sentinel.
func strictChatPreludeEvents(wire string) ([]string, error) {
	var events, data []string
	scanner := bufio.NewScanner(strings.NewReader(wire))
	for scanner.Scan() {
		line := scanner.Text()
		if value, ok := strings.CutPrefix(line, "data:"); ok {
			data = append(data, strings.TrimPrefix(value, " "))
		} else if line == "" && len(data) > 0 {
			payload := strings.Join(data, "\n")
			if payload != "[DONE]" {
				var document json.RawMessage
				if err := json.Unmarshal([]byte(payload), &document); err != nil {
					return nil, fmt.Errorf("event %d: %w", len(events)+1, err)
				}
			}
			events = append(events, payload)
			data = nil
		}
	}
	if len(data) != 0 {
		return nil, errors.New("undispatched SSE data at EOF")
	}
	return events, scanner.Err()
}

func TestRawChatDeepSeekStreamPrelude(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		padding   = `data: {"id":"fixture-padding","object":"chat.completion.chunk","created":42,"choices":[{"index":0,"delta":{},"logprobs":null,"finish_reason":null}],"usage":null}`
		role      = `data: {"id":"fixture-stream","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`
		reasoning = `data: {"id":"fixture-stream","choices":[{"index":0,"delta":{"reasoning_content":"thinking"}}]}`
		text      = `data: {"id":"fixture-stream","choices":[{"index":0,"delta":{"content":"ok"}}]}`
		tool      = `data: {"id":"fixture-stream","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-fixture","type":"function","function":{"name":"show","arguments":"{}"}}]}}]}`
		finish    = `data: {"id":"fixture-stream","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`
		usage     = `data: {"id":"fixture-stream","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13}}`
		done      = "data: [DONE]\n\n"
		prefix    = ": opening\n\n"
	)
	tail := strings.Join([]string{role, reasoning, text, tool, finish, usage}, "\n\n") + "\n\n" + done
	canonical := prefix + tail
	malformed := prefix + padding + "\n" + tail
	delimited := prefix + strings.Replace(padding, "fixture-padding", "fixture-stream", 1) + "\n\n" + tail
	_, err := strictChatPreludeEvents(malformed)
	require.ErrorContains(t, err, "event 1")
	require.ErrorContains(t, err, "after top-level value")
	_, err = strictChatPreludeEvents(strings.TrimSuffix(canonical, "\n"))
	require.ErrorContains(t, err, "undispatched")

	for _, tc := range []struct {
		name, model, wire, want string
		setting                 any
		valid                   bool
	}{
		{"flash", "deepseek-v4.1-flash", malformed, canonical, true, true},
		{"pro CRLF", "deepseek-v4-pro", strings.ReplaceAll(malformed, "\n", "\r\n"), canonical, true, true},
		{"same chunk ID", "deepseek-flash", strings.Replace(malformed, "fixture-padding", "fixture-stream", 1), canonical, true, true},
		{"normal stream", "deepseek-v4-pro", canonical, canonical, true, true},
		{"properly delimited empty delta", "deepseek-v4-pro", delimited, delimited, true, true},
		{"valid multiline JSON", "deepseek-v4-pro", prefix + strings.Replace(tail, `,"choices"`, ",\ndata: \"choices\"", 1), prefix + strings.Replace(tail, `,"choices"`, ",\ndata: \"choices\"", 1), true, true},
		{"other upstream account", "deepseek-v4-pro", malformed, malformed, nil, false},
		{"disabled", "deepseek-v4-pro", malformed, malformed, false, false},
		{"string flag", "deepseek-v4-pro", malformed, malformed, "true", false},
		{"other model", "gpt-5.4", malformed, malformed, true, false},
		{"other DeepSeek family", "deepseek-reasoner", malformed, malformed, true, false},
		{"later event", "deepseek-v4-pro", text + "\n\n" + malformed, text + "\n\n" + malformed, true, false},
	} {
		for _, platform := range []string{PlatformDeepseek, PlatformOpenAI} {
			t.Run(tc.name+"/"+platform, func(t *testing.T) {
				account := rawChatCompletionsTestAccount()
				account.Platform = platform
				account.Credentials["api_protocol"] = APIProtocolChatCompletions
				account.Extra = map[string]any{openai_compat.ExtraKeyResponsesSupported: false}
				if tc.setting != nil {
					account.Extra[deepSeekChatPreludeRepairKey] = tc.setting
				}
				account.Credentials["model_mapping"] = map[string]any{"fixture-chat": tc.model}
				up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(iotest.OneByteReader(strings.NewReader(tc.wire)))}}
				svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: up}
				const body = `{"model":"fixture-chat","messages":[{"role":"user","content":"hello"}],"stream":true}`
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
				res, err := svc.ForwardAsChatCompletions(context.Background(), c, account, []byte(body), "", "")
				require.NoError(t, err)
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, tc.model, res.UpstreamModel)
				require.Equal(t, tc.want, rec.Body.String())
				require.Equal(t, 9, res.Usage.InputTokens)
				require.Equal(t, 4, res.Usage.OutputTokens)
				events, err := strictChatPreludeEvents(rec.Body.String())
				if !tc.valid {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				if tc.want == canonical {
					require.Len(t, events, 7)
					require.Equal(t, "assistant", gjson.Get(events[0], "choices.0.delta.role").String())
					require.Equal(t, "[DONE]", events[len(events)-1])
					for _, event := range events[:len(events)-1] {
						require.Equal(t, "fixture-stream", gjson.Get(event, "id").String())
					}
				}
			})
		}
	}
}

func TestRawChatDeepSeekStreamPreludeUserScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		owner     int64 = 1042
		padding         = `data: {"id":"fixture-padding","choices":[{"delta":{}}]}`
		role            = `data: {"id":"fixture-stream","choices":[{"delta":{"role":"assistant","content":""}}]}`
		text            = `data: {"id":"fixture-stream","choices":[{"delta":{"content":"ok"}}]}`
		finish          = `data: {"id":"fixture-stream","choices":[{"delta":{},"finish_reason":"stop"}]}`
		canonical       = role + "\n\n" + text + "\n\n" + finish + "\n\ndata: [DONE]\n\n"
		malformed       = padding + "\n" + canonical
	)
	for _, tc := range []struct {
		name, model string
		authUserID  int64
		selector    any
		accountWide bool
		input, want string
	}{
		{"owner Flash", "deepseek-flash", owner, float64(owner), false, malformed, canonical},
		{"owner Pro", "deepseek-v4-pro", owner, "1042", false, malformed, canonical},
		{"other customer same account", "deepseek-flash", owner + 1, float64(owner), false, malformed, malformed},
		{"owner valid first event", "deepseek-flash", owner, float64(owner), false, canonical, canonical},
		{"other customer valid first event", "deepseek-flash", owner + 1, float64(owner), false, canonical, canonical},
		{"scope overrides account switch", "deepseek-v4-pro", owner + 1, float64(owner), true, malformed, malformed},
		{"request without authenticated owner", "deepseek-flash", 0, float64(owner), true, malformed, malformed},
		{"invalid scope keeps shared account closed", "deepseek-flash", owner, nil, true, malformed, malformed},
		{"fractional ID", "deepseek-flash", owner, float64(owner) + 0.25, true, malformed, malformed},
		{"rounded JSON number", "deepseek-flash", 1<<53 + 1, float64(1 << 53), true, malformed, malformed},
		{"exact large decimal ID", "deepseek-flash", 1<<53 + 1, "9007199254740993", false, malformed, canonical},
		{"different model for owner", "fixture-other", owner, float64(owner), false, malformed, malformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := rawChatCompletionsTestAccount()
			account.Platform = PlatformDeepseek
			account.Credentials["api_protocol"] = APIProtocolChatCompletions
			account.Extra = map[string]any{
				openai_compat.ExtraKeyResponsesSupported: false,
				deepSeekChatPreludeRepairKey:             tc.accountWide,
				deepSeekChatPreludeRepairUserIDKey:       tc.selector,
			}
			up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(tc.input))}}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: up}
			body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hello"}],"stream":true,"user":"1042"}`, tc.model)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
			c.Request.Header.Set("X-User-ID", "1042")
			if tc.authUserID > 0 {
				ctx := context.WithValue(c.Request.Context(), ctxkey.UserID, tc.authUserID)
				c.Request = c.Request.WithContext(ctx)
			}
			_, err := svc.ForwardAsChatCompletions(c.Request.Context(), c, account, []byte(body), "", "")
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, tc.want, rec.Body.String())
			events, err := strictChatPreludeEvents(rec.Body.String())
			if tc.want == malformed {
				require.ErrorContains(t, err, "event 1")
				return
			}
			require.NoError(t, err)
			require.Len(t, events, 4)
			require.Equal(t, "assistant", gjson.Get(events[0], "choices.0.delta.role").String())
			require.Equal(t, "[DONE]", events[3])
			for _, e := range events[:3] {
				require.Equal(t, "fixture-stream", gjson.Get(e, "id").String())
			}
		})
	}
}

func TestDeepSeekChatPreludePreservesAmbiguousInput(t *testing.T) {
	const (
		empty = `data: {"choices":[{"delta":{}}]}`
		role  = `data: {"choices":[{"delta":{"role":"assistant"}}]}`
	)
	account := &Account{Platform: PlatformDeepseek, Type: AccountTypeAPIKey, Extra: map[string]any{deepSeekChatPreludeRepairKey: true}}
	for _, tc := range []struct{ name, first, next string }{
		{"finish reason", `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`, role},
		{"usage", `data: {"choices":[{"delta":{}}],"usage":{"completion_tokens":1}}`, role},
		{"logprobs", `data: {"choices":[{"delta":{},"logprobs":{"content":[]}}]}`, role},
		{"metadata extension", `data: {"choices":[{"delta":{}}],"vendor_metadata":{"x":42}}`, role},
		{"reasoning", `data: {"choices":[{"delta":{"reasoning_content":"a"}}]}`, role},
		{"multiple choices", `data: {"choices":[{"delta":{}},{"delta":{}}]}`, role},
		{"error", `data: {"choices":[{"delta":{}}],"error":{"message":"failure"}}`, role},
		{"different choice index", empty, `data: {"choices":[{"index":1,"delta":{"role":"assistant"}}]}`},
		{"different event type", empty, `data: {"object":"different","choices":[{"delta":{"role":"assistant"}}]}`},
		{"invalid next JSON", empty, role + " trailing"},
		{"unrelated next chunk", empty, `data: {"choices":[{"delta":{"content":"hello"}}]}`},
		{"DONE", empty, "data: [DONE]"},
		{"intervening comment", empty, ": keepalive\n" + role},
		{"third data line in event", empty, role + "\n" + role},
		{"explicit error event", "event: error\n" + empty, role},
		{"EOF during lookahead", empty, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := tc.first + "\n"
			if tc.next != "" {
				wire += tc.next + "\n\n"
			}
			scanner := bufio.NewScanner(strings.NewReader(wire))
			lines := rawChatStreamLines(scanner, account, "deepseek-v4-pro", nil)
			var out strings.Builder
			for lines.Scan() {
				out.WriteString(lines.Text() + "\n")
			}
			require.NoError(t, scanner.Err())
			require.Equal(t, wire, out.String())
		})
	}
	t.Run("EOF after role without event delimiter", func(t *testing.T) {
		scanner := bufio.NewScanner(strings.NewReader(empty + "\n" + role + "\n"))
		lines := rawChatStreamLines(scanner, account, "deepseek-v4-pro", nil)
		for _, want := range []string{empty, role} {
			require.True(t, lines.Scan())
			require.Equal(t, want, lines.Text())
		}
		require.False(t, lines.Scan())
		require.NoError(t, scanner.Err())
	})
	t.Run("read failure during lookahead", func(t *testing.T) {
		scanner := bufio.NewScanner(io.MultiReader(strings.NewReader(empty+"\n"), iotest.ErrReader(io.ErrUnexpectedEOF)))
		lines := rawChatStreamLines(scanner, account, "deepseek-v4-flash", nil)
		require.True(t, lines.Scan())
		require.Equal(t, empty, lines.Text())
		require.False(t, lines.Scan())
		require.ErrorIs(t, scanner.Err(), io.ErrUnexpectedEOF)
	})
}

func TestDeepSeekChatPreludeNonStreaming(t *testing.T) {
	gin.SetMode(gin.TestMode)
	account := rawChatCompletionsTestAccount()
	account.Extra = map[string]any{openai_compat.ExtraKeyResponsesSupported: false, deepSeekChatPreludeRepairKey: true}
	const request = `{"model":"deepseek-v4-pro","messages":[{"role":"user","content":"hello"}],"stream":false}`
	const response = `{"id":"fixture-stream","object":"chat.completion","model":"deepseek-v4-pro","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":4,"total_tokens":13}}`
	up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(response))}}
	svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: up}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(request))
	res, err := svc.ForwardAsChatCompletions(context.Background(), c, account, []byte(request), "", "")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, response, rec.Body.String())
	require.Equal(t, 9, res.Usage.InputTokens)
	require.Equal(t, 4, res.Usage.OutputTokens)
}
