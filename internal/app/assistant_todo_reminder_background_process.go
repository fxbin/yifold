// [INPUT]: 保留的本机有限后台等待子进程 argv 与窄用户环境。
// [OUTPUT]: 已校验原授权编号、修订、等待编号、外层摘要与一次物理启动摘要。
// [POS]: 纯格式校验；此处不读取授权、状态目录、用户配置或网络。
package app

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

const NativeTodoReminderBackgroundChildFlag = "--yifold-native-todo-reminder-background-v1"

var errNativeTodoReminderBackgroundProcess = errors.New("本机后台等待启动范围无法核对")

type NativeTodoReminderBackgroundChildArgs struct {
	MandateID    string
	Revision     uint64
	WaitID       string
	ReviewDigest string
	LaunchDigest string
}

// HasNativeTodoReminderBackgroundChildMarker 拒绝把任何保留标记的畸形写法当成正常 GUI 启动。
func HasNativeTodoReminderBackgroundChildMarker(args []string) bool {
	for _, arg := range args {
		if strings.HasPrefix(arg, NativeTodoReminderBackgroundChildFlag) {
			return true
		}
	}
	return false
}

// ParseNativeTodoReminderBackgroundChildArgs 不读环境或状态。严格限定固定 6 项参数。
func ParseNativeTodoReminderBackgroundChildArgs(args []string) (NativeTodoReminderBackgroundChildArgs, error) {
	var out NativeTodoReminderBackgroundChildArgs
	if len(args) != 6 || args[0] != NativeTodoReminderBackgroundChildFlag || !personal.ValidMandateID(args[1]) ||
		!nativeTodoReminderWaitID.MatchString(args[3]) || !contract.ValidEvidenceDigest(args[4]) ||
		!contract.ValidEvidenceDigest(args[5]) || args[4] == args[5] {
		return out, errNativeTodoReminderBackgroundProcess
	}
	revision, err := strconv.ParseUint(args[2], 10, 64)
	if err != nil || revision == 0 || revision > nativeTodoReminderMaxRevision-2 || strconv.FormatUint(revision, 10) != args[2] {
		return out, errNativeTodoReminderBackgroundProcess
	}
	return NativeTodoReminderBackgroundChildArgs{MandateID: args[1], Revision: revision, WaitID: args[3], ReviewDigest: args[4], LaunchDigest: args[5]}, nil
}

func nativeTodoReminderBackgroundChildArgv(a NativeTodoReminderBackgroundChildArgs) []string {
	return []string{NativeTodoReminderBackgroundChildFlag, a.MandateID, strconv.FormatUint(a.Revision, 10), a.WaitID, a.ReviewDigest, a.LaunchDigest}
}

func nativeTodoReminderBackgroundAbsolutePath(value string) bool {
	return value != "" && value != string(filepath.Separator) && len(value) <= 4096 && filepath.IsAbs(value) &&
		filepath.Clean(value) == value && strings.IndexFunc(value, unicode.IsControl) < 0
}

type nativeTodoReminderBackgroundEnvironmentSpec struct {
	state string
	env   []string
}

// nativeTodoReminderBackgroundEnvironment 不接收调用者提供的路径或环境集合，
// 只允许宿主当前 HOME、Linux/Unix 的 XDG_STATE_HOME 和安全的时区名称。
func nativeTodoReminderBackgroundEnvironment(goos string, lookup func(string) (string, bool)) (nativeTodoReminderBackgroundEnvironmentSpec, error) {
	var out nativeTodoReminderBackgroundEnvironmentSpec
	home, ok := lookup("HOME")
	if !ok || !nativeTodoReminderBackgroundAbsolutePath(home) {
		return out, errNativeTodoReminderBackgroundProcess
	}
	out.env = []string{"HOME=" + home}
	xdg, _ := lookup("XDG_STATE_HOME")
	if xdg != "" {
		if !nativeTodoReminderBackgroundAbsolutePath(xdg) {
			return nativeTodoReminderBackgroundEnvironmentSpec{}, errNativeTodoReminderBackgroundProcess
		}
		out.env = append(out.env, "XDG_STATE_HOME="+xdg)
	}
	if zone, ok := lookup("TZ"); ok && len(zone) <= 128 && zone != "" && !strings.HasPrefix(zone, "/") && !strings.Contains(zone, "..") &&
		strings.IndexFunc(zone, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/_+-", r))
		}) < 0 {
		out.env = append(out.env, "TZ="+zone)
	}
	switch goos {
	case "darwin":
		out.state = filepath.Join(home, "Library", "Application Support", "YiFold")
	case "linux":
		if xdg != "" {
			out.state = filepath.Join(xdg, "yifold")
		} else {
			out.state = filepath.Join(home, ".local", "state", "yifold")
		}
	default:
		return nativeTodoReminderBackgroundEnvironmentSpec{}, errNativeTodoReminderBackgroundProcess
	}
	if !nativeTodoReminderBackgroundAbsolutePath(out.state) {
		return nativeTodoReminderBackgroundEnvironmentSpec{}, errNativeTodoReminderBackgroundProcess
	}
	return out, nil
}
