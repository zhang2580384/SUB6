package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type nativeToolsUpstream struct {
	service.HTTPUpstream
	successAccount int64
	calls          []int64
}

const nativeToolsSuccess = `{"results":[{"title":"test"}]}`

func TestDeepSeekToolPromptAuditInputs(t *testing.T) {
	for _, tc := range []struct{ model, body, want string }{
		{"deepseek-search", `{"query":"search terms","ori_question":"original question"}`, "search terms\noriginal question"},
		{"deepseek-tts", `{"text":"read this aloud"}`, "read this aloud"},
	} {
		snapshot, err := securityaudit.ExtractPromptSnapshot(securityaudit.Request{Protocol: service.ContentModerationProtocolOpenAIChat, Body: deepSeekToolAuditBody(tc.model, []byte(tc.body))})
		require.NoError(t, err)
		require.Equal(t, tc.want, snapshot.ScanText)
	}
	for _, model := range []string{"deepseek-fetch", "deepseek-asr", "deepseek-ocr"} {
		body := deepSeekToolAuditBody(model, []byte("PRIVATE_BINARY_PAYLOAD"))
		require.NotContains(t, string(body), "PRIVATE_BINARY_PAYLOAD")
		_, err := securityaudit.ExtractPromptSnapshot(securityaudit.Request{Protocol: service.ContentModerationProtocolOpenAIChat, Body: body})
		require.ErrorIs(t, err, securityaudit.ErrNoPromptText)
	}
}

func (u *nativeToolsUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.calls = append(u.calls, accountID)
	status, contentType, body := http.StatusNotFound, "application/json", `{"error":{"type":"upstream_error","message":"Native DeepSeek tool endpoint is unavailable"}}`
	if accountID == u.successAccount {
		status, contentType, body = http.StatusOK, "application/json", nativeToolsSuccess
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

func TestDeepSeekToolHandlerPipeline(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name           string
		accountCount   int
		successAccount int64
		maxSwitches    int
		wantCalls      []int64
		wantStatus     int
		wantBody       string
	}{
		{"success", 1, 1, 2, []int64{1}, http.StatusOK, nativeToolsSuccess},
		{"unsupported then success", 2, 2, 2, []int64{1, 2}, http.StatusOK, nativeToolsSuccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &openAIWSFailoverHandlerAccountRepoStub{}
			for i := 1; i <= tc.accountCount; i++ {
				account := newPinnedCodexAccount(int64(i), service.StatusActive, true, false)
				account.Concurrency = 0
				account.Platform = service.PlatformDeepseek
				account.Credentials = map[string]any{"base_url": "https://provider.example/v1", "api_key": "fixture-token", "model_mapping": map[string]any{"deepseek-search": "deepseek-search"}}
				account.Credentials["pool_mode"] = true
				account.Credentials["pool_mode_retry_status_codes"] = []any{400}
				repo.accounts = append(repo.accounts, account)
			}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			upstream := &nativeToolsUpstream{successAccount: tc.successAccount}
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			gateway := service.NewOpenAIGatewayService(repo, nil, usage, nil, nil, nil, nil, nil, cfg,
				nil, nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, upstream,
				&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			h.maxAccountSwitches = tc.maxSwitches
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/tools/search", strings.NewReader(`{"query":"hello"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			group := &service.Group{ID: 42, Platform: service.PlatformDeepseek, RateMultiplier: 1}
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1, GroupID: &group.ID, Group: group, User: &service.User{ID: 2}})
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 2})

			h.DeepSeekTool(c)

			require.Equal(t, tc.wantCalls, upstream.calls)
			require.Equal(t, tc.wantStatus, rec.Code)
			require.Equal(t, tc.wantBody, rec.Body.String())
			require.Empty(t, repo.rateLimitedIDs)
			if tc.wantStatus == http.StatusOK {
				require.Len(t, usage.created, 1)
				row := <-usage.created
				require.Equal(t, tc.successAccount, row.AccountID)
				require.InDelta(t, 0.00075, row.ActualCost, 1e-12)
				require.Equal(t, "deepseek-search", row.Model)
				require.Equal(t, "/v1/tools/search", *row.UpstreamEndpoint)
				require.True(t, strings.HasPrefix(row.RequestID, "deepseek_tool:"))
				require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
			} else {
				require.Empty(t, usage.created)
				require.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
			}
		})
	}
}
