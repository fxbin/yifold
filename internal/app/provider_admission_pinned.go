// [INPUT]: 已解析本机状态目录、工作区及请求合同指纹。
// [OUTPUT]: 有界准入链读取、证据冷读、完整本机决定的排他原子发布。
// [POS]: 复用现有 Provider 文件合同；调用者负责共同 mutation lock 与业务CAS。
package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

const providerAdmissionPinnedFileLimit = 16 << 10
const providerAdmissionPinnedEntriesLimit = 4096

type pinnedProviderStore struct {
	path     string
	roots    []*os.Root
	infos    []os.FileInfo
	parts    []string
	ownsBase bool
}

func providerStoreDirectory(info os.FileInfo, private bool) bool {
	return info != nil && info.IsDir() && (!private || runtime.GOOS == "windows" || info.Mode().Perm() == 0700)
}
func providerStoreBase(state string) (*os.Root, os.FileInfo, string, error) {
	if state == "" {
		state = DefaultStateDir()
	}
	path, err := filepath.Abs(state)
	if err != nil {
		return nil, nil, "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, nil, path, err
	}
	if !providerStoreDirectory(info, false) {
		return nil, nil, path, ErrStateCorrupt
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, path, ErrStateCorrupt
	}
	actual, err := root.Stat(".")
	if err != nil || !providerStoreDirectory(actual, false) || !os.SameFile(info, actual) {
		_ = root.Close()
		return nil, nil, path, ErrStateCorrupt
	}
	return root, info, path, nil
}
func (s *pinnedProviderStore) Close() {
	first := 1
	if s.ownsBase {
		first = 0
	}
	for i := len(s.roots) - 1; i >= first; i-- {
		_ = s.roots[i].Close()
	}
}
func (s *pinnedProviderStore) current() bool {
	if len(s.roots) == 0 || len(s.roots) != len(s.infos) {
		return false
	}
	a, ae := s.roots[0].Stat(".")
	b, be := os.Lstat(s.path)
	if ae != nil || be != nil || !providerStoreDirectory(a, false) || !providerStoreDirectory(b, false) || !os.SameFile(s.infos[0], a) || !os.SameFile(s.infos[0], b) {
		return false
	}
	for i := 1; i < len(s.roots); i++ {
		a, ae := s.roots[i].Stat(".")
		b, be := s.roots[i-1].Lstat(s.parts[i-1])
		private := i == len(s.parts)
		if ae != nil || be != nil || !providerStoreDirectory(a, private) || !providerStoreDirectory(b, private) || !os.SameFile(s.infos[i], a) || !os.SameFile(s.infos[i], b) {
			return false
		}
	}
	return true
}
func (s *pinnedProviderStore) leaf() *os.Root { return s.roots[len(s.roots)-1] }

// Windows legacy Provider storage verifies the directory but does not claim FlushFileBuffers
// support on directory handles. Unix synchronizes directory entries before success.
func syncPinnedProviderDirectory(root *os.Root) error {
	if runtime.GOOS == "windows" {
		info, err := root.Stat(".")
		if err != nil || !info.IsDir() {
			return ErrStateCorrupt
		}
		return nil
	}
	return syncAssistantProbeDir(root)
}

