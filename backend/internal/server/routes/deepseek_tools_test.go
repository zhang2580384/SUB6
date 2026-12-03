package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDeepSeekToolRoutes(t *testing.T) {
	router := newGatewayRoutesTestRouter(service.PlatformDeepseek)
	paths := map[string]bool{}
	for _, route := range router.Routes() {
		if route.Method == http.MethodPost {
			paths[route.Path] = true
		}
	}
	for _, tool := range []string{"search", "fetch", "tts", "asr", "ocr"} {
		require.True(t, paths["/v1/tools/"+tool])
	}
	request := httptest.NewRequest("POST", "/v1/tools/search", strings.NewReader(strings.Repeat("x", (64<<10)+1)))
	request.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, request)
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
}

func TestDeepSeekToolRejectsOtherPlatforms(t *testing.T) {
	router := newGatewayRoutesTestRouter(service.PlatformOpenAI)
	req := httptest.NewRequest("POST", "/v1/tools/search", strings.NewReader(`{"query":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}
