package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// DeepSeekToolUsage keeps native quantities separate from chat token usage.
// Units are successful calls, weighted characters, rounded seconds, or pages.
type DeepSeekToolUsage struct{ Units float64 }

const DeepSeekToolUnsupportedReason GatewayFailureReason = "deepseek_tool_unsupported"

func IsDeepSeekToolModel(model string) bool {
	return requestmodel.DeepSeekToolModel("/v1/tools/"+strings.TrimPrefix(model, "deepseek-")) == model && model != ""
}

// Prices in USD, verified against the provider's native tool docs on 2026-12-03.
// TTS and ASR use the published limited-time price. Explicit per-request group
// or channel pricing overrides the entire successful call, never each unit.
func deepSeekToolCost(model string, units, multiplier float64, resolved *ResolvedPricing) *CostBreakdown {
	cost := &CostBreakdown{BillingMode: string(BillingModePerRequest)}
	if units <= 0 || math.IsNaN(units) || math.IsInf(units, 0) {
		return cost
	}
	price := 0.0
	switch model {
	case "deepseek-search", "deepseek-fetch":
		price = 0.75 / 1000
	case "deepseek-tts":
		price = 0.225 / 10000
	case "deepseek-asr":
		price = 0.058 / 3600
	case "deepseek-ocr":
		price = 0.225 / 1000
	}
	cost.TotalCost = price * units
	if resolved != nil && (resolved.Source == PricingSourceGroup || resolved.Source == PricingSourceChannel) && resolved.Mode == BillingModePerRequest {
		cost.TotalCost = math.Max(0, resolved.DefaultPerRequestPrice)
		// Native tools have no token context. Only the base (zero-context)
		// request tier can override the flat price; quantity is not a token tier.
		for _, tier := range resolved.RequestTiers {
			if tier.MinTokens == 0 && tier.PerRequestPrice != nil {
				cost.TotalCost = math.Max(0, *tier.PerRequestPrice)
				break
			}
		}
	}
	cost.ActualCost = cost.TotalCost * math.Max(0, multiplier)
	return cost
}

