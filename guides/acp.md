# 在 YiFold 使用外部 Agent

[返回首页](../README.md)

在原生 Studio 选择项目，打开 **任务中心 → 外部 Agent**。选择一个入口，核对实际路径，勾选本次确认并点击 **离线检测**。检测只协商 ACP v1，不发送草稿、模型请求或密钥。

| Agent | 固定启动方式 | 可选的单个凭据变量 | 安装参考 |
| --- | --- | --- | --- |
| Codex | `codex-acp` | `OPENAI_API_KEY` | [Codex ACP](https://github.com/agentclientprotocol/codex-acp) |
| DeepSeek Harness | `dsh --profile acp` | `DEEPSEEK_API_KEY` | [DSH ACP](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/acp/acp/README.md) |
| Gemini CLI | `gemini --acp` | `GEMINI_API_KEY` | [Gemini ACP 模式](https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/acp-mode.md) |
| Claude Code | `claude-agent-acp` | `ANTHROPIC_API_KEY` | [Claude Agent ACP](https://github.com/agentclientprotocol/claude-agent-acp) |
| Pi Agent | `pi-acp` | `OPENAI_API_KEY` | [Pi ACP](https://github.com/Attamusc/pi-acp) |

### 找不到入口

- YiFold 查找 `~/.yifold/acp/bin`、`~/.yifold/acp/node_modules/.bin`、`~/.local/bin`、进程 PATH 和常用系统目录。不会运行登录 shell、自动安装软件或从项目目录选取入口。
- Codex、Claude Code 和 Pi 的 CLI 与适配器分别检测。有适配器但缺少底层依赖时，握手或建会话仍会失败。Node 启动脚本还要求桌面进程能找到 `node`。
- 对于已信任的安装，可以在 `~/.yifold/acp/bin` 放指向其入口的符号链接。不要链接到待分析项目中的程序。安装或升级后点刷新，重新核对路径。
- 使用 macOS Seatbelt 或 Linux bubblewrap 的本机只读工作区。缺少原生沙箱、禁止执行、只读预设和 Docker 隔离项目均不会回落到未受限运行。HTTP 与演示桥不提供该功能。

如果需要把 Node 适配器装在 YiFold 专用目录，可按需选择以下命令。先核实包来源与版本。命令会联网安装软件，YiFold 不会代为执行。

```bash
npm install --prefix "$HOME/.yifold/acp" @agentclientprotocol/codex-acp
npm install --prefix "$HOME/.yifold/acp" @google/gemini-cli
npm install --prefix "$HOME/.yifold/acp" @agentclientprotocol/claude-agent-acp
npm install --prefix "$HOME/.yifold/acp" @earendil-works/pi-coding-agent pi-acp
```

DeepSeek Harness 使用随发行版提供的 `acp` 配置。可先运行 `dsh --profile acp --help` 核对本机版本。

### 发消息与续聊

填写消息。需要调用在线模型时，单独选择联网。需要凭据时另选表中的变量，YiFold 依次从自身进程环境和权限为 0600 的 `~/.yifold/keys.env` 取值。只向子进程传递所选变量。适配器如何选模型及认证取决于具体版本。即使握手通过，也可能需要登录或配置模型。

**只启动可信的 Agent。** 工作区限制写入，系统临时目录可写。原生沙箱没有限制所有本机文件的读取。Agent 可以自行读取文件、加载项目扩展，联网后也能向外发送数据或产生费用。YiFold 不向它提供文件或终端 RPC，不批准反向权限请求，不传递内置对话、个人记忆或 MCP 服务器。临时 HOME 不复用日常终端里的订阅登录态。

- 同一窗口只保留一条活动连接。继续发送沿用原项目、程序和权限。要切换 Agent 或权限，请先断开。离开任务中心或空闲五分钟会断开。窗口最多保留前八轮问答供浏览。
- 新连接可填入外部会话 ID。优先使用对端声明的 `session/resume`，否则按能力选择 `session/load`。加载时不把历史内容拼成本轮回答。外部会话必须能被该进程找到。仅保存在上一次临时 HOME 中的会话无法跨进程恢复。
- 启动握手及建会话共限 30 秒，单轮总时限五分钟。输入上限 64 KiB，回答上限 256 KiB。停止会向对端发送取消请求。没有确认时先核对外部状态，避免重复操作。
- 本地在 `~/.yifold/acp-runs/` 按回合记录启动意图与结果，不记录问题、回答和凭据。只有意图而没有结果时视为未知。外部回复只供审阅，不改变内置任务、审批或验收状态。

### 给自动化调用的 CLI

在工作区使用已构建的 `yifold`。先列出目录，核对所选条目的 `executable`、`args` 与 `digest`。下例中的 `$DIGEST` 表示你核对过的摘要。

```bash
yifold acp list --workspace "$PWD" --json
yifold acp probe --workspace "$PWD" --agent dsh --confirm "$DIGEST" --json
printf '%s' '概括这个项目的入口。' | yifold acp prompt --workspace "$PWD" --agent dsh --confirm "$DIGEST" --json
```

可用 ID 为 `codex`、`dsh`、`gemini`、`claude` 和 `pi`。每次 CLI 调用都会关闭进程。仅 `prompt` 支持 `--network`、`--network --use-key` 和 `--session <id>`。命令从标准输入读取问题。JSON 模式每次返回一行目录或最终状态。握手成功或完整结束返回 0，用法错误返回 2，未完成或失败返回 4。