func openPinnedProviderStoreFromBase(base *os.Root, info os.FileInfo, path, hash, kind string, create bool) (*pinnedProviderStore, error) {
	if base == nil || info == nil || !contract.ValidEvidenceDigest(hash) || (kind != "admission" && kind != "evidence") {
		return nil, ErrTaskConflict
	}
	s := &pinnedProviderStore{path: path, roots: []*os.Root{base}, infos: []os.FileInfo{info}, parts: []string{"workspaces", safeWorkspaceDir(hash), "provider", kind}}
	fail := func(err error) (*pinnedProviderStore, error) { s.Close(); return nil, err }
	if !s.current() {
		return fail(ErrStateCorrupt)
	}
	for index, part := range s.parts {
		parent := s.leaf()
		observed, err := parent.Lstat(part)
		if errors.Is(err, os.ErrNotExist) {
			if !s.current() {
				return fail(ErrStateCorrupt)
			}
			if !create {
				if _, last := parent.Lstat(part); errors.Is(last, os.ErrNotExist) && s.current() {
					return fail(os.ErrNotExist)
				}
				return fail(ErrStateCorrupt)
			}
			if err = parent.Mkdir(part, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return fail(err)
			}
			if err = syncPinnedProviderDirectory(parent); err != nil {
				return fail(err)
			}
			observed, err = parent.Lstat(part)
			if err != nil {
				return fail(ErrStateCorrupt)
			}
		}
		private := index == len(s.parts)-1
		if err != nil || !providerStoreDirectory(observed, private) {
			return fail(ErrStateCorrupt)
		}
		child, err := parent.OpenRoot(part)
		if err != nil {
			return fail(ErrStateCorrupt)
		}
		actual, err := child.Stat(".")
		if err != nil || !providerStoreDirectory(actual, private) || !os.SameFile(observed, actual) {
			_ = child.Close()
			return fail(ErrStateCorrupt)
		}
		s.roots = append(s.roots, child)
		s.infos = append(s.infos, observed)
		if !s.current() {
			return fail(ErrStateCorrupt)
		}
	}
	return s, nil
}
func openPinnedProviderStore(state, hash, kind string, create bool) (*pinnedProviderStore, error) {
	base, info, path, err := providerStoreBase(state)
	if errors.Is(err, os.ErrNotExist) {
		if _, last := os.Lstat(path); errors.Is(last, os.ErrNotExist) && !create {
			return nil, os.ErrNotExist
		}
		return nil, ErrStateCorrupt
	}
	if err != nil {
		return nil, err
	}
	s, err := openPinnedProviderStoreFromBase(base, info, path, hash, kind, create)
	if err != nil {
		_ = base.Close()
		return nil, err
	}
	s.ownsBase = true
	return s, nil
}
func readProviderAdmissionFile(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	return readAssistantPrivateBytesPinned(root, name, info, providerAdmissionPinnedFileLimit)
}
func pinnedProviderNames(root *os.Root) ([]string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, ErrStateCorrupt
	}
	defer dir.Close()
	names := []string{}
	count := 0
	for {
		entries, err := dir.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, ErrStateCorrupt
		}
		count += len(entries)
		if count > providerAdmissionPinnedEntriesLimit {
			return nil, ErrStateCorrupt
		}
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
				continue
			}
			names = append(names, entry.Name())
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if len(entries) == 0 {
			return nil, ErrStateCorrupt
		}
	}
	sort.Strings(names)
	return names, nil
}
func (s *pinnedProviderStore) partition(profile string) ([]provider.ProviderAdmissionDecision, error) {
	if !contract.ValidEvidenceDigest(profile) || !s.current() {
		return nil, ErrStateCorrupt
	}
	names, err := pinnedProviderNames(s.leaf())
	if err != nil {
		return nil, err
	}
	rows := []provider.ProviderAdmissionDecision{}
	for _, name := range names {
		raw, err := readProviderAdmissionFile(s.leaf(), name)
		if err != nil {
			return nil, ErrStateCorrupt
		}
		var decision provider.ProviderAdmissionDecision
		if json.Unmarshal(raw, &decision) != nil {
			return nil, ErrStateCorrupt
		}
		canonical, err := json.Marshal(decision)
		if err != nil || !bytes.Equal(raw, append(canonical, '\n')) {
			return nil, ErrStateCorrupt
		}
		fingerprint, err := decision.ComputeFingerprint()
		if err != nil || decision.DecisionFingerprint != fingerprint || name != safeWorkspaceDir(fingerprint)+".json" {
			return nil, ErrStateCorrupt
		}
		if decision.Binding.RequestProfileFingerprint == profile {
			rows = append(rows, decision)
		}
	}
	last, err := pinnedProviderNames(s.leaf())
	if err != nil || strings.Join(names, "\x00") != strings.Join(last, "\x00") || !s.current() {
		return nil, ErrStateCorrupt
	}
	if len(rows) > 0 {
		if _, err = provider.ResolveChainHead(rows); err != nil {
			return nil, ErrStateCorrupt
		}
	}
	return rows, nil
}

