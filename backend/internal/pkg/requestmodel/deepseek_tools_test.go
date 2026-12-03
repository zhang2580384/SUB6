package requestmodel

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestDeepSeekToolImplicitModels(t *testing.T) {
	for _, tool := range []string{"search", "fetch", "tts", "asr", "ocr"} {
		path := "/v1/tools/" + tool
		require.Equal(t, "deepseek-"+tool, FromBodyForRoute(path, "application/json", []byte(`{}`)))
		require.Equal(t, []string{"deepseek-" + tool, "other"}, FromBodyCandidates(path, "application/json", []byte(`{"model":"other"}`)))
	}
	require.Empty(t, DeepSeekToolModel("/v1/tools/search/other"))
	require.Empty(t, DeepSeekToolModel("/v1/chat/completions"))
}
