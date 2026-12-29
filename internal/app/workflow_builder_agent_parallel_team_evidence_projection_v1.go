package app

import (
	"bytes"
	"encoding/json"
	"math"
	"path"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// These are journal observations, not transport, billing, verification or authorization.
type BuilderParallelTeamTokenUsageV1 struct {
	Input  int64 `json:"input"`
	Output int64 `json:"output"`
	Total  int64 `json:"total"`
}
type BuilderParallelTeamUsageV1 struct {
	ReportedAttempts  int                             `json:"reported_attempts"`
	EstimatedAttempts int                             `json:"estimated_attempts"`
	MissingAttempts   int                             `json:"missing_attempts"`
	ProviderReported  BuilderParallelTeamTokenUsageV1 `json:"provider_reported"`
}

// The digest and size are of the whole file at the recorded read, not a
// current observation. Offset/limit and the tail-truncation bit are the
// original result coordinates, not a claim that all file text was returned.
type BuilderParallelTeamRecordedReadV1 struct {
	FullFileSHA256 string `json:"full_file_sha256"`
	TotalBytes     int64  `json:"total_bytes"`
	Offset         int64  `json:"offset"`
	Limit          int64  `json:"limit"`
	Truncated      bool   `json:"truncated"`
}
type BuilderParallelTeamReadPathV1 struct {
	ToolName         string                             `json:"tool_name"`
	Path             string                             `json:"path"`
	OperationID      domain.OperationID                 `json:"operation_id"`
	StartedSequence  uint64                             `json:"started_sequence"`
	TerminalSequence uint64                             `json:"terminal_sequence"`
	Status           string                             `json:"status"`
	RecordedRead     *BuilderParallelTeamRecordedReadV1 `json:"recorded_read,omitempty"`
}
type BuilderParallelTeamRunEvidenceV1 struct {
	StepID         string                          `json:"step_id"`
	RunID          domain.RunID                    `json:"run_id"`
	Sequence       uint64                          `json:"sequence"`
	EventHash      string                          `json:"event_hash"`
	AnswerDigest   string                          `json:"answer_digest"`
	ModelAttempts  int                             `json:"model_attempts"`
	StartedReads   int                             `json:"started_reads"`
	SucceededReads int                             `json:"succeeded_reads"`
	Usage          BuilderParallelTeamUsageV1      `json:"usage"`
	ReadPaths      []BuilderParallelTeamReadPathV1 `json:"read_paths"`
	PathsComplete  bool                            `json:"paths_complete"`
}

const (
	builderParallelTeamEvidenceMaxEventsV1  = 512
	builderParallelTeamEvidenceMaxPayloadV1 = 1024 * 1024
	builderParallelTeamEvidenceMaxBytesV1   = 8 * 1024 * 1024
	builderParallelTeamEvidenceMaxPathsV1   = 64
	// Also leaves ample headroom to sum three independently bounded runs.
	builderParallelTeamEvidenceMaxTokensV1 = int64(1 << 40)
)

var builderParallelTeamPathCharsV1 = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
var builderParallelTeamReadDigestV1 = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var builderParallelTeamOperationIDV1 = regexp.MustCompile(`^op_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

// Only a literal, conservative portable workspace-relative path is disclosed.
// No normalization, probing current files, expanding globs, or reading arguments refs.
func builderParallelTeamReadPathV1(raw json.RawMessage) string {
	exact, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return ""
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(exact, &fields) != nil {
		return ""
	}
	for k := range fields {
		switch k {
		case "path", "offset", "limit", "start_line", "line_count":
		default:
			return ""
		}
	}
	var p string
	if json.Unmarshal(fields["path"], &p) != nil || len(p) == 0 || len(p) > 512 || path.Clean(p) != p ||
		strings.HasPrefix(p, "/") || !builderParallelTeamPathCharsV1.MatchString(p) ||
		!bytes.Equal(contract.Redact([]byte(p)), []byte(p)) {
		return ""
	}
	for _, segment := range strings.Split(p, "/") {
		// Hidden files, sensitive names, aliases and Windows device spellings are omitted.
		name := strings.ToLower(strings.SplitN(segment, ".", 2)[0])
		if segment == "" || strings.HasPrefix(segment, ".") || strings.HasSuffix(segment, ".") ||
			contract.SensitiveKey(segment) || name == "con" || name == "prn" || name == "aux" || name == "nul" ||
			(strings.HasPrefix(name, "com") || strings.HasPrefix(name, "lpt")) && len(name) == 4 && name[3] >= '0' && name[3] <= '9' {
			return ""
		}
	}
	return p
}

type builderParallelTeamAttemptV1 struct {
	turn     domain.TurnID
	terminal bool
}
type builderParallelTeamOperationV1 struct {
	turn               domain.TurnID
	tool, path, status string
	started, terminal  uint64
	recorded           *BuilderParallelTeamRecordedReadV1
}

func builderParallelTeamUsageV1(raw json.RawMessage) (BuilderParallelTeamTokenUsageV1, bool) {
	var u struct {
		Input  *int64 `json:"prompt_tokens"`
		Output *int64 `json:"completion_tokens"`
		Total  *int64 `json:"total_tokens"`
	}
	exact, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil || json.Unmarshal(exact, &u) != nil || u.Input == nil || u.Output == nil || u.Total == nil ||
		*u.Input < 0 || *u.Output < 0 || *u.Total < 0 || *u.Input > builderParallelTeamEvidenceMaxTokensV1 ||
		*u.Output > builderParallelTeamEvidenceMaxTokensV1 || *u.Total > builderParallelTeamEvidenceMaxTokensV1 ||
		*u.Input > math.MaxInt64-*u.Output || *u.Input+*u.Output != *u.Total {
		return BuilderParallelTeamTokenUsageV1{}, false
	}
	return BuilderParallelTeamTokenUsageV1{*u.Input, *u.Output, *u.Total}, true
}

// Read only selected metadata from the existing inline terminal event, not a
// result artifact or current file. Missing/invalid coordinates cannot invent
// a digest or full-file observation; the path itself may still be known.
func builderParallelTeamObservedPathV1(raw json.RawMessage, o *builderParallelTeamOperationV1) bool {
	exact, err := canonicaljson.NormalizeObjectMembers(raw)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(exact, &fields) != nil {
		return false
	}
	for k := range fields {
		switch k {
		case "ok", "code", "data", "preview", "truncated", "bytes", "sha256", "result_ref", "is_error":
		default:
			return false
		}
	}
	var dataFields map[string]json.RawMessage
	if json.Unmarshal(fields["data"], &dataFields) != nil || dataFields == nil {
		return false
	}
	for k := range dataFields {
		// Exact known read_file output members: encoding/json struct decoding
		// otherwise treats case-folded aliases as equivalent and can overwrite
		// the recorded spelling with a conflicting value.
		switch k {
		case "path", "content", "total_bytes", "offset", "limit":
		default:
			return false
		}
	}
	var result struct {
		OK        bool   `json:"ok"`
		Code      string `json:"code"`
		Bytes     *int64 `json:"bytes"`
		SHA256    string `json:"sha256"`
		Truncated *bool  `json:"truncated"`
		Data      struct {
			Path       string `json:"path"`
			TotalBytes *int64 `json:"total_bytes"`
			Offset     *int64 `json:"offset"`
			Limit      *int64 `json:"limit"`
		} `json:"data"`
	}
	if json.Unmarshal(exact, &result) != nil || !result.OK || o.path == "" || result.Data.Path != o.path {
		return false
	}
	d := result.Data
	const max = int64(1<<53 - 1)
	if result.Code == "ok" && builderParallelTeamReadDigestV1.MatchString(result.SHA256) &&
		result.Bytes != nil && d.TotalBytes != nil && d.Offset != nil && d.Limit != nil && result.Truncated != nil &&
		*result.Bytes == *d.TotalBytes && *d.TotalBytes >= 0 && *d.TotalBytes <= max &&
		*d.Offset >= 0 && *d.Offset <= *d.TotalBytes && *d.Limit >= 0 && *d.Limit <= max &&
		*result.Truncated == (*d.Limit < *d.TotalBytes-*d.Offset) {
		o.recorded = &BuilderParallelTeamRecordedReadV1{FullFileSHA256: result.SHA256, TotalBytes: *d.TotalBytes, Offset: *d.Offset, Limit: *d.Limit, Truncated: *result.Truncated}
	}
	return true
}

// Input must be the original, already scope/link-verified Run used for
// the caller's current Join recorded-event evidence. No artifact body is read. Independently recheck its exact terminal
// head and replay; telemetry alone is not a Run authority.
func projectBuilderParallelTeamRunEvidenceV1(view BuilderAgentParallelRootViewV1, events []domain.Event) (BuilderParallelTeamRunEvidenceV1, error) {
	bad := func() (BuilderParallelTeamRunEvidenceV1, error) {
		return BuilderParallelTeamRunEvidenceV1{}, ErrStateCorrupt
	}
	if view.Status != "succeeded" || len(events) == 0 || len(events) > builderParallelTeamEvidenceMaxEventsV1 ||
		view.Sequence != events[len(events)-1].Seq || view.EventHash != events[len(events)-1].EventHash ||
		events[len(events)-1].Type != domain.EventRunCompleted {
		return bad()
	}
	payloadBytes := 0
	for _, e := range events {
		if len(e.Payload) > builderParallelTeamEvidenceMaxPayloadV1 || len(e.Payload) > builderParallelTeamEvidenceMaxBytesV1-payloadBytes {
			return bad()
		}
		payloadBytes += len(e.Payload)
	}
	p, err := domain.Replay(events)
	if err != nil || p.ID != view.RunID || p.State != domain.RunCompleted ||
		p.LastAssistantMessage == "" || workflow.BuilderAgentParallelGoalDigestV1(p.LastAssistantMessage) != view.ResponseDigest ||
		p.PendingApproval != nil || p.PendingOperation != nil {
		return bad()
	}
	out := BuilderParallelTeamRunEvidenceV1{StepID: view.StepID, RunID: view.RunID, Sequence: view.Sequence, EventHash: view.EventHash,
		AnswerDigest: view.ResponseDigest, ReadPaths: []BuilderParallelTeamReadPathV1{}, PathsComplete: true}
	attempts := map[domain.AttemptID]*builderParallelTeamAttemptV1{}
	ops := map[domain.OperationID]*builderParallelTeamOperationV1{}
	started := []domain.OperationID{}
	for _, e := range events {
		switch e.Type {
		case domain.EventModelRequestStarted:
			if e.AttemptID == nil || *e.AttemptID == "" || e.TurnID == nil || *e.TurnID == "" || attempts[*e.AttemptID] != nil {
				return bad()
			}
			attempts[*e.AttemptID] = &builderParallelTeamAttemptV1{turn: *e.TurnID}
			out.ModelAttempts++
			out.Usage.MissingAttempts++
		case domain.EventModelResponseFinished, domain.EventModelRequestFailed:
			if e.AttemptID == nil || e.TurnID == nil {
				return bad()
			}
			a := attempts[*e.AttemptID]
			if a == nil || a.terminal || a.turn != *e.TurnID {
				return bad()
			}
			a.terminal = true
			if e.Type == domain.EventModelRequestFailed {
				continue
			}
			exact, err := canonicaljson.NormalizeObjectMembers(e.Payload)
			var r struct {
				Usage     json.RawMessage `json:"usage"`
				Estimated bool            `json:"usage_estimated"`
			}
			if err != nil || json.Unmarshal(exact, &r) != nil {
				return bad()
			}
			if r.Estimated {
				out.Usage.EstimatedAttempts++
				out.Usage.MissingAttempts--
			} else if u, ok := builderParallelTeamUsageV1(r.Usage); ok {
				out.Usage.ReportedAttempts++
				out.Usage.MissingAttempts--
				out.Usage.ProviderReported.Input += u.Input
				out.Usage.ProviderReported.Output += u.Output
				out.Usage.ProviderReported.Total += u.Total
			}
		case domain.EventToolCallProposed:
			if e.OperationID == nil || *e.OperationID == "" || e.TurnID == nil || ops[*e.OperationID] != nil {
				return bad()
			}
			exact, err := canonicaljson.NormalizeObjectMembers(e.Payload)
			var r struct {
				Tool      string          `json:"tool_name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err != nil || json.Unmarshal(exact, &r) != nil || !builderParallelToolV1(r.Tool) {
				return bad()
			}
			o := &builderParallelTeamOperationV1{turn: *e.TurnID, tool: r.Tool}
			if r.Tool == "read_file" {
				o.path = builderParallelTeamReadPathV1(r.Arguments)
			}
			ops[*e.OperationID] = o
		case domain.EventOperationStarted, domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled:
			if e.OperationID == nil || e.TurnID == nil {
				return bad()
			}
			o := ops[*e.OperationID]
			exact, err := canonicaljson.NormalizeObjectMembers(e.Payload)
			var r struct {
				Tool       string          `json:"tool_name"`
				SideEffect string          `json:"side_effect_class"`
				Result     json.RawMessage `json:"result"`
			}
			if err != nil || json.Unmarshal(exact, &r) != nil || o == nil || o.turn != *e.TurnID || o.tool != r.Tool || o.terminal != 0 {
				return bad()
			}
			if e.Type == domain.EventOperationStarted {
				if o.started != 0 || r.SideEffect != "none" {
					return bad()
				}
				o.started = e.Seq
				started = append(started, *e.OperationID)
				out.StartedReads++
			} else {
				// Policy/preparation can fail before physical start; never report that as a read.
				o.terminal = e.Seq
				switch e.Type {
				case domain.EventOperationSucceeded:
					if o.started == 0 {
						return bad()
					}
					o.status = "succeeded"
					out.SucceededReads++
					if o.tool == "read_file" {
						// A successfully read file can resolve a symlink or an alias.
						// Only an exact literal agreement with the observed result path
						// makes this safe path row available. Never resolve it today.
						if !builderParallelTeamObservedPathV1(r.Result, o) {
							o.path = ""
						}
					}
				case domain.EventOperationFailed:
					o.status = "failed"
				case domain.EventOperationCancelled:
					o.status = "cancelled"
				}
			}
		}
	}
	if out.ModelAttempts != view.ModelAttempts || out.SucceededReads != view.Reads {
		return bad()
	}
	for _, id := range started {
		o := ops[id]
		if o.terminal == 0 {
			return bad()
		}
		if o.tool != "read_file" {
			continue
		}
		if o.path == "" || !builderParallelTeamOperationIDV1.MatchString(string(id)) || len(out.ReadPaths) == builderParallelTeamEvidenceMaxPathsV1 {
			out.PathsComplete = false
			continue
		}
		if o.status == "succeeded" && o.recorded == nil {
			out.PathsComplete = false
		}
		out.ReadPaths = append(out.ReadPaths, BuilderParallelTeamReadPathV1{ToolName: o.tool, Path: o.path, OperationID: id, StartedSequence: o.started, TerminalSequence: o.terminal, Status: o.status, RecordedRead: o.recorded})
	}
	return out, nil
}
