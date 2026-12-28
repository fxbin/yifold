package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

var errNativeSourceReview = errors.New("公开来源或资料版本已变化，请重新核对")

type nativeSourceReader func(context.Context, string) ([]byte, error)

func nativeSourceText(s string, limit int) bool {
	return s != "" && len(s) <= limit && utf8.ValidString(s) && strings.TrimSpace(s) == s && !hasMemoryControl(PersonalEntry{Text: s}) && string(contract.Redact([]byte(s))) == s
}
func nativePublicSourceURL(raw string) bool {
	return nativeSourceText(raw, 512) && !strings.ContainsRune(raw, '\\') && strings.IndexFunc(raw, unicode.IsSpace) < 0 && tools.ValidPublicSourceURL(raw)
}

// ValidNativePublicSourceURL reports the existing native URL shape only; it does not read the source or grant a request.
func ValidNativePublicSourceURL(raw string) bool { return nativePublicSourceURL(raw) }
func validNativePublicSource(q NativePublicSourceRequest) bool {
	return q.AllowPublicRead && (q.Kind == "case" || q.Kind == "counterexample" || q.Kind == "signal") && nativePublicSourceURL(q.URL) && nativeSourceText(q.Match, 512)
}
func nativeSourceReview(role, base, src string, q NativePublicSourceRequest) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-public-source-review-v1", struct {
		Role, Base, Source string
		Request            NativePublicSourceRequest
	}{role, base, src, q})
}
func existingNativeSource(f personalFile, e PersonalEntry, now time.Time) (*PersonalRecord, error) {
	var found *PersonalRecord
	for i := range f.Records {
		r := &f.Records[i]
		if nativeMemoryState(*r, now) == "active" && reflect.DeepEqual(r.Entry, e) {
			if found != nil {
				return nil, errNativeSourceReview
			}
			found = r
		}
	}
	return found, nil
}

// 同一只读根、同一文件身份横跨整个读取过程。首次使用时保持目录和分区都不存在，不为预览落盘。
func withNativeSourceSnapshot(state string, seed personalFile, visit func(personalFile, string) error) error {
	return withNativeSourceSnapshotGuarded(state, seed, nil, visit)
}

// The detached watch binds this separately opened source snapshot to its
// original physical launch root. Failure never permits visit/GET on a new
// root or a missing/unsafe source. Nil preserves the existing preview path.
func withNativeSourceSnapshotGuarded(state string, seed personalFile, guard func(*os.Root, string) error, visit func(personalFile, string) error) (err error) {
	path, e := assistantRoot(state)
	if e != nil {
		return e
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return e
	}
	info, e := os.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		if guard != nil {
			return errNativeSourceReview
		}
		base, e := nativePersonalBaseDigest(canonical, seed, true)
		if e != nil {
			return e
		}
		absent := func() bool {
			_, e := os.Lstat(path)
			now, ce := canonicalNativePersonalRoot(path)
			return errors.Is(e, os.ErrNotExist) && ce == nil && now == canonical
		}
		if !absent() {
			return errNativeSourceReview
		}
		if e = visit(seed, base); e != nil {
			return e
		}
		if !absent() {
			return errNativeSourceReview
		}
		return nil
	}
	if e != nil {
		return e
	}
	root, info2, e := openAssistantProbeRoot(path)
	if e != nil {
		return e
	}
	if guard == nil {
		defer root.Close()
	} else {
		defer func() { err = errors.Join(err, root.Close()) }()
	}
	current := func() bool {
		return nativePersonalRootCurrent(root, path, canonical, info2) && (guard == nil || guard(root, canonical) == nil)
	}
	if !os.SameFile(info, info2) || !current() {
		return errNativeSourceReview
	}
	if guard != nil {
		fi, fe := root.Lstat(seed.name())
		if fe != nil || !nativeSignalBackgroundPrivateData(fi) {
			return errNativeSourceReview
		}
	}
	before, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil {
		return e
	}
	if guard != nil && (before.absent || !nativeSignalBackgroundPrivateData(before.info) || !current()) {
		return errNativeSourceReview
	}
	if e = visit(before.file, before.baseDigest); e != nil {
		return e
	}
	if guard != nil {
		fi, fe := root.Lstat(seed.name())
		if fe != nil || !nativeSignalBackgroundPrivateData(fi) || !os.SameFile(fi, before.info) || !current() {
			return errNativeSourceReview
		}
	}
	after, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(before, after) || guard != nil && !nativeSignalBackgroundPrivateData(after.info) || !current() {
		return errNativeSourceReview
	}
	return nil
}

