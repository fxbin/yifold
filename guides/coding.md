# 编码与项目配置

[← 返回 YiFold 首页](../README.md)

在目标项目目录启动 `yifold`。首次启动时按向导配置模型。下文用 `./yifold` 表示当前目录中的可执行文件。

```bash
./yifold
./yifold --help
```

## 本地数据与项目身份

用户配置、凭据、技能与全局规约使用 `~/.yifold/`。个人助手和桌面端采用独立的 YiFold 状态目录。工作区配置仍使用 `.agent/config.yaml`。

## 用外部工具访问 GitHub

让编码 Agent 在允许执行命令的环境里按需使用 GitHub CLI。可以直接说「用 gh 查看 owner/repo 的 PR 17，核对头提交和 CI，只读，给出链接」。本地任务无需安装 gh。

[GitHub CLI 技能](skills/github-cli/SKILL.md)提供可选操作指引。先检查内容，需要时再安装到目标工作区。在 YiFold 源码目录运行以下命令，并替换工作区路径。

```bash
./yifold skills inspect-source guides/skills/github-cli --json
./yifold skills install guides/skills/github-cli --scope workspace --workspace /path/to/project
```

技能不携带凭据，也不会开放命令或网络。受控环境可能无法使用终端里的登录态。缺少权限时先报告限制。旧的 `task issue-observe` 和 `task pr-ci-observe` 会以用法错误退出。改用 `gh issue view`、`gh pr checks` 或 `gh run view`，每次指定 `--repo`。远端写入仍需单独授权。

## 编码时的项目规约

新运行在创建时冻结用户和项目的 `AGENTS.md`。首轮只注入用户全局和工作区根规约。成功读取文件、列目录、搜索、应用补丁或运行命令后，下一次请求采用最近一轮有效访问的目录和祖先规约。命令只按工作目录选择，程序不解析命令参数里的文件名。进入子目录修改前先读取目标文件或列目录。规约不会授予写入权，也不拦截首次直接写入。

规约最多 128 份，原文合计最多 512 KiB，单条目录链及每次注入的规约正文合计均不得超过 32 KiB。一次访问多个目录导致正文超限时，运行会记录失败。压缩与恢复只使用创建时的快照和运行日志。旧版快照沿用原注入规则。

## 检查技能包

当现有生态没有合适的技能，且一次实际操作已经成功并可独立核验时，可按[从成功实践提炼候选技能](skills/skill-acquisition/SKILL.md)编写和复验未安装包；不自动安装或激活。

- **检查还没安装的技能包**：`yifold skills inspect-source <目录> --json` 逐文件核对 `SKILL.md`、声明与有界资源，不是原子快照。`declared_user_invocable` 只在作者明确填写布尔值时返回；`user_invocable_hint` 缺省为 `true`，只是原生解析提示。该检查不读取注册目录、不授权安装或激活，也不检验运行时兼容性。同目录另有 `package.yaml` 时，显式加 `--compare-content-package`，分别重新打开同一规范源路径非原子核验两种格式，按路径原样和摘要比较载荷覆盖（只接受精确拼写的根清单，根清单本身不计）。只报告计数、`SKILL.md` 是否精确匹配和包名是否相符；观察到目录身份不一致、路径别名或字节差异即拒绝部分结果，两种安装渠道始终独立。
- **确认技能依赖的文字资料随包交付**：`yifold skills inspect-source <目录> --require-text-resource references/guide.md --json`。单次可重复指定 1–32 个不同的规范相对路径，大小写按原样匹配现有核验清单，不另行打开这些路径。采用技能读取工具的 UTF-8 且无空字节规则，只报告指定项、文本匹配、缺失和非文本的数量，后两类任一非零时命令失败。该选项与内容包覆盖对照分开执行；不追踪 Markdown 引用、不授权安装或激活，也不证明运行可用。

