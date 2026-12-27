// [INPUT]: 固定当前用户主目录、首次配置不存在的原观察摘要和明确确认的YAML字节。
// [OUTPUT]: 排他发布及精确冷读状态，不返回当前配置内容、路径或凭据。
// [POS]: 只处理用户级config.yaml，无工作区、Provider、网络或隐式覆盖。
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const (
	assistantUserSetupDir            = ".yifold"
	assistantUserSetupName           = "config.yaml"
	assistantUserSetupConfigLimit    = 16 << 10
	assistantUserSetupDirectoryLimit = 4096
)

var errAssistantUserSetupUnconfirmed = errors.New("initial user configuration publication unconfirmed")

type assistantUserSetupObservation struct {
	Status, Identity string
}

type assistantUserSetupAnchor struct {
	home                       string
	base, root                 *os.Root
	homeInfo, rootInfo         os.FileInfo
	homeIdentity, rootIdentity string
}

func assistantUserSetupConfigDigest(body []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(body))
}

// Only the fixed current user path; never a state/workspace/relative input.
// Refuse a missing home, symlink ancestry or alternate canonical spelling.
func assistantUserSetupPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || filepath.Clean(home) != home || filepath.Dir(home) == home {
		return "", ErrTaskConflict
	}
	target, err := config.UserConfigPath()
	if err != nil || target != filepath.Join(home, assistantUserSetupDir, assistantUserSetupName) {
		return "", ErrTaskConflict
	}
	physical, err := filepath.EvalSymlinks(home)
	if err != nil || physical != home {
		return "", ErrTaskConflict
	}
	return home, nil
}

// A case-insensitive filesystem can resolve a case alias even with Lstat.
// For an existing expected child, check its literal name in at most 4096
// immediate entries. No sibling bodies are opened or names returned.
func assistantUserSetupLiteral(root *os.Root, name string) bool {
	d, err := root.Open(".")
	if err != nil {
		return false
	}
	found := false
	for seen := 0; seen < assistantUserSetupDirectoryLimit; {
		rows, readErr := d.ReadDir(min(128, assistantUserSetupDirectoryLimit-seen))
		seen += len(rows)
		for _, row := range rows {
			if row.Name() == name {
				found = true
				break
			}
		}
		if found || readErr != nil || len(rows) == 0 {
			if readErr != nil && !errors.Is(readErr, io.EOF) {
				found = false
			}
			break
		}
	}
	return d.Close() == nil && found
}

func (h *assistantUserSetupAnchor) close() error {
	var err error
	if h.root != nil {
		err = h.root.Close()
	}
	if h.base != nil {
		err = errors.Join(err, h.base.Close())
	}
	return err
}

func (h *assistantUserSetupAnchor) current() bool {
	home, err := assistantUserSetupPath()
	if err != nil || home != h.home || h.base == nil {
		return false
	}
	pathInfo, pe := os.Lstat(home)
	actual, ae := h.base.Stat(".")
	if pe != nil || ae != nil || assistantUserSetupDirectoryIdentity(pathInfo, false) != h.homeIdentity ||
		assistantUserSetupDirectoryIdentity(actual, false) != h.homeIdentity ||
		!os.SameFile(h.homeInfo, pathInfo) || !os.SameFile(h.homeInfo, actual) {
		return false
	}
	child, ce := h.base.Lstat(assistantUserSetupDir)
	if h.root == nil {
		return errors.Is(ce, os.ErrNotExist)
	}
	opened, oe := h.root.Stat(".")
	return ce == nil && oe == nil && assistantUserSetupDirectoryIdentity(child, true) == h.rootIdentity &&
		assistantUserSetupDirectoryIdentity(opened, true) == h.rootIdentity && os.SameFile(h.rootInfo, child) &&
		os.SameFile(h.rootInfo, opened) && assistantUserSetupLiteral(h.base, assistantUserSetupDir)
}

