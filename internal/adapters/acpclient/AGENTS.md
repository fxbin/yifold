# ACP 客户端

> 上层 [YiFold](../../../AGENTS.md)

- transport.go 负责有界 JSON-RPC 帧、请求关联、取消与反向调用拒绝。
- client.go 负责 ACP v1 握手、会话选择、文本回合和事件投影。
- client_test.go 使用双向管道测试协议。外部声明不能授权工具或验收任务。

[PROTOCOL]: Update this header on change, then check AGENTS.md
