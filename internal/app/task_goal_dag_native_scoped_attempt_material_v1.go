package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
)

func scopedPatchArgHashB189(raw []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) }

func scopedPatchProposalMatchB189(events []domain.Event, p agent.ScopedPatchProposalV1) bool {
	count := 0
	for _, ev := range events {
		if ev.Type != domain.EventToolCallProposed || ev.OperationID == nil || *ev.OperationID != p.OperationID {
			continue
		}
		var body struct {
			Tool string          `json:"tool_name"`
			Args json.RawMessage `json:"arguments"`
		}
		if ev.TurnID == nil || *ev.TurnID != p.TurnID || json.Unmarshal(ev.Payload, &body) != nil || body.Tool != "apply_patch" || scopedPatchArgHashB189(body.Args) != scopedPatchArgHashB189(p.Arguments) {
			return false
		}
		count++
	}
	return count == 1
}