- **核对候选内容身份**：`yifold skills review-source <绝对目录> --json` 返回可移植的 `package_digest`，钉住包身份、精确相对文件名、文件字节与规范化可执行位，不包含绝对路径或安装管理标记。仍需实际独立评估，不代表运行有效或已授权安装。
- **另行明确安装已复验候选**：只有人工批准确切摘要和目标后，才执行 `yifold skills install-reviewed <绝对目录> --expect-package-digest sha256:<已复验摘要> --workspace <已有配置的工作区绝对目录> --json`。候选仍须在实际技能发现根之外，目标为已有 coding 配置且 Skills 已启用的工作区。核对摘要、同名不覆盖，原子发布为停用（`disabled: true`），不运行或激活。仅 Darwin（macOS）/Linux 且底层支持固定目录中原子不替换发布时可用；不支持时拒绝，不退回替换发布。Windows 及其它平台在写入前拒绝本安装入口，`review-source` 仍可只读核对。旧 `skills install` 默认启用的行为不变；也不是跨外部根的原子事务。结果不明时只冷读原目标，不断言未发布，不重新安装或激活。是否启用须另行人工确认，不自动启用。
- **只读核对原停用/启用状态**：`yifold skills status-reviewed <原包名> --workspace <原工作区绝对目录> --json` 返回原同名工作区包的名称、内容摘要、文件数/字节数及 `disabled`；不读运行配置，不创建或修改注册目录，不证明运行语义或授权执行。安装或启用回执不明时均使用该原号冷读，不自动重试。
- **另行明确启用已复验的停用包**：用户另行批准确切摘要、同一工作区及包名后，才执行 `yifold skills enable-reviewed <原包名> --expect-package-digest sha256:<已复验摘要> --workspace <原工作区绝对目录> --json`。核对当前原停用包及精确内容，不自动加载或执行；仅 macOS/Linux 实现支持的严格本地路径，Windows 不支持本激活入口，其它平台按实际能力只读核对。成功不是历史安装/审阅来源或独立效果证据，也不保证此后无外部改写。旧 `skills enable` 不绑定摘要、行为不变，不是精确启用路径；失败或回执不明只冷读原状态，不自动启用、重试或改用旧命令。
- **正式任务明确选择已审手动技能**：先按普通四阶段流程审阅、保存、准入并准备有明确请求上限的本地 Task（`task prepare-reviewed-plan`，尚未启动），确认同一原生工作区 `skills status-reviewed` 为启用。仅支持单个非可执行 `SKILL.md`、明确 `disable-model-invocation: true` 与 `user-invocable: true`、无附加资源的精确包。以原准备任务修订、工作流标识、定义修订、技能名称、包摘要及明确工作区和状态目录运行 `task review-prepared-skill` 只读审阅；另行确认返回的 `review_digest` 后，使用相同参数的 `task start-prepared-with-skill --expect-review-digest <摘要>`。以 `yifold --help` 为参数参考。只让原首 Worker 可明确加载该技能；不会从旧任务正文隐式解锁，也不把正文自动传给程序验证或独立审查。首次新加载复验精确包，旧已落盘的同 Run 说明只作为历史，不自动刷新、不给予新工具或执行权限。若首派发不明，仅冷核原任务或明确停止，不改用普通首启。只有下述本地交付核对的精确单包条件满足时，才支持此类工作区的 CLI 与本机原生 Studio 交付核对；其它已安装技能的工作区不因此获得支持。

- **本机原生 Studio 明确选技首启**：在同一已准备且未启动的普通有限四阶段 Task 内，打开“首次启动时使用一条已审技能（可选）”，手动读取本机候选并明确选一项。列表仅供选择，不证明包资格。只读预览核对原准备身份、当前单正文精确包及包/正文/内容/来源/审阅摘要，同时展示原模型目标、准入和冻结逻辑请求、输入、输出、时长上限；不发送请求。分别明确同意原首 Worker 按需加载该技能及模型发送，再确认首次启动。不会自动选取、安装、启用、扩大执行权限、代替固定程序检查或独立审查。与普通首次启动共用同一原任务领取边界；回执无法核实则仅核对原记录，不重试、重新准备或换普通首启。宿主 returned 仅代表原首 Worker 的实际运行记录已观察，不代表技能加载成功、审批完成、任务验收或远端交付；网页和演示不开放。

## 从 Issue 到 PR 的人工验收

以下均为 `yifold task` 子命令。先确认目标仓库、任务和候选提交，再按需核对。**证据一致不等于验收通过。**

| 要核对什么 | 命令与边界 |
| --- | --- |
| 冻结来源 | 创建任务时可指定仓库名、仓库数字 ID、Issue 编号、Issue 数字 ID 和修订摘要。五项必须齐全，不能与 `--autonomous` 同用。 |
| 本地计划 | `plan` 预览，`save-plan` **写入本地计划**，`plan-ready` 按修订号和摘要复核。`plan-admission` 仅预检，不启动执行。 |
| 计划来源 | `issue-plan-check --offline` 比对未分配任务的五项来源与已保存的计划。明确指定工作区、状态目录、任务修订、模板修订和计划摘要。只报告本地一致性。 |
| 本地交付 | `delivery-check` 按完整提交 SHA 和工作流序号，对照待人工验收的任务、程序检查和独立审查记录。 |
| 离线材料 | `pr-checkout-inspect` 核对四项作业的检出声明。`pr-snapshot-check` 对照本地交付检查独立的 PR 快照。两者从标准输入读取不同的 JSON，不能直接串接。 |

