package tools

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/contract"
)

// The rooted publication primitive cannot itself grant workspace write access.
// The separately scoped bound registry is the only production caller.
var (
	errSkillStageTarget      = errors.New("skill resource staging target unavailable")
	errSkillStageUnconfirmed = errors.New("skill resource staging publication unconfirmed")
	skillStagePathComponent  = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
)

type skillStageDir struct {
	relative string
	identity os.FileInfo
}

type skillStageTarget struct {
	workspace    Workspace
	root, parent *os.Root
	rootInfo     os.FileInfo
	dirs         []skillStageDir
	path, name   string
}

// validateSkillStagePath restricts this primitive to the fixed ordinary staging
// tree. The future approved caller must additionally bind the exact source name
// and resource path, and exclude configured package discovery roots.
func validateSkillStagePath(relative string) bool {
	if len(relative) > 640 || filepath.ToSlash(filepath.Clean(relative)) != relative ||
		!bytes.Equal(contract.Redact([]byte(relative)), []byte(relative)) {
		return false
	}
	parts := strings.Split(relative, "/")
	if len(parts) < 3 || len(parts) > 14 || parts[0] != "skill-material" {
		return false
	}
	for _, p := range parts {
		if !skillStagePathComponent.MatchString(p) || strings.HasSuffix(p, ".") {
			return false
		}
	}
	return true
}

func skillStageLiteralEntry(root *os.Root, directory, name string) bool {
	dir, err := root.Open(filepath.FromSlash(directory))
	if err != nil {
		return false
	}
	defer dir.Close()
	entries, err := dir.ReadDir(4097)
	if err != nil && !errors.Is(err, io.EOF) || len(entries) > 4096 {
		return false
	}
	if err == nil {
		more, e := dir.ReadDir(1)
		if !errors.Is(e, io.EOF) || len(more) != 0 {
			return false
		}
	}
	for _, entry := range entries {
		if entry.Name() == name && entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			return true
		}
	}
	return false
}

func openSkillStageTarget(workspace Workspace, relative string) (*skillStageTarget, error) {
	return openSkillStageTargetMode(workspace, relative, true)
}

func openSkillStageTargetMode(workspace Workspace, relative string, requireAbsent bool) (*skillStageTarget, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" || !validateSkillStagePath(relative) ||
		workspace.Ignore(filepath.FromSlash(relative)) {
		return nil, errSkillStageTarget
	}
	resolved, literal, err := workspace.Resolve(relative)
	if err != nil || filepath.ToSlash(literal) != relative || resolved != filepath.Join(workspace.Root, filepath.FromSlash(relative)) {
		return nil, errSkillStageTarget
	}
	canonical, err := filepath.EvalSymlinks(workspace.Root)
	if err != nil || canonical != workspace.Root {
		return nil, errSkillStageTarget
	}
	root, err := os.OpenRoot(workspace.Root)
	if err != nil {
		return nil, errSkillStageTarget
	}
	target := &skillStageTarget{workspace: workspace, root: root, path: relative, name: filepath.Base(relative)}
	fail := func() (*skillStageTarget, error) { target.close(); return nil, errSkillStageTarget }
	target.rootInfo, err = root.Stat(".")
	if err != nil || !target.rootInfo.IsDir() {
		return fail()
	}
	parts := strings.Split(relative, "/")
	for i := 1; i < len(parts); i++ {
		parent := "."
		if i > 1 {
			parent = strings.Join(parts[:i-1], "/")
		}
		prefix := strings.Join(parts[:i], "/")
		info, err := root.Lstat(filepath.FromSlash(prefix))
		if err != nil || !info.IsDir() || !skillStageLiteralEntry(root, parent, parts[i-1]) {
			return fail()
		}
		target.dirs = append(target.dirs, skillStageDir{relative: prefix, identity: info})
	}
	target.parent, err = root.OpenRoot(filepath.FromSlash(target.dirs[len(target.dirs)-1].relative))
	if err != nil || !target.current() || requireAbsent && !target.absent() {
		return fail()
	}
	return target, nil
}

func (target *skillStageTarget) close() {
	if target.parent != nil {
		_ = target.parent.Close()
	}
	if target.root != nil {
		_ = target.root.Close()
	}
}

