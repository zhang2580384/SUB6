package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func toolMultipart(t *testing.T, tool string) ([]byte, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	f, err := w.CreateFormFile("file", "fixture.bin")
	require.NoError(t, err)
	_, err = f.Write([]byte("synthetic fixture"))
	require.NoError(t, err)
	if tool == "ocr" {
		require.NoError(t, w.WriteField("purpose", "text_recognition"))
	}
	require.NoError(t, w.Close())
	return b.Bytes(), w.FormDataContentType()
}

func TestDeepSeekToolValidation(t *testing.T) {
	for _, tc := range []struct {
		tool, body string
		units      int
		bad        bool
	}{
		{"search", `{"query":"hello"}`, 1, false},
		{"search", `{"query":" "}`, 0, true},
		{"search", `{"query":"hello","count":1.5}`, 0, true},
		{"search", `{"query":"hello","model":"deepseek-ocr"}`, 0, true},
		{"search", `{"query":"hello","MODEL":"deepseek-ocr"}`, 0, true},
		{"tts", `{"text":"x","text":"a much longer second text"}`, 0, true},
		{"fetch", `{"url":"https://example.com/article"}`, 1, false},
		{"fetch", `{"url":"file:///etc/passwd"}`, 0, true},
		{"fetch", `{"url":"https://name:pass@example.com"}`, 0, true},
		{"tts", `{"text":"中文Hi😀","format":"pcm"}`, 7, false},
		{"tts", `{"text":"hello","format":"mp3"}`, 0, true},
		{"tts", `{"text":""}`, 0, true},
	} {
		t.Run(tc.tool+tc.body, func(t *testing.T) {
			u, err := ValidateDeepSeekToolRequest("/v1/tools/"+tc.tool, "application/json", []byte(tc.body))
			if tc.bad {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.units, u)
			}
		})
	}
	for _, tool := range []string{"asr", "ocr"} {
		body, ct := toolMultipart(t, tool)
		u, err := ValidateDeepSeekToolRequest("/v1/tools/"+tool, ct, body)
		require.NoError(t, err)
		if tool == "asr" {
			require.Equal(t, 120, u)
		} else {
			require.Equal(t, 1000, u)
		}
	}
}

type nativeToolUpstream struct {
	HTTPUpstream
	call func(*http.Request, string, int64, int) (*http.Response, error)
}

func (u nativeToolUpstream) Do(r *http.Request, p string, id int64, n int) (*http.Response, error) {
	return u.call(r, p, id, n)
}

func TestDeepSeekToolForwardNativePayloads(t *testing.T) {
	gin.SetMode(gin.TestMode)
	wav := append([]byte("RIFF\x28\x00\x00\x00WAVE"), make([]byte, 36)...)
	for _, tc := range []struct {
		tool, request, response, ct string
		units                       float64
	}{
		{"search", `{"query":"test"}`, `{"results":[{"title":"fixture"}]}`, "application/json", 1},
		{"fetch", `{"url":"https://example.com"}`, `{"title":"fixture","content":"text"}`, "application/json", 1},
		{"tts", `{"text":"hi"}`, string(wav), "audio/wav", 2},
		{"asr", "", `{"text":"hello","duration_ms":1001}`, "application/json", 2},
		{"ocr", "", "\n\n" + `{"object":"ocr.result","page_count":1,"pages":[{"text":"hello"}],"usage":{"total_tokens":999999}}`, "application/json", 1},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			body, ct := []byte(tc.request), "application/json"
			if tc.request == "" {
				body, ct = toolMultipart(t, tc.tool)
			}
			path := "/v1/tools/" + tc.tool
			account := &Account{ID: 1, Platform: PlatformDeepseek, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://provider.example/v1", "api_key": "fixture-token"}}
			calls := 0
			svc := &OpenAIGatewayService{httpUpstream: nativeToolUpstream{call: func(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
				calls++
				require.Equal(t, "https://provider.example"+path, req.URL.String())
				require.Equal(t, "Bearer fixture-token", req.Header.Get("Authorization"))
				require.Equal(t, ct, req.Header.Get("Content-Type"))
				require.True(t, HTTPUpstreamRedirectsDisabled(req.Context()))
				data, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				require.Equal(t, body, data)
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {tc.ct}}, Body: io.NopCloser(strings.NewReader(tc.response))}, nil
			}}}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest("POST", path, bytes.NewReader(body))
			result, err := svc.ForwardDeepSeekTool(context.Background(), c, account, path, body, ct)
			require.NoError(t, err)
			require.Equal(t, 1, calls)
			require.Equal(t, 200, rec.Code)
			require.Equal(t, tc.response, rec.Body.String())
			if tc.tool == "tts" {
				require.Equal(t, "complete", rec.Result().Trailer.Get("X-Sub6-Audio-Status"))
			}
			require.Equal(t, tc.units, result.DeepSeekToolUsage.Units)
			require.Zero(t, result.Usage.InputTokens)
			require.Equal(t, path, result.UpstreamEndpoint)
			ctx := context.WithValue(context.Background(), ctxkey.ClientRequestID, "repeated-client-id")
			require.Equal(t, result.RequestID, resolveUsageBillingRequestID(ctx, result.RequestID))
		})
	}
}

