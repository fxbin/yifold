# 普通 Run 的精确 Skill 资源复制

当已配置的外部 Skill 自带脚本或文本资源时，YiFold 可以在普通编码 Run 中按原始字节复制一份到当前工作区，不必让模型重新键入资源正文。它不是安装、启用 Skill 或执行脚本的权限。

## 显式启用

首版只支持 macOS/Linux 本机普通独立 coding Run。使用单独的明确配置（以下仅列相关字段，Provider 等其余配置照常填写）：

```yaml
preset: coding
policy:
  write: ask
  exec: ask
skills:
  enabled: true
  deferred_discovery: true
  materialize_resources: true
  extra_dirs:
    - /absolute/external-skills
```

- 默认关闭。仅一个已存在、规范绝对外部技能根，物理上与当前工作区独立；本次不混用 shared、skillshare 配置。使用 skillshare 等生态时可明确选择其实际外部根。
- 仅已经按原能力发现并成功加载的普通外部 Skill，不能借用正式任务审阅 pin、手动限定 Skill 或历史技能成功的权限。
- 不用于正式 Task/Workflow、会话续链、队列、子代理/委派、项目隔离投影、MCP、hooks 或自动验证；不接入 Studio 新界面。单独的普通 Run 配置不得作为上层任务启动授权。
- 预先显式准备工作区内的真实目录 `skill-material/<name>/<资源父目录>`。不自动创建目录。已存在的目标（即使字节相同）不允许覆盖；资源、目录或来源身份变化需重新核实。

## 工具调用与两次审批

先按常规方式发现 Skill（如已启用的 `skill_search`），再调用 `skill` 成功加载。根据实际已激活清单的内容提交现有 `apply_patch` 的新模式：

```json
{
  "path": "skill-material/example/scripts/normalize.awk",
  "mode": "create_from_skill_resource",
  "expected_sha256": "absent",
  "skill_resource": {
    "name": "example",
    "source_digest": "<实际 Skill source_digest>",
    "skill_sha256": "<实际 Skill SHA256>",
    "path": "scripts/normalize.awk",
    "sha256": "<该资源 SHA256>",
    "bytes": 123
  }
}
```

示例名称、字节数和摘要均需替换为实际清单中的精确值。不传 `content`、`replacements`、绝对宿主源路径或其它资源。只接受不超过 64 KiB 的非空安全 UTF-8 文本；拒绝二进制、链接、已停用或漂移来源、受保护/忽略路径及已识别的敏感内容。复制过程不把资源正文作为提议或回执传给模型；普通 Skill 说明、之后另行明确读取工作区文件仍走既有权限与上下文规则，并不保证资源没有任何秘密。

1. 首次写入总有独立的原操作审批（即使普通写策略为 allow，也不能跳过）。核对摘要中原技能、资源、来源身份、目标和内容摘要，再按原 `run` ID、待审批指纹走既有 `resume --approve`。只有精确原来源和目标条件仍成立时，才原子地发布新文件并验证原始字节和非可执行权限。
2. 若确需运行复制后的资源，再独立提议普通 `exec_command`，使用实际 argv，并经过原 sandbox、原策略与新的人工审批。例如使用 `awk -f skill-material/example/scripts/normalize.awk sample.txt` 的 argv。复制本身不执行、不联网、不安装、不自动启动任何其它资源。复制审批不能代替执行审批。

若发布可能已发生但结算无法确认，原 Run 保留该 workspace 操作待对账。冷读取原编号和原操作的真实事件，不重新提交复制、不以目标文件存在就推断原成功；只有掌握事实后才执行原有显式对账/终止流程。无需自动重试。

以上边界不宣称外部资源天生可信、无副作用、没有秘密，也不替代独立验证或人工验收。

原发布结果未知时，可用 `yifold inspect --skill-stage-publication` 及原Run、操作ID、启动事件哈希和物理工作区、状态、配置路径（`--json`）只读核对当前目标字节；匹配不证明原发布成功，不授予新写入。明确的人工对账只结算原待决操作，不自动派发后续请求；后续普通 Resume 必须另行显式执行。