// current validates the original literal chain and held parent, not merely the
// same final basename. A cooperating host may still change paths between
// checks; this is not protection against hostile same-UID mutation or ABA.
func (target *skillStageTarget) current() bool {
	if target == nil || target.root == nil || target.parent == nil || len(target.dirs) == 0 {
		return false
	}
	canonical, canonicalErr := filepath.EvalSymlinks(target.workspace.Root)
	pathInfo, pathErr := os.Lstat(target.workspace.Root)
	rootInfo, rootErr := target.root.Stat(".")
	if canonicalErr != nil || canonical != target.workspace.Root || pathErr != nil || rootErr != nil ||
		!pathInfo.IsDir() || !os.SameFile(pathInfo, target.rootInfo) || !os.SameFile(rootInfo, target.rootInfo) {
		return false
	}
	for i, d := range target.dirs {
		parent := "."
		if i > 0 {
			parent = target.dirs[i-1].relative
		}
		info, err := target.root.Lstat(filepath.FromSlash(d.relative))
		if err != nil || !info.IsDir() || !os.SameFile(d.identity, info) ||
			!skillStageLiteralEntry(target.root, parent, filepath.Base(d.relative)) {
			return false
		}
	}
	parentInfo, err := target.parent.Stat(".")
	return err == nil && os.SameFile(target.dirs[len(target.dirs)-1].identity, parentInfo)
}

func (target *skillStageTarget) identityDigest() string {
	if !target.current() {
		return ""
	}
	infos := []os.FileInfo{target.rootInfo}
	for _, d := range target.dirs {
		infos = append(infos, d.identity)
	}
	return stageTargetIdentityDigest(infos)
}

func skillStageLink(root *os.Root, from, to string) error { return root.Link(from, to) }

func (target *skillStageTarget) absent() bool {
	_, err := target.parent.Lstat(target.name)
	return errors.Is(err, os.ErrNotExist)
}

