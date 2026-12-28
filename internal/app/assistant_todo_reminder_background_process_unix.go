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

type nativeBackgroundProcessPreflight struct {
	environment nativeTodoReminderBackgroundEnvironmentSpec
	executable  string
	original    os.FileInfo
}

// prepareNativeBackgroundProcess 在领取前核对同一已安装程序和固定状态目录，不启动或访问状态。
func prepareNativeBackgroundProcess(ctx context.Context, state string) (nativeBackgroundProcessPreflight, error) {
	var none nativeBackgroundProcessPreflight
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
	return nativeBackgroundProcessPreflight{environment: env, executable: exe, original: info}, nil
}

// start 再次核对原程序，只尝试一次物理启动。cmd.Start 成功不证明进程存活或业务完成。
func (p nativeBackgroundProcessPreflight) start(ctx context.Context, argv []string) bool {
	if ctx.Err() != nil {
		return false
	}
	current, err := os.Lstat(p.executable)
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(p.original, current) || current.Mode().Perm()&0111 == 0 {
		return false
	}
	child := nativeTodoReminderBackgroundProcessCommand(p.executable, argv, p.environment.env)
	if ctx.Err() != nil {
		return false
	}
	if err = child.Start(); err != nil {
		return false
	}
	// 不以父 Context 取消子进程，不等待就绪或按 PID 终止；父仍存活时仅回收子进程。
	go func() { _ = child.Wait() }()
	return true
}

// StartNativeTodoReminderBackgroundWait 在固定原授权领取之后，只尝试创建一个
// 独立有限子进程。launch_requested 只证明 cmd.Start 成功，绝不说明仍存活、
// 原检查曾执行、提醒已生成或能够恢复。
func (s Service) StartNativeTodoReminderBackgroundWait(ctx context.Context, state string, q NativeTodoReminderBackgroundWaitStartRequest) (NativeTodoReminderBackgroundWaitReceipt, error) {
	var none NativeTodoReminderBackgroundWaitReceipt
	process, err := prepareNativeBackgroundProcess(ctx, state)
	if err != nil {
		return none, err
	}
	out := NativeTodoReminderBackgroundWaitReceipt{Status: "unconfirmed", MandateID: q.MandateID, Revision: q.Revision, WaitID: q.WaitID, Mode: q.Mode, ReviewDigest: q.ReviewDigest}
	launch, err := s.claimNativeTodoReminderBackgroundWait(ctx, process.environment.state, q, time.Now)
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
	if _, err = ParseNativeTodoReminderBackgroundChildArgs(argv); err != nil || launch.Mode != "background" || !process.start(ctx, argv) {
		return out, nil
	}
	out.Status = "launch_requested"
	return out, nil
}
