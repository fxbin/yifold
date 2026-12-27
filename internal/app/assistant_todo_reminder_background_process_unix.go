//go:build !server && (darwin || linux)

// [INPUT]: 明确同意的原委托与有限后台等待确认。
// [OUTPUT]: 已领取后的单次 launch_requested 或原号 unconfirmed。
// [POS]: 仅运行当前同一 Studio 可执行文件，不注册服务、不等待就绪、不隐式重试。
package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

// NativeTodoReminderBackgroundWaitState 只解析受限当前用户环境中的固定状态根。
// 宿主子进程入口先验证参数再调用，不打开状态目录、不访问凭据。
func NativeTodoReminderBackgroundWaitState() (string, error) {
	spec, err := nativeTodoReminderBackgroundEnvironment(runtime.GOOS, os.LookupEnv)
	if err != nil || spec.state != DefaultStateDir() {
		return "", errNativeTodoReminderBackgroundProcess
	}
	return spec.state, nil
}

func nativeTodoReminderBackgroundProcessCommand(exe string, args []string, env []string) *exec.Cmd {
	child := exec.Command(exe, args...)
	child.Dir = "/"
	child.Env = append([]string{}, env...)
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// nil 标准流由 os/exec 连接 /dev/null。不继承用户 Shell、进程组、凭据或日志。
	return child
}

// StartNativeTodoReminderBackgroundWait 在固定原授权领取之后，只尝试创建一个
// 独立有限子进程。launch_requested 只证明 cmd.Start 成功，绝不说明仍存活、
// 原检查曾执行、提醒已生成或能够恢复。
func (s Service) StartNativeTodoReminderBackgroundWait(ctx context.Context, state string, q NativeTodoReminderBackgroundWaitStartRequest) (NativeTodoReminderBackgroundWaitReceipt, error) {
	var none NativeTodoReminderBackgroundWaitReceipt
	if err := ctx.Err(); err != nil {
		return none, err
	}
	env, err := nativeTodoReminderBackgroundEnvironment(runtime.GOOS, os.LookupEnv)
	if err != nil || env.state != DefaultStateDir() || state != "" && state != env.state {
		return none, errNativeTodoReminderBackgroundProcess
	}
	exe, err := os.Executable()
	if err != nil || !nativeTodoReminderBackgroundAbsolutePath(exe) {
		return none, errNativeTodoReminderBackgroundProcess
	}
	info, err := os.Lstat(exe)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return none, errNativeTodoReminderBackgroundProcess
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	out := NativeTodoReminderBackgroundWaitReceipt{Status: "unconfirmed", MandateID: q.MandateID, Revision: q.Revision, WaitID: q.WaitID, Mode: q.Mode, ReviewDigest: q.ReviewDigest}
	launch, err := s.claimNativeTodoReminderBackgroundWait(ctx, env.state, q, time.Now)
	if err != nil {
		if errors.Is(err, errNativeTodoReminderBackgroundLaunchUnconfirmed) {
			return out, nil
		}
		return none, errNativeTodoReminderBackgroundProcess
	}
	if launch.Grant.MandateID != q.MandateID || launch.Grant.Revision != q.Revision || launch.Grant.WaitID != q.WaitID || launch.Mode != q.Mode || launch.ReviewDigest != q.ReviewDigest {
		return out, nil
	}
	argv := nativeTodoReminderBackgroundChildArgv(NativeTodoReminderBackgroundChildArgs{MandateID: launch.Grant.MandateID, Revision: launch.Grant.Revision, WaitID: launch.Grant.WaitID, ReviewDigest: launch.ReviewDigest, LaunchDigest: launch.LaunchDigest})
	if _, err = ParseNativeTodoReminderBackgroundChildArgs(argv); err != nil || launch.Mode != "background" || ctx.Err() != nil {
		return out, nil
	}
	// 再次核对同一原可执行文件身份；有变化时不启动、不自动重派。
	current, err := os.Lstat(exe)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(info, current) || current.Mode().Perm()&0111 == 0 {
		return out, nil
	}
	child := nativeTodoReminderBackgroundProcessCommand(exe, argv, env.env)
	if ctx.Err() != nil {
		return out, nil
	}
	if err = child.Start(); err != nil {
		return out, nil
	}
	// 不用 CommandContext、Pdeathsig、等待就绪管道或 pid-kill。真实终态由原回执冷读。
	// 父仍存活时仅回收子进程，父退出后由操作系统完成回收。
	go func() { _ = child.Wait() }()
	out.Status = "launch_requested"
	return out, nil
}
