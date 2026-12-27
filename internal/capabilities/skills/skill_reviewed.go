// [INPUT]: 显式本地候选目录、完整包摘要以及原技能仓库的排他管理锁。
// [OUTPUT]: 有界可比较包证据、原子发布且仍禁用的同一版本。
// [POS]: 不运行候选、不授予权限、不替代旧安装或自动启用。
package skills

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

// ReviewedSkillPackage 只给出核验内容身份和规模，不返回资源内容、主机路径或执行授权。
type ReviewedSkillPackage struct {
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
}

type reviewedSkillResource struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	SHA256     string `json:"sha256"`
	Executable bool   `json:"executable"`
}

func reviewedSkillPackageFingerprint(name string, resources []reviewedSkillResource) (string, error) {
	return canonicaljson.Fingerprint("yifold.skill.reviewed-package.v1", struct {
		Name      string                  `json:"name"`
		Resources []reviewedSkillResource `json:"resources"`
	}{name, resources})
}

// ReviewedSingleFileSkillPackageDigest 由已知的非执行 SKILL.md 原始摘要与字节数
// 重建单文件包的可移植身份。不读取或核验实际文件、声明、来源或运行效果。
func ReviewedSingleFileSkillPackageDigest(name, rawSHA string, bytes int64) (string, error) {
	if !ValidSkillName(name) || !reviewedSkillPathOK(name) || string(contract.Redact([]byte(name))) != name ||
		!contract.ValidEvidenceDigest(rawSHA) || bytes <= 0 || bytes > SkillMaxInstructionsBytes {
		return "", errReviewedSkillSource
	}
	return reviewedSkillPackageFingerprint(name, []reviewedSkillResource{
		{Path: "SKILL.md", Bytes: bytes, SHA256: rawSHA, Executable: false},
	})
}

type reviewedSkillFile struct {
	reviewedSkillResource
	data []byte
}

// 已发布后无法冷核对时，只报告未知，绝不能补装或删除可能已发布的原包。
var ErrReviewedSkillInstallUnconfirmed = errors.New("reviewed skill installation is unconfirmed; inspect the original disabled package without reinstalling")

var errReviewedSkillSource = errors.New("reviewed skill source did not pass exact package checks")

type reviewedSkillSnapshot struct {
	report     ReviewedSkillPackage
	files      []reviewedSkillFile
	info       os.FileInfo
	marker     bool
	markerInfo os.FileInfo
}

// ReviewSkillSource 独立核验本地候选的规范有效载荷，不读取其他目录或生成启用状态。
func ReviewSkillSource(source string, factory PackageViewFactory) (ReviewedSkillPackage, error) {
	snapshot, err := readReviewedSkillSnapshot(source, "", factory, false)
	return snapshot.report, err
}

func reviewedSkillRootCurrent(root *os.Root, path string, identity os.FileInfo) bool {
	pinned, pinErr := root.Stat(".")
	actual, pathErr := os.Lstat(path)
	return pinErr == nil && pathErr == nil && actual.IsDir() && os.SameFile(identity, pinned) && os.SameFile(identity, actual)
}

func reviewedSkillPathOK(path string) bool {
	if path == "." || !fs.ValidPath(path) || !utf8.ValidString(path) || len(path) > 4096 ||
		strings.ContainsAny(path, "\\<>:\"|?*") || strings.IndexFunc(path, func(r rune) bool {
		return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control)
	}) >= 0 {
		return false
	}
	for _, component := range strings.Split(path, "/") {
		stem := strings.ToLower(strings.SplitN(component, ".", 2)[0])
		if strings.TrimSpace(component) != component || strings.HasSuffix(component, ".") ||
			stem == "con" || stem == "prn" || stem == "aux" || stem == "nul" ||
			(len(stem) == 4 && (strings.HasPrefix(stem, "com") || strings.HasPrefix(stem, "lpt")) && stem[3] >= '1' && stem[3] <= '9') {
			return false
		}
	}
	return true
}

func reviewedSkillModeOK(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}

