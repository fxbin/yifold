// [INPUT]: 已核对的单次助手探测编号、选择身份、固定物理请求上限。
// [OUTPUT]: 独占耐久领取、每程发送前的意图及严格关联证据冷读。
// [POS]: 仅保存脱敏事实；已有或不确定领取不能重发，不自动准入。
package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

// AssistantProbeLeg 仅记录已经在本机观察到的单程计量；未知用量不能当成零。
type AssistantProbeLeg struct {
	Request      int  `json:"request"`
	InputTokens  int  `json:"input_tokens"`
	OutputTokens int  `json:"output_tokens"`
	TotalTokens  int  `json:"total_tokens"`
	UsageKnown   bool `json:"usage_known"`
}

type AssistantProbeObservation struct {
	Result              string              `json:"result"`
	RequestCount        int                 `json:"request_count"`
	Legs                []AssistantProbeLeg `json:"legs"`
	EvidenceFingerprint string              `json:"evidence_fingerprint,omitempty"`
}

// AssistantProbeReceipt 的意图数不表示实际请求、送达或计费。未确认结果没有观察结论。
type AssistantProbeReceipt struct {
	ProbeID       string                     `json:"probe_id"`
	PreviewDigest string                     `json:"preview_digest"`
	State         string                     `json:"state"`
	ReservedLegs  int                        `json:"reserved_legs"`
	Observation   *AssistantProbeObservation `json:"observation,omitempty"`
}

const (
	assistantProbeReceiptLimit = 4 << 10
	assistantProbeClaimName    = "claim.json"
	assistantProbeResultName   = "result.json"
)