// ValidateDeepSeekToolRequest validates native input without rewriting it and
// returns a conservative reservation quantity. Multipart files stay byte exact.
func ValidateDeepSeekToolRequest(path, contentType string, body []byte) (int, error) {
	model := requestmodel.DeepSeekToolModel(path)
	if model == "" {
		return 0, errors.New("unsupported DeepSeek tool")
	}
	if int64(len(body)) > requestmodel.DeepSeekToolBodyLimit(path) {
		return 0, errors.New("tool request exceeds size limit")
	}
	for _, candidate := range requestmodel.FromBodyCandidates(path, contentType, body) {
		if candidate != model {
			return 0, errors.New("model conflicts with tool endpoint")
		}
	}
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return 0, errors.New("invalid Content-Type")
	}
	if model == "deepseek-asr" || model == "deepseek-ocr" {
		if media != "multipart/form-data" || params["boundary"] == "" {
			return 0, errors.New("multipart/form-data with boundary is required")
		}
		r := multipart.NewReader(bytes.NewReader(body), params["boundary"])
		seen := map[string]bool{}
		for {
			part, err := r.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return 0, errors.New("invalid multipart body")
			}
			name := part.FormName()
			if seen[name] {
				return 0, errors.New("duplicate multipart field")
			}
			seen[name] = true
			switch name {
			case "file":
				limit := int64(8 << 20)
				if model == "deepseek-ocr" {
					limit = 100 << 20
				}
				n, err := io.Copy(io.Discard, io.LimitReader(part, limit+1))
				if err != nil || n == 0 || n > limit || part.FileName() == "" {
					return 0, errors.New("invalid or oversized file")
				}
			case "purpose":
				value, err := io.ReadAll(io.LimitReader(part, 64))
				if model != "deepseek-ocr" || err != nil || (string(value) != "text_recognition" && string(value) != "rich_layout_recognition") {
					return 0, errors.New("invalid OCR purpose")
				}
			default:
				return 0, errors.New("unsupported multipart field")
			}
		}
		if !seen["file"] {
			return 0, errors.New("file is required")
		}
		if model == "deepseek-ocr" {
			if !seen["purpose"] {
				return 0, errors.New("purpose is required")
			}
			return 1000, nil
		}
		return 120, nil
	}
	if media != "application/json" || !utf8.Valid(body) || !json.Valid(body) || !gjson.ParseBytes(body).IsObject() {
		return 0, errors.New("JSON object is required")
	}
	// Native providers may select the last duplicate field whereas gjson selects
	// the first. Reject ambiguity before validating quantities or forwarding.
	seenFields := map[string]bool{}
	duplicate := false
	gjson.ParseBytes(body).ForEach(func(key, _ gjson.Result) bool {
		name := strings.ToLower(key.String())
		duplicate = duplicate || seenFields[name]
		seenFields[name] = true
		return true
	})
	if duplicate {
		return 0, errors.New("duplicate JSON field")
	}
	get := func(key string) string {
		v := gjson.GetBytes(body, key)
		if v.Type != gjson.String {
			return ""
		}
		return v.String()
	}
	switch model {
	case "deepseek-search":
		query := get("query")
		if strings.TrimSpace(query) == "" || utf8.RuneCountInString(query) > 128 {
			return 0, errors.New("query must contain 1 to 128 characters")
		}
		count := gjson.GetBytes(body, "count")
		if count.Exists() && (count.Type != gjson.Number || count.Float() < 1 || count.Float() > 50 || math.Trunc(count.Float()) != count.Float()) {
			return 0, errors.New("count must be an integer from 1 to 50")
		}
	case "deepseek-fetch":
		raw := get("url")
		u, err := url.Parse(raw)
		if err != nil || len(raw) > 8192 || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return 0, errors.New("valid HTTP(S) URL is required")
		}
	case "deepseek-tts":
		text := get("text")
		units := 0
		for _, r := range text {
			units++
			if unicode.Is(unicode.Han, r) {
				units++
			}
		}
		if strings.TrimSpace(text) == "" || units > 10000 {
			return 0, errors.New("text must contain 1 to 10000 billed characters")
		}
		if v := get("voice_id"); v != "" && v != "stella" && v != "tide" {
			return 0, errors.New("unsupported voice_id")
		}
		if v := get("format"); v != "" && v != "wav" && v != "pcm" {
			return 0, errors.New("unsupported audio format")
		}
		return units, nil
	}
	return 1, nil
}

func deepSeekToolResponseUnits(model string, data []byte) (float64, error) {
	if !json.Valid(data) {
		return 0, errors.New("invalid tool JSON response")
	}
	doc := gjson.ParseBytes(data)
	if doc.Get("error").Exists() {
		return 0, nil
	}
	switch model {
	case "deepseek-search":
		results := doc.Get("results")
		if !results.IsArray() {
			break
		}
		if len(results.Array()) > 0 {
			return 1, nil
		}
		return 0, nil
	case "deepseek-fetch":
		content := doc.Get("content")
		if content.Type != gjson.String {
			break
		}
		if strings.TrimSpace(content.String()) != "" {
			return 1, nil
		}
		return 0, nil
	case "deepseek-asr":
		duration := doc.Get("duration_ms")
		if duration.Type != gjson.Number || duration.Float() < 0 || duration.Float() > 120000 || doc.Get("text").Type != gjson.String {
			break
		}
		return math.Ceil(duration.Float() / 1000), nil
	case "deepseek-ocr":
		n := doc.Get("page_count")
		pages := doc.Get("pages")
		if doc.Get("object").String() != "ocr.result" || n.Type != gjson.Number || n.Float() < 0 || n.Float() > 1000 || !pages.IsArray() || n.Float() != float64(len(pages.Array())) {
			break
		}
		return n.Float(), nil
	}
	return 0, errors.New("invalid tool result schema")
}