// readReviewedSkillFile 读取同一根句柄下的同一普通文件，避免路径解析与实际读取分属两份资源。
func readReviewedSkillFile(root *os.Root, path string, maximum int64) ([]byte, os.FileInfo, error) {
	before, err := root.Lstat(filepath.FromSlash(path))
	if err != nil || !reviewedSkillModeOK(before) || before.Size() > maximum {
		return nil, nil, errReviewedSkillSource
	}
	file, err := openReviewedSkillRegular(root, filepath.FromSlash(path))
	if err != nil {
		return nil, nil, errReviewedSkillSource
	}
	opened, statErr := file.Stat()
	if statErr != nil || !reviewedSkillModeOK(opened) || !os.SameFile(before, opened) || before.Mode() != opened.Mode() ||
		before.Size() != opened.Size() || !before.ModTime().Equal(opened.ModTime()) || !reviewedSkillSingleLink(file, opened) {
		_ = file.Close()
		return nil, nil, errReviewedSkillSource
	}
	raw, readErr := io.ReadAll(io.LimitReader(file, maximum+1))
	after, afterErr := file.Stat()
	single := reviewedSkillSingleLink(file, opened)
	closeErr := file.Close()
	current, currentErr := root.Lstat(filepath.FromSlash(path))
	if readErr != nil || afterErr != nil || closeErr != nil || currentErr != nil || !single ||
		!reviewedSkillModeOK(after) || !reviewedSkillModeOK(current) ||
		!os.SameFile(opened, after) || !os.SameFile(opened, current) || opened.Mode() != after.Mode() || opened.Mode() != current.Mode() ||
		opened.Size() != int64(len(raw)) || opened.Size() != after.Size() || opened.Size() != current.Size() ||
		!opened.ModTime().Equal(after.ModTime()) || !opened.ModTime().Equal(current.ModTime()) || int64(len(raw)) > maximum {
		return nil, nil, errReviewedSkillSource
	}
	return raw, current, nil
}

type reviewedSkillSnapshotMode uint8

const (
	reviewedSkillSourceMode reviewedSkillSnapshotMode = iota
	reviewedSkillInstalledDisabled
	reviewedSkillInstalledEither
)

// readReviewedSkillSnapshot 保留已安装禁用发布与源审阅的原合同。
func readReviewedSkillSnapshot(source, logicalName string, factory PackageViewFactory, installed bool) (reviewedSkillSnapshot, error) {
	mode := reviewedSkillSourceMode
	if installed {
		mode = reviewedSkillInstalledDisabled
	}
	return readReviewedSkillSnapshotWithMode(source, logicalName, factory, mode)
}

// readReviewedSkillSnapshotWithMode 在有界物理目录内读取规范清单；已发布包权限始终独立核对。
func readReviewedSkillSnapshotWithMode(source, logicalName string, factory PackageViewFactory, mode reviewedSkillSnapshotMode) (reviewedSkillSnapshot, error) {
	var zero reviewedSkillSnapshot
	abs, err := filepath.Abs(source)
	if err != nil || strings.TrimSpace(source) == "" {
		return zero, errReviewedSkillSource
	}
	before, err := os.Lstat(abs)
	if err != nil || !before.IsDir() {
		return zero, errReviewedSkillSource
	}
	view, canonical, err := openPackageView(factory, abs)
	if err != nil {
		return zero, errReviewedSkillSource
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return zero, errReviewedSkillSource
	}
	defer root.Close()
	current := func() bool {
		return reviewedSkillRootCurrent(root, abs, before) && reviewedSkillRootCurrent(root, canonical, before)
	}
	if !current() {
		return zero, errReviewedSkillSource
	}
	return readReviewedSkillOpened(root, before, view, canonical, logicalName, mode, current, nil)
}

