package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func followupRecoveryFixture(t *testing.T) (SignalFollowupRequest, SignalFollowupView, PersonalScope) {
	t.Helper()
	_, q := decisionFixture(t)
	svc := Service{}
	dr := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute)}
	p, err := svc.DecideSignal(t.Context(), dr, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.DecideSignal(t.Context(), dr, p.Digest); err != nil {
		t.Fatal(err)
	}
	d, err := organizer()
	if err != nil {
		t.Fatal(err)
	}
	todos := PersonalScope{StateDir: q.StateDir, Agent: d, Category: "todo"}
	req := SignalFollowupRequest{SignalReviewRequest: q, DecisionVersion: 1, Text: "核对合成活动规则，不执行报名", Due: time.Now().Add(10 * time.Minute)}
	preview, err := svc.PrepareSignalFollowup(t.Context(), req, "")
	if err != nil {
		t.Fatal(err)
	}
	return req, preview, todos
}

func followupRecoverySnapshot(t *testing.T, state string) map[string]string {
	t.Helper()
	dir, err := assistantRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]string)
	for _, f := range list {
		if f.IsDir() {
			t.Fatal("unexpected directory", f.Name())
		}
		raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name()] = string(raw)
	}
	return out
}

// 两次真实子进程中断，分别发生在预留落盘与待办落盘后的准确生产边界。
func TestSignalFollowupColdRecovery(t *testing.T) {
	const marker = "--followup-interrupt"
	const interrupted = 73
	args := os.Args
	if len(args) >= 5 && args[len(args)-4] == marker {
		var req SignalFollowupRequest
		if err := json.Unmarshal([]byte(args[len(args)-3]), &req); err != nil {
			t.Fatal(err)
		}
		digest := args[len(args)-2]
		want := signalFollowupStage(args[len(args)-1])
		if want != followupReserved && want != followupTodoWritten {
			t.Fatal("invalid fixture stage")
		}
		_, err := (Service{}).prepareSignalFollowup(t.Context(), req, digest, func(stage signalFollowupStage) {
			if stage == want {
				os.Exit(interrupted)
			}
		})
		t.Fatalf("未进入预期中断点: %v", err)
	}
	for _, stage := range []signalFollowupStage{followupReserved, followupTodoWritten} {
		t.Run(string(stage), func(t *testing.T) {
			req, preview, todos := followupRecoveryFixture(t)
			sentinel, err := todos.Add(PersonalEntry{Text: "隔离哨兵，不应被跟进影响"}, 0)
			if err != nil {
				t.Fatal(err)
			}
			before := followupRecoverySnapshot(t, req.StateDir)
			raw, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, exe, "-test.run=^TestSignalFollowupColdRecovery$", "--", marker, string(raw), preview.Digest, string(stage))
			output, err := child.CombinedOutput()
			var exit *exec.ExitError
			if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != interrupted {
				t.Fatalf("未复现中断: %v: %s", err, output)
			}
			after := followupRecoverySnapshot(t, req.StateDir)
			for _, name := range []string{req.ID + ".json", signalDecisionFilename(req.ID)} {
				if before[name] == "" || before[name] != after[name] {
					t.Fatal("原委托/决定被中断修改", name)
				}
			}
			_, todoFile, err := todos.locate()
			if err != nil {
				t.Fatal(err)
			}
			if stage == followupReserved && before[todoFile.name()] != after[todoFile.name()] {
				t.Fatal("仅预留时待办已发生变化")
			}
			var receipt signalFollowupReceipt
			err = withAssistantState(req.StateDir, preview.ID+".json", false, func(root *os.Root) error {
				var readErr error
				receipt, readErr = loadCheckpoint[signalFollowupReceipt](root, preview.ID+".json")
				return readErr
			})
			if err != nil || receipt.State != "pending" || receipt.Digest != preview.Digest || receipt.TodoID == "" {
				t.Fatal("真实预留回执丢失", err)
			}
			svc := Service{}
			want := "missing"
			expectedRows := 1
			if stage == followupTodoWritten {
				want, expectedRows = "open", 2
			}
			status, err := svc.SignalFollowupStatus(t.Context(), req.StateDir, preview.ID)
			if err != nil || status.State != "pending" || status.TodoStatus != want || status.TodoID != receipt.TodoID || status.Text != "" {
				t.Fatal("冷读状态错误", status, err)
			}
			rows, err := todos.All()
			if err != nil || len(rows) != expectedRows {
				t.Fatal("意外待办数量", len(rows), err)
			}
			for _, r := range rows {
				if r.ID == sentinel.ID {
					if !reflect.DeepEqual(r, sentinel) {
						t.Fatal("哨兵被更改")
					}
				} else {
					h, err := todoIdentity(r)
					if r.ID != receipt.TodoID || r.Text != req.Text || r.At == nil || !r.At.Equal(req.Due) || h != receipt.TodoDigest || err != nil {
						t.Fatal("实际待办身份不符", err)
					}
				}
			}
			bad := req
			bad.Text += " 再试"
			for _, replay := range []struct {
				q       SignalFollowupRequest
				confirm string
			}{{req, ""}, {req, preview.Digest}, {bad, preview.Digest}} {
				if _, err = svc.PrepareSignalFollowup(t.Context(), replay.q, replay.confirm); err == nil {
					t.Fatal("中断结果被重派")
				}
			}
			if !reflect.DeepEqual(after, followupRecoverySnapshot(t, req.StateDir)) {
				t.Fatal("冷读/拒绝重派改写文件")
			}
			if stage == followupTodoWritten {
				if _, err = todos.Close(receipt.TodoID, false); err != nil {
					t.Fatal(err)
				}
				status, err = svc.SignalFollowupStatus(t.Context(), req.StateDir, preview.ID)
				if err != nil || status.State != "pending" || status.TodoStatus != "closed" {
					t.Fatal(status, err)
				}
				if _, err = todos.Close(receipt.TodoID, true); err != nil {
					t.Fatal(err)
				}
				status, err = svc.SignalFollowupStatus(t.Context(), req.StateDir, preview.ID)
				if err != nil || status.State != "pending" || status.TodoStatus != "missing" {
					t.Fatal(status, err)
				}
				if _, err = svc.PrepareSignalFollowup(t.Context(), req, preview.Digest); err == nil {
					t.Fatal("删除后重派")
				}
				rows, err = todos.All()
				if err != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], sentinel) {
					t.Fatal("意外新增或改写", err)
				}
			}
		})
	}
}

