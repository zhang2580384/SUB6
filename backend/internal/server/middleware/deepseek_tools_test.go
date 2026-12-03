package middleware

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDeepSeekToolAllowlistUsesImplicitModel(t *testing.T) {
	for _, tool := range []string{"search", "fetch", "tts", "asr", "ocr"} {
		for _, allowed := range []bool{true, false} {
			key := allowlistAPIKey(true, "other")
			key.Group.Platform = service.PlatformDeepseek
			if allowed {
				key.Group.ModelAllowlist.Models = []string{"deepseek-" + tool}
			}
			router := gin.New()
			router.Use(func(c *gin.Context) { c.Set(string(ContextKeyAPIKey), key); c.Next() }, GroupModelAllowlist())
			path := "/v1/tools/" + tool
			called := false
			router.POST(path, func(c *gin.Context) { called = true; c.Status(http.StatusOK) })
			body, ct := []byte(`{}`), "application/json"
			if tool == "asr" || tool == "ocr" {
				var b bytes.Buffer
				w := multipart.NewWriter(&b)
				f, err := w.CreateFormFile("file", "fixture.wav")
				require.NoError(t, err)
				_, err = f.Write([]byte("fixture"))
				require.NoError(t, err)
				require.NoError(t, w.Close())
				body, ct = b.Bytes(), w.FormDataContentType()
			}
			req := httptest.NewRequest("POST", path, bytes.NewReader(body))
			req.Header.Set("Content-Type", ct)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, allowed, called, "tool=%s allowed=%v status=%d", tool, allowed, rec.Code)
		}
	}
}
