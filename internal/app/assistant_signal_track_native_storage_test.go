package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type nativeTrackFixture struct {
	State, Base string
	M           personal.Mandate
	Valid       time.Time
}

func nativeTrackStorageFixture(t *testing.T) (nativeTrackFixture, PersonalScope) {
	t.Helper()
	s, q, entry := signalFixture(t)
	_, seed, err := nativePersonalMemoryScope(s.StateDir, "explorer")
	if err != nil {
		t.Fatal(err)
	}
	_, base, err := readNativePersonalFile(s.StateDir, seed)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := signalDigest(seed.Agent, entry)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	spec := personal.MandateSpec{Title: q.Title, Every: q.Every, Checks: q.Checks, Until: now.Add(q.Duration),
		Signal: &personal.SignalBinding{RecordID: q.RecordID, Baseline: digest, MatchBytes: len(q.Match)}}
	m, err := personal.NewMandate(spec, seed.Agent, now)
	if err != nil {
		t.Fatal(err)
	}
	return nativeTrackFixture{State: q.StateDir, Base: base, M: m, Valid: now.Add(time.Minute * 5)}, s
}

func TestNativeTrackStorageProcessRecovery(t *testing.T) {
	const key = "YIFOLD_NATIVE_TRACK_STORAGE_CHILD"
	if raw := os.Getenv(key); raw != "" {
		var f nativeTrackFixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(85)
		}
		cold, err := claimNativeSignalTrack(context.Background(), f.State, f.Base, f.M, f.Valid)
		if err != nil || !reflect.DeepEqual(cold, f.M) {
			os.Exit(86)
		}
		os.Exit(79)
	}
	f, _ := nativeTrackStorageFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	before, ok, err := readNativeSignalTrack(ctx, f.State, f.M.ID)
	if err != nil || ok || before.ID != "" {
		t.Fatalf("初始冷读: %s %v %v", before.ID, ok, err)
	}
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeTrackStorageProcessRecovery$")
	cmd.Env = append(os.Environ(), key+"="+string(raw))
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 79 {
		t.Fatalf("子进程退出 %v %s", err, output)
	}
	cold, ok, err := readNativeSignalTrack(ctx, f.State, f.M.ID)
	if err != nil || !ok || !reflect.DeepEqual(cold, f.M) || cold.Revision != 1 || len(cold.History) != 0 || !cold.Next.Equal(f.M.Created) {
		t.Fatal("真实冷读与固定 ID/预算/期限不符", ok, err)
	}
	if _, err = claimNativeSignalTrack(ctx, f.State, f.Base, f.M, f.Valid); err == nil {
		t.Fatal("已领取 ID 可重放")
	}
	second := f.M
	second.ID = domain.NewID("mandate")
	existing, ok, err := findNativeSignalTrack(ctx, f.State, second, time.Now())
	if err != nil || !ok || existing.ID != cold.ID {
		t.Fatal("未命中同一委托", err)
	}
	ctrl, err := (Service{}).RunMandate(ctx, MandateCommand{StateDir: f.State, ID: cold.ID, Action: "pause", Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	forward, ok, err := readNativeSignalTrack(ctx, f.State, cold.ID)
	if err != nil || !ok || !reflect.DeepEqual(ctrl.Mandate, forward) || forward.Revision != 2 || forward.State != "paused" {
		t.Fatal("冷读未保留当前控制变更", err)
	}
	if _, err = claimNativeSignalTrack(ctx, f.State, f.Base, second, f.Valid); err == nil {
		t.Fatal("暂停期间被重复登记")
	}
	dir, err := assistantRoot(f.State)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(dir, cold.ID+".json")); err != nil {
		t.Fatal(err)
	}
	if _, ok, err = readNativeSignalTrack(ctx, f.State, cold.ID); err == nil || ok {
		t.Fatal("仅剩领取痕迹不应被报告为不存在")
	}
	if _, err = claimNativeSignalTrack(ctx, f.State, f.Base, f.M, f.Valid); err == nil {
		t.Fatal("只有领取痕迹时重建了同一 ID")
	}
}

