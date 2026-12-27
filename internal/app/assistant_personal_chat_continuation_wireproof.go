package app

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
)

// 每个会话共享 model-sends 目录。冷读只确认目标Run的一对真实发送记录，
// 但必须检查有限目录中不存在另一条该Run的发送意图。
func verifyNativePersonalChatWireForRun(dir string, c nativePersonalChatClaim, j nativeDiscoveryJournalProof) error {
	root, ri, e := openAssistantProbeRoot(dir)
	if e != nil {
		return e
	}
	defer root.Close()
	sends, si, e := openAssistantProbeChild(root, modelSendsDir)
	if e != nil {
		return e
	}
	defer sends.Close()
	list := func() ([]string, error) {
		d, e := sends.Open(".")
		if e != nil {
			return nil, e
		}
		names, e := d.Readdirnames(129)
		closeErr := d.Close()
		if len(names) > 128 || closeErr != nil || e != nil && !errors.Is(e, io.EOF) {
			return nil, ErrStateCorrupt
		}
		if len(names) < 2 {
			return nil, ErrStateCorrupt
		}
		// Short positive Readdirnames may return EOF.
		slices.Sort(names)
		return names, nil
	}
	names, e := list()
	if e != nil {
		return e
	}
	target := fmt.Sprintf("%x", sha256.Sum256([]byte(j.attempt)))
	intents := map[string]modelSendIntent{}
	observations := map[string]modelHTTPObservation{}
	count := 0
	for _, name := range names {
		if prefix, ok := strings.CutSuffix(name, ".intent.json"); ok {
			var v modelSendIntent
			if readNativeDiscoveryWire(sends, name, &v) != nil || prefix != fmt.Sprintf("%x", sha256.Sum256([]byte(v.Attempt))) || v.Attempt == "" || v.Run == "" || !contract.ValidEvidenceDigest(v.BodySHA256) || v.At.IsZero() {
				return ErrStateCorrupt
			}
			intents[prefix] = v
			if v.Run == c.RunID {
				count++
			}
		} else if prefix, ok := strings.CutSuffix(name, ".http.json"); ok {
			var v modelHTTPObservation
			if readNativeDiscoveryWire(sends, name, &v) != nil || prefix != fmt.Sprintf("%x", sha256.Sum256([]byte(v.Attempt))) || v.Attempt == "" || v.At.IsZero() {
				return ErrStateCorrupt
			}
			observations[prefix] = v
		} else {
			return ErrStateCorrupt
		}
	}
	for prefix, v := range observations {
		intent, ok := intents[prefix]
		if !ok || v.Attempt != intent.Attempt || v.At.Before(intent.At) {
			return ErrStateCorrupt
		}
	}
	i, found := intents[target]
	o, observed := observations[target]
	if count != 1 || !found || !observed || i.Attempt != j.attempt || i.Run != c.RunID || i.Protocol != c.Protocol || i.Remaining != c.MaxOutputTokens || o.Status < 200 || o.Status >= 300 || i.At.Before(j.started.OccurredAt) || o.At.After(j.finished.OccurredAt) {
		return ErrStateCorrupt
	}
	if c.Memory != nil {
		if i.PersonalContextDigest != c.Memory.ContextDigest || !i.At.Before(c.Memory.ExpiresAt) || !i.At.Before(c.ValidUntil) {
			return ErrStateCorrupt
		}
	} else if i.PersonalContextDigest != "" {
		return ErrStateCorrupt
	}
	again, e := list()
	if e != nil || !slices.Equal(names, again) || !probeRootCurrent(root, dir, ri) || !probeChildCurrent(root, sends, modelSendsDir, si) {
		return ErrStateCorrupt
	}
	// Recheck all candidate bytes; another run's changed intent cannot become
	// an unnoticed second dispatch of this selected Run.
	for prefix, expected := range intents {
		var actual modelSendIntent
		if readNativeDiscoveryWire(sends, prefix+".intent.json", &actual) != nil || !reflect.DeepEqual(expected, actual) {
			return ErrStateCorrupt
		}
	}
	for prefix, expected := range observations {
		var actual modelHTTPObservation
		if readNativeDiscoveryWire(sends, prefix+".http.json", &actual) != nil || !reflect.DeepEqual(expected, actual) {
			return ErrStateCorrupt
		}
	}
	last, e := list()
	if e != nil || !slices.Equal(names, last) || !probeRootCurrent(root, dir, ri) || !probeChildCurrent(root, sends, modelSendsDir, si) {
		return ErrStateCorrupt
	}
	return nil
}
