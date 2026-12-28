package app

import (
	"errors"
	"strconv"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
)

const NativeSignalBackgroundChildFlag = "--yifold-native-signal-background-v1"

var errNativeSignalBackgroundProcess = errors.New("本机后台信号检查启动范围无法核对")

type NativeSignalBackgroundChildArgs struct {
	MandateID, WatchID, ReviewDigest, LaunchDigest string
	Revision                                       uint64
}

// HasNativeSignalBackgroundChildMarker 拒绝把任何专用标记畸形写法当成正常桌面启动。
func HasNativeSignalBackgroundChildMarker(args []string) bool {
	for _, arg := range args {
		if strings.HasPrefix(arg, NativeSignalBackgroundChildFlag) {
			return true
		}
	}
	return false
}

// ParseNativeSignalBackgroundChildArgs 只核对固定原号和摘要，不读环境、状态或网络。
func ParseNativeSignalBackgroundChildArgs(args []string) (NativeSignalBackgroundChildArgs, error) {
	var none NativeSignalBackgroundChildArgs
	if len(args) != 6 || args[0] != NativeSignalBackgroundChildFlag ||
		!nativeWatchIDPattern.MatchString(args[3]) || !contract.ValidEvidenceDigest(args[4]) ||
		!contract.ValidEvidenceDigest(args[5]) || args[4] == args[5] {
		return none, errNativeSignalBackgroundProcess
	}
	revision, err := strconv.ParseUint(args[2], 10, 64)
	if err != nil || !validNativeTrackAction(args[1], revision) || strconv.FormatUint(revision, 10) != args[2] {
		return none, errNativeSignalBackgroundProcess
	}
	return NativeSignalBackgroundChildArgs{MandateID: args[1], Revision: revision, WatchID: args[3], ReviewDigest: args[4], LaunchDigest: args[5]}, nil
}

func nativeSignalBackgroundChildArgv(a NativeSignalBackgroundChildArgs) []string {
	return []string{NativeSignalBackgroundChildFlag, a.MandateID, strconv.FormatUint(a.Revision, 10), a.WatchID, a.ReviewDigest, a.LaunchDigest}
}
