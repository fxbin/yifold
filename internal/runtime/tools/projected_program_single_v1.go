//go:build darwin || linux

package tools

import (
	"context"
	"errors"

	"github.com/fxbin/yifold/internal/contract"
)

var errProjectedSingleProfileV1 = errors.New("invalid frozen projected verification single profile")

// ValidateProjectedProgramSingleProfileV1 仅校验一条明确冻结的固定命令与
// 运行时声明，不能证明来源、实际隔离或上层领取，更不产生执行权限。
func ValidateProjectedProgramSingleProfileV1(frozen, current ProjectedProgramPairProfileV1, command contract.VerificationCommandSpec) error {
	if !projectedProgramRuntimeProfileV1(frozen, current) {
		return errProjectedSingleProfileV1
	}
	if _, err := projectedPairArgumentsV1(command); err != nil {
		return errProjectedSingleProfileV1
	}
	digest, err := contract.FingerprintVerificationCommands([]contract.VerificationCommandSpec{command})
	if err != nil || digest != frozen.CommandsFingerprint {
		return errProjectedSingleProfileV1
	}
	return nil
}

// CheckProjectedProgramSingleRuntimeV1 预检明确固定的本机 Docker 运行时，
// 不创建容器、不启动工作负载、不拉取镜像。
func CheckProjectedProgramSingleRuntimeV1(ctx context.Context, privateParent string, frozen, current ProjectedProgramPairProfileV1, command contract.VerificationCommandSpec) error {
	if err := ValidateProjectedProgramSingleProfileV1(frozen, current, command); err != nil {
		return err
	}
	return checkProjectedFixedRuntimeV1(ctx, privateParent, frozen)
}

// RunProjectedProgramSingleCommandV1 在调用方已独占并领取的独立投影视图中
// 运行唯一固定命令，不引入第二条命令、任务验收、通用执行或重派权限。
func RunProjectedProgramSingleCommandV1(ctx context.Context, view *ProjectedRunView, expected ProjectedGitBaseline, frozen, current ProjectedProgramPairProfileV1, command contract.VerificationCommandSpec) (ProjectedProgramPairCommandReceiptV1, []byte, error) {
	receipt := ProjectedProgramPairCommandReceiptV1{CommandIndex: 0, ExitCode: -1, Outcome: "not_started"}
	if err := ValidateProjectedProgramSingleProfileV1(frozen, current, command); err != nil {
		return receipt, nil, err
	}
	if view == nil || ctx.Err() != nil {
		return receipt, nil, errors.Join(errProjectedSingleProfileV1, ctx.Err())
	}
	return runProjectedFixedProgramV1(ctx, view, expected, frozen, command, 0, "yifold-project-single-")
}
