package domain

import (
	"bytes"
	"encoding/json"
	"strings"
)

func nativeSelectedNameV1(a, b string) bool {
	return strings.EqualFold(strings.ReplaceAll(a, "_", ""), strings.ReplaceAll(b, "_", ""))
}

// Walk the raw envelope (not a map, which silently collapses duplicate keys).
// An explicit nested marker even null/invalid/duplicate is enough to deny.
// A malformed envelope before any marker still fails normal replay.
func nativeSelectedScopePayloadV1(body []byte, field string) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return false
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return false
		}
		name, ok := key.(string)
		if !ok {
			return false
		}
		if !nativeSelectedNameV1(name, field) {
			var raw json.RawMessage
			if dec.Decode(&raw) != nil {
				return false
			}
			continue
		}
		// Peek via Token so truncated JSON after the nested marker still holds.
		tok, err = dec.Token()
		if err != nil {
			return false
		}
		if tok == json.Delim('{') {
			for dec.More() {
				key, err = dec.Token()
				if err != nil {
					return false
				}
				name, ok = key.(string)
				if !ok {
					return false
				}
				if nativeSelectedNameV1(name, "native_selected_scope") {
					return true
				}
				var raw json.RawMessage
				if dec.Decode(&raw) != nil {
					return false
				}
			}
			if _, err = dec.Token(); err != nil {
				return false
			}
		} else if tok == json.Delim('[') {
			for dec.More() {
				var raw json.RawMessage
				if dec.Decode(&raw) != nil {
					return false
				}
			}
			if _, err = dec.Token(); err != nil {
				return false
			}
		}
	}
	return false
}

// HasRawGoalDAGNativeSelectedScopeMarkerV1 is negative recognition only.
// It does not establish a valid route, marker-free history or authority.
func HasRawGoalDAGNativeSelectedScopeMarkerV1(events []Event) bool {
	for i, e := range events {
		if i > 1 {
			break
		}
		// Check both reserved envelopes at either original birth coordinate;
		// misplaced/orphan explicit markers must not downgrade authority.
		if nativeSelectedScopePayloadV1(e.Payload, GoalDAGPermissionRouteFieldV1) ||
			nativeSelectedScopePayloadV1(e.Payload, GoalDAGPermissionAdmissionFieldV1) {
			return true
		}
	}
	return false
}