func readNativePublicExcerpt(ctx context.Context, state string, q NativePublicSourceRequest, confirm *NativePublicSourceConfirmRequest, read nativeSourceReader) (NativePublicSourcePreview, PersonalEntry, error) {
	var out NativePublicSourcePreview
	var entry PersonalEntry
	if e := ctx.Err(); e != nil {
		return out, entry, e
	}
	if !validNativePublicSource(q) || read == nil {
		return out, entry, errors.New("需明确同意读取一个公开 HTTPS 地址，并提供类别与定位词")
	}
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		return out, entry, e
	}
	e = withNativeSourceSnapshot(state, seed, func(f personalFile, base string) error {
		if confirm != nil {
			c := confirm
			if c.BaseDigest != base || !contract.ValidEvidenceDigest(c.SourceDigest) || !contract.ValidEvidenceDigest(c.ReviewDigest) || c.SourceDigest == base || c.ReviewDigest == base || c.ReviewDigest == c.SourceDigest {
				return errNativeSourceReview
			}
			proof, e := nativeSourceReview(seed.Agent, base, c.SourceDigest, q)
			if e != nil || proof != c.ReviewDigest {
				return errNativeSourceReview
			}
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		raw, e := read(ctx, q.URL)
		if e != nil {
			return errors.New("公开来源未能读取")
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		entry, e = discoverySourceEntry(raw, q.Kind, q.URL, q.Match)
		if e != nil {
			return e
		}
		observed := time.Now().UTC()
		src, e := signalDigest(seed.Agent, entry)
		if e != nil {
			return e
		}
		if confirm != nil && src != confirm.SourceDigest {
			return errNativeSourceReview
		}
		out = NativePublicSourcePreview{URL: q.URL, Kind: q.Kind, Match: q.Match, BaseDigest: base, SourceDigest: src, ObservedAt: observed, Excerpt: entry.Text, Status: "reviewable"}
		found, e := existingNativeSource(f, entry, observed)
		if e != nil {
			return e
		}
		if found != nil {
			if confirm != nil {
				return errNativeSourceReview
			}
			out.Status = "existing"
			out.RecordID = found.ID
			out.ExpiresAt = found.Expires
			return nil
		}
		if len(f.Records) >= personal.MaxRecords {
			return errors.New("资料已达上限，请先撤回旧资料")
		}
		out.ReviewDigest, e = nativeSourceReview(seed.Agent, base, src, q)
		return e
	})
	if e != nil {
		return NativePublicSourcePreview{}, PersonalEntry{}, e
	}
	if e = ctx.Err(); e != nil {
		return NativePublicSourcePreview{}, PersonalEntry{}, e
	}
	return out, entry, nil
}

// PreviewNativePublicSource 仅取材一次，不写入个人资料，不调用模型。
func (Service) PreviewNativePublicSource(ctx context.Context, state string, q NativePublicSourceRequest) (NativePublicSourcePreview, error) {
	return previewNativePublicSource(ctx, state, q, tools.PublicSource)
}
func previewNativePublicSource(ctx context.Context, state string, q NativePublicSourceRequest, read nativeSourceReader) (NativePublicSourcePreview, error) {
	p, _, e := readNativePublicExcerpt(ctx, state, q, nil, read)
	return p, e
}

// ConfirmNativePublicSource 原版本和核对摘要通过后才重新取材；只落盘本次相同的实际摘录。
func (Service) ConfirmNativePublicSource(ctx context.Context, state string, q NativePublicSourceConfirmRequest) (NativePublicSourceReceipt, error) {
	return confirmNativePublicSource(ctx, state, q, tools.PublicSource)
}
func confirmNativePublicSource(ctx context.Context, state string, q NativePublicSourceConfirmRequest, read nativeSourceReader) (NativePublicSourceReceipt, error) {
	var out NativePublicSourceReceipt
	p, entry, e := readNativePublicExcerpt(ctx, state, q.NativePublicSourceRequest, &q, read)
	if e != nil {
		return out, e
	}
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		return out, e
	}
	actual, r, digest, e := withNativePersonalMutation(state, seed, p.BaseDigest, func(f *personalFile, now time.Time) (PersonalRecord, error) {
		if e := ctx.Err(); e != nil {
			return PersonalRecord{}, e
		}
		existing, e := existingNativeSource(*f, entry, now)
		if e != nil || existing != nil || len(f.Records) >= personal.MaxRecords {
			return PersonalRecord{}, errNativeSourceReview
		}
		_, r, e := personal.Add(nil, seed.Category, entry, personal.DefaultTTL, now)
		if e != nil {
			return PersonalRecord{}, e
		}
		f.Records = append(f.Records, r)
		return r, ctx.Err()
	})
	if e != nil {
		return out, errors.New("资料保存结果未核对；请重新读取探索角色，不要自动重试")
	}
	saved, found := nativeFindMemory(actual, r.ID)
	if !found || r.Expires == nil || !reflect.DeepEqual(r, saved) || !contract.ValidEvidenceDigest(digest) || digest == p.BaseDigest {
		return out, errNativeSourceReview
	}
	return NativePublicSourceReceipt{RecordID: r.ID, Kind: q.Kind, URL: q.URL, BaseDigest: p.BaseDigest, NewDigest: digest, SourceDigest: p.SourceDigest, ReviewDigest: p.ReviewDigest, ObservedAt: p.ObservedAt, ExpiresAt: *r.Expires, State: "applied"}, nil
}