// ForwardDeepSeekTool uses one HTTP execution: tool errors must not disable
// otherwise healthy chat accounts or replay a potentially billable operation.
func (s *OpenAIGatewayService) ForwardDeepSeekTool(ctx context.Context, c *gin.Context, account *Account, path string, body []byte, contentType string) (*OpenAIForwardResult, error) {
	if err := CheckUpstreamModeration(ctx, c, account); err != nil {
		return nil, err
	}
	if account == nil || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityDeepSeekTools) {
		return nil, errors.New("ineligible tool account")
	}
	units, err := ValidateDeepSeekToolRequest(path, contentType, body)
	if err != nil {
		return nil, err
	}
	model := requestmodel.DeepSeekToolModel(path)
	// Prefer the configured provider origin even for a non-chat protocol account;
	// never send a third-party key to an unrelated official fallback origin.
	base := strings.TrimSpace(account.GetCredential("base_url"))
	if account.IsAdaptiveAPIProtocol() {
		if urls, ok := account.Credentials["api_base_urls"].(map[string]any); ok {
			if v, ok := urls[APIProtocolChatCompletions].(string); ok && strings.TrimSpace(v) != "" {
				base = strings.TrimSpace(v)
			}
		}
	}
	if base == "" {
		base = account.GetCNProtocolBaseURL(APIProtocolChatCompletions)
	}
	base, err = s.validateUpstreamBaseURL(base)
	if err != nil {
		return nil, errors.New("invalid tool upstream URL")
	}
	token, _, err := s.getRequestCredential(ctx, c, account)
	if err != nil {
		return nil, err
	}
	upstreamCtx, release := detachUpstreamContext(ctx)
	defer release()
	upstreamCtx, cancel := context.WithTimeout(WithHTTPUpstreamRedirectsDisabled(upstreamCtx), 4*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(upstreamCtx, http.MethodPost, buildOpenAIEndpointURL(base, path), bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid tool upstream request")
	}
	account.ApplyHeaderOverrides(req.Context(), req.Header)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json, audio/wav, audio/pcm")
	req.Header.Set("Authorization", "Bearer "+token)
	proxy := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxy = account.Proxy.URL()
	}
	started := time.Now()
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(started).Milliseconds())
	if err != nil {
		return nil, errors.New("tool upstream transport failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == 404 || resp.StatusCode == 405 || resp.StatusCode == 501 {
			return nil, &UpstreamFailoverError{StatusCode: resp.StatusCode, ResponseBody: []byte(`{"error":{"type":"upstream_error","message":"Native DeepSeek tool endpoint is unavailable"}}`), Reason: DeepSeekToolUnsupportedReason}
		}
		status := resp.StatusCode
		if status < 400 || status > 599 {
			status = http.StatusBadGateway
		}
		// Provider error bodies may contain credentials or private infrastructure.
		c.JSON(status, gin.H{"error": gin.H{"type": "upstream_error", "message": fmt.Sprintf("DeepSeek tool returned HTTP %d", resp.StatusCode)}})
		return nil, nil
	}
	result := &OpenAIForwardResult{RequestID: "deepseek_tool:" + generateRequestID(), Model: model, UpstreamModel: model, UpstreamEndpoint: path, UpstreamHeaders: resp.Header, DeepSeekToolUsage: &DeepSeekToolUsage{}}
	if model == "deepseek-tts" {
		err = s.streamDeepSeekToolAudio(c, resp, gjson.GetBytes(body, "format").String())
		if err != nil {
			return nil, err
		}
		result.DeepSeekToolUsage.Units = float64(units)
	} else {
		var reader io.Reader = resp.Body
		if model == "deepseek-ocr" {
			reader = &deepSeekOCRKeepaliveReader{Reader: resp.Body, c: c}
		}
		data, readErr := readUpstreamResponseBodyLimited(reader, resolveUpstreamResponseReadLimit(s.cfg))
		if readErr != nil {
			return nil, errors.New("failed to read tool result")
		}
		result.DeepSeekToolUsage.Units, err = deepSeekToolResponseUnits(model, data)
		if err != nil {
			return nil, err
		}
		if gjson.GetBytes(data, "error").Exists() {
			c.JSON(http.StatusOK, gin.H{"error": gin.H{"type": "upstream_error", "message": "DeepSeek tool execution failed"}})
			return nil, nil
		}
		if model == "deepseek-ocr" {
			data = bytes.TrimLeft(data, " \t\r\n")
		}
		c.Data(http.StatusOK, "application/json", data)
	}
	result.Duration = time.Since(started)
	return result, nil
}