自主任务的 Worker、程序检查与独立审查均在首轮通过时，也可在任务尚未获人工验收的情况下进行本地 `delivery-check`。授权的最大返工次数不是实际次数；成功回执的 JSON 中 `rework_attempts_used` 省略表示实际返工 0 次。首轮通过仍须按原工作流序号重新核验实际运行证据，并与指定 Git 提交的工作区观察一致。此核对不提交验收、不批准远端 PR，也不改变下文的 Issue 与 PR 复核条件。

**已选手动技能的本地候选（CLI / 本机原生 Studio）**：原普通四阶段任务已明确审阅并启动同一原生工作区的单个手动技能，且原 Worker 有实际成功加载的精确记录、固定程序与独立审查均通过时，在原工作流待人工验收阶段，仍使用 `yifold task delivery-check <任务ID> --head <完整提交SHA> --expect-seq <原工作流序号> --workspace <原工作区> --state-dir <原状态目录> --json`。无需增加路径豁免参数。成功时 `projection: "reviewed_manual_skill_v1"` 仅表示本次本机候选核对采用该严格管理目录边界。

- 原 `.agent` 中只允许 `skills`，其中只允许原选定的单个已启用技能包（单一非可执行 `SKILL.md`）及既有管理锁 `.yifold-skills.lock`。仍须核对同一份原包身份、完整内容与原加载证据；不允许附加配置（包括 `.agent/config.yaml`）、其他技能、停用标记、额外文件或目录、链接或内容漂移。原技能与锁仅作本地核对，不计入候选源码的文件、字节或工作区观察；Git 候选及索引不得跟踪这些管理路径，不省略任何已跟踪文件。不要为取得回执删除原管理资料或扩大忽略范围；不满足即停止。
- 这只是当前本机范围的有界双采样，不是永久保证、远端 PR/CI、历史未泄露或部署证明。它不替用户制作或提交候选，也不自动验收、推送、合并或发布。工作流批准与任务验收仍是独立的明确操作。
- 原无技能选择、Issue、其它投影的交付路径不改变。本机原生 Studio 复用现有“核对指定本地提交（只读）”控件：原任务与工作流必须有同一权威明确选技标记，输入原候选完整 SHA 后核对同一 B60 专用投影；该标记只表示选择，仍由应用实际核验原加载成功记录、当前包及同一 Git 候选。网页、演示和未确认原状态不提供此结果，旧普通回执不会被解释为已选技能。

需要同时对照已复核的工作流内容和同一次 CI 的四项检出制品时，给 `pr-checkout-inspect` 加 `--expect-workflow` 和 `--reviewed-workflow-sha256`。两项都由操作者独立指定：标准输入另外提供工作流 Git 对象、检查记录及原 v2 包。组合模式只报告各份离线证据是否一致，不能当成 GitHub 实际检出的证明。格式见 `yifold --help`。

`pr-checkout-inspect` 需要 `--expect-repository owner/repo`。使用 `--require-catalog` 时还须独立指定 `--expect-repository-id`。这些离线命令仍检查 YiFold 原有的 main 分支、CI 工作流和四项作业格式。普通 gh 输出不能直接作为检出包或快照。

需要连同制品目录一起核对时，组合模式仅接受首次尝试。使用 `catalog` 与 `checkout`，或提供留存的 `capture` 和按编号配对的四份归档。两种输入都须包含工作流 Git 对象。多余、过期或身份不符的条目会使核对失败。目录只反映采集时的声明。

`task create` 接受 `--issue-repository owner/repo --issue-repository-id 123 --issue 42 --issue-id 456 --issue-revision <摘要>`。两个数字 ID 与 Issue 编号分开填写。修订摘要使用独立留存的材料计算，格式为 `sha256:` 加 64 位小写十六进制字符，不能全零。保留原始材料和计算方式以便复核。来源只代表操作者声明。

在 `delivery-check` 中先保存离线候选的 `binding_digest`。要复核完整冻结来源，另加 `--offline --issue-repository-id 123 --issue-id 456 --expect-binding <候选摘要>`。缺少 `--offline` 的旧复查请求会被拒绝。该检查不查询 Issue 当前状态，不能与 `--projected-base` 同用。

未冻结来源时，`pr-snapshot-check` 需要 `--expect-repository owner/repo`。任务已冻结来源时，使用严格模式的五项来源和全部 PR、CI 参数，仓库由 `--issue-repository` 指定。还可从先前 `delivery-check --json` 的结果独立留存 `task_digest`，作为 `--expect-task-digest` 提交。不要从待验快照抄取，或混用 `binding_digest`。

投影计划仅适用于受保护文件从未落盘的独立副本。预览和保存时须指定同一 `--projected-base`。复核后在此停止：投影执行尚未开放，当前副本也不能证明过去的执行环境。

即使 CI 全绿且离线材料一致，也不能据此认定 CI 实际检出了预期的合并提交。未独立核实检出时，不放行。接受本地交付与合并 PR 是两次独立的人工决定，以上命令都不会自动批准或合并。
