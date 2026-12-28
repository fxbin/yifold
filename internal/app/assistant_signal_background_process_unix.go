//go:build !server && (darwin || linux)

package app

import (
	"context"
	"errors"
	"time"
)

// NativeSignalBackgroundWatchState 在明确子进程参数核验后，仅解析既有本机固定状态目录。
func NativeSignalBackgroundWatchState() (string, error) {
	state, err := NativeTodoReminderBackgroundWaitState()
	if err != nil {
		return "", errNativeSignalBackgroundProcess
	}
	return state, nil
}

// StartNativeSignalBackgroundWatch 在领取有限单次公开检查后，只尝试创建一个独立子进程。
// OS 启动回执不证明活跃、访问源、信号变化或检查完成。
func (s Service) StartNativeSignalBackgroundWatch(ctx context.Context, state string, q NativeSignalBackgroundWatchStartRequest) (NativeSignalBackgroundWatchReceipt, error) {
	var none NativeSignalBackgroundWatchReceipt
	process, err := prepareNativeBackgroundProcess(ctx, state)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return none, err
		}
		return none, errNativeSignalBackgroundProcess
	}
	out := NativeSignalBackgroundWatchReceipt{Status: "unconfirmed", MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID, Mode: q.Mode, ReviewDigest: q.ReviewDigest}
	launch, err := s.claimNativeSignalBackgroundWatch(ctx, process.environment.state, q, time.Now)
	if err != nil {
		if errors.Is(err, errNativeSignalBackgroundWatchLaunchUnconfirmed) {
			return out, nil
		}
		return none, errNativeSignalBackgroundProcess
	}
	if launch.Grant.MandateID != q.MandateID || launch.Grant.Revision != q.Revision || launch.Grant.WatchID != q.WatchID || launch.Grant.MaxChecks != 1 || launch.Mode != q.Mode || launch.Mode != "background" || launch.ReviewDigest != q.ReviewDigest {
		return out, nil
	}
	argv := nativeSignalBackgroundChildArgv(NativeSignalBackgroundChildArgs{MandateID: launch.Grant.MandateID, Revision: launch.Grant.Revision, WatchID: launch.Grant.WatchID, ReviewDigest: launch.ReviewDigest, LaunchDigest: launch.LaunchDigest})
	if _, err = ParseNativeSignalBackgroundChildArgs(argv); err != nil || !process.start(ctx, argv) {
		return out, nil
	}
	out.Status = "launch_requested"
	return out, nil
}
