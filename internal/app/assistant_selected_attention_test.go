package app

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// 真实历史回执的明确选择不能被当前最新材料替换。
func TestSelectedAttentionUsesExactReceipt(t *testing.T) {
	f := setupSelectedCourse(t)
	ctx := t.Context()
	req := f.request()
	report, err := f.svc.RunDiscovery(ctx, req)
	if err != nil || report.Selection == nil || report.Phase != "awaiting_choice" {
		t.Fatal(report, err)
	}
	assert := func(wantOptions bool) {
		t.Helper()
		before := followupStateSnapshot(t, f.scope.StateDir)
		v, err := f.svc.Attention(ctx, f.scope.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		matches := 0
		for _, row := range v.Opportunities {
			if row.ID == report.ID {
				matches++
			}
		}
		stale := false
		for _, row := range v.Issues {
			if row.ID == report.ID && row.Status == "stale" {
				stale = true
			}
		}
		if wantOptions && (matches != 2 || stale) || !wantOptions && (matches != 0 || !stale) {
			t.Fatal("明确选择的报告有效性投影错误", v.Opportunities, v.Issues)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, selected := range f.preview.Input.Evidence {
			for _, private := range []string{selected.ID, selected.Text, selected.Source, f.preview.ConfirmDigest, f.preview.Digest} {
				if private != "" && strings.Contains(string(raw), private) {
					t.Fatal("原生关注不应披露所选材料")
				}
			}
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, f.scope.StateDir)) || *f.providerHits != 2 || len(f.model.requests) != 2 {
			t.Fatal("关注重派模型或更改状态")
		}
	}
	assert(true) // 已有更新的五类材料，报告仍按原选择有效。
	if _, err = f.scope.Add(PersonalEntry{Kind: "case", Text: "再新增但未选择的案例", Source: "未选择新出处"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	assert(true)
	if _, err = f.scope.Close(f.selection.CaseID, true); err != nil {
		t.Fatal(err)
	}
	assert(false)
	if history, err := f.svc.DiscoveryHistory(ctx, f.scope.StateDir, report.ID); err != nil || history.Digest != report.Digest {
		t.Fatal("原始报告不是可冷读事实", err)
	}
}
