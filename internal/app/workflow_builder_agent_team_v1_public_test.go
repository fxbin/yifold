//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func publicTeamHashV1(body []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(body)) }

func publicTeamReceiptFileV1(t *testing.T, path string, expected any) []byte {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		t.Fatalf("原私有持久回执缺失或身份不符：%v", err)
	}
	body, err := os.ReadFile(path)
	want, marshalErr := json.Marshal(expected)
	if err != nil || marshalErr != nil || !bytes.Equal(body, want) {
		t.Fatalf("原持久回执不等于公开API的冷读结果：read=%v marshal=%v", err, marshalErr)
	}
	return body
}

// publicTeamColdJournalV1 独立从真实每根本机 SQLite Journal 重放，核读文件
// 回执、原绑定和最终正文，而非把端口自述/团队 result 本身当成执行证据。
func publicTeamColdJournalV1(t *testing.T, ctx context.Context, state string, r SyntheticAgentTeamRunReceiptV1, fingerprint, path string, body []byte, answer string) (domain.RunProjection, []domain.Event, os.FileInfo) {
	t.Helper()
	j, err := openReadOnlyJournalContext(ctx, state, r.WorkspaceHash)
	if err != nil {
		t.Fatalf("原角色独立Journal无法冷读：%v", err)
	}
	defer func() {
		if err := j.Close(); err != nil {
			t.Error(err)
		}
	}()
	rows, err := j.Load(ctx, r.RunID)
	if err != nil || len(rows) == 0 {
		t.Fatalf("原run事件缺失: %v", err)
	}
	p, err := domain.Replay(rows)
	if err != nil {
		t.Fatalf("原真实Journal回放失败：%v", err)
	}
	last := rows[len(rows)-1]
	if p.ID != r.RunID || p.SessionID != r.SessionID || p.WorkspaceHash != r.WorkspaceHash || p.ConfigFingerprint != fingerprint ||
		p.State != domain.RunCompleted || p.LastSeq != r.TerminalSeq || last.EventHash != r.TerminalHash || last.Type != domain.EventRunCompleted ||
		p.PendingOperation != nil || p.PendingApproval != nil || p.LastMutationSeq != 0 || p.VerificationSucceeded ||
		p.PrevRunID != "" || p.ParentRunID != "" || p.ForkSource != nil || publicTeamHashV1([]byte(p.Task)) != r.TaskSHA256 {
		t.Fatal("独立原只读角色Projection与实际团队回执不一致")
	}
	var final domain.RunCompletedPayload
	if json.Unmarshal(last.Payload, &final) != nil || final.FinalResponse != answer || p.LastAssistantMessage != answer ||
		r.ResponseSHA256 != publicTeamHashV1([]byte(answer)) {
		t.Fatal("角色真实最终正文或冷摘要不符")
	}
	var op domain.OperationID
	var proposed, started, succeeded, toolResults, modelStarts, modelFinished int
	var successful contract.ToolResult
	for _, e := range rows {
		switch e.Type {
		case domain.EventModelRequestStarted:
			modelStarts++
		case domain.EventModelResponseFinished:
			modelFinished++
		case domain.EventToolCallProposed:
			proposed++
			var a struct {
				ToolName  string `json:"tool_name"`
				Arguments struct {
					Path string `json:"path"`
				} `json:"arguments"`
			}
			if e.OperationID == nil || json.Unmarshal(e.Payload, &a) != nil || a.ToolName != "read_file" || a.Arguments.Path != path {
				t.Fatalf("第%d事件不是原角色真实固定读取：%s", e.Seq, e.Payload)
			}
			op = *e.OperationID
		case domain.EventOperationStarted:
			started++
			var a struct {
				ToolName        string `json:"tool_name"`
				SideEffectClass string `json:"side_effect_class"`
			}
			if e.OperationID == nil || *e.OperationID != op || json.Unmarshal(e.Payload, &a) != nil || a.ToolName != "read_file" || a.SideEffectClass != "none" {
				t.Fatal("不是原唯一只读工具开始")
			}
		case domain.EventOperationSucceeded:
			succeeded++
			var a struct {
				ToolName string              `json:"tool_name"`
				Result   contract.ToolResult `json:"result"`
			}
			if e.OperationID == nil || *e.OperationID != op || json.Unmarshal(e.Payload, &a) != nil || a.ToolName != "read_file" {
				t.Fatal("原工具成功未绑定原read_file")
			}
			successful = a.Result
			var read struct {
				Path       string `json:"path"`
				Content    string `json:"content"`
				Offset     int64  `json:"offset"`
				TotalBytes int64  `json:"total_bytes"`
			}
			if json.Unmarshal(successful.Data, &read) != nil || read.Path != path || read.Content != string(body) ||
				read.Offset != 0 || read.TotalBytes != int64(len(body)) || successful.Bytes != int64(len(body)) ||
				successful.SHA256 != publicTeamHashV1(body) || successful.Truncated || !successful.OK || successful.Code != "ok" {
				t.Fatalf("冷Journal真实read_file内容、摘要或范围错：%s", e.Payload)
			}
		case domain.EventToolResultAppended:
			toolResults++
			var a contract.ToolResult
			if e.OperationID == nil || *e.OperationID != op || json.Unmarshal(e.Payload, &a) != nil ||
				!a.OK || a.SHA256 != successful.SHA256 || !bytes.Equal(a.Data, successful.Data) {
				t.Fatal("原真实读取回执未如实进入工具结果")
			}
		case domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled, domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1, domain.EventVerificationCommandProposed:
			t.Fatalf("只读团队运行出现不应有的操作/权限事件：%s", e.Type)
		}
	}
	if proposed != 1 || started != 1 || succeeded != 1 || toolResults != 1 || r.ReadCount != 1 || modelStarts != 2 || modelFinished != 2 {
		t.Fatalf("原角色物理工具/替身轮次计数不符：%d/%d/%d/%d, model events=%d/%d", proposed, started, succeeded, toolResults, modelStarts, modelFinished)
	}
	info, err := os.Lstat(filepath.Join(state, "workspaces", safeWorkspaceDir(r.WorkspaceHash), "runs.db"))
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("原每根独立SQLite缺失: %v", err)
	}
	t.Logf("角色 %s 原run=%s session=%s workspace=%s terminal_seq=%d read=%s sha=%s 模型端替身调用2/真实读取1", r.NodeID, r.RunID, r.SessionID, r.WorkspaceHash, r.TerminalSeq, path, successful.SHA256)
	return p, rows, info
}