func TestSignalFollowupSnapshotDrift(t *testing.T) {
	t.Run("todo", func(t *testing.T) {
		req, preview, todos := followupRecoveryFixture(t)
		svc := Service{}
		v, err := svc.PrepareSignalFollowup(t.Context(), req, preview.Digest)
		if err != nil {
			t.Fatal(err)
		}
		got, err := svc.signalFollowupStatus(t.Context(), req.StateDir, v.ID, func() {
			if _, err := todos.Close(v.TodoID, false); err != nil {
				t.Fatal(err)
			}
		})
		if err == nil || got != (SignalFollowupView{}) {
			t.Fatal("读取期间待办变化仍返回旧状态", got, err)
		}
		cold, err := svc.SignalFollowupStatus(t.Context(), req.StateDir, v.ID)
		if err != nil || cold.TodoStatus != "closed" || cold.State != "created" {
			t.Fatal(cold, err)
		}
	})
	t.Run("receipt", func(t *testing.T) {
		req, preview, _ := followupRecoveryFixture(t)
		svc := Service{}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		reserved := make(chan struct{})
		resume := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			_, err := svc.prepareSignalFollowup(ctx, req, preview.Digest, func(stage signalFollowupStage) {
				if stage == followupReserved {
					close(reserved)
					select {
					case <-resume:
					case <-ctx.Done():
					}
				}
			})
			done <- err
		}()
		select {
		case <-reserved:
		case err := <-done:
			t.Fatal("未达到真实预留", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		got, err := svc.signalFollowupStatus(ctx, req.StateDir, preview.ID, func() {
			close(resume)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
		if err == nil || got != (SignalFollowupView{}) {
			t.Fatal("读取期间回执变化仍返回旧状态", got, err)
		}
		cold, err := svc.SignalFollowupStatus(ctx, req.StateDir, preview.ID)
		if err != nil || cold.State != "created" || cold.TodoStatus != "open" {
			t.Fatal(cold, err)
		}
	})
}
