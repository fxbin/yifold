package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const ContainedMCPLifecycleObservationVersion = 1
const ContainedMCPLifecycleObservedRunning = "running_observed"
const ContainedMCPLifecycleObservedReaped = "reaped_observed"
const MaxContainedMCPLifecycleFacts = 32

var containedMCPLifecycleDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var containedMCPLifecycleServer = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
var containedMCPLifecycleAlias = regexp.MustCompile(`^mcp__[A-Za-z0-9_]{1,32}__[A-Za-z0-9_]+_[0-9a-f]{8}$`)

func ValidContainedMCPLifecycleDigest(value string) bool {
	return containedMCPLifecycleDigest.MatchString(value) && strings.Trim(value[7:], "0") != ""
}

// ContainedMCPLifecycleFact 是可信本机执行器已观察的有限宿主生命周期事实。
// 不携带原容器ID、完整 inspect 内容、路径、参数、原响应或凭据；不授予权限或验收。
type ContainedMCPLifecycleFact struct {
	SessionDigest            string `json:"session_digest"`
	Server                   string `json:"server"`
	ImageID                  string `json:"image_id"`
	Stage                    string `json:"stage"`
	PrestartInspectionSHA256 string `json:"prestart_inspection_sha256"`
	RunningInspectionSHA256  string `json:"running_inspection_sha256"`
	TerminalInspectionSHA256 string `json:"terminal_inspection_sha256,omitempty"`
}

// ContainedMCPLifecycleObservation 是专属、版本化、有界的 MCP 观察合同；
// 不是任意 host metadata 通道，不从 ToolResult.Data 解析。
type ContainedMCPLifecycleObservation struct {
	Version int                         `json:"version"`
	Facts   []ContainedMCPLifecycleFact `json:"facts"`
}

func (f ContainedMCPLifecycleFact) valid(stage string) bool {
	if f.Stage != stage || !containedMCPLifecycleServer.MatchString(f.Server) || !ValidContainedMCPLifecycleDigest(f.SessionDigest) || !ValidContainedMCPLifecycleDigest(f.ImageID) || !ValidContainedMCPLifecycleDigest(f.PrestartInspectionSHA256) || !ValidContainedMCPLifecycleDigest(f.RunningInspectionSHA256) {
		return false
	}
	if stage == ContainedMCPLifecycleObservedReaped {
		return ValidContainedMCPLifecycleDigest(f.TerminalInspectionSHA256)
	}
	return stage == ContainedMCPLifecycleObservedRunning && f.TerminalInspectionSHA256 == ""
}

// ValidatedCloneForTool 仅接受当前固定工具的证据形状，并复制不变快照。
// 调用者仍须确认真实原 operation success；验证通过不表示原事实真实性。
func (o *ContainedMCPLifecycleObservation) ValidatedCloneForTool(name string) *ContainedMCPLifecycleObservation {
	if o == nil || o.Version != ContainedMCPLifecycleObservationVersion || len(o.Facts) == 0 || len(o.Facts) > MaxContainedMCPLifecycleFacts {
		return nil
	}
	stage := ContainedMCPLifecycleObservedRunning
	if name == "mcp_close" {
		stage = ContainedMCPLifecycleObservedReaped
	} else if name != "mcp_discover" && !strings.HasPrefix(name, "mcp__") {
		return nil
	}
	if stage == ContainedMCPLifecycleObservedRunning && len(o.Facts) != 1 {
		return nil
	}
	seen := make(map[string]struct{}, len(o.Facts))
	previous := ""
	for _, f := range o.Facts {
		if !f.valid(stage) {
			return nil
		}
		if strings.HasPrefix(name, "mcp__") && (!containedMCPLifecycleAlias.MatchString(name) || len(name) > 64 || !strings.HasPrefix(name, "mcp__"+strings.ReplaceAll(f.Server, "-", "_")+"__")) {
			return nil
		}
		key := f.Server + "\x00" + f.SessionDigest
		if previous != "" && key <= previous {
			return nil
		}
		previous = key
		if _, ok := seen[f.SessionDigest]; ok {
			return nil
		}
		seen[f.SessionDigest] = struct{}{}
	}
	return &ContainedMCPLifecycleObservation{Version: o.Version, Facts: slices.Clone(o.Facts)}
}

