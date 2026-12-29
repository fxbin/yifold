//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
)

// projectVerificationReservationClaimModeV1 仅选择后续完整冷验证器，不从单个字段推断有效性。
// 历史双验证 claim 没有 mode；单验证必须具有唯一、精确的显式模式，拒绝别名、重复键和未知模式。
func projectVerificationReservationClaimModeV1(start workflowsqlite.ScheduleContinuationRecord) (string, error) {
	if len(start.Body) < 1 || len(start.Body) > projectVerificationPairReviewRecordMax {
		return "", ErrStateCorrupt
	}
	canonical, err := canonicaljson.NormalizeObjectMembers(start.Body)
	if err != nil || !bytes.Equal(canonical, start.Body) {
		return "", ErrStateCorrupt
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(start.Body, &members) != nil || members == nil {
		return "", ErrStateCorrupt
	}
	for key := range members {
		if key != "mode" && strings.EqualFold(key, "mode") {
			return "", ErrStateCorrupt
		}
	}
	mode, present := members["mode"]
	if !present {
		return "", nil
	}
	if string(mode) != `"`+workflow.ProjectVerificationSingleModeV1+`"` {
		return "", ErrStateCorrupt
	}
	return workflow.ProjectVerificationSingleModeV1, nil
}

// projectVerificationSingleReservationsAvailable 沿用双验证的同一持久索引、历史复读及租约。
// slot 是调用方刚从已验证原计划重建的原检查身份；已知终态也不允许新 launch 重复领取它。
func projectVerificationSingleReservationsAvailable(ctx context.Context, store *workflowsqlite.ScheduleContinuationStore, scope TaskScope, hash, stateHash, launchID, singleSlot string) error {
	if !projectVerificationPairReviewDigestPin(singleSlot) {
		return ErrTaskConflict
	}
	return projectVerificationReservationsAvailableV1(ctx, store, scope, hash, stateHash, launchID, singleSlot)
}

// projectVerificationSingleCheckNewLaunch 在物化和写入之前冷查同一专属库。
// 缺失的索引绝不把残存制品推断为未领取；除明确的两者均不存在外不得放行。
func projectVerificationSingleCheckNewLaunch(ctx context.Context, scope TaskScope, hash, stateHash, launchID, singleSlot string) (err error) {
	if !workflow.DefinitionID(launchID).Valid() || !projectVerificationPairReviewDigestPin(singleSlot) ||
		!projectVerificationPairReviewDigestPin(hash) || !projectVerificationPairReviewDigestPin(stateHash) || scope.StateDir == "" {
		return ErrTaskConflict
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	store, err := openProjectVerificationPairStore(ctx, scope, hash, true)
	if errors.Is(err, os.ErrNotExist) {
		for _, path := range []string{filepath.Join(filepath.Dir(scope.databasePath(hash)), "project-verification-pair.db"), projectVerificationPairArtifactRoot(scope, hash)} {
			if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
				return ErrTaskUnverified
			}
		}
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	return projectVerificationSingleReservationsAvailable(ctx, store, scope, hash, stateHash, launchID, singleSlot)
}
