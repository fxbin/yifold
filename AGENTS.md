# YiFold 开发指南

Go 事件溯源 Agent 引擎。版本见 `go.mod`，用法见 `README.md` 和 `yifold --help`。

## 协作

- 中文沟通、注释和提交。先查 Git 状态与模块指南。保留无关修改。规则只写在适用范围内，避免复制文件清单和易过期的实现状态。
- **测试无需单独确认。** 随实现直接新增、调整和运行回归测试。不得削弱断言或跳过失败。
- 提交只含本次内容，格式为 `<type>(<scope>): <中文说明>`。忽略本地文档、评测资产、配置和构建产物。
- 提交、委派、推送和发布分别取得授权。真实模型调用、扩大权限及不可逆操作遵守用户授权与预算。

## 代码与注释

- 用命名、类型、测试和架构检查表达可执行的约束。Go 导出接口保留简洁文档。
- 只补充难以从代码推断的原因、风险、外部协议和不变量。调整实现时核对受影响的注释。
- 不强制统一文件头、作者行或逐函数说明。保留构建与嵌入指令、许可证及版权声明。
- 根规约只放长期约束，局部规约只放该目录独有的规则。规约不可授予额外权限。

## 工程质量

- 修复前复现问题，修复后执行回归验证。
- 记录重要设计决策的依据，说明已验证的范围和缺口。按影响范围安排独立复核。
- 每次提交应能独立验证。不得提交本地进度、原始证据或凭据。

推荐使用 [DevProof](https://github.com/fxbin/devproof) 辅助工程决策、代码审查与验证。该技能为可选工具。

## 项目身份

- 命令和模块路径使用 yifold，产品名使用 YiFold。使用独立的配置和状态目录。
- 指纹域、媒体类型和数据库迁移均使用 YiFold 命名空间。仅使用新格式的状态和制品。
- 外部平台操作优先复用已有 CLI、技能或 MCP。核心不绑定仓库、工作流或平台凭据。GitHub 操作经受控工具调用外部 gh。未独立核验时不得声称远端事实。离线声明不能产生远端授权。

## 架构

- [CLI](internal/cli/AGENTS.md)、TUI 和 [桌面端](studio/AGENTS.md) 经 [App](internal/app/AGENTS.md) 调用业务。App 装配资源，子包不得反向引用。JSON 标准输出只写 NDJSON。
- [Core](internal/core/agent/AGENTS.md) 只依赖共享合同。宿主注入角色和执行环境。[编码](internal/capabilities/workbench/coding/AGENTS.md)与[个人助手](internal/capabilities/workbench/assistant/AGENTS.md)工作台独立。助手不加载项目规约、配置或凭据。[个人资料](internal/capabilities/personal/AGENTS.md)按角色隔离，模型仅读取本次授权的类别。
- [ACP 客户端](internal/adapters/acpclient/AGENTS.md)由 App 装配，仅向原生桌面和 CLI 提供。外部进程使用只读工作区、临时 HOME 和单独确认的网络及凭据。外部回合不授权内置任务。
- [Journal](internal/adapters/journal/sqlite/AGENTS.md) 是运行事实源。回放只用冻结材料。维护事件兼容、哈希链和配置指纹。运行完成、可信验证、工作流批准和任务验收分开判断。
- 工具依次经过提议、策略、必要审批、启动记录、结果或对账。未知结果不重派。写入和命令默认询问。遵守路径、沙箱与凭据边界。角色、记忆、规约和扩展不能授予权限。长期委托默认只读。显式绑定的待办逾期后，最多创建一次本地提醒。结果不明时停止。独立值守沿用原期限和次数，控制变更使旧宿主失效。公开取材与模型授权分开，确认摘录后才入库。定期取材必须显式绑定信号和网址。请求前扣额度，变化后停下等待核对。个人关注清单仅供原生 Studio。探索立项需明确选择，不自动执行。复盘仅作用户陈述。
- 密钥只用环境引用或私有凭据文件。遥测默认关闭，不参与判定。评测隔离工作区、配置和验证器。

## 验证

文档核对事实和链接。Go 代码执行 `gofmt`、`git diff --check` 和受影响测试。核心、跨模块或发布改动运行完整矩阵。桌面改动另验绑定、类型、前端测试、构建和原生端。交付时区分离线、真实运行和发布证据。

```bash
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/yifold
go test ./internal/adapters/provider/openaicompat -run Contract -count=1
go test ./test/fault -tags=faultinject -count=1
go test ./test/e2e -tags=e2e -count=1
```