func syncSkillStageDir(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

type skillStagePublishOps struct {
	link     func(*os.Root, string, string) error
	sync     func(*os.Root) error
	validate func() bool
}

// publishSkillResource is the exact no-replace primitive used by physical tests. An error
// after the final link may exist is explicitly unknown, not a retryable failure.
func (target *skillStageTarget) publishSkillResource(ctx context.Context, raw []byte, digest string) error {
	return target.publish(ctx, raw, digest, skillStagePublishOps{
		link: func(root *os.Root, from, to string) error { return root.Link(from, to) },
		sync: syncSkillStageDir,
	})
}

func (target *skillStageTarget) publish(ctx context.Context, raw []byte, digest string, ops skillStagePublishOps) (err error) {
	if ctx == nil || ctx.Err() != nil || len(raw) == 0 || len(raw) > 64*1024 ||
		!utf8.Valid(raw) || !bytes.Equal(contract.Redact(raw), raw) ||
		strings.IndexFunc(string(raw), func(r rune) bool {
			return (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') || unicode.In(r, unicode.Bidi_Control)
		}) >= 0 ||
		!contract.ValidEvidenceDigest(digest) || sha256Reference(raw) != digest ||
		ops.link == nil || ops.sync == nil || !target.current() || !target.absent() {
		return errSkillStageTarget
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errSkillStageTarget
	}
	temp := ".yifold-skill-stage-" + hex.EncodeToString(nonce[:])
	f, err := target.parent.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return errSkillStageTarget
	}
	identity, statErr := f.Stat()
	removed, published := false, false
	// Clean only the exact inode this operation exclusively created. Once
	// publication may have happened never delete the destination as rollback.
	defer func() {
		closeErr := f.Close()
		if !removed {
			current, e := target.parent.Lstat(temp)
			if e != nil || identity == nil || !os.SameFile(identity, current) ||
				target.parent.Remove(temp) != nil || ops.sync(target.parent) != nil {
				err = errSkillStageUnconfirmed
			}
		}
		if closeErr != nil {
			if published || err != nil {
				err = errSkillStageUnconfirmed
			} else {
				err = errSkillStageTarget
			}
		}
	}()
	if statErr != nil || !identity.Mode().IsRegular() || f.Chmod(0600) != nil {
		return errSkillStageTarget
	}
	n, writeErr := f.Write(raw)
	if writeErr != nil || n != len(raw) || f.Sync() != nil || ctx.Err() != nil || !target.current() || !target.absent() {
		return errSkillStageTarget
	}
	current, statErr := target.parent.Lstat(temp)
	if statErr != nil || !current.Mode().IsRegular() || !os.SameFile(identity, current) || !stageTargetSingleLink(current) || ops.validate != nil && !ops.validate() || !target.current() || !target.absent() {
		return errSkillStageTarget
	}
	// Link is atomic and cannot replace a destination. Keep the file open so
	// postconditions can read the original inode without opening a raced pathname.
	if linkErr := ops.link(target.parent, temp, target.name); linkErr != nil {
		actual, e := target.parent.Lstat(target.name)
		if !target.current() || e == nil && os.SameFile(identity, actual) || e != nil && !errors.Is(e, os.ErrNotExist) {
			published = true // possible final publication, not proof of success
			return errSkillStageUnconfirmed
		}
		return errSkillStageTarget
	}
	published = true
	actual, statErr := target.parent.Lstat(target.name)
	tmpInfo, tempErr := target.parent.Lstat(temp)
	if statErr != nil || tempErr != nil || !os.SameFile(identity, actual) || !os.SameFile(identity, tmpInfo) ||
		target.parent.Remove(temp) != nil {
		return errSkillStageUnconfirmed
	}
	removed = true
	if ops.sync(target.parent) != nil || !target.current() || ctx.Err() != nil {
		return errSkillStageUnconfirmed
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return errSkillStageUnconfirmed
	}
	final, readErr := io.ReadAll(io.LimitReader(f, int64(len(raw))+1))
	fdInfo, fdErr := f.Stat()
	actual, statErr = target.parent.Lstat(target.name)
	if readErr != nil || fdErr != nil || statErr != nil || !actual.Mode().IsRegular() || actual.Mode().Perm() != 0600 ||
		!os.SameFile(identity, actual) || !os.SameFile(identity, fdInfo) || !stageTargetSingleLink(actual) || !stageTargetSingleLink(fdInfo) || !bytes.Equal(final, raw) ||
		sha256Reference(final) != digest || !target.current() {
		return errSkillStageUnconfirmed
	}
	return nil
}

// SkillStageSelectorFromProposal validates the original strict ordinary staging
// selector without resolving the source or reading any files.
func SkillStageSelectorFromProposal(raw []byte) (string, contract.SkillResourceStageSelector, error) {
	q, err := parseSkillStageArgs(raw)
	return q.Path, q.Resource, err
}

// ObserveSkillStageTarget reports only current bounded bytes, not who created
// them or whether the original unknown publication ever happened.
func ObserveSkillStageTarget(ctx context.Context, workspace Workspace, raw []byte) string {
	const unknown = "unconfirmed"
	if ctx == nil || ctx.Err() != nil {
		return unknown
	}
	q, err := parseSkillStageArgs(raw)
	if err != nil {
		return unknown
	}
	target, err := openSkillStageTargetMode(workspace, q.Path, false)
	if err != nil {
		return unknown
	}
	defer target.close()
	// A folded spelling must never masquerade as the exact leaf or absence.
	literal := func() (bool, bool) {
		dir, e := target.parent.Open(".")
		if e != nil {
			return false, false
		}
		entries, re := dir.ReadDir(4097)
		ce := dir.Close()
		if ce != nil || re != nil && !errors.Is(re, io.EOF) || len(entries) > 4096 {
			return false, false
		}
		exists := false
		for _, entry := range entries {
			if strings.EqualFold(entry.Name(), target.name) {
				if entry.Name() != target.name || exists {
					return false, false
				}
				exists = true
			}
		}
		return exists, true
	}
	exists, listed := literal()
	info, err := target.parent.Lstat(target.name)
	if !listed || !target.current() {
		return unknown
	}
	if !exists {
		again, ok := literal()
		if errors.Is(err, os.ErrNotExist) && ok && !again && target.current() && target.absent() && ctx.Err() == nil {
			return "absent"
		}
		return unknown
	}
	if err != nil || !stageObservationFileSafe(info) || info.Size() < 0 || info.Size() > 64*1024 {
		return unknown
	}
	stable := func(current os.FileInfo) bool {
		return stageObservationFileSafe(current) && os.SameFile(info, current) && info.Mode() == current.Mode() &&
			info.Size() == current.Size() && info.ModTime().Equal(current.ModTime())
	}
	current := func() bool {
		leaf, e := target.parent.Lstat(target.name)
		exists, ok := literal()
		return e == nil && stable(leaf) && exists && ok && target.current() && ctx.Err() == nil
	}
	if !current() {
		return unknown
	}
	if info.Size() != q.Resource.Bytes {
		return "different"
	}
	f, e := openStageObservationRegular(target.parent, target.name)
	if e != nil {
		return unknown
	}
	opened, e := f.Stat()
	if e != nil || !stable(opened) || !current() {
		_ = f.Close()
		return unknown
	}
	body, re := io.ReadAll(io.LimitReader(f, 64*1024+1))
	after, ae := f.Stat()
	ce := f.Close()
	if re != nil || ae != nil || ce != nil || !stable(after) || !current() || int64(len(body)) != info.Size() {
		return unknown
	}
	if sha256Reference(body) != q.Resource.SHA256 {
		return "different"
	}
	return "matching_bytes"
}