// Read-only: initial genuine absence means an empty partition; corruption, races and nonregular files never do.
func readProviderAdmissionPartitionPinned(stateDir, workspaceHash, requestProfileFingerprint string) ([]provider.ProviderAdmissionDecision, error) {
	if !contract.ValidEvidenceDigest(workspaceHash) || !contract.ValidEvidenceDigest(requestProfileFingerprint) {
		return nil, ErrTaskConflict
	}
	store, err := openPinnedProviderStore(stateDir, workspaceHash, "admission", false)
	if errors.Is(err, os.ErrNotExist) {
		return []provider.ProviderAdmissionDecision{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer store.Close()
	return store.partition(requestProfileFingerprint)
}
func readProviderAdmissionPartitionFromProbe(h *assistantProbeReadHandle, seal assistantProbeSeal) ([]provider.ProviderAdmissionDecision, error) {
	store, err := openPinnedProviderStoreFromBase(h.base, h.baseInfo, h.dir, seal.WorkspaceHash, "admission", false)
	if errors.Is(err, os.ErrNotExist) {
		return []provider.ProviderAdmissionDecision{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer store.Close()
	return store.partition(seal.ProfileFingerprint)
}

func (s *pinnedProviderStore) evidence(fingerprint string) (provider.ProviderProbeEvidence, error) {
	var ev provider.ProviderProbeEvidence
	if !contract.ValidEvidenceDigest(fingerprint) || !s.current() {
		return ev, ErrStateCorrupt
	}
	raw, err := readProviderAdmissionFile(s.leaf(), safeWorkspaceDir(fingerprint)+".json")
	if err != nil {
		return ev, ErrStateCorrupt
	}
	if json.Unmarshal(raw, &ev) != nil {
		return ev, ErrStateCorrupt
	}
	canonical, err := json.Marshal(ev)
	if err != nil || !bytes.Equal(raw, append(canonical, '\n')) {
		return ev, ErrStateCorrupt
	}
	actual, err := ev.ComputeFingerprint()
	if err != nil || actual != fingerprint || ev.EvidenceFingerprint != fingerprint || !s.current() {
		return provider.ProviderProbeEvidence{}, ErrStateCorrupt
	}
	return ev, nil
}
func readProviderAdmissionEvidencePinned(stateDir, workspaceHash, evidence string) (provider.ProviderProbeEvidence, error) {
	if !contract.ValidEvidenceDigest(workspaceHash) || !contract.ValidEvidenceDigest(evidence) {
		return provider.ProviderProbeEvidence{}, ErrTaskConflict
	}
	store, err := openPinnedProviderStore(stateDir, workspaceHash, "evidence", false)
	if err != nil {
		return provider.ProviderProbeEvidence{}, err
	}
	defer store.Close()
	return store.evidence(evidence)
}

func pinnedAdmissionHead(rows []provider.ProviderAdmissionDecision) (*provider.ProviderAdmissionDecision, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	return provider.ResolveChainHead(rows)
}

// Caller holds the shared Provider mutation lock. Publish only complete canonical bytes under an exclusive content address.
// Temporary files can survive a crash but never form a visible decision; only the final hardlink is a chain node.
func (s *pinnedProviderStore) appendDecision(decision provider.ProviderAdmissionDecision) (err error) {
	fingerprint, err := decision.ComputeFingerprint()
	if err != nil || decision.DecisionFingerprint != fingerprint || !s.current() {
		return ErrTaskConflict
	}
	rows, err := s.partition(decision.Binding.RequestProfileFingerprint)
	if err != nil {
		return err
	}
	head, err := pinnedAdmissionHead(rows)
	if err != nil {
		return err
	}
	if (head == nil && decision.SupersedesDecisionFingerprint != "") || (head != nil && decision.SupersedesDecisionFingerprint != head.DecisionFingerprint) {
		return ErrTaskConflict
	}
	raw, err := json.Marshal(decision)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if len(raw) > providerAdmissionPinnedFileLimit {
		return ErrStateCorrupt
	}
	root := s.leaf()
	temporary := ".append-" + domain.NewID("admission") + ".tmp"
	target := safeWorkspaceDir(fingerprint) + ".json"
	f, err := root.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	defer func() {
		observed, e := root.Lstat(temporary)
		if e == nil && os.SameFile(info, observed) {
			if e = root.Remove(temporary); e != nil {
				err = errors.Join(err, e)
			}
			err = errors.Join(err, syncPinnedProviderDirectory(root))
		}
	}()
	n, writeErr := f.Write(raw)
	syncErr := f.Sync()
	closeErr := f.Close()
	if n != len(raw) || writeErr != nil || syncErr != nil || closeErr != nil {
		return errors.Join(ErrStateCorrupt, writeErr, syncErr, closeErr)
	}
	encoded, err := readProviderAdmissionFile(root, temporary)
	if err != nil || !bytes.Equal(encoded, raw) || !s.current() {
		return ErrStateCorrupt
	}
	if err = root.Link(temporary, target); err != nil {
		return err
	}
	if err = syncPinnedProviderDirectory(root); err != nil {
		return err
	}
	actual, err := readProviderAdmissionFile(root, target)
	if err != nil || !bytes.Equal(actual, raw) || !s.current() {
		return ErrStateCorrupt
	}
	rows, err = s.partition(decision.Binding.RequestProfileFingerprint)
	if err != nil {
		return err
	}
	head, err = pinnedAdmissionHead(rows)
	if err != nil || head == nil || head.DecisionFingerprint != fingerprint {
		return ErrStateCorrupt
	}
	encodedHead, e := json.Marshal(head)
	if e != nil || !bytes.Equal(raw, append(encodedHead, '\n')) {
		return ErrStateCorrupt
	}
	return nil
}

func appendProviderAdmissionDecisionPinned(stateDir, workspaceHash string, decision provider.ProviderAdmissionDecision) error {
	if !contract.ValidEvidenceDigest(workspaceHash) {
		return ErrTaskConflict
	}
	store, err := openPinnedProviderStore(stateDir, workspaceHash, "admission", true)
	if err != nil {
		return err
	}
	defer store.Close()
	return store.appendDecision(decision)
}
