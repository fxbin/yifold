package app

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestGoalDeferredOriginalFiniteDecisionAndSingleSlot(t *testing.T) {
	r := GoalDeferredContinuationReviewV1{Digest: "sha256:" + strings.Repeat("a", 64)}
	r.OriginalA.Checkpoint.GoalTaskID = "task_fixture"
	r.OriginalA.Checkpoint.GoalRevision = 1
	r.Next.TaskID = "task_selected"
	now := time.Now().UTC()
	d := GoalDeferredContinuationDecisionV1{ReviewDigest: r.Digest, AcceptedAt: now, ExpiresAt: now.Add(goalContinuationTTL), Reason: "明确一次有限后续"}
	record, err := goalDeferredGrantDecision(r, d)
	if err != nil || !validResidentDigest(record.GrantDigest) || record.Decision != d || !goalDeferredFresh(d) {
		t.Fatal("原固定授权时间不符", err)
	}
	again, err := goalDeferredGrantDecision(r, d)
	if err != nil || again != record {
		t.Fatal("原授权不稳定", err)
	}
	for _, change := range []func(*GoalDeferredContinuationDecisionV1){
		func(v *GoalDeferredContinuationDecisionV1) { v.ExpiresAt = v.ExpiresAt.Add(time.Nanosecond) },
		func(v *GoalDeferredContinuationDecisionV1) { v.ExpiresAt = v.ExpiresAt.Add(-time.Nanosecond) },
		func(v *GoalDeferredContinuationDecisionV1) { v.AcceptedAt = time.Time{} },
		func(v *GoalDeferredContinuationDecisionV1) {
			v.AcceptedAt = v.AcceptedAt.In(time.FixedZone("other", 0))
		},
		func(v *GoalDeferredContinuationDecisionV1) { v.ReviewDigest = "wrong" },
		func(v *GoalDeferredContinuationDecisionV1) { v.Reason = "bad\nreason" },
	} {
		bad := d
		change(&bad)
		if got, err := goalDeferredGrantDecision(r, bad); err == nil || !reflect.DeepEqual(got, goalDeferredGrantRecord{}) {
			t.Fatal("无效时限或授权未拒绝")
		}
	}
	past := d
	past.AcceptedAt = now.Add(-16 * time.Minute)
	past.ExpiresAt = past.AcceptedAt.Add(goalContinuationTTL)
	future := d
	future.AcceptedAt = now.Add(time.Hour)
	future.ExpiresAt = future.AcceptedAt.Add(goalContinuationTTL)
	if goalDeferredFresh(past) || goalDeferredFresh(future) {
		t.Fatal("未来或过去原决定被接受")
	}
	gn, an := goalDeferredNames(r)
	changed := r
	changed.Next.TaskID = "task_other"
	changed.Digest = "sha256:" + strings.Repeat("b", 64)
	g2, a2 := goalDeferredNames(changed)
	if gn == an || gn != g2 || an != a2 {
		t.Fatal("通过换候选/摘要规避唯一原授权槽")
	}
	changed.OriginalA.Checkpoint.GoalRevision++
	g2, a2 = goalDeferredNames(changed)
	if g2 == gn || a2 == an {
		t.Fatal("不同原目标修订槽冲突")
	}
}
func TestGoalDeferredAggregateBudgetNoCarryover(t *testing.T) {
	for _, row := range []struct {
		a, b, total uint64
		ok          bool
	}{
		{5, 5, 10, true}, {5, 5, 9, false}, {5, 5, 11, false}, {0, 5, 5, false}, {5, 0, 5, false}, {1, taskDeliverySelectionMaxJSInteger - 1, taskDeliverySelectionMaxJSInteger, true},
		{taskDeliverySelectionMaxJSInteger, 1, taskDeliverySelectionMaxJSInteger + 1, false}, {^uint64(0), 1, 0, false},
	} {
		if got := goalDeferredBudgetValid(row.a, row.b, row.total); got != row.ok {
			t.Fatal("原聚合额度或溢出判断", row, got)
		}
	}
}
func TestGoalDeferredReceiptStrictNoReplace(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "fixture.v1"
	record := goalDeferredGrantRecord{Version: 1, GrantDigest: "fixture"}
	// 真实写入无替换：此处私有存储测试只使用固定合成内容。
	raw := []byte(`{"decision":{"accepted_at":"0001-01-01T00:00:00Z","expires_at":"0001-01-01T00:00:00Z","reason":"","review_digest":""},"grant_digest":"fixture","version":1}`)
	if err = writeResidentReceipt(root, name, raw); err != nil {
		t.Fatal(err)
	}
	got, body, info, err := goalDeferredReceipt[goalDeferredGrantRecord](root, name)
	if err != nil || !reflect.DeepEqual(got, record) || !bytes.Equal(raw, body) || info.Mode().Perm() != 0600 {
		t.Fatal("真实原回执不符", err, got)
	}
	if err = writeResidentReceipt(root, name, []byte("{}")); err == nil {
		t.Fatal("原领取可覆盖")
	}
	if err = goalDeferredVerifyReceipt(root, name, raw, info); err != nil {
		t.Fatal("原领取变化", err)
	}
	if err = writeResidentReceipt(root, "bad.v1", []byte(`{"version":1,"version":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err = goalDeferredReceipt[goalDeferredGrantRecord](root, "bad.v1"); err == nil {
		t.Fatal("重复/非完整回执被接受")
	}
}
