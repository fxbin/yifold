package app

import (
	"context"
	"reflect"
	"testing"
)

func TestAcceptedAuthorHistoryRejectsMissingOrCancelledQuery(t *testing.T) {
	var svc Service
	for _, ctx := range []context.Context{nil, context.Background()} {
		r, e := svc.ReadAcceptedSkillAuthorHistory(ctx, TaskScope{}, WorkspaceSkillCandidateSourceQuery{})
		if e == nil || !reflect.DeepEqual(r, WorkspaceSkillCandidateSourceReview{}) {
			t.Fatal("invalid query returned proof", e)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r, e := svc.ReadAcceptedSkillAuthorHistory(ctx, TaskScope{}, WorkspaceSkillCandidateSourceQuery{}); e == nil || !reflect.DeepEqual(r, WorkspaceSkillCandidateSourceReview{}) {
		t.Fatal("cancelled query returned proof", e)
	}
}