// readReviewedSkillOpened 复用原清单编码及受限根读取。仅新固定候选路径额外提供
// 父根的读取边界复核；旧显式来源和已安装包的读取合同保持原样。
func readReviewedSkillOpened(root *os.Root, before os.FileInfo, view PackageView, canonical, logicalName string, mode reviewedSkillSnapshotMode, current, beforeRead func() bool) (reviewedSkillSnapshot, error) {
	var zero reviewedSkillSnapshot
	installed := mode != reviewedSkillSourceMode
	if beforeRead != nil && !beforeRead() {
		return zero, errReviewedSkillSource
	}
	if logicalName == "" {
		logicalName = filepath.Base(canonical)
	}
	if !ValidSkillName(logicalName) {
		return zero, errReviewedSkillSource
	}
	result := reviewedSkillSnapshot{info: before}
	seen := []string{}
	var instructions []byte
	err := walkSkillPackage(root.FS(), func(path string, entry fs.DirEntry) error {
		if beforeRead != nil && !beforeRead() {
			return errReviewedSkillSource
		}
		if !reviewedSkillPathOK(path) || slices.ContainsFunc(seen, func(existing string) bool { return strings.EqualFold(existing, path) }) {
			return errReviewedSkillSource
		}
		seen = append(seen, path)
		if strings.EqualFold(filepath.Base(path), skillDisabledFile) {
			if path != skillDisabledFile || entry.IsDir() || result.marker {
				return errReviewedSkillSource
			}
			raw, info, err := readReviewedSkillFile(root, path, 0)
			if err != nil || len(raw) != 0 || info.Mode().Perm()&0111 != 0 ||
				(installed && !reviewedSkillPublishedMode(info, false)) {
				return errReviewedSkillSource
			}
			result.marker, result.markerInfo = true, info
			return nil
		}
		physical, rel, err := view.Resolve(path)
		if err != nil || rel != path || physical != filepath.Join(canonical, filepath.FromSlash(path)) || view.Ignore(path) || view.Ignore(rel) || view.Ignore(strings.ToLower(path)) {
			return errReviewedSkillSource
		}
		if beforeRead != nil && !beforeRead() {
			return errReviewedSkillSource
		}
		if entry.IsDir() {
			info, err := root.Lstat(filepath.FromSlash(path))
			if err != nil || !info.IsDir() || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
				return errReviewedSkillSource
			}
			return nil
		}
		if len(result.files) >= SkillMaxFiles {
			return errReviewedSkillSource
		}
		limit := int64(SkillMaxResourceBytes)
		if path == "SKILL.md" {
			limit = SkillMaxInstructionsBytes
		} else if strings.EqualFold(path, "SKILL.md") {
			return errReviewedSkillSource
		}
		raw, info, err := readReviewedSkillFile(root, path, limit)
		if err != nil {
			return err
		}
		executable := info.Mode().Perm()&0111 != 0
		if installed && !reviewedSkillPublishedMode(info, executable) {
			return errReviewedSkillSource
		}
		result.report.PackageBytes += int64(len(raw))
		if result.report.PackageBytes > SkillMaxPackageBytes {
			return errReviewedSkillSource
		}
		result.files = append(result.files, reviewedSkillFile{
			reviewedSkillResource{Path: path, Bytes: int64(len(raw)), SHA256: skillDigest(raw), Executable: executable}, raw,
		})
		if path == "SKILL.md" {
			instructions = raw
		}
		return nil
	})
	if err != nil || !current() || (mode == reviewedSkillInstalledDisabled && !result.marker) {
		return zero, errReviewedSkillSource
	}
	if _, _, err := parseSkill(instructions, logicalName); err != nil {
		return zero, errReviewedSkillSource
	}
	slices.SortFunc(result.files, func(a, b reviewedSkillFile) int { return strings.Compare(a.Path, b.Path) })
	resources := make([]reviewedSkillResource, len(result.files))
	for i := range result.files {
		resources[i] = result.files[i].reviewedSkillResource
	}
	result.report.Name = logicalName
	result.report.PackageFiles = len(resources)
	result.report.PackageDigest, err = reviewedSkillPackageFingerprint(logicalName, resources)
	if err != nil {
		return zero, errReviewedSkillSource
	}
	return result, nil
}

func writeReviewedSkillFile(root *os.Root, path string, raw []byte, executable bool) error {
	if err := root.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return errors.New("prepare reviewed skill directory failed")
	}
	mode := os.FileMode(0600)
	if executable {
		mode = 0700
	}
	f, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return errors.New("create reviewed skill file failed")
	}
	n, writeErr := f.Write(raw)
	if n != len(raw) {
		writeErr = errors.Join(writeErr, io.ErrShortWrite)
	}
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return errors.New("write reviewed skill file failed")
	}
	return nil
}

func reviewedSkillDestinationAbsent(root *os.Root, name string) bool {
	_, err := root.Lstat(name)
	return errors.Is(err, fs.ErrNotExist)
}

// InstallReviewedDisabled 检查原审阅摘要、在既有锁内生成私有禁用包并冷读。
// 回调仅核对上层目录冲突，不允许取得同一个锁或写入源包。
func (store SkillStore) InstallReviewedDisabled(source, expectedDigest string, beforePublish func(name string) error) (ReviewedSkillPackage, error) {
	return store.installReviewedDisabled(expectedDigest, beforePublish, func(logicalName string) (reviewedSkillSnapshot, error) {
		return readReviewedSkillSnapshot(source, logicalName, store.openPackage, false)
	}, nil, nil)
}