// TestSyntheticAgentTeamPublicV1 使用公开真实 Draft/Run/Read 串联两个根、
// 独立审查和待人工节点。端口均为显式本机合成实现；没有真实模型/HTTP。
func TestSyntheticAgentTeamPublicV1(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	f := newSyntheticTeamAcceptanceFixture(t)
	indexPath := filepath.Join(f.req.Workspace, ".git", "index")
	beforeIndex, err := os.ReadFile(indexPath)
	if err != nil || len(beforeIndex) == 0 {
		t.Fatalf("原合成 Git index 无法核对：%v", err)
	}
	assertIndexUnchanged := func() {
		t.Helper()
		current, err := os.ReadFile(indexPath)
		if err != nil || !bytes.Equal(current, beforeIndex) {
			t.Fatalf("原合成 Git index 字节改变：%v", err)
		}
	}
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Error("公开合成入口不应调用外层通用真实Provider factory")
		return nil, errors.New("unexpected generic provider")
	}}
	review, err := service.DraftSyntheticAgentTeamV1(ctx, f.req, f.coordinator)
	if err != nil {
		t.Fatalf("实际公开合成设计失败：%v", err)
	}
	if len(review.Draft.Draft.Nodes) != 4 || !review.Draft.ReviewOnly || review.Request != f.req || review.Baseline.Base != f.req.Base || review.Digest == "" {
		t.Fatal("未获得精确待人工审阅图/同源冻结基线")
	}
	nodes := review.Draft.Draft.Nodes
	wantWaves := [][]string{{nodes[0].ID, nodes[1].ID}, {nodes[2].ID}, {nodes[3].ID}}
	if !reflect.DeepEqual(review.Draft.Waves, wantWaves) {
		t.Fatalf("实际依赖wave不符:%v", review.Draft.Waves)
	}
	if initial := f.stats(); initial.Coordinator != 1 || initial.Calls != ([3]int{}) {
		t.Fatal("草案应仅消费1次无工具协调端口")
	}
	claimPath := filepath.Join(f.req.StateDir, "synthetic-team-v1-"+f.req.LaunchID+".claim.json")
	resultPath := filepath.Join(f.req.StateDir, "synthetic-team-v1-"+f.req.LaunchID+".result.json")
	assertAbsent := func(path string) {
		t.Helper()
		if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
			t.Fatalf("未获审阅前意外持久化 %s: %v", filepath.Base(path), e)
		}
	}
	assertAbsent(claimPath)
	assertAbsent(resultPath)
	if _, e := service.RunSyntheticAgentTeamV1(ctx, review, "sha256:"+strings.Repeat("0", 64), f.providers); e == nil {
		t.Fatal("不匹配原审阅摘要竟能执行")
	}
	assertAbsent(claimPath)
	assertAbsent(resultPath)
	if _, e := service.ReadSyntheticAgentTeamV1(ctx, review, review.Digest); e == nil {
		t.Fatal("原领取/结果不存在不应猜测已完成")
	}
	if f.stats().Calls != ([3]int{}) {
		t.Fatal("无效确认或冷读派发了合成端口")
	}
	result, err := service.RunSyntheticAgentTeamV1(ctx, review, review.Digest, f.providers)
	if err != nil {
		t.Fatalf("实际公开合成团队运行失败：%v", err)
	}
	if result.State != "waiting_human" || result.HumanNode != nodes[3].ID || !result.CleanupConfirmed || result.ReviewDigest != review.Digest {
		t.Fatal("公共运行必须停在原人工门而非视作验收")
	}
	stats := f.stats()
	if stats.Coordinator != 1 || stats.Calls != ([3]int{2, 2, 2}) || !stats.RootOverlap || !stats.DistinctViews {
		t.Fatalf("真实两根重叠/三角色独立view/替身请求计数未达：%+v", stats)
	}
	entered := stats.RootEntered[0]
	if stats.RootEntered[1].After(entered) {
		entered = stats.RootEntered[1]
	}
	left := stats.RootLeft[0]
	if stats.RootLeft[1].Before(left) {
		left = stats.RootLeft[1]
	}
	overlap := left.Sub(entered)
	if stats.RootFinished != ([2]bool{true, true}) || entered.IsZero() || left.IsZero() || overlap <= 0 {
		t.Fatalf("双根真实同步交叠窗口及两终态未达：%v", overlap)
	}
	t.Logf("双根同步屏障内实际交叠=%s，双根均完成，已现场核三视图不同inode", overlap)
	if stats.ReviewInputs != ([2]SyntheticAgentTeamRunReceiptV1{result.Runs[0], result.Runs[1]}) ||
		stats.ReviewAnswers != ([2]string{f.answers[0], f.answers[1]}) {
		t.Fatal("独立审查实际收到的两根冷结果/完整正文与原回执不同")
	}
	var projections [3]domain.RunProjection
	var infos [3]os.FileInfo
	var heads [3]string
	viewBindings := map[string]string{}
	for _, path := range stats.ViewPaths {
		if path == "" {
			t.Fatal("同步屏障未核对真实视图目录")
		}
	}
	for i, path := range stats.ViewPaths {
		if stats.ViewHashes[i] == "" || viewBindings[path] != "" {
			t.Fatal("现场三视图映射不独立")
		}
		viewBindings[path] = stats.ViewHashes[i]
	}
	for i, r := range result.Runs {
		if r.NodeID != nodes[i].ID || r.RunID == "" || r.SessionID == "" || r.WorkspaceHash == "" || stats.ReadSHAs[i] != publicTeamHashV1(f.readBytes[i]) {
			t.Fatal("角色/读取原SHA身份不符")
		}
		p, rows, info := publicTeamColdJournalV1(t, ctx, f.req.StateDir, r, review.ConfigFingerprint, f.readPaths[i], f.readBytes[i], f.answers[i])
		projections[i], infos[i], heads[i] = p, info, rows[len(rows)-1].EventHash
		if viewBindings[p.Workspace] != r.WorkspaceHash {
			t.Fatal("冷读工作区并非同步屏障现场核对的三物化之一")
		}
		delete(viewBindings, p.Workspace)
		rel, e := filepath.Rel(f.req.ViewParent, p.Workspace)
		if e != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			t.Fatal("真实独立工作区非原受控视图")
		}
		if _, e := os.Lstat(p.Workspace); !errors.Is(e, os.ErrNotExist) {
			t.Fatalf("真实角色视图未清理：%v", e)
		}
		for k := 0; k < i; k++ {
			other := result.Runs[k]
			if r.RunID == other.RunID || r.SessionID == other.SessionID || r.WorkspaceHash == other.WorkspaceHash || p.Workspace == projections[k].Workspace || os.SameFile(info, infos[k]) {
				t.Fatal("跨角色重复Run/Session/Workspace/SQLite")
			}
		}
	}
	if len(viewBindings) != 0 {
		t.Fatal("现场三物化与后续三个真实Journal未一一对应")
	}
	// 从 reviewer 实际持久任务再次解析两个完整答案和精确回执，而不是
	// 只用端口内存统计或待人工回执自述作证。
	_, raw, ok := strings.Cut(projections[2].Task, "\n资料 JSON：")
	var received struct {
		Runs    [2]SyntheticAgentTeamRunReceiptV1
		Answers [2]string
	}
	if !ok || json.Unmarshal([]byte(raw), &received) != nil || received.Runs != stats.ReviewInputs || received.Answers != stats.ReviewAnswers {
		t.Fatal("第三根真实持久审查任务并非原两个冷结果整块")
	}
	f.assertSourceUnchanged(t)
	assertIndexUnchanged()
	f.assertCleanup(t)
	claimBody := publicTeamReceiptFileV1(t, claimPath, review)
	resultBody := publicTeamReceiptFileV1(t, resultPath, result)
	cold, err := (Service{}).ReadSyntheticAgentTeamV1(ctx, review, review.Digest)
	if err != nil || cold != result {
		t.Fatalf("公开冷读独立Service不能精确还原已领取结果:%v", err)
	}
	if _, err = service.RunSyntheticAgentTeamV1(ctx, review, review.Digest, f.providers); err == nil {
		t.Fatal("相同原launch重复应失败关闭")
	}
	if after := f.stats(); after.Coordinator != stats.Coordinator || after.Calls != stats.Calls {
		t.Fatal("冷读/重复请求实际再次派发")
	}
	if !bytes.Equal(claimBody, publicTeamReceiptFileV1(t, claimPath, review)) || !bytes.Equal(resultBody, publicTeamReceiptFileV1(t, resultPath, result)) {
		t.Fatal("冷读或重复请求改变持久领取/结算")
	}
	for i, r := range result.Runs {
		_, rows, _ := publicTeamColdJournalV1(t, ctx, f.req.StateDir, r, review.ConfigFingerprint, f.readPaths[i], f.readBytes[i], f.answers[i])
		if heads[i] != rows[len(rows)-1].EventHash {
			t.Fatal("冷读/重派失败不应改原角色Journal")
		}
	}
	f.assertCleanup(t)
	f.assertSourceUnchanged(t)
	assertIndexUnchanged()
	t.Logf("原合成Git index 未变，SHA=%s，现场三view与三个冷Journal精确集合对应", publicTeamHashV1(beforeIndex))
	t.Log("真实公开合成团队：Coordinator 1次无工具；双根实际重叠；Worker 2+2/Reviewer 2次本机注入调用，三次真实只读工具；独立冷读及重复拒；0 HTTP/真实模型，停在 waiting_human，不表示验收。")
}
