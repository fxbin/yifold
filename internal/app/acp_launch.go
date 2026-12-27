// [INPUT]: 用户确认的 ACP 入口、工作区和本轮进程权限。
// [OUTPUT]: 只读隔离进程与不含原始文本、路径或凭据的本机操作记录。
// [POS]: 先持久化派发意图，再允许启动。外部记录不进入内置 Run Journal。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package app

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/fxbin/yifold/internal/adapters/acpclient"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/credential"
	"github.com/fxbin/yifold/internal/runtime/tools"
	"github.com/fxbin/yifold/internal/runtime/userdir"
)

type acpLaunch struct {
	workspace tools.Workspace
	agent     ACPAgent
	path      string
}

func resolveACP(q ACPRequest) (acpLaunch, error) {
	ws, err := acpScope(q.Workspace)
	if err != nil {
		return acpLaunch{}, err
	}
	rows, paths, err := acpCatalog(ws)
	if err != nil {
		return acpLaunch{}, err
	}
	for _, row := range rows {
		if row.ID == q.Agent && row.Executable != "" && row.Digest == q.Digest {
			return acpLaunch{ws, row, strings.Join(paths, ":")}, nil
		}
	}
	return acpLaunch{}, errACPSelection
}

type acpLink struct {
	client  *acpclient.Client
	process *tools.StdioProcess
	home    *tools.CommandHome
	secret  string
}

func (s acpLaunch) launch(q ACPRequest) (*acpLink, error) {
	home := tools.NewCommandHome(s.workspace.Root)
	dir, err := home.Ensure()
	if err != nil || dir == "" {
		return nil, errACPPolicy
	}
	env := map[string]string{"PATH": s.path, "HOME": dir, "TMPDIR": dir, "LANG": "en_US.UTF-8"}
	var secret string
	if q.UseKey {
		keyPath, pathErr := credential.UserKeysPath()
		if pathErr != nil {
			_ = home.Release()
			return nil, errACPPolicy
		}
		secret, err = credential.ResolveEnv(s.agent.KeyEnv, keyPath)
		if err != nil || s.agent.KeyEnv == "" || len(secret) < 8 || len(secret) > 8192 {
			_ = home.Release()
			return nil, errors.New("指定的认证环境变量不可用")
		}
		env[s.agent.KeyEnv] = secret
	}
	tool := tools.ExecCommand{Workspace: s.workspace, Backend: tools.ExecBackendHost, HostConfined: true, Grace: 300 * time.Millisecond}
	process, err := tool.StartReadOnlyStdio(append([]string{s.agent.Executable}, s.agent.Args...), env, q.Network)
	if err != nil {
		_ = home.Release()
		return nil, errors.New("无法在原生只读沙箱启动 ACP")
	}
	return &acpLink{acpclient.New(process.Reader, process.Writer), process, home, secret}, nil
}

func (l *acpLink) sanitize(text string) string {
	if l.secret != "" {
		text = strings.ReplaceAll(text, l.secret, "[REDACTED]")
	}
	return strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, string(contract.Redact([]byte(text))))
}

func (l *acpLink) close() error {
	l.client.Close()
	if l.process.Close() != nil {
		return acpclient.ErrUnconfirmed
	}
	if l.home.Release() != nil {
		return acpclient.ErrUnconfirmed
	}
	return nil
}

type acpRecord struct{ file *os.File }

var errACPRecord = errors.New("无法保存 ACP 本地操作记录")

func startACPRecord(q ACPRequest, id string) (*acpRecord, error) {
	dir, err := userdir.Path("acp-runs")
	if err != nil || os.MkdirAll(dir, 0700) != nil {
		return nil, errACPRecord
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, errACPRecord
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errACPRecord
	}
	defer root.Close()
	f, err := root.OpenFile(id+".jsonl", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, errACPRecord
	}
	record := &acpRecord{file: f}
	if record.write(map[string]any{"event": "acp_intent", "time": time.Now().UTC(), "id": id, "previous": q.Previous, "agent": q.Agent, "digest": q.Digest, "probe": q.Probe, "network": q.Network, "credential": q.UseKey, "resume": q.Session != ""}) != nil {
		_ = f.Close()
		return nil, errACPRecord
	}
	return record, nil
}

func (r *acpRecord) write(event any) error {
	if err := json.NewEncoder(r.file).Encode(event); err != nil {
		return err
	}
	return r.file.Sync()
}

func (r *acpRecord) finish(v ACPView) error {
	err := r.write(map[string]any{"event": "acp_result", "time": time.Now().UTC(), "phase": v.Phase, "stop": v.StopReason, "tools": v.Tools, "denied": v.Denied})
	return errors.Join(err, r.file.Close())
}