func (s *OpenAIGatewayService) streamDeepSeekToolAudio(c *gin.Context, resp *http.Response, format string) error {
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !strings.HasPrefix(media, "audio/") && media != "application/octet-stream" {
		return errors.New("invalid TTS content type")
	}
	// Validate the first bytes before committing HTTP 200. Keep streaming bounded
	// to the documented 30 minute PCM limit, without buffering the entire audio.
	first := make([]byte, 44)
	n, err := io.ReadFull(resp.Body, first)
	if format == "pcm" {
		if n == 0 || (err != nil && err != io.ErrUnexpectedEOF) {
			return errors.New("empty TTS audio")
		}
	} else if err != nil || string(first[:4]) != "RIFF" || string(first[8:12]) != "WAVE" {
		return errors.New("invalid WAV response")
	}
	c.Header("Content-Type", resp.Header.Get("Content-Type"))
	c.Header("Trailer", "X-Sub6-Audio-Status")
	complete := false
	defer func() {
		status := "incomplete"
		if complete {
			status = "complete"
		}
		c.Header("X-Sub6-Audio-Status", status)
	}()
	c.Status(http.StatusOK)
	_, writeErr := c.Writer.Write(first[:n])
	if writeErr == nil {
		c.Writer.Flush()
	}
	total := int64(n)
	buffer := make([]byte, 32<<10)
	for {
		n, readErr := resp.Body.Read(buffer)
		total += int64(n)
		if total > 30*60*24000*2+(64<<10) {
			return errors.New("TTS audio exceeds duration limit")
		}
		if n > 0 && writeErr == nil {
			_, writeErr = c.Writer.Write(buffer[:n])
			if writeErr == nil {
				c.Writer.Flush()
			}
		}
		// Finish draining after a client disconnect so successful upstream work
		// is still accounted for; an upstream read failure is never retried.
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return errors.New("incomplete TTS audio")
		}
	}
	if format == "pcm" && total%2 != 0 {
		return errors.New("incomplete PCM sample")
	}
	if format != "pcm" && total <= 44 {
		return errors.New("empty WAV audio")
	}
	if format != "pcm" {
		size := int64(binary.LittleEndian.Uint32(first[4:8]))
		// Streaming WAV uses an unspecified-length sentinel. A finite header
		// also lets us detect a truncated response ending with a clean EOF.
		if size != 0xffffffff && size+8 != total {
			return errors.New("incomplete WAV audio")
		}
	}
	complete = true
	return nil
}

// Only leading JSON whitespace is sent early. It keeps long OCR requests alive
// while the final result remains bounded and validated before accounting.
type deepSeekOCRKeepaliveReader struct {
	io.Reader
	c       *gin.Context
	started bool
}

func (r *deepSeekOCRKeepaliveReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if !r.started && n > 0 {
		prefix := n - len(bytes.TrimLeft(p[:n], " \t\r\n"))
		if prefix > 0 {
			r.c.Header("Content-Type", "application/json")
			r.c.Status(http.StatusOK)
			_, _ = r.c.Writer.Write(p[:prefix])
			r.c.Writer.Flush()
		}
		r.started = prefix < n
	}
	return n, err
}
