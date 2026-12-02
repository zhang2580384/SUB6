package service

import "errors"

import (
	"bytes"
	"encoding/json"
)

import coderws "github.com/coder/websocket"
import "github.com/tidwall/gjson"

const (
	ResponsesWSBridgeHistoryLimit        = 8 << 20
	responsesWSBridgeHistoryItemOverhead = 64
)

// ResponsesWSBridgeHistoryLimitError identifies history that cannot be retained
// within the existing SUB6 aggregate replay-history budget.
var ErrResponsesWSBridgeHistoryLimit = errors.New("responses websocket bridge replay history unavailable")

func NewResponsesWSBridgeHistoryCloseError() error {
	return NewOpenAIWSClientCloseError(coderws.StatusTryAgainLater, "bridge replay history unavailable; reconnect and send full input", ErrResponsesWSBridgeHistoryLimit)
}

type ResponsesWSBridgeHistory struct{ bytes int }

func (h *ResponsesWSBridgeHistory) TryReserve(size int) bool {
	if h == nil || size < 0 || size > ResponsesWSBridgeHistoryLimit-h.bytes || !reserveOpenAIWSBridgeHistory(int64(size)) {
		return false
	}
	h.bytes += size
	return true
}

func (h *ResponsesWSBridgeHistory) Release(size int) {
	if h == nil || size < 0 || size > h.bytes {
		panic("invalid bridge history release")
	}
	h.bytes -= size
	openAIWSBridgeHistoryBytes.Add(-int64(size))
}

func (h *ResponsesWSBridgeHistory) LogSize(path string) {
	logOpenAIWSModeDebug("bridge_history_bytes path=%s connection_bytes=%d process_bytes=%d", path, h.bytes, openAIWSBridgeHistoryBytes.Load())
}
func (h *ResponsesWSBridgeHistory) LogReservationFailure(path string, size int) {
	reason := "process"
	if size > ResponsesWSBridgeHistoryLimit-h.bytes {
		reason = "connection"
	}
	logOpenAIWSModeWarn("bridge_history_limit path=%s reason=%s connection_bytes=%d process_bytes=%d", path, reason, h.bytes, openAIWSBridgeHistoryBytes.Load())
}
func (h *ResponsesWSBridgeHistory) LogLimit(path, reason string) {
	logOpenAIWSModeWarn("bridge_history_limit path=%s reason=%s connection_bytes=%d process_bytes=%d", path, reason, h.bytes, openAIWSBridgeHistoryBytes.Load())
}

func ResponsesWSBridgeReplayInputFits(payload []byte, limit int) bool {
	input := gjson.Get(openAIWSPayloadStringView(payload), "input")
	if !input.IsArray() {
		return !input.Exists() || len(input.Raw)+responsesWSBridgeHistoryItemOverhead <= limit
	}
	remaining := limit - len(input.Raw)
	input.ForEach(func(_, _ gjson.Result) bool {
		remaining -= responsesWSBridgeHistoryItemOverhead
		return remaining >= 0
	})
	return remaining >= 0
}

func ResponsesWSBridgeReplayItemsBytes(items []json.RawMessage) int {
	size := len(items) * responsesWSBridgeHistoryItemOverhead
	for _, item := range items {
		size += len(item)
	}
	return size
}

func ResponsesWSBridgeReplayUnionBytes(a, b []json.RawMessage) int {
	if len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0]) {
		return ResponsesWSBridgeReplayItemsBytes(a)
	}
	size := ResponsesWSBridgeReplayItemsBytes(a) + len(b)*responsesWSBridgeHistoryItemOverhead
	prefix := 0
	for prefix < len(a) && prefix < len(b) && sameResponsesWSBridgeReplayBody(a[prefix], b[prefix]) {
		prefix++
	}
	seen := make(map[*byte]int, len(a)-prefix)
	for _, item := range a[prefix:] {
		if len(item) > 0 {
			seen[&item[0]] = len(item)
		}
	}
	for _, item := range b[prefix:] {
		if len(item) == 0 {
			continue
		}
		if seenLen, shared := seen[&item[0]]; !shared || seenLen != len(item) {
			size += len(item)
		}
	}
	return size
}

func sameResponsesWSBridgeReplayBody(a, b json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	return len(a) == 0 || &a[0] == &b[0]
}

func CloneResponsesWSBridgeReplayItems(items []json.RawMessage) []json.RawMessage {
	if len(items) == 0 {
		return nil
	}
	out := make([]json.RawMessage, len(items))
	for i, item := range items {
		out[i] = bytes.Clone(item)
	}
	return out
}

const openAIWSLegacyBridgeHistoryPath = "openai_grok"

type openAIWSLegacyBridgeHistory struct {
	budget *ResponsesWSBridgeHistory
	held   int
}

func (h *openAIWSLegacyBridgeHistory) reserve(size int) bool {
	if !h.budget.TryReserve(size) {
		h.budget.LogReservationFailure(openAIWSLegacyBridgeHistoryPath, size)
		return false
	}
	h.held += size
	return true
}
func (h *openAIWSLegacyBridgeHistory) resize(size int) bool {
	if size > h.held {
		return h.reserve(size - h.held)
	}
	h.budget.Release(h.held - size)
	h.held = size
	return true
}
func (h *openAIWSLegacyBridgeHistory) close() {
	h.resize(0)
	h.budget.LogSize(openAIWSLegacyBridgeHistoryPath)
}
