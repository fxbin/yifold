# YiFold

**释放你的注意力，拓展你的可能性。**

Free your attention. Expand your possibilities.

YiFold 是一个在终端里使用的 AI 助手。它能帮你读代码、改项目，也能整理今天的待办，跟踪你关心的网页。指定的网页摘录发生变化时，YiFold 会暂停跟踪，等你核对。

## 快速开始

安装 [Go](https://go.dev/dl/) 1.26.4 或更高版本，在仓库根目录构建。

```bash
go build ./cmd/yifold
```

**想写代码？** 运行 `./yifold` 进入交互界面。首次使用时，按向导连接模型。

**想先离线试试？** 记一条待办，再查看今天的清单。两条命令都不需要 API 密钥。

```bash
./yifold assistant todo add --text "确认下一次访谈时间"
./yifold assistant today
```

你会在清单里看到这条待办。个人记录保存在本机，对话默认不读取这些记录。

## 使用指南

| 想做什么 | 从这里开始 |
| --- | --- |
| 连接模型、开始对话、管理记忆 | [个人助手](guides/assistant.md) |
| 定期检查待办，逾期时提醒一次 | [长期委托](guides/mandates.md) |
| 跟踪网页变化，设计并复盘实验 | [公开信号与实验](guides/discovery.md) |
| 连接 Codex、DSH、Gemini、Claude Code 或 Pi | [外部 Agent 与 ACP](guides/acp.md) |
| 查看项目配置和代码验收流程 | [编码与项目配置](guides/coding.md) |
| 恢复中断的任务、复用已验收的经验 | [任务交接](guides/tasks.md) · [经验评测](guides/experience.md) |

[开发指南](AGENTS.md) · [Apache 2.0 许可证](LICENSE) · [相关项目 DevProof](https://github.com/fxbin/devproof)
