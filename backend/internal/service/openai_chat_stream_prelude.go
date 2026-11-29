package service

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/tidwall/gjson"
)

const (
	deepSeekChatPreludeRepairKey       = "deepseek_chat_stream_prelude_repair"
	deepSeekChatPreludeRepairUserIDKey = "deepseek_chat_stream_prelude_repair_user_id"
)

type rawChatLineScanner interface {
	Scan() bool
	Text() string
	Err() error
}

// Use the resolved upstream model so aliases work and mixed-model accounts
// can enable the repair for their Flash/Pro routes alone.
func rawChatStreamLines(scanner *bufio.Scanner, account *Account, upstreamModel string, req *http.Request) rawChatLineScanner {
	if account == nil || account.Type != AccountTypeAPIKey ||
		(account.Platform != PlatformDeepseek && account.Platform != PlatformOpenAI) ||
		!deepSeekChatPreludeRepairEnabled(account, req) {
		return scanner
	}
	model, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(upstreamModel)), "deepseek-")
	if ok {
		for tier := range strings.SplitSeq(model, "-") {
			if tier == "flash" || tier == "pro" {
				return &deepSeekChatPreludeScanner{Scanner: scanner}
			}
		}
	}
	return scanner
}

// A user selector opts in only the authenticated API key owner. Its presence
// takes precedence over the account-wide switch, even if the value is invalid.
func deepSeekChatPreludeRepairEnabled(account *Account, req *http.Request) bool {
	if account == nil {
		return false
	}
	selector, scoped := account.Extra[deepSeekChatPreludeRepairUserIDKey]
	if !scoped {
		return account.getExtraBool(deepSeekChatPreludeRepairKey)
	}
	if req == nil {
		return false
	}
	userID, _ := req.Context().Value(ctxkey.UserID).(int64)
	if userID <= 0 {
		return false
	}
	switch id := selector.(type) {
	case float64:
		// JSONB decoded into map[string]any uses float64. Above the exact
		// integer range a decimal string is needed to distinguish adjacent IDs.
		return userID < 1<<53 && id == float64(userID)
	case string:
		return id == strconv.FormatInt(userID, 10)
	case json.Number:
		n, err := id.Int64()
		return err == nil && n == userID
	case int64:
		return id == userID
	case int:
		return int64(id) == userID
	default:
		return false
	}
}

type deepSeekChatPreludeScanner struct {
	*bufio.Scanner
	checked bool
	pending []string // at most the role chunk and its following line
	line    string
}

func (s *deepSeekChatPreludeScanner) Text() string { return s.line }

func (s *deepSeekChatPreludeScanner) Scan() bool {
	if len(s.pending) > 0 {
		s.line = s.pending[0]
		s.pending[0] = ""
		s.pending = s.pending[1:]
		return true
	}
	if !s.Scanner.Scan() {
		return false
	}
	s.line = s.Scanner.Text()
	if s.checked || s.line == "" || strings.HasPrefix(s.line, ":") {
		return true
	}
	s.checked = true
	if !isDeepSeekPreludePadding(s.line) || !s.Scanner.Scan() {
		return true
	}
	// Only drop the padding for a complete two-data-line event. Replay each
	// inspected line in order for well-framed streams, ambiguous data and EOF.
	next := s.Scanner.Text()
	s.pending = []string{next}
	_, choice := deepSeekPreludeChatChoice(next)
	if choice.Get("delta.role").Str != "assistant" || !s.Scanner.Scan() {
		return true
	}
	boundary := s.Scanner.Text()
	if boundary == "" {
		s.line = next
		s.pending[0] = boundary
	} else {
		s.pending = append(s.pending, boundary)
	}
	return true
}

// Inspect only small, complete chat chunks. The upstream scanner keeps its
// configured line limit. A larger line is forwarded without parsing it here.
func deepSeekPreludeChatChoice(line string) (chunk, choice gjson.Result) {
	const maxPreludeLineBytes = 16 * 1024
	if len(line) > maxPreludeLineBytes {
		return
	}
	payload, ok := extractOpenAISSEDataLine(line)
	if !ok || !gjson.Valid(payload) {
		return
	}
	chunk = gjson.Parse(payload)
	if object := chunk.Get("object"); object.Exists() && object.Str != "chat.completion.chunk" {
		return gjson.Result{}, gjson.Result{}
	}
	if chunk.Get("error").Type != gjson.Null {
		return gjson.Result{}, gjson.Result{}
	}
	choices := chunk.Get("choices")
	if choices.IsArray() && choices.Get("#").Int() == 1 {
		choice = choices.Get("0")
		if index := choice.Get("index"); index.Exists() && index.Raw != "0" {
			return gjson.Result{}, gjson.Result{}
		}
	}
	return
}

func isDeepSeekPreludePadding(line string) bool {
	chunk, choice := deepSeekPreludeChatChoice(line)
	delta := choice.Get("delta")
	if !delta.IsObject() || len(delta.Map()) != 0 {
		return false
	}
	// An empty delta can carry a finish reason, usage, logprobs, or provider
	// extensions. Only discard the known metadata-only placeholder.
	for key, value := range choice.Map() {
		switch key {
		case "delta", "index":
		case "finish_reason", "logprobs":
			if value.Type != gjson.Null {
				return false
			}
		default:
			return false
		}
	}
	for key, value := range chunk.Map() {
		switch key {
		case "id", "object", "created", "model", "choices", "system_fingerprint", "service_tier":
		case "usage", "error":
			if value.Type != gjson.Null {
				return false
			}
		default:
			return false
		}
	}
	return true
}
