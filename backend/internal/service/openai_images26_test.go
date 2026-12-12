package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGPTImage26UnifiedGenerationsWithImageInputs(t *testing.T) {
	for _, model := range []string{"gpt-image-2.6", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst", "gpt-image-2.6-flare-2026-11-06"} {
		for _, multipartInput := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/multipart=%t", model, multipartInput), func(t *testing.T) {
				body := []byte(fmt.Sprintf(`{"model":%q,"prompt":"combine and edit","complexity":"high","quality":"high","size":"1024x1024","images":[{"image_url":"data:image/png;base64,aW1nMQ=="},{"url":"https://example.com/ref2.png"}],"mask":{"image_url":"data:image/png;base64,bWFzaw=="},"markup":{"image_url":"data:image/png;base64,bWFya3Vw"}}`, model))
				contentType := "application/json"
				if multipartInput {
					var buf bytes.Buffer
					writer := multipart.NewWriter(&buf)
					for key, value := range map[string]string{
						"model": model, "prompt": "combine and edit", "complexity": "high", "quality": "high", "size": "1024x1024",
					} {
						require.NoError(t, writer.WriteField(key, value))
					}
					for _, partSpec := range []struct{ field, content string }{
						{"image[]", "img1"},
						{"image[]", "img2"},
						{"mask", "mask"},
						{"markup", "markup"},
					} {
						header := textproto.MIMEHeader{}
						header.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename="in.png"`, partSpec.field))
						header.Set("Content-Type", "image/png")
						part, err := writer.CreatePart(header)
						require.NoError(t, err)
						_, err = part.Write([]byte(partSpec.content))
						require.NoError(t, err)
					}
					require.NoError(t, writer.Close())
					body, contentType = buf.Bytes(), writer.FormDataContentType()
				}

				c, _ := newOpenAIImagesTestContext(t, body)
				c.Request.Header.Set("Content-Type", contentType)
				upstream := &httpUpstreamRecorder{resp: openAIImagesJSONResponse()}
				svc := newOpenAIImagesTestService(upstream)

				parsed, err := svc.ParseOpenAIImagesRequest(c, body)
				require.NoError(t, err)
				require.Equal(t, OpenAIImagesCapabilityNative, parsed.RequiredCapability)
				require.Len(t, gjson.GetBytes(parsed.ModerationBody(), "images").Array(), 4)

				result, err := svc.ForwardImages(context.Background(), c, directImagesTestAccount(), body, parsed, "")
				require.NoError(t, err)
				require.Equal(t, "/backend-api/codex/images/generations", result.UpstreamEndpoint)
				require.Len(t, gjson.GetBytes(upstream.lastBody, "images").Array(), 2)
				require.NotEmpty(t, gjson.GetBytes(upstream.lastBody, "mask.image_url").String())
				require.NotEmpty(t, gjson.GetBytes(upstream.lastBody, "markup.image_url").String())
				require.Equal(t, "high", gjson.GetBytes(upstream.lastBody, "complexity").String())
			})
		}
	}

	for _, invalidBody := range []string{
		`{"model":"gpt-image-2.6-flare","prompt":"edit","images":[]}`,
		`{"model":"gpt-image-2.6-flare","prompt":"edit","images":"bad"}`,
		`{"model":"gpt-image-2.6-flare","prompt":"edit","images":[{"file_id":"file-1"}]}`,
		`{"model":"gpt-image-2.6-flare","prompt":"edit","images":[{"image_url":"data:image/png;base64,AA=="},{}]}`,
		`{"model":"gpt-image-2.6-flare","prompt":"edit","images":["data:image/png;base64,AA==",""]}`,
		`{"model":"gpt-image-2.6-flare","prompt":"edit","images":[{"image_url":"data:image/png;base64,AA=="}],"mask":{}}`,
		`{"model":"gpt-image-2.6-flare","prompt":"edit","images":[{"image_url":"data:image/png;base64,AA=="}],"mask":""}`,
		`{"model":"gpt-image-2.6-flare","prompt":"edit","mask":{"image_url":"data:image/png;base64,AA=="}}`,
		`{"model":"gpt-image-2.6-flare","prompt":"edit","markup":{"image_url":"data:image/png;base64,AA=="}}`,
	} {
		t.Run(invalidBody, func(t *testing.T) {
			c, _ := newOpenAIImagesTestContext(t, []byte(invalidBody))
			_, err := newOpenAIImagesTestService(nil).ParseOpenAIImagesRequest(c, []byte(invalidBody))
			require.Error(t, err)
		})
	}

	nullOptionalBody := []byte(`{"prompt":"draw a cat","images":null,"mask":null,"markup":null}`)
	cNull, _ := newOpenAIImagesTestContext(t, nullOptionalBody)
	parsedNull, err := newOpenAIImagesTestService(nil).ParseOpenAIImagesRequest(cNull, nullOptionalBody)
	require.NoError(t, err)
	require.False(t, parsedNull.HasMask)
	require.False(t, parsedNull.HasImageInputs())
	require.Equal(t, OpenAIImagesCapabilityBasic, parsedNull.RequiredCapability)
}

func TestGPTImage26EditsFallsForwardToUnifiedGenerationsWhenEditsUnavailable(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var paths []string
			var lastPayload []byte
			upstream := &codexModelsHTTPUpstreamStub{do: func(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
				paths = append(paths, req.URL.Path)
				lastPayload, _ = io.ReadAll(req.Body)
				if len(paths) == 1 {
					return &http.Response{
						StatusCode: status,
						Header:     http.Header{},
						Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"edits endpoint retired"}}`)),
					}, nil
				}
				return openAIImagesJSONResponse(), nil
			}}
			body := []byte(`{"model":"gpt-image-2.6-flare","prompt":"edit","complexity":"low","images":[{"image_url":"data:image/png;base64,AA=="}],"markup":{"image_url":"data:image/png;base64,bWFya3Vw"}}`)
			c, _ := newOpenAIImagesTestContext(t, body)
			c.Request.URL.Path = openAIImagesEditsEndpoint
			svc := newOpenAIImagesTestService(upstream)
			parsed, err := svc.ParseOpenAIImagesRequest(c, body)
			require.NoError(t, err)
			result, err := svc.ForwardImages(context.Background(), c, directImagesTestAccount(), body, parsed, "")
			require.NoError(t, err)
			require.NotNil(t, result)
			require.Equal(t, []string{"/backend-api/codex/images/edits", "/backend-api/codex/images/generations"}, paths)
			require.Len(t, gjson.GetBytes(lastPayload, "images").Array(), 1)
			require.Equal(t, "data:image/png;base64,bWFya3Vw", gjson.GetBytes(lastPayload, "markup.image_url").String())
		})
	}

	t.Run("model_not_found_404_does_not_retry_generations_on_same_account", func(t *testing.T) {
		var paths []string
		upstream := &codexModelsHTTPUpstreamStub{do: func(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
			paths = append(paths, req.URL.Path)
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"code":"model_not_found","message":"The model 'gpt-image-2.6-flare' does not exist"}}`)),
			}, nil
		}}
		body := []byte(`{"model":"gpt-image-2.6-flare","prompt":"edit","images":[{"image_url":"data:image/png;base64,AA=="}]}`)
		c, _ := newOpenAIImagesTestContext(t, body)
		c.Request.URL.Path = openAIImagesEditsEndpoint
		svc := newOpenAIImagesTestService(upstream)
		parsed, err := svc.ParseOpenAIImagesRequest(c, body)
		require.NoError(t, err)
		_, err = svc.ForwardImages(context.Background(), c, directImagesTestAccount(), body, parsed, "")
		require.Error(t, err)
		require.Equal(t, []string{"/backend-api/codex/images/edits"}, paths)
	})
}