func (h *assistantUserSetupAnchor) openChild(expected os.FileInfo) error {
	identity := assistantUserSetupDirectoryIdentity(expected, true)
	if identity == "" || !assistantUserSetupLiteral(h.base, assistantUserSetupDir) {
		return ErrStateCorrupt
	}
	root, err := h.base.OpenRoot(assistantUserSetupDir)
	if err != nil {
		return ErrStateCorrupt
	}
	h.root, h.rootInfo, h.rootIdentity = root, expected, identity
	if !h.current() {
		return ErrStateCorrupt
	}
	return nil
}

func openAssistantUserSetup(ctx context.Context) (*assistantUserSetupAnchor, error) {
	if ctx == nil || !detachedTaskParallelObservationPlatform() {
		return nil, ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	home, err := assistantUserSetupPath()
	if err != nil {
		return nil, ErrTaskConflict
	}
	info, err := os.Lstat(home)
	token := assistantUserSetupDirectoryIdentity(info, false)
	if err != nil || token == "" {
		return nil, ErrStateCorrupt
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, ErrStateCorrupt
	}
	h := &assistantUserSetupAnchor{home: home, base: root, homeInfo: info, homeIdentity: token}
	fail := func() (*assistantUserSetupAnchor, error) { _ = h.close(); return nil, ErrStateCorrupt }
	info, err = root.Lstat(assistantUserSetupDir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if !h.current() {
			return fail()
		}
	case err == nil:
		if h.openChild(info) != nil {
			return fail()
		}
	default:
		return fail()
	}
	return h, nil
}

func assistantUserSetupFileInfo(info os.FileInfo) bool {
	return probePrivateFile(info, assistantUserSetupConfigLimit) && detachedObservationFileInfo(info) &&
		info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}

func (h *assistantUserSetupAnchor) observe() assistantUserSetupObservation {
	unavailable := assistantUserSetupObservation{Status: "unavailable"}
	if !h.current() {
		return unavailable
	}
	var directoryModified string
	if h.root != nil {
		initial, e := h.root.Stat(".")
		if e != nil || assistantUserSetupDirectoryIdentity(initial, true) != h.rootIdentity {
			return unavailable
		}
		observed, err := h.root.Lstat(assistantUserSetupName)
		if err == nil {
			if !assistantUserSetupFileInfo(observed) || !assistantUserSetupLiteral(h.root, assistantUserSetupName) {
				return unavailable
			}
			final, e := h.root.Lstat(assistantUserSetupName)
			if e != nil || !assistantUserSetupFileInfo(final) || !adoptedDiscoveryInfoSame(observed, final) || !h.current() {
				return unavailable
			}
			// An existing file is never read during the first-setup preview.
			return assistantUserSetupObservation{Status: "exists"}
		}
		if !errors.Is(err, os.ErrNotExist) {
			return unavailable
		}
		if _, e := h.root.Lstat(assistantUserSetupName); !errors.Is(e, os.ErrNotExist) {
			return unavailable
		}
		final, e := h.root.Stat(".")
		if e != nil || assistantUserSetupDirectoryIdentity(final, true) != h.rootIdentity || !initial.ModTime().Equal(final.ModTime()) {
			return unavailable
		}
		directoryModified = final.ModTime().UTC().Format(time.RFC3339Nano)
	}
	if !h.current() {
		return unavailable
	}
	identity, err := canonicaljson.Fingerprint("yifold-native-user-setup-missing-v1", struct {
		Home, HomeIdentity, DirectoryIdentity, DirectoryModified string
	}{h.home, h.homeIdentity, h.rootIdentity, directoryModified})
	if err != nil || !contract.ValidEvidenceDigest(identity) {
		return unavailable
	}
	return assistantUserSetupObservation{Status: "missing", Identity: identity}
}

// After this call creates its own stage, directory modification time is
// expected to change. Continue checking physical root + exact absence without
// treating other contenders' stages as a new reviewed directory identity.
func (h *assistantUserSetupAnchor) configStillAbsent() bool {
	if h.root == nil || !h.current() {
		return false
	}
	_, first := h.root.Lstat(assistantUserSetupName)
	_, last := h.root.Lstat(assistantUserSetupName)
	return errors.Is(first, os.ErrNotExist) && errors.Is(last, os.ErrNotExist) && h.current()
}

func observeAssistantUserSetup(ctx context.Context) (out assistantUserSetupObservation, err error) {
	out.Status = "unavailable"
	if ctx == nil {
		return out, ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	h, e := openAssistantUserSetup(ctx)
	if e != nil {
		if err = ctx.Err(); err != nil {
			return out, err
		}
		return out, nil
	}
	defer func() {
		if h.close() != nil {
			out = assistantUserSetupObservation{Status: "unavailable"}
		}
	}()
	out = h.observe()
	return out, ctx.Err()
}

// Publication exclusively creates complete new config bytes. No backup or
// replace. Existing config, parent alias, old preview, context or proof
// change may not publish. A successful hardlink is the one-way boundary;
// unknown after it never removes the final file or retries.
func createAssistantUserSetup(ctx context.Context, expectedIdentity string, body []byte, verify func() error) (digest string, err error) {
	if ctx == nil || verify == nil || !contract.ValidEvidenceDigest(expectedIdentity) || len(body) == 0 || len(body) > assistantUserSetupConfigLimit {
		return "", ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if verify() != nil {
		return "", ErrTaskConflict
	}
	h, e := openAssistantUserSetup(ctx)
	if e != nil {
		return "", ErrTaskConflict
	}
	published := false
	finish := func(e error) {
		if e != nil {
			digest = ""
			if published {
				err = errAssistantUserSetupUnconfirmed
			} else {
				err = ErrStateCorrupt
			}
		}
	}
	defer func() { finish(h.close()) }()
	want := h.observe()
	if want.Status != "missing" || want.Identity != expectedIdentity || ctx.Err() != nil || verify() != nil || h.observe() != want {
		return "", ErrTaskConflict
	}
	originalDirectoryAbsent := h.root == nil
	if originalDirectoryAbsent {
		// The old preview bound actual absence; do not silently adopt a
		// competing new directory to which this review never referred.
		if e = h.base.Mkdir(assistantUserSetupDir, 0700); e != nil {
			return "", ErrTaskConflict
		}
		if e = syncAssistantProbeDir(h.base); e != nil {
			return "", ErrStateCorrupt
		}
		info, e := h.base.Lstat(assistantUserSetupDir)
		if e != nil || h.openChild(info) != nil {
			return "", ErrStateCorrupt
		}
	}
	preStage := h.observe()
	if preStage.Status != "missing" || (!originalDirectoryAbsent && preStage != want) || ctx.Err() != nil || verify() != nil || h.observe() != preStage {
		return "", ErrTaskConflict
	}

	stage := ".setup-" + domain.NewID("config") + ".tmp"
	f, e := h.root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return "", ErrTaskConflict
	}
	stageInfo, e := f.Stat()
	if e != nil || !detachedObservationFileInfo(stageInfo) {
		_ = f.Close()
		return "", ErrStateCorrupt
	}
	stagePresent := true
	cleanStage := func() error {
		if !stagePresent {
			return nil
		}
		actual, e := h.root.Lstat(stage)
		if e != nil || !os.SameFile(actual, stageInfo) {
			return ErrStateCorrupt
		}
		if e = h.root.Remove(stage); e != nil {
			return ErrStateCorrupt
		}
		stagePresent = false
		return nil
	}
	defer func() {
		if stagePresent {
			finish(errors.Join(cleanStage(), syncAssistantProbeDir(h.root)))
		}
	}()
	n, we := f.Write(body)
	se, ce := f.Sync(), f.Close()
	if n != len(body) || we != nil || se != nil || ce != nil {
		return "", ErrStateCorrupt
	}
	info, e := h.root.Lstat(stage)
	if e != nil || !assistantUserSetupFileInfo(info) || !os.SameFile(info, stageInfo) {
		return "", ErrStateCorrupt
	}
	actual, e := readAssistantPrivateBytesPinned(h.root, stage, info, assistantUserSetupConfigLimit)
	if e != nil || !bytes.Equal(actual, body) || !h.current() || ctx.Err() != nil || verify() != nil || !h.configStillAbsent() {
		return "", ErrTaskConflict
	}
	last, e := h.root.Lstat(stage)
	if e != nil || !assistantUserSetupFileInfo(last) || !adoptedDiscoveryInfoSame(last, info) || !h.current() || ctx.Err() != nil {
		return "", ErrTaskConflict
	}
	// Rooted hardlink has no-replace semantics on supported local OSes.
	// The source is a private same-directory random exclusive file. Any
	// unexpected publication failure is uncertain rather than a retry grant.
	if e = h.root.Link(stage, assistantUserSetupName); e != nil {
		if errors.Is(e, os.ErrExist) {
			return "", ErrTaskConflict
		}
		published = true
		return "", errAssistantUserSetupUnconfirmed
	}
	published = true
	target, e := h.root.Lstat(assistantUserSetupName)
	if e != nil || !os.SameFile(target, stageInfo) || !h.current() {
		return "", errAssistantUserSetupUnconfirmed
	}
	if e = cleanStage(); e != nil {
		return "", errAssistantUserSetupUnconfirmed
	}
	if e = syncAssistantProbeDir(h.root); e != nil {
		return "", errAssistantUserSetupUnconfirmed
	}
	target, e = h.root.Lstat(assistantUserSetupName)
	if e != nil || !assistantUserSetupFileInfo(target) || !os.SameFile(target, stageInfo) || !assistantUserSetupLiteral(h.root, assistantUserSetupName) {
		return "", errAssistantUserSetupUnconfirmed
	}
	actual, e = readAssistantPrivateBytesPinned(h.root, assistantUserSetupName, target, assistantUserSetupConfigLimit)
	final, fe := h.root.Lstat(assistantUserSetupName)
	if e != nil || fe != nil || !assistantUserSetupFileInfo(final) || !adoptedDiscoveryInfoSame(final, target) ||
		!bytes.Equal(actual, body) || !h.current() || ctx.Err() != nil {
		return "", errAssistantUserSetupUnconfirmed
	}
	return assistantUserSetupConfigDigest(body), nil
}

// User explicitly asks to recover the exact reviewed original config digest.
// The current raw bytes are never returned, nor parsed as settings/credentials.
func readAssistantUserSetupStatus(ctx context.Context, expectedDigest string) (status string, err error) {
	if ctx == nil || !contract.ValidEvidenceDigest(expectedDigest) {
		return "unconfirmed", ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return "unconfirmed", err
	}
	h, e := openAssistantUserSetup(ctx)
	if e != nil {
		if e = ctx.Err(); e != nil {
			return "unconfirmed", e
		}
		return "unconfirmed", nil
	}
	defer func() {
		if h.close() != nil {
			status = "unconfirmed"
		}
	}()
	switch h.observe().Status {
	case "missing":
		return "not_found", ctx.Err()
	case "exists":
		info, e := h.root.Lstat(assistantUserSetupName)
		if e != nil || !assistantUserSetupFileInfo(info) || !assistantUserSetupLiteral(h.root, assistantUserSetupName) {
			return "unconfirmed", nil
		}
		body, e := readAssistantPrivateBytesPinned(h.root, assistantUserSetupName, info, assistantUserSetupConfigLimit)
		final, fe := h.root.Lstat(assistantUserSetupName)
		if e != nil || fe != nil || !assistantUserSetupFileInfo(final) || !adoptedDiscoveryInfoSame(info, final) || !h.current() ||
			!assistantUserSetupLiteral(h.root, assistantUserSetupName) {
			return "unconfirmed", ctx.Err()
		}
		if e = ctx.Err(); e != nil {
			return "unconfirmed", e
		}
		if assistantUserSetupConfigDigest(body) != expectedDigest {
			return "other", nil
		}
		return "recorded", nil
	default:
		return "unconfirmed", ctx.Err()
	}
}