// installReviewedDisabled 复用原发布事务。仅固定候选入口附带完整审阅与源根身份复核。
func (store SkillStore) installReviewedDisabled(expectedDigest string, beforePublish func(name string) error, readSource func(string) (reviewedSkillSnapshot, error), expected *ReviewedSkillPackage, verifySource func() bool) (report ReviewedSkillPackage, err error) {
	if !reviewedSkillPublicationSupported() {
		return ReviewedSkillPackage{}, ErrReviewedSkillInstallUnsupported
	}
	if !contract.ValidEvidenceDigest(expectedDigest) || beforePublish == nil || readSource == nil {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	initial, err := readSource("")
	if err != nil || initial.report.PackageDigest != expectedDigest || (expected != nil && initial.report != *expected) {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}

	root, verifyStore, closeStore, err := store.openReviewedWorkspace()
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	published := false
	defer func() {
		err = errors.Join(err, closeStore())
		if err != nil && published {
			report, err = ReviewedSkillPackage{}, ErrReviewedSkillInstallUnconfirmed
		}
	}()
	name := initial.report.Name
	if !verifyStore() || !reviewedSkillDestinationAbsent(root, name) {
		return ReviewedSkillPackage{}, errors.New("reviewed skill destination already exists or cannot be inspected")
	}
	if err := beforePublish(name); err != nil {
		return ReviewedSkillPackage{}, err
	}
	fresh, err := readSource(name)
	if err != nil || fresh.report != initial.report || !os.SameFile(initial.info, fresh.info) {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return ReviewedSkillPackage{}, errors.New("reserve reviewed skill stage failed")
	}
	stage := ".skill-reviewed-" + hex.EncodeToString(random[:])
	if !verifyStore() || root.Mkdir(stage, 0700) != nil {
		return ReviewedSkillPackage{}, errors.New("reserve reviewed skill stage failed")
	}
	stageInfo, err := root.Lstat(stage)
	if err != nil || !stageInfo.IsDir() {
		return ReviewedSkillPackage{}, errors.New("reviewed skill stage unavailable")
	}
	defer func() {
		// 只处理本次私有暂存；若身份变化，宁可保留未知目录。
		if !published {
			if actual, readErr := root.Lstat(stage); readErr == nil && os.SameFile(actual, stageInfo) {
				err = errors.Join(err, root.RemoveAll(stage))
			}
		}
	}()
	target, err := root.OpenRoot(stage)
	if err != nil {
		return ReviewedSkillPackage{}, errors.New("open reviewed skill stage failed")
	}
	for _, file := range fresh.files {
		if err := writeReviewedSkillFile(target, filepath.FromSlash(file.Path), file.data, file.Executable); err != nil {
			_ = target.Close()
			return ReviewedSkillPackage{}, err
		}
	}
	if err := writeReviewedSkillFile(target, skillDisabledFile, nil, false); err != nil {
		_ = target.Close()
		return ReviewedSkillPackage{}, err
	}
	if err := errors.Join(syncSkillTree(target), target.Close()); err != nil {
		return ReviewedSkillPackage{}, errors.New("sync reviewed skill stage failed")
	}
	// 外部目录/源包复核必须先于最终暂存读取，否则回调期间变化可能漏过确认。
	if err := beforePublish(name); err != nil {
		return ReviewedSkillPackage{}, err
	}
	finalSource, err := readSource(name)
	if err != nil || finalSource.report != initial.report || !os.SameFile(initial.info, finalSource.info) {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	staged, err := readReviewedSkillSnapshot(filepath.Join(root.Name(), stage), name, store.openPackage, true)
	if err != nil || staged.report != initial.report || !os.SameFile(stageInfo, staged.info) {
		return ReviewedSkillPackage{}, errors.New("reviewed skill stage changed before publication")
	}
	if !verifyStore() || !reviewedSkillDestinationAbsent(root, name) {
		return ReviewedSkillPackage{}, errors.New("reviewed skill destination changed")
	}
	actualStage, err := root.Lstat(stage)
	if err != nil || !os.SameFile(stageInfo, actualStage) {
		return ReviewedSkillPackage{}, errors.New("reviewed skill stage changed before publication")
	}
	if verifySource != nil {
		if !verifySource() || !verifyStore() || !reviewedSkillDestinationAbsent(root, name) {
			return ReviewedSkillPackage{}, errReviewedSkillSource
		}
		actualStage, err = root.Lstat(stage)
		if err != nil || !os.SameFile(stageInfo, actualStage) {
			return ReviewedSkillPackage{}, errors.New("reviewed skill stage changed before publication")
		}
	}
	published, err = publishReviewedSkillNoReplace(root, stage, name)
	if err != nil {
		if published {
			return ReviewedSkillPackage{}, ErrReviewedSkillInstallUnconfirmed
		}
		return ReviewedSkillPackage{}, errors.New("publish reviewed skill failed")
	}
	if !published {
		return ReviewedSkillPackage{}, errors.New("publish reviewed skill failed")
	}
	if err := syncSkillStore(root); err != nil {
		return ReviewedSkillPackage{}, ErrReviewedSkillInstallUnconfirmed
	}
	cold, err := readReviewedSkillSnapshot(filepath.Join(root.Name(), name), name, store.openPackage, true)
	if err != nil || cold.report != initial.report || !os.SameFile(stageInfo, cold.info) || !verifyStore() {
		return ReviewedSkillPackage{}, ErrReviewedSkillInstallUnconfirmed
	}
	return cold.report, nil
}