func TestNativeTrackStorageContention(t *testing.T) {
	for _, mode := range []string{"same-id", "distinct-id"} {
		t.Run(mode, func(t *testing.T) {
			f, _ := nativeTrackStorageFixture(t)
			start := make(chan struct{})
			results := make(chan string, 12)
			for range 12 {
				m := f.M
				if mode == "distinct-id" {
					m.ID = domain.NewID("mandate")
				}
				go func() {
					<-start
					got, err := claimNativeSignalTrack(t.Context(), f.State, f.Base, m, f.Valid)
					if err != nil {
						results <- ""
						return
					}
					results <- got.ID
				}()
			}
			close(start)
			wins := 0
			var winner string
			for range 12 {
				if id := <-results; id != "" {
					wins++
					winner = id
				}
			}
			if wins != 1 {
				t.Fatalf("实际成功 %d/12", wins)
			}
			dir, err := assistantRoot(f.State)
			if err != nil {
				t.Fatal(err)
			}
			all, err := filepath.Glob(filepath.Join(dir, "mandate_*.json"))
			if err != nil || len(all) != 1 {
				t.Fatal("物理委托数", len(all), err)
			}
			got, ok, err := readNativeSignalTrack(t.Context(), f.State, winner)
			if err != nil || !ok || got.ID != winner || got.Revision != 1 || len(got.History) != 0 {
				t.Fatal("持久事实不匹配", err)
			}
		})
	}
}

func TestNativeTrackStorageRejects(t *testing.T) {
	for _, mode := range []string{"stale-partition", "expired-review", "wrong-role", "wrong-id", "wrong-binding", "expired-source", "cancel", "legacy-memory-lock", "unsafe-mandate-lock", "partial-checkpoint", "foreign-checkpoint", "duplicate-legacy", "scan-limit"} {
		t.Run(mode, func(t *testing.T) {
			f, s := nativeTrackStorageFixture(t)
			dir, err := assistantRoot(f.State)
			if err != nil {
				t.Fatal(err)
			}
			ctx := t.Context()
			name := f.M.ID + ".json"
			path := filepath.Join(dir, name)
			var preserved []byte
			switch mode {
			case "stale-partition":
				_, err = s.Add(PersonalEntry{Kind: "intent", Text: "新的隔离偏好"}, time.Hour)
			case "expired-review":
				f.Valid = f.M.Created
			case "wrong-role":
				_, other, e := nativePersonalMemoryScope(f.State, "organizer")
				if e != nil {
					t.Fatal(e)
				}
				f.M.AgentDigest = other.Agent
			case "wrong-id":
				f.M.ID = "../invalid"
			case "wrong-binding":
				f.M.Spec.Signal.Baseline = strings.Repeat("a", 64)
			case "expired-source":
				f.M.Spec.Until = f.M.Created.Add(48 * time.Hour)
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "legacy-memory-lock":
				_, seed, e := nativePersonalMemoryScope(f.State, "explorer")
				if e != nil {
					t.Fatal(e)
				}
				lease, e := lock.Acquire(filepath.Join(dir, seed.name()+".lock"))
				if e != nil {
					t.Fatal(e)
				}
				defer lease.Release()
			case "unsafe-mandate-lock":
				err = os.Symlink(filepath.Join(t.TempDir(), "absent"), path+".lock")
			case "partial-checkpoint":
				preserved = []byte("{")
				err = os.WriteFile(path, preserved, 0600)
			case "foreign-checkpoint":
				_, other, e := nativePersonalMemoryScope(f.State, "organizer")
				if e != nil {
					t.Fatal(e)
				}
				m := f.M
				m.AgentDigest = other.Agent
				preserved, e = checkpointBytes(name, m)
				if e != nil {
					t.Fatal(e)
				}
				err = os.WriteFile(path, preserved, 0600)
			case "duplicate-legacy":
				m := f.M
				m.ID = domain.NewID("mandate")
				_, err = storeMandate(ctx, f.State, m)
			case "scan-limit":
				// 目录预算测试只登记隔离空条目，不创建或扫描用户文件。
				for range nativeTrackMaxCheckpoints + 1 {
					m := f.M
					m.ID = domain.NewID("mandate")
					m.State = "revoked"
					n := m.ID + ".json"
					b, e := checkpointBytes(n, m)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(filepath.Join(dir, n), b, 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = claimNativeSignalTrack(ctx, f.State, f.Base, f.M, f.Valid); err == nil {
				t.Fatal("接受无效/不确定状态")
			}
			if preserved != nil {
				if b, e := os.ReadFile(path); e != nil || !bytes.Equal(preserved, b) {
					t.Fatal("覆盖原文件", e)
				}
				if _, ok, e := readNativeSignalTrack(ctx, f.State, f.M.ID); e == nil || ok {
					t.Fatal("异角色或不完整检查点泄露/可见")
				}
			} else if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("意外创建检查点", e)
			}
		})
	}
}