func TestDeepSeekToolResponseAccounting(t *testing.T) {
	for _, tc := range []struct {
		model, body string
		units       float64
		bad         bool
	}{
		{"search", `{"results":[]}`, 0, false},
		{"fetch", `{"content":"  "}`, 0, false},
		{"ocr", "\n" + `{"error":{"message":"failed"}}`, 0, false},
		{"asr", `{"text":"x","duration_ms":1}`, 1, false},
		{"asr", `{"text":"x","duration_ms":120001}`, 0, true},
		{"ocr", `{"object":"ocr.result","page_count":2,"pages":[]}`, 0, true},
		{"search", "<html>not an API</html>", 0, true},
	} {
		u, err := deepSeekToolResponseUnits("deepseek-"+tc.model, []byte(tc.body))
		if tc.bad {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
			require.Equal(t, tc.units, u)
		}
	}
}

func TestDeepSeekToolBillingAndReservation(t *testing.T) {
	s := &OpenAIGatewayService{}
	for _, tc := range []struct {
		model string
		units int
		price float64
	}{
		{"deepseek-search", 1, 0.00075}, {"deepseek-fetch", 1, 0.00075}, {"deepseek-tts", 10000, 0.225}, {"deepseek-asr", 120, 0.058 / 30}, {"deepseek-ocr", 3, 0.000675},
	} {
		result := &OpenAIForwardResult{Model: tc.model, DeepSeekToolUsage: &DeepSeekToolUsage{Units: float64(tc.units)}}
		cost, err := s.calculateOpenAIRecordUsageCost(context.Background(), result, nil, []string{tc.model}, 9, 9, 9, 2, UsageTokens{InputTokens: 999999}, "", nil, false, time.Time{})
		require.NoError(t, err)
		require.InDelta(t, tc.price, cost.TotalCost, 1e-12)
		require.InDelta(t, tc.price*2, cost.ActualCost, 1e-12)
		reserved := (inflightEstimateDeps{}).estimateOne(context.Background(), nil, tc.model, InflightEstimateRequest{Model: tc.model, Units: tc.units, Kind: InflightEstimateDeepSeekTool}, 2, 2)
		require.InDelta(t, cost.ActualCost, reserved, 1e-12)
	}
	resolved := &ResolvedPricing{Source: PricingSourceGroup, Mode: BillingModePerRequest, DefaultPerRequestPrice: 0.02}
	require.InDelta(t, 0.04, deepSeekToolCost("deepseek-tts", 10000, 2, resolved).ActualCost, 1e-12)
	require.Zero(t, deepSeekToolCost("deepseek-search", 0, 2, resolved).ActualCost)
	resolved.DefaultPerRequestPrice = 0
	require.Zero(t, deepSeekToolCost("deepseek-search", 1, 2, resolved).ActualCost)
	price := 0.03
	resolved.RequestTiers = []PricingInterval{{MinTokens: 0, PerRequestPrice: &price}}
	require.InDelta(t, 0.06, deepSeekToolCost("deepseek-tts", 10000, 2, resolved).ActualCost, 1e-12)
}

type failingToolAudio struct{ sent bool }

func (r *failingToolAudio) Read(b []byte) (int, error) {
	if r.sent {
		return 0, errors.New("connection reset")
	}
	r.sent = true
	return copy(b, append([]byte("RIFF\x28\x00\x00\x00WAVE"), make([]byte, 36)...)), nil
}
func TestDeepSeekToolAudioFailure(t *testing.T) {
	for _, body := range []io.Reader{strings.NewReader("not audio"), &failingToolAudio{}} {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		err := (&OpenAIGatewayService{}).streamDeepSeekToolAudio(c, &http.Response{Header: http.Header{"Content-Type": {"audio/wav"}}, Body: io.NopCloser(body)}, "")
		require.Error(t, err)
		if rec.Flushed {
			require.Equal(t, "incomplete", rec.Result().Trailer.Get("X-Sub6-Audio-Status"))
		}
	}
}

func TestDeepSeekToolNeverReplaysProviderErrors(t *testing.T) {
	for _, status := range []int{200, 302, 400, 401, 403, 429, 500, 503} {
		calls := 0
		service := &OpenAIGatewayService{httpUpstream: nativeToolUpstream{call: func(*http.Request, string, int64, int) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"private provider detail"}}`))}, nil
		}}}
		account := &Account{ID: 1, Platform: PlatformDeepseek, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-token", "base_url": "https://provider.example"}}
		body, ct := toolMultipart(t, "ocr")
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/v1/tools/ocr", bytes.NewReader(body))
		result, err := service.ForwardDeepSeekTool(context.Background(), c, account, "/v1/tools/ocr", body, ct)
		require.NoError(t, err)
		require.Nil(t, result)
		require.Equal(t, 1, calls)
		require.NotContains(t, rec.Body.String(), "private provider detail")
	}
}

func TestDeepSeekToolCapabilityBoundary(t *testing.T) {
	a := &Account{Platform: PlatformDeepseek, Type: AccountTypeAPIKey, Credentials: map[string]any{}}
	require.True(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityDeepSeekTools))
	require.True(t, a.IsModelSupported("deepseek-search"))
	require.False(t, accountSupportsOpenAICapabilitiesForRequest(context.Background(), a, "deepseek-search", OpenAIEndpointCapabilityChatCompletions, ""))
	a.Credentials["model_mapping"] = map[string]any{"deepseek-tts": "deepseek-tts"}
	require.False(t, a.IsModelSupported("deepseek-search"))
	a.Platform = PlatformOpenAI
	require.False(t, a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityDeepSeekTools))
}