const containedMCPLifecycleObservationField = "contained_mcp_lifecycle_observation"

// Ignore legacy events without the field. For the new dedicated observation,
// reject duplicate/ambiguous original event objects before normalization.
func validateContainedMCPDraftAmbiguity(raw json.RawMessage) error {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return nil
	} // legacy normalizer handles malformed input.
	if _, present := object[containedMCPLifecycleObservationField]; !present {
		return nil
	}
	if _, e := normalizeContainedMCPObject(raw); e != nil {
		return fmt.Errorf("contained MCP terminal observation requires unambiguous payload")
	}
	return nil
}

// normalizeContainedMCPObject is deliberately local to the dedicated event
// shape. Domain remains independent from infrastructure packages; unlike the
// legacy event normalizer, this new optional proof rejects duplicate members
// recursively before any map/typed decoding can discard them.
func normalizeContainedMCPObject(raw []byte) ([]byte, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, fmt.Errorf("invalid contained MCP object")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := scanContainedMCPValue(decoder); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing contained MCP object data")
	}
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil || object == nil {
		return nil, fmt.Errorf("expected contained MCP object")
	}
	return json.Marshal(object)
}

func scanContainedMCPValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, container := token.(json.Delim)
	if !container {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]struct{}{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			key, ok := keyToken.(string)
			if err != nil || !ok {
				return fmt.Errorf("invalid contained MCP object member")
			}
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate contained MCP object member")
			}
			seen[key] = struct{}{}
			if err := scanContainedMCPValue(decoder); err != nil {
				return err
			}
		}
	case '[':
		for decoder.More() {
			if err := scanContainedMCPValue(decoder); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unexpected contained MCP object delimiter")
	}
	_, err = decoder.Token()
	return err
}

func exactContainedMCPObject(raw json.RawMessage, target any) bool {
	actual, e := normalizeContainedMCPObject(raw)
	if e != nil || json.Unmarshal(raw, target) != nil {
		return false
	}
	encoded, e := json.Marshal(target)
	if e != nil {
		return false
	}
	expected, e := normalizeContainedMCPObject(encoded)
	return e == nil && bytes.Equal(actual, expected)
}

// ValidateContainedMCPLifecycleTerminal 只验证原成功事件的封闭结构和结果对应关系。
// 它不推断实际容器状态或更改任何操作授权；跨原事件的配对另由冷读核对。
func ValidateContainedMCPLifecycleTerminal(raw json.RawMessage, object map[string]json.RawMessage) error {
	observation, present := object[containedMCPLifecycleObservationField]
	if !present {
		return nil
	}
	fail := func() error { return fmt.Errorf("invalid contained MCP original terminal observation") }
	if e := validateContainedMCPDraftAmbiguity(raw); e != nil {
		return fail()
	}
	var name string
	var o ContainedMCPLifecycleObservation
	var result struct {
		OK        bool            `json:"ok"`
		Code      string          `json:"code"`
		Truncated *bool           `json:"truncated"`
		Data      json.RawMessage `json:"data"`
	}
	if json.Unmarshal(object["tool_name"], &name) != nil || !exactContainedMCPObject(observation, &o) || o.ValidatedCloneForTool(name) == nil || json.Unmarshal(object["result"], &result) != nil || !result.OK || result.Code != "ok" || result.Truncated == nil || *result.Truncated {
		return fail()
	}
	if name == "mcp_close" {
		var closed struct {
			ClientSessionsClosed     int `json:"client_sessions_closed"`
			RemoteReleaseUnsupported int `json:"remote_release_unsupported"`
		}
		if !exactContainedMCPObject(result.Data, &closed) || closed.ClientSessionsClosed != len(o.Facts) || closed.RemoteReleaseUnsupported != 0 {
			return fail()
		}
	}
	return nil
}
