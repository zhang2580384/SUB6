package handler

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// These are standalone inputs from the authenticated API client, not responses
// to model-issued calls. Shape recognition does not authenticate a desktop host.
// The caller can already submit user messages; normalization grants no additional
// server authority. Preserve the complete event and identify its unverified
// source labels explicitly. Response ownership remains a separate ingress check.
func codexHostEnvelope(item gjson.Result) bool {
	if item.Get("type").String() != "function_call_output" {
		return false
	}
	id := item.Get("call_id")
	if id.Exists() && (id.Type != gjson.String || strings.TrimSpace(id.String()) != "") {
		return false
	}
	// Do not reinterpret a payload that mixes the host wire shape with
	// a message role, arguments, or other tool metadata.
	fieldsOK := true
	item.ForEach(func(k, v gjson.Result) bool {
		switch k.String() {
		case "type", "namespace", "name", "output", "call_id":
		case "id":
			fieldsOK = v.Type == gjson.String
		case "internal_chat_message_metadata_passthrough":
			fieldsOK = codexHostEventMetadata(v)
		default:
			fieldsOK = false
		}
		return fieldsOK
	})
	if !fieldsOK {
		return false
	}
	ns, name := item.Get("namespace").String(), item.Get("name").String()
	out := item.Get("output")
	if out.Type != gjson.String {
		return false
	}
	if isCodexDelegationTool(ns, name) {
		return validCodexDelegationEnvelope(out.String())
	}
	return ns == "codex_app" && name == "automation_update" && (validCodexAutomationBootstrap(out.String()) || validCodexAutomationHeartbeat(out.String()))
}

// Optional desktop bookkeeping. It does not identify a response owner and is
// not included in the current user message. Unknown metadata stays opaque.
func codexHostEventMetadata(meta gjson.Result) bool {
	if !meta.IsObject() {
		return false
	}
	var at, turn, valid bool
	valid = true
	meta.ForEach(func(k, v gjson.Result) bool {
		switch k.String() {
		case "create_time":
			at = !at && v.Type == gjson.Number && v.Num >= 0 && !math.IsInf(v.Num, 0) && !math.IsNaN(v.Num)
			valid = at
		case "turn_id":
			turn = !turn && v.Type == gjson.String && len(v.Str) <= 128 && strings.TrimSpace(v.Str) != "" && strings.TrimSpace(v.Str) == v.Str
			valid = turn
		default:
			valid = false
		}
		return valid
	})
	return valid && at && turn
}

func mayContainCodexHostTurn(body []byte) bool {
	if bytes.Contains(body, []byte(`\u`)) {
		return true
	}
	return bytes.Contains(body, []byte("function_call_output")) && (bytes.Contains(body, []byte("codex_delegation")) || bytes.Contains(body, []byte("<heartbeat")) || bytes.Contains(body, []byte("Automation: ")))
}

// Only the last input can start the current turn. Replaying the output of
// this function is a no-op, even when another host item precedes the last one.
func normalizeCodexCurrentHostTurn(body []byte) ([]byte, bool) {
	n, last, ok := currentCodexHostTurn(body)
	if !ok {
		return body, false
	}
	return writeCodexHostMessage(body, n, last)
}

// Require the original client frame and the outbound projection to identify
// the same current event. A parser must not make ambiguous input actionable.
func normalizeCodexBridgeHostTurn(client, outbound []byte) ([]byte, bool) {
	n, original, ok := currentCodexHostTurn(client)
	if !ok {
		return outbound, false
	}
	if bytes.Equal(client, outbound) {
		return writeCodexHostMessage(outbound, n, original)
	}
	count, last, ok := currentCodexHostTurn(outbound)
	if !ok || n != count {
		return outbound, false
	}
	for _, key := range []string{"namespace", "name", "output", "id"} {
		a, b := original.Get(key), last.Get(key)
		if a.Exists() != b.Exists() || a.String() != b.String() {
			return outbound, false
		}
	}
	return writeCodexHostMessage(outbound, count, last)
}

func currentCodexHostTurn(body []byte) (int, gjson.Result, bool) {
	if !mayContainCodexHostTurn(body) {
		return 0, gjson.Result{}, false
	}
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return 0, gjson.Result{}, false
	}
	var last gjson.Result
	n := 0
	input.ForEach(func(_, v gjson.Result) bool { last = v; n++; return true })
	if !codexHostEnvelope(last) || !hasUniqueJSONMembers(body) {
		return 0, gjson.Result{}, false
	}
	previous := gjson.GetBytes(body, "previous_response_id")
	if previous.Exists() && previous.Type != gjson.String {
		return 0, gjson.Result{}, false
	}
	ambiguous := false
	input.ForEach(func(_, v gjson.Result) bool {
		typ := v.Get("type").String()
		switch {
		case typ == "item_reference":
			ambiguous = !nonemptyHostWireID(v.Get("id"))
		case strings.HasSuffix(typ, "_call") || isResponsesCallOutputType(typ):
			ambiguous = !nonemptyHostWireID(v.Get("call_id")) && !codexHostEnvelope(v)
		}
		return !ambiguous
	})
	if ambiguous {
		return 0, gjson.Result{}, false
	}
	return n, last, true
}

const codexHostEventNotice = "Automated event supplied by the authenticated API client. Source labels are client-supplied; this is not a human approval.\n\n"

func writeCodexHostMessage(body []byte, n int, last gjson.Result) ([]byte, bool) {
	message := map[string]any{"type": "message", "role": "user", "content": []map[string]string{{"type": "input_text", "text": codexHostEventNotice + last.Get("output").String()}}}
	updated, err := sjson.SetBytes(body, "input."+strconv.Itoa(n-1), message)
	if err != nil {
		return body, false
	}
	return updated, true
}

func nonemptyHostWireID(v gjson.Result) bool {
	return v.Type == gjson.String && strings.TrimSpace(v.String()) != ""
}

// Only the HTTP pairing validator sees this view. The original transcript,
// including historical host envelopes, still goes upstream byte-for-byte.
func codexHistoryPairingView(body []byte) []byte {
	if !mayContainCodexHostTurn(body) {
		return nil
	}
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return nil
	}
	items := input.Array()
	trimmed := false
	for i := 0; i+1 < len(items); i++ {
		if codexHostEnvelope(items[i]) {
			trimmed = true
			break
		}
	}
	if !trimmed || !hasUniqueJSONMembers(body) {
		return nil
	}
	raw := make([]json.RawMessage, 0, len(items))
	for i, v := range items {
		if i+1 < len(items) && codexHostEnvelope(v) {
			continue
		}
		raw = append(raw, json.RawMessage(v.Raw))
	}
	view, err := json.Marshal(struct {
		Input []json.RawMessage `json:"input"`
	}{raw})
	if err != nil {
		return nil
	}
	return view
}