var assistantProbeAttemptID = regexp.MustCompile(`^attempt_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

type assistantProbeClaim struct {
	ProbeID, PreviewDigest, ProfileFingerprint, WorkspaceHash string
	Selection                                                 contract.ProviderSelection
	MaxRequests, PerInput, TotalInput, PerOutput, TotalOutput int
	CreatedAt                                                 time.Time
}

type assistantProbeLegIntent struct {
	ProbeID, ClaimDigest string
	Ordinal              int
	AttemptID            domain.AttemptID
	At                   time.Time
}

type assistantProbeResult struct {
	ProbeID, ClaimDigest, State string
	LegDigests                  []string
	Observation                 AssistantProbeObservation
	FinishedAt                  time.Time
}

type assistantProbeReservation struct {
	mu                    sync.Mutex
	dir                   string
	base, receipt         *os.Root
	baseInfo, receiptInfo os.FileInfo
	claim                 assistantProbeClaim
	claimBytes            []byte
	poisoned              bool
}

func probePrivateDirectory(info os.FileInfo) bool {
	return info != nil && info.IsDir() && (runtime.GOOS == "windows" || info.Mode().Perm() == 0700)
}

func probePrivateFile(info os.FileInfo, limit int) bool {
	return info != nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= int64(limit) && (runtime.GOOS == "windows" || info.Mode().Perm() == 0600)
}

// 新建祖先目录时同时同步其父目录。同步失败时不允许任何探测请求。
func ensureAssistantProbeDirectory(path string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.IsDir() {
			return ErrStateCorrupt
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(path)
	if parent == path {
		return ErrStateCorrupt
	}
	if err := ensureAssistantProbeDirectory(parent); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return ErrStateCorrupt
	}
	p, err := os.Open(parent)
	if err != nil {
		return err
	}
	return errors.Join(p.Sync(), p.Close())
}

func syncAssistantProbeDir(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func openAssistantProbeRoot(dir string) (*os.Root, os.FileInfo, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, err
	}
	if !probePrivateDirectory(info) {
		return nil, nil, ErrStateCorrupt
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, ErrStateCorrupt
	}
	opened, err := root.Stat(".")
	if err != nil || !probePrivateDirectory(opened) || !os.SameFile(info, opened) {
		_ = root.Close()
		return nil, nil, ErrStateCorrupt
	}
	return root, info, nil
}

func openAssistantProbeChild(parent *os.Root, name string) (*os.Root, os.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !probePrivateDirectory(info) {
		return nil, nil, ErrStateCorrupt
	}
	root, err := parent.OpenRoot(name)
	if err != nil {
		return nil, nil, ErrStateCorrupt
	}
	opened, err := root.Stat(".")
	if err != nil || !probePrivateDirectory(opened) || !os.SameFile(info, opened) {
		_ = root.Close()
		return nil, nil, ErrStateCorrupt
	}
	return root, info, nil
}

func probeRootCurrent(root *os.Root, path string, expected os.FileInfo) bool {
	if root == nil || expected == nil {
		return false
	}
	a, ae := root.Stat(".")
	b, be := os.Lstat(path)
	return ae == nil && be == nil && probePrivateDirectory(a) && probePrivateDirectory(b) && os.SameFile(expected, a) && os.SameFile(expected, b)
}

func probeChildCurrent(parent, child *os.Root, name string, expected os.FileInfo) bool {
	if parent == nil || child == nil || expected == nil {
		return false
	}
	a, ae := child.Stat(".")
	b, be := parent.Lstat(name)
	return ae == nil && be == nil && probePrivateDirectory(a) && probePrivateDirectory(b) && os.SameFile(expected, a) && os.SameFile(expected, b)
}

func (h *assistantProbeReservation) current() bool {
	return probeRootCurrent(h.base, h.dir, h.baseInfo) && probeChildCurrent(h.base, h.receipt, h.claim.ProbeID, h.receiptInfo)
}

// Only initial absence is a missing record; a raced disappearance/changed descriptor is corruption.
func readAssistantProbeBytes(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	return readAssistantProbeBytesPinned(root, name, info)
}

func readAssistantProbeBytesPinned(root *os.Root, name string, info os.FileInfo) ([]byte, error) {
	return readAssistantPrivateBytesPinned(root, name, info, assistantProbeReceiptLimit)
}

// Shared bounded private-file descriptor read for the probe receipt and admission decision store.
func readAssistantPrivateBytesPinned(root *os.Root, name string, info os.FileInfo, limit int) ([]byte, error) {
	if !probePrivateFile(info, limit) {
		return nil, ErrStateCorrupt
	}
	f, err := openAssistantData(root, name)
	if err != nil {
		return nil, ErrStateCorrupt
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !probePrivateFile(opened, limit) || !os.SameFile(info, opened) || opened.Size() != info.Size() || !opened.ModTime().Equal(info.ModTime()) {
		return nil, ErrStateCorrupt
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(raw) > limit || int64(len(raw)) != opened.Size() {
		return nil, ErrStateCorrupt
	}
	after, err := f.Stat()
	if err != nil || !probePrivateFile(after, limit) || !os.SameFile(opened, after) || after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) {
		return nil, ErrStateCorrupt
	}
	last, err := root.Lstat(name)
	if err != nil || !probePrivateFile(last, limit) || !os.SameFile(opened, last) || last.Size() != opened.Size() || !last.ModTime().Equal(opened.ModTime()) {
		return nil, ErrStateCorrupt
	}
	return raw, nil
}

func readAssistantProbeRecord[T any](root *os.Root, name string) (T, []byte, error) {
	var envelope assistantCheckpoint[T]
	raw, err := readAssistantProbeBytes(root, name)
	if err != nil {
		return envelope.Value, nil, err
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return envelope.Value, nil, ErrStateCorrupt
	}
	canonical, err := checkpointBytes(name, envelope.Value)
	if err != nil || !bytes.Equal(raw, canonical) {
		return envelope.Value, nil, ErrStateCorrupt
	}
	return envelope.Value, raw, nil
}

func writeAssistantProbeRecord[T any](root *os.Root, name string, value T) ([]byte, error) {
	raw, err := checkpointBytes(name, value)
	if err != nil || len(raw) == 0 || len(raw) > assistantProbeReceiptLimit {
		return nil, ErrStateCorrupt
	}
	// Exclusive file creation plus file and directory fsync; never remove or replace a partial receipt.
	if err = writeResidentReceipt(root, name, raw); err != nil {
		return nil, err
	}
	actual, err := readAssistantProbeBytes(root, name)
	if err != nil || !bytes.Equal(raw, actual) {
		return nil, ErrStateCorrupt
	}
	return raw, nil
}

func validAssistantProbeClaim(c assistantProbeClaim, id string) bool {
	return c.ProbeID == id && validAssistantProbeID(id) && contract.ValidEvidenceDigest(c.PreviewDigest) && contract.ValidEvidenceDigest(c.ProfileFingerprint) && contract.ValidEvidenceDigest(c.WorkspaceHash) && c.MaxRequests == 2 && c.PerInput > 0 && c.PerInput <= 4096 && c.TotalInput == 2*c.PerInput && c.PerOutput > 0 && c.PerOutput <= 1024 && c.TotalOutput == 2*c.PerOutput && !c.CreatedAt.IsZero() && c.Selection.SchemaVersion == 1 && c.Selection.ProviderID != "" && c.Selection.ProtocolID != "" && c.Selection.ModelRef != "" && contract.ValidEvidenceDigest(c.Selection.EndpointDigest)
}

// reserveAssistantProbe 只有显式确认前置核对通过才调用；目录本身就是一次性 tombstone。
// 即使在创建目录后、写 claim 前崩溃，也永不补领该编号。
func reserveAssistantProbe(state string, plan AssistantProbePlan, profile contract.ResolvedProviderProfile) (*assistantProbeReservation, error) {
	if !validAssistantProbeID(plan.ProbeID) || plan.Status != "reviewable" || !contract.ValidEvidenceDigest(plan.PreviewDigest) || plan.MaxRequests != 2 || plan.ProviderID != profile.Selection.ProviderID || plan.ProviderID+"/"+plan.Model != profile.Selection.ModelRef || plan.Protocol != profile.Selection.ProtocolID || plan.EndpointIdentity != profile.Selection.EndpointDigest {
		return nil, ErrTaskConflict
	}
	fp, err := profile.Fingerprint()
	if err != nil {
		return nil, err
	}
	dir, err := assistantRoot(state)
	if err != nil {
		return nil, err
	}
	if err = ensureAssistantProbeDirectory(dir); err != nil {
		return nil, err
	}
	base, baseInfo, err := openAssistantProbeRoot(dir)
	if err != nil {
		return nil, err
	}
	h := &assistantProbeReservation{dir: dir, base: base, baseInfo: baseInfo}
	fail := func(e error) (*assistantProbeReservation, error) { _ = h.Close(); return nil, e }
	hash, err := WorkspaceHash(dir, config.Defaults())
	if err != nil {
		return fail(err)
	}
	h.claim = assistantProbeClaim{ProbeID: plan.ProbeID, PreviewDigest: plan.PreviewDigest, ProfileFingerprint: fp, WorkspaceHash: hash, Selection: profile.Selection, MaxRequests: plan.MaxRequests, PerInput: plan.PerRequestMaxInputTokens, TotalInput: plan.TotalMaxInputTokens, PerOutput: plan.PerRequestMaxOutputTokens, TotalOutput: plan.TotalMaxOutputTokens, CreatedAt: time.Now().UTC()}
	if !validAssistantProbeClaim(h.claim, plan.ProbeID) || !probeRootCurrent(base, dir, baseInfo) {
		return fail(ErrTaskConflict)
	}
	if err = base.Mkdir(plan.ProbeID, 0700); err != nil {
		return fail(errors.New("probe reservation already exists or is uncertain; no repeat"))
	}
	if err = syncAssistantProbeDir(base); err != nil {
		return fail(err)
	}
	h.receipt, h.receiptInfo, err = openAssistantProbeChild(base, plan.ProbeID)
	if err != nil || !h.current() {
		return fail(ErrStateCorrupt)
	}
	h.claimBytes, err = writeAssistantProbeRecord(h.receipt, assistantProbeClaimName, h.claim)
	if err != nil || !h.current() {
		return fail(ErrStateCorrupt)
	}
	return h, nil
}

func (h *assistantProbeReservation) Root() string { return h.dir }
func (h *assistantProbeReservation) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var err error
	if h.receipt != nil {
		err = h.receipt.Close()
		h.receipt = nil
	}
	if h.base != nil {
		err = errors.Join(err, h.base.Close())
		h.base = nil
	}
	return err
}

func assistantProbeLegName(i int) string { return fmt.Sprintf("leg-%d.json", i) }
func (h *assistantProbeReservation) checkClaim() error {
	if !h.current() {
		return ErrStateCorrupt
	}
	claim, raw, err := readAssistantProbeRecord[assistantProbeClaim](h.receipt, assistantProbeClaimName)
	if err != nil || claim != h.claim || !bytes.Equal(h.claimBytes, raw) {
		return ErrStateCorrupt
	}
	return nil
}

// 顺序、不同attempt和claim的原始摘要已固化；任何第二次领取或超出2程一律拒绝。
func probeReadLegs(root *os.Root, c assistantProbeClaim, claimDigest string) ([]assistantProbeLegIntent, []string, error) {
	legs := []assistantProbeLegIntent{}
	digests := []string{}
	for i := 1; i <= 2; i++ {
		leg, raw, err := readAssistantProbeRecord[assistantProbeLegIntent](root, assistantProbeLegName(i))
		if errors.Is(err, os.ErrNotExist) {
			if i == 1 {
				if _, e := root.Lstat(assistantProbeLegName(2)); !errors.Is(e, os.ErrNotExist) {
					return legs, digests, ErrStateCorrupt
				}
			}
			break
		}
		if err != nil || leg.ProbeID != c.ProbeID || leg.ClaimDigest != claimDigest || leg.Ordinal != i || !assistantProbeAttemptID.MatchString(string(leg.AttemptID)) || leg.At.Before(c.CreatedAt) || (i == 2 && (leg.AttemptID == legs[0].AttemptID || leg.At.Before(legs[0].At))) {
			return legs, digests, ErrStateCorrupt
		}
		legs = append(legs, leg)
		digests = append(digests, residentDigest(raw))
	}
	return legs, digests, nil
}

func (h *assistantProbeReservation) recordLeg(ordinal int, id domain.AttemptID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.poisoned || ordinal < 1 || ordinal > 2 || !assistantProbeAttemptID.MatchString(string(id)) {
		return ErrTaskConflict
	}
	if h.checkClaim() != nil {
		h.poisoned = true
		return ErrTaskConflict
	}
	if _, err := h.receipt.Lstat(assistantProbeResultName); !errors.Is(err, os.ErrNotExist) {
		return ErrTaskConflict
	}
	claimDigest := residentDigest(h.claimBytes)
	legs, _, err := probeReadLegs(h.receipt, h.claim, claimDigest)
	if err != nil {
		h.poisoned = true
		return ErrTaskConflict
	}
	if len(legs)+1 != ordinal || (len(legs) > 0 && legs[0].AttemptID == id) {
		return ErrTaskConflict
	}
	leg := assistantProbeLegIntent{ProbeID: h.claim.ProbeID, ClaimDigest: claimDigest, Ordinal: ordinal, AttemptID: id, At: time.Now().UTC()}
	if leg.At.Before(h.claim.CreatedAt) || (len(legs) > 0 && leg.At.Before(legs[0].At)) {
		return ErrTaskConflict
	}
	if _, err = writeAssistantProbeRecord(h.receipt, assistantProbeLegName(ordinal), leg); err != nil || !h.current() {
		h.poisoned = true
		return ErrStateCorrupt
	}
	return nil
}

func validAssistantProbeObservation(c assistantProbeClaim, legs int, o AssistantProbeObservation, state string) bool {
	if o.RequestCount < 0 || o.RequestCount > legs || legs > 2 || o.Legs == nil || len(o.Legs) > o.RequestCount {
		return false
	}
	if state == "completed" {
		if o.Result != "pass" || legs != 2 || o.RequestCount != 2 || len(o.Legs) != 2 || !contract.ValidEvidenceDigest(o.EvidenceFingerprint) {
			return false
		}
	} else if state != "failed" || (o.Result != "fail" && o.Result != "inconclusive") {
		return false
	}
	if o.EvidenceFingerprint != "" && !contract.ValidEvidenceDigest(o.EvidenceFingerprint) {
		return false
	}
	last, remainingInput, remainingOutput := 0, c.TotalInput, c.TotalOutput
	for _, leg := range o.Legs {
		if leg.Request <= last || leg.Request > o.RequestCount || leg.InputTokens < 0 || leg.OutputTokens < 0 || leg.TotalTokens < 0 || leg.OutputTokens > leg.TotalTokens || leg.InputTokens != leg.TotalTokens-leg.OutputTokens {
			return false
		}
		last = leg.Request
		if !leg.UsageKnown && (leg.InputTokens != 0 || leg.OutputTokens != 0 || leg.TotalTokens != 0) {
			return false
		}
		if state == "completed" {
			if !leg.UsageKnown || leg.InputTokens > c.PerInput || leg.OutputTokens > c.PerOutput || leg.InputTokens > remainingInput || leg.OutputTokens > remainingOutput {
				return false
			}
			remainingInput -= leg.InputTokens
			remainingOutput -= leg.OutputTokens
		}
	}
	return true
}

// Content-addressed evidence uses the existing provider on-disk canonical JSON format;
// pin every directory and bounded regular file before decoding so a FIFO/symlink cannot block cold reads.
func readAssistantProbeEvidence(root *os.Root, c assistantProbeClaim, result assistantProbeResult) error {
	if result.Observation.EvidenceFingerprint == "" {
		if result.State == "completed" {
			return ErrStateCorrupt
		}
		return nil
	}
	parts := []string{"workspaces", safeWorkspaceDir(c.WorkspaceHash), "provider", "evidence"}
	opened := []*os.Root{root}
	infos := []os.FileInfo{}
	defer func() {
		for i := len(opened) - 1; i > 0; i-- {
			_ = opened[i].Close()
		}
	}()
	for _, part := range parts {
		child, info, err := openAssistantProbeChild(opened[len(opened)-1], part)
		if err != nil {
			return ErrStateCorrupt
		}
		opened = append(opened, child)
		infos = append(infos, info)
	}
	name := safeWorkspaceDir(result.Observation.EvidenceFingerprint) + ".json"
	raw, err := readAssistantProbeBytes(opened[len(opened)-1], name)
	if err != nil {
		return ErrStateCorrupt
	}
	var ev provider.ProviderProbeEvidence
	if json.Unmarshal(raw, &ev) != nil {
		return ErrStateCorrupt
	}
	canonical, err := json.Marshal(ev)
	if err != nil || !bytes.Equal(raw, append(canonical, '\n')) {
		return ErrStateCorrupt
	}
	fp, err := ev.ComputeFingerprint()
	if err != nil || fp != result.Observation.EvidenceFingerprint || ev.EvidenceFingerprint != fp || ev.Selection != c.Selection || ev.ProbedAt.Before(c.CreatedAt) || ev.ProbedAt.After(result.FinishedAt) {
		return ErrStateCorrupt
	}
	if result.State == "completed" && (ev.Outcome != provider.EvidenceOutcomeCompleted || ev.Observations.ToolRoundtrip != provider.RoundtripOK || ev.Observations.UsageStreamed != provider.ObservationObservedTrue) {
		return ErrStateCorrupt
	}
	for i, part := range parts {
		if !probeChildCurrent(opened[i], opened[i+1], part, infos[i]) {
			return ErrStateCorrupt
		}
	}
	return nil
}

func validAssistantProbeResult(c assistantProbeClaim, claimDigest string, legs []assistantProbeLegIntent, digests []string, r assistantProbeResult) bool {
	if r.ProbeID != c.ProbeID || r.ClaimDigest != claimDigest || len(r.LegDigests) != len(digests) || r.LegDigests == nil || r.FinishedAt.Before(c.CreatedAt) || !validAssistantProbeObservation(c, len(legs), r.Observation, r.State) {
		return false
	}
	for i, d := range digests {
		if r.LegDigests[i] != d || r.FinishedAt.Before(legs[i].At) {
			return false
		}
	}
	return true
}

func (h *assistantProbeReservation) finish(observation AssistantProbeObservation, state string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.poisoned {
		return ErrTaskConflict
	}
	if h.checkClaim() != nil {
		h.poisoned = true
		return ErrTaskConflict
	}
	claimDigest := residentDigest(h.claimBytes)
	legs, digests, err := probeReadLegs(h.receipt, h.claim, claimDigest)
	if err != nil {
		return err
	}
	if observation.Legs == nil {
		observation.Legs = []AssistantProbeLeg{}
	}
	r := assistantProbeResult{ProbeID: h.claim.ProbeID, ClaimDigest: claimDigest, State: state, LegDigests: digests, Observation: observation, FinishedAt: time.Now().UTC()}
	if !validAssistantProbeResult(h.claim, claimDigest, legs, digests, r) || readAssistantProbeEvidence(h.base, h.claim, r) != nil || !h.current() {
		return ErrStateCorrupt
	}
	if _, err = writeAssistantProbeRecord(h.receipt, assistantProbeResultName, r); err != nil || !h.current() {
		h.poisoned = true
		return ErrStateCorrupt
	}
	return nil
}

// The private seal is produced only by the same full cold reader as the public receipt.
// It binds the specific original claim, both durable legs, actual evidence and complete result.
type assistantProbeSeal struct {
	ProbeID, PreviewDigest, ProfileFingerprint, WorkspaceHash, ClaimDigest, ResultDigest, EvidenceFingerprint string
	Selection                                                                                                 contract.ProviderSelection
	LegDigests                                                                                                []string
	FinishedAt                                                                                                time.Time
}

type assistantProbeReadHandle struct {
	dir, id               string
	base, receipt         *os.Root
	baseInfo, receiptInfo os.FileInfo
}

func (h *assistantProbeReadHandle) current() bool {
	return probeRootCurrent(h.base, h.dir, h.baseInfo) && probeChildCurrent(h.base, h.receipt, h.id, h.receiptInfo)
}
func (h *assistantProbeReadHandle) Close() error {
	return errors.Join(h.receipt.Close(), h.base.Close())
}

// Only genuine initial absence can be returned as not_started; changed or invalid physical objects stay unconfirmed.
func openAssistantProbeReadHandle(state, id string) (*assistantProbeReadHandle, error) {
	if !validAssistantProbeID(id) {
		return nil, ErrTaskConflict
	}
	dir, err := assistantRoot(state)
	if err != nil {
		return nil, ErrStateCorrupt
	}
	base, baseInfo, err := openAssistantProbeRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		if _, last := os.Lstat(dir); errors.Is(last, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, ErrStateCorrupt
	}
	if err != nil {
		return nil, ErrStateCorrupt
	}
	receipt, receiptInfo, err := openAssistantProbeChild(base, id)
	if err != nil {
		missing := false
		if errors.Is(err, os.ErrNotExist) {
			if _, last := base.Lstat(id); errors.Is(last, os.ErrNotExist) && probeRootCurrent(base, dir, baseInfo) {
				missing = true
			}
		}
		_ = base.Close()
		if missing {
			return nil, os.ErrNotExist
		}
		return nil, ErrStateCorrupt
	}
	h := &assistantProbeReadHandle{dir: dir, id: id, base: base, receipt: receipt, baseInfo: baseInfo, receiptInfo: receiptInfo}
	if !h.current() {
		_ = h.Close()
		return nil, ErrStateCorrupt
	}
	return h, nil
}

func (h *assistantProbeReadHandle) snapshot() (AssistantProbeReceipt, assistantProbeSeal) {
	var seal assistantProbeSeal
	out := AssistantProbeReceipt{ProbeID: h.id, State: "unconfirmed"}
	claim, claimBytes, err := readAssistantProbeRecord[assistantProbeClaim](h.receipt, assistantProbeClaimName)
	if err != nil || !validAssistantProbeClaim(claim, h.id) || !h.current() {
		return out, seal
	}
	hash, err := WorkspaceHash(h.dir, config.Defaults())
	if err != nil || claim.WorkspaceHash != hash {
		return out, seal
	}
	out.PreviewDigest = claim.PreviewDigest
	claimDigest := residentDigest(claimBytes)
	legs, digests, err := probeReadLegs(h.receipt, claim, claimDigest)
	out.ReservedLegs = len(legs)
	if err != nil || !h.current() {
		return out, seal
	}
	res, resultBytes, err := readAssistantProbeRecord[assistantProbeResult](h.receipt, assistantProbeResultName)
	if err != nil || !validAssistantProbeResult(claim, claimDigest, legs, digests, res) || readAssistantProbeEvidence(h.base, claim, res) != nil || !h.current() {
		return out, seal
	}
	// Recheck exact bytes after evidence reads; a concurrently changed record is not a completed result.
	lastClaim, err := readAssistantProbeBytes(h.receipt, assistantProbeClaimName)
	if err != nil || !bytes.Equal(lastClaim, claimBytes) {
		return out, seal
	}
	_, lastDigests, err := probeReadLegs(h.receipt, claim, claimDigest)
	if err != nil || len(lastDigests) != len(digests) {
		return out, seal
	}
	for i, d := range digests {
		if lastDigests[i] != d {
			return out, seal
		}
	}
	lastResult, err := readAssistantProbeBytes(h.receipt, assistantProbeResultName)
	if err != nil || !bytes.Equal(lastResult, resultBytes) || !h.current() {
		return out, seal
	}
	out.State = res.State
	out.Observation = &res.Observation
	if res.State == "completed" {
		seal = assistantProbeSeal{ProbeID: h.id, PreviewDigest: claim.PreviewDigest, ProfileFingerprint: claim.ProfileFingerprint, WorkspaceHash: claim.WorkspaceHash, ClaimDigest: claimDigest, ResultDigest: residentDigest(resultBytes), EvidenceFingerprint: res.Observation.EvidenceFingerprint, Selection: claim.Selection, LegDigests: digests, FinishedAt: res.FinishedAt}
	}
	return out, seal
}

// Cold read never writes or reconstructs orphan evidence; only initial genuine absence is not_started.
func readAssistantProbeReceipt(state, id string) (AssistantProbeReceipt, error) {
	if !validAssistantProbeID(id) {
		return AssistantProbeReceipt{}, ErrTaskConflict
	}
	out := AssistantProbeReceipt{ProbeID: id, State: "unconfirmed"}
	h, err := openAssistantProbeReadHandle(state, id)
	if errors.Is(err, os.ErrNotExist) {
		out.State = "not_started"
		return out, nil
	}
	if err != nil {
		return out, nil
	}
	defer h.Close()
	out, _ = h.snapshot()
	return out, nil
}

func readAssistantProbeAdmissionSeal(state, id string) (AssistantProbeReceipt, assistantProbeSeal, error) {
	h, err := openAssistantProbeReadHandle(state, id)
	if err != nil {
		return AssistantProbeReceipt{}, assistantProbeSeal{}, err
	}
	defer h.Close()
	out, seal := h.snapshot()
	if out.State != "completed" || seal.ProbeID != id {
		return out, assistantProbeSeal{}, ErrStateCorrupt
	}
	return out, seal, nil
}
