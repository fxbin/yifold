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

- **发现任务实际配置的技能生态**：`yifold skills list-configured --workspace <物理绝对目录> [--config <绝对配置路径>] --json` 与运行时使用同一个技能目录发现规则，包含启用配置中的工作区、用户、共享、Skillshare 与额外目录及停用/覆盖状态；`skills show-configured <名称> ...` 沿用同一有界发现，仅展示明确选定包的正文与资源清单。全局技能未启用时明确拒绝，不把空目录当作能力缺失；旧 `skills list/show` 仍用于旧管理视图。不会调模型、安装、运行外部命令或增加权限。
- **从已完成原Run识别学习机会（只读）**：`yifold skills review-learning-opportunities <原Run ID> --workspace <原物理绝对目录> --state-dir <原物理状态目录> --expect-workspace-hash <原摘要> --json` 从已重验的原Journal及制品中识别同一直接CLI、同一目录的真实失败→帮助→不同调用成功序列，输出原事件、制品摘要与有限覆盖，不返回命令实参、路径、正文或凭据。可额外明确传入同一原Worker的 `--task-id <编号> --task-revision <修订> --criterion-id <标准>`，此时必须匹配普通独立已验收任务。即使有通过标准，也不证明帮助造成成功、技能效果或可发布；没有观察不等于不能学习，不生成或启用候选、不自动授权新操作。
  - 另加 `--include-mcp` 时，原顶层状态仍仅表示CLI观察，`mcp_learning` 单独报告有界的历史发现、审批、成功调用及覆盖；不复活原连接目录或审批、不证明当前工具定义、服务可用性或收益，不返回原参数/结果正文/凭据。新任务仍需显式选择并通过自己的实际发现与业务审批。
  - 对一个明确原历史 MCP 观测，`skills review-mcp-author-draft` 绑定其冷核的 `observation_digest`，仅审阅另行明确的普通作者任务目标、候选名称和固定检查计划，不能把历史MCP目录或审批当作当前执行能力。作者配置与MCP实际运行保持隔离；固定验证计划不表示已经执行，后续普通独立Run仍需新连接和业务审批。 已明确审阅的MCP原观察还可用 `create-reviewed-mcp-author-task` 携同一原审阅和接受决定独占创建未启动Task；未知仅以 `read-reviewed-mcp-author-task` 冷核原领取，不能借旧CLI作者入口或自动恢复旧授权。此步不执行候选、固定检查或模型。
- **核对已验收技能复用的历史事实**：`yifold skills review-accepted-reuse <名称> --workspace <原物理绝对目录> --state-dir <原物理状态目录> --expect-workspace-hash <原摘要> --expect-package-digest <原包摘要> --task-id <原任务编号> --task-revision <验收修订> --criterion-id <通过标准编号> --json`，只核对原任务、原技能加载事件与程序、独审证据。原包停用、删除及当前配置缺失仍可核历；不读取当前技能正文，不证明因果收益，不触发采用、模型或执行。
- **只观察可能存在的本机CLI**：coding 配置显式打开 `tools.command_presence: true`，且原执行策略为 ask/allow 时，Agent 可通过 `command_presence` 一次观察 1–8 个明确裸命令名的受信系统安装目录候选。只返回 candidate_found/not_observed/unconfirmed，不读取任意程序正文、不暴露PATH与用户私有路径、不启动进程，也不保证实际沙箱可执行、版本或认证可用；Docker与无法核实的环境保守unknown。默认关闭、旧指纹不变，后续 help/实际命令仍经原 `exec_command` 及审批。
- **按需发现已有技能而非每轮携带完整目录**：可明确启用 `skills.deferred_discovery: true`（默认关闭，旧指纹与全目录提示保持不变）。已允许的技能目录由原Boot冻结，`skill_search` 按有限普通文本匹配、最多8个已允许候选，输出限长脱敏元数据；不返回未选手动或已停用对象，不读正文、不激活、不安装、不扩权、不联网。原有 `skill{name}` 明确加载、已审选定身份/摘要与审批规则保持，不把搜索提示当执行权限。
- **显式公开网页读取**：默认不启用网页工具。有效 `tools.web: true` 仅将实际可用的严格公开HTTPS `web_fetch` 纳入运行，未配置的搜索不作为模型能力伪装。每个公开读取仍显示原URL和请求审批（Exec deny拒绝，ask/allow均需独立Ask），私网/非HTTPS/凭据URL/重定向/过大非文本等保守拒绝。原本机CLI/MCP/已有明确的搜索工具可沿各自原权限独立使用；不自动连网或安装。
- **显式本机隔离 MCP（可选）**：配置 `sandbox.backend: docker` 与 `sandbox.docker_image: sha256:<本机已安装完整镜像ID>`，并在对应 `mcp.servers` 的 `transport: stdio` 条目明确设置 `containment: local_contained_stdio_v1`、`cwd: .`、`connect_policy: ask`、`call_policy: ask`，不配置 `env` 或 HTTP/凭据。仅支持受信本机 Unix Docker daemon 与镜像，核实原容器身份、递归只读工作区、只读根、Docker 网络禁用、无额外宿主挂载及不继承环境凭据；使用标准安装位置的本机 Docker CLI，而不是工作区或环境 PATH 中的命令；工作区仅进行有界（最多 100,000 个条目）无正文元数据检查，拒绝符号链接、套接字、FIFO、设备等非普通文件或目录及无法确认的检查结果。依赖受信镜像与共同维护的工作区，不承诺对工作区已有可读内容或并发引入的宿主 IPC 对象提供隐私隔离。不拉取镜像、不回退宿主执行；隔离无法核实或清理状态不明时停止。实际生命周期见证只描述已观察的容器配置与清理，不消除普通进程副作用屏障，也不证明零外部影响、业务正确性或正式验收。默认未启用，原 MCP 规则不变。`mcp inspect-contained-run <原Run> --workspace <原物理目录> --state-dir <原状态目录> --expect-workspace-hash <原摘要> --json` 独立冷核原Journal中受限生命周期事实；仅当实际原session及关闭证据相符时报告已观察，未记录/未知关闭视为部分或未确认，不启动进程或加载当前凭据，不构成正式验收。
- **由原学习观察生成待审作者任务草案**：`yifold skills review-author-draft <原Run ID> --workspace <物理目录> --source-state-dir <原观察状态目录> --state-dir <作者状态目录> --config <明确配置文件> --expect-workspace-hash <原摘要> --command-digest <原观察命令摘要> --candidate-name <名称> --check-id <配置中实际独立检查ID> --max-model-requests <有限上限> --json`。重新核对同一原失败/help/成功证据与固定空候选路径不进入技能发现根，仅暴露原帮助中实际出现的首个安全选项提示，其余参数全部占位，不推断CLI语法、不重放。输出可机读原Task定义、程序验收条件、配置指纹及请求上限的确定性审阅摘要；不创建任务/路径/候选，不安装、启用、自动授权或发送模型，实际创建和原冻结执行仍分别明确核对。
- **显式创建一次原已审候选作者Task**：在同一原审阅参数上运行 `yifold skills create-reviewed-author-task <原Run ID> ... --expect-review-digest <原审阅摘要> --accepted-at <UTC> --reason <明确理由> --json`。15分钟原接受时限内重新审阅当前配置/原观察/候选目标，按源观察及目标物理状态范围一次独占写领取，并持久化原Task ID；不同候选、检查、理由或限额不重置原槽。只创建未启动Task，不写候选、不启动模型、不安装或启用；审阅中的请求上限仍须在随后独立计划/准入中冻结。结果未知只用 `skills read-reviewed-author-task <原Run ID> --workspace <原物理目录> --source-state-dir <原观察状态目录> --state-dir <原作者状态目录> --command-digest <原观察摘要> --expect-review-digest <原审阅摘要> --accepted-at <原UTC> --reason <原理由> --json` 冷核同一领取与原Task事实，reserved不再创建。
- **按原领取冻结作者任务的计划与准备**：同一原作者Task/原观察/同一明确配置与审阅限额，用 `skills review-author-plan` 只读生成原四步有界计划；另明确 `skills prepare-reviewed-author-plan ... --expect-plan-review-digest <原摘要>` 保存原初始计划并准备原绑定，不创建运行实例、不启动模型、不执行或安装。部分成功或未知时用 `skills read-author-plan ... --expect-plan-digest <原摘要>` 核原已保存定义与原准备事实，不重复prepare、不把已绑定当已执行。原后续真实执行及工具、独立审查、人工验收仍分别按既有程序。原历史 MCP 观察领取的作者任务须走独立入口 `skills review-mcp-author-plan`、`skills prepare-reviewed-mcp-author-plan`，绑定原 MCP 观察摘要、原审阅决定、原配置及请求上限；`skills read-mcp-author-plan` 不加载当前配置，冷核原保存/准备事实，不复活原授权或启动模型。
- **对照两次真实已观察复用**：`yifold skills compare-observed-reuse --baseline-run <原冷Run> --variant-run <原复用Run> --workspace <物理目录> --state-dir <原物理状态目录> --expect-workspace-hash <原摘要> --skill <原技能名> --skill-sha256 <原正文摘要> --skill-source-digest <原来源摘要> --json` 只读核对冻结配置、原独立Run、同一末端CLI参数/目录/批准指纹与已记录输出、实际用户批准和模型请求尝试数以及原历史技能加载。没有未知结果且全部匹配才返回观察差异；不披露原实参/正文、不等同独立正确性、因果收益、真实物理模型请求或输入完全等价，不授权执行。
- **检查还没安装的技能包**：`yifold skills inspect-source <目录> --json` 逐文件核对 `SKILL.md`、声明与有界资源，不是原子快照。`declared_user_invocable` 只在作者明确填写布尔值时返回；`user_invocable_hint` 缺省为 `true`，只是原生解析提示。该检查不读取注册目录、不授权安装或激活，也不检验运行时兼容性。同目录另有 `package.yaml` 时，显式加 `--compare-content-package`，分别重新打开同一规范源路径非原子核验两种格式，按路径原样和摘要比较载荷覆盖（只接受精确拼写的根清单，根清单本身不计）。只报告计数、`SKILL.md` 是否精确匹配和包名是否相符；观察到目录身份不一致、路径别名或字节差异即拒绝部分结果，两种安装渠道始终独立。
- **确认技能依赖的文字资料随包交付**：`yifold skills inspect-source <目录> --require-text-resource references/guide.md --json`。单次可重复指定 1–32 个不同的规范相对路径，大小写按原样匹配现有核验清单，不另行打开这些路径。采用技能读取工具的 UTF-8 且无空字节规则，只报告指定项、文本匹配、缺失和非文本的数量，后两类任一非零时命令失败。该选项与内容包覆盖对照分开执行；不追踪 Markdown 引用、不授权安装或激活，也不证明运行可用。

- **无桌面端核对固定工作区候选与原任务来源**：`yifold skills review-candidate <名称> --workspace <工作区绝对目录> --json` 只读取固定候选目录下的精确包，并返回工作区摘要、包摘要、文件数和字节数。如果是原先实际通过独立审查和人工验收的单一非可执行正文候选，可以选择原任务证据：`yifold skills review-candidate-source <名称> --workspace <工作区绝对目录> --state-dir <状态目录绝对路径> --expect-workspace-hash <原工作区摘要> --expect-package-digest <原包摘要> --package-files 1 --package-bytes <原字节数> --source-task-id <原任务编号> --source-task-revision <原验收修订> --source-criterion-id <已通过标准编号> --json`。只读核对原普通任务、原创建补丁、独立审查与程序验收证据和当前包身份；不返回原正文，不自动搜索、安装、激活、运行模型或授权下一项。原验收可证明来源和当时证据，不证明候选未来有效、安全或实际收益。
- **独立冷核原作者历史**：`skills review-accepted-author-history` 采用相同原 Task/修订/标准、工作区/状态及明确包身份，不读取当前配置、候选或技能注册。原已采用甚至暂不可用时仍可核对原独立验收记录；`--json` 返回同一原作者事实类型，可另作为受审跨工作区采用的输入。此回执不证明当前包仍在或可执行；采用时独立检查实际固定包，不能自动安装、启用或运行。
- **明确采用原验收候选**：把上述原候选来源核对 JSON 保存到显式绝对文件，再明确执行 `skills install-accepted-candidate <原来源审阅.json> --confirm-package-digest <原包摘要> --workspace <原工作区> --state-dir <原状态目录> --config <原配置> --json`。同一工作区与本地发布管理锁内复核原验收事实、候选与完整包；只停用安装，另行确认才能启用。不执行模型或技能，不改变任务权限。回执不明只冷核原名称、摘要与当前状态，不重试。
- **另行明确跨工作区采用原验收包**：`skills install-accepted-transfer <原作者审阅.json> --confirm-package-digest <原摘要> --source-workspace <原工作区> --source-state-dir <原状态> --workspace <独立目标> --state-dir <目标状态> --config <目标配置> --json`。历史核对使用原验收事实与固定候选真实字节，不依赖当前源技能启停注册；实际原候选必须仍可访问且完整摘要相同。精确固定源与独立目标的现有管理锁及原子停用发布；不启用、执行、扩大权限或推断当前状态。未知只核对原目标名称与摘要，不自动重试。
- **历史跨工作区复用证据**：`skills review-accepted-transfer <名称>` 需明确原作者与后续独立验收使用任务的各自工作区、状态目录、摘要、Task/修订/标准及共同完整包摘要（见帮助）。冷核六个原Run与同一记录的正文及完整包身份，不依赖当前候选或安装，也不证明采用路径、因果收益或持续有效。
- **无桌面端明确停用已采用的精确包**：先从原审阅和当前 `skills status-reviewed` 核对同一工作区、包名/摘要、文件数与字节数，再明确执行 `yifold skills disable-reviewed <名称> --workspace <工作区绝对目录> --expect-workspace-hash <原工作区摘要> --expect-package-digest <原包摘要> --package-files <原文件数> --package-bytes <原字节数> --json`。只停用原精确当前包，不删除、不取消正在运行的任务、不影响其他同名包，不读取模型连接。未知时核对原当前状态，不自动重试。
- **核对候选内容身份**：`yifold skills review-source <绝对目录> --json` 返回可移植的 `package_digest`，钉住包身份、精确相对文件名、文件字节与规范化可执行位，不包含绝对路径或安装管理标记。仍需实际独立评估，不代表运行有效或已授权安装。
- **另行明确安装已复验候选**：只有人工批准确切摘要和目标后，才执行 `yifold skills install-reviewed <绝对目录> --expect-package-digest sha256:<已复验摘要> --workspace <已有配置的工作区绝对目录> --json`。候选仍须在实际技能发现根之外，目标为已有 coding 配置且 Skills 已启用的工作区。核对摘要、同名不覆盖，原子发布为停用（`disabled: true`），不运行或激活。仅 Darwin（macOS）/Linux 且底层支持固定目录中原子不替换发布时可用；不支持时拒绝，不退回替换发布。Windows 及其它平台在写入前拒绝本安装入口，`review-source` 仍可只读核对。旧 `skills install` 默认启用的行为不变；也不是跨外部根的原子事务。结果不明时只冷读原目标，不断言未发布，不重新安装或激活。是否启用须另行人工确认，不自动启用。
- **只读核对原停用/启用状态**：`yifold skills status-reviewed <原包名> --workspace <原工作区绝对目录> --json` 返回原同名工作区包的名称、内容摘要、文件数/字节数及 `disabled`；不读运行配置，不创建或修改注册目录，不证明运行语义或授权执行。安装或启用回执不明时均使用该原号冷读，不自动重试。
- **另行明确启用已复验的停用包**：用户另行批准确切摘要、同一工作区及包名后，才执行 `yifold skills enable-reviewed <原包名> --expect-package-digest sha256:<已复验摘要> --workspace <原工作区绝对目录> --json`。核对当前原停用包及精确内容，不自动加载或执行；仅 macOS/Linux 实现支持的严格本地路径，Windows 不支持本激活入口，其它平台按实际能力只读核对。成功不是历史安装/审阅来源或独立效果证据，也不保证此后无外部改写。旧 `skills enable` 不绑定摘要、行为不变，不是精确启用路径；失败或回执不明只冷读原状态，不自动启用、重试或改用旧命令。
- **正式任务明确选择已审手动技能**：先按普通四阶段流程审阅、保存、准入并准备有明确请求上限的本地 Task（`task prepare-reviewed-plan`，尚未启动），确认同一原生工作区 `skills status-reviewed` 为启用。仅支持单个非可执行 `SKILL.md`、明确 `disable-model-invocation: true` 与 `user-invocable: true`、无附加资源的精确包。以原准备任务修订、工作流标识、定义修订、技能名称、包摘要及明确工作区和状态目录运行 `task review-prepared-skill` 只读审阅；另行确认返回的 `review_digest` 后，使用相同参数的 `task start-prepared-with-skill --expect-review-digest <摘要>`。以 `yifold --help` 为参数参考。只让原首 Worker 可明确加载该技能；不会从旧任务正文隐式解锁，也不把正文自动传给程序验证或独立审查。首次新加载复验精确包，旧已落盘的同 Run 说明只作为历史，不自动刷新、不给予新工具或执行权限。若首派发不明，仅冷核原任务或明确停止，不改用普通首启。只有下述本地交付核对的精确单包条件满足时，才支持此类工作区的 CLI 与本机原生 Studio 交付核对；其它已安装技能的工作区不因此获得支持。

- **本机原生 Studio 候选技能只读审阅**：先在原 coding 工作区的 `candidate-skill/<技能名>/` 中准备唯一候选。在技能设置输入明确技能名，再手动核对内容身份。仅读取该固定候选的包内容与规范摘要，校验已有发现根不重叠、无同名冲突及真实目录身份；目录名大小写别名、链接、危险文件或源漂移均拒绝。两个固定父目录仅有界按名称和类型核对（各不超过 1024 项），不遍历其它候选正文。不安装、不启用、不读取模型凭据、不运行技能或模型。完整包摘要只说明本次观测内容身份，不代表独立效果验证、信任或执行授权；候选采用仍须另行确认。网页和演示不开放。

- **可选核对原已验收任务来源**：若当前只读审阅的是单一非可执行正文候选，可在技能设置另行输入原普通已完成任务 ID、当前已验收任务修订及通过的标准 ID。只读核对当前工作区、原真实创建补丁、独立审查原完整文件读取及对应固定程序检查证据，并比较当前完整包摘要。仅在原生已核验的原任务、三次原运行、原选中标准和文件身份均匹配时返回原证据标识，不返回历史正文。原任务人工验收及独立审查曾读取同一字节，不等于证明候选行为质量、收益、未来安全或授予安装、启用、执行权限；本机只读核对失败或外部来源没有该原任务证据时，仍可按原独立手工采用边界进行判断。不会自动搜索旧任务、自动安装或向模型发送。

- **本机原生 Studio 明确停用安装与原目标冷读**：完成上一步固定候选只读审阅后，另行明确勾选并确认此次停用安装；绑定原工作区、候选名、完整包摘要及文件数、字节数。系统重新核验同一固定候选、配置和包内容，并使用现有管理锁与原子不覆盖发布，成功时该包仍停用。不是技能启用、执行或模型发送权限。回执不明确时，仅以原工作区、名称、包摘要手动冷核当前安装状态；若精确匹配，显示当前启用或停用事实，不证明本次安装归因，也不承诺未找到就是不存在。不自动重新安装、启用或退回旧安装入口。现有目标目录不覆盖；此前未知或重复操作不能当作成功。旧 CLI/独立安装入口仍保持原行为。

- **本机原生 Studio 独立确认启用**：仅在用户手动冷核对原工作区、技能名及完整包摘要，确认原精确安装包当前存在且停用之后，才可另行勾选并确认启用。可选择本应用会话中的原证明，或手动填入原回执的工作区摘要、名称、完整包摘要，再明确冷读；不猜测原身份。系统再次核对同一原工作区和包目录的实际物理身份，拒绝路径别名及同名冲突，复用已有管理锁和 B57 仅移除原停用标记的操作；不安装或更换有效载荷，不执行技能或发送模型。启用回执仅证明本次标记操作的观察；不证明技能实际被加载、后续效果或执行授权。结果不明确仅再手动核对原当前状态，不自动重试或退回旧启用入口。旧 CLI 及独立管理操作保持原边界。

- **本机原生 Studio 独立确认停用**：先手动冷读原工作区、原工作区摘要、技能名称与完整包摘要，确认精确原包当前存在且启用，再另行勾选并确认停用。系统复核包摘要、文件数、字节数和原真实目录身份，复用已有管理锁，在同一个包内仅排他创建空停用标记；不需要当前运行配置，不读取或修改低优先级同名技能。当前原包停用不等于全局禁用，不取消已运行任务或已加载的技能。回执不明确时仅手动冷核原状态，不自动重试、删除原包、执行技能或退回旧入口；网页与演示不开放。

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


**多个原本机管理技能的额外核对（仅本机原生 Studio）**：若上述已选原技能任务确需核对工作区内另外 1–7 个已管理的单正文技能包，可在原候选核对面板另行输入每个原包名称、完整摘要、字节数及通过手动冷读确认的当前启停状态，逐一明确并确认本次集合。不自动搜索技能、扩大忽略范围或授予其他技能加载和执行权限。系统仍从原任务真实加载证据核对原选技能（必须当前启用），以原锁及准确集合重新核验全部当前包、原身份以及实际 Git 候选与索引；其他包可处于启用或停用状态，未明确包、额外管理文件、链接、内容或状态漂移、已跟踪管理路径一律拒绝。回执仅表示本机双采样候选核对，`projection: "reviewed_manual_skills_v2"`、`managed_skill_count`（含原选技能）、`managed_skill_set_digest` 绑定实际管理材料集合，省略跟踪文件数为 0；不表明其他包曾加载、效果已验证或授权任务验收、远端交付。原单包 CLI/Studio 路径、无选技路径及 Issue/PR 复核保持原边界，网页与演示不开放。

需要同时对照已复核的工作流内容和同一次 CI 的四项检出制品时，给 `pr-checkout-inspect` 加 `--expect-workflow` 和 `--reviewed-workflow-sha256`。两项都由操作者独立指定：标准输入另外提供工作流 Git 对象、检查记录及原 v2 包。组合模式只报告各份离线证据是否一致，不能当成 GitHub 实际检出的证明。格式见 `yifold --help`。

`pr-checkout-inspect` 需要 `--expect-repository owner/repo`。使用 `--require-catalog` 时还须独立指定 `--expect-repository-id`。这些离线命令仍检查 YiFold 原有的 main 分支、CI 工作流和四项作业格式。普通 gh 输出不能直接作为检出包或快照。

需要连同制品目录一起核对时，组合模式仅接受首次尝试。使用 `catalog` 与 `checkout`，或提供留存的 `capture` 和按编号配对的四份归档。两种输入都须包含工作流 Git 对象。多余、过期或身份不符的条目会使核对失败。目录只反映采集时的声明。

`task create` 接受 `--issue-repository owner/repo --issue-repository-id 123 --issue 42 --issue-id 456 --issue-revision <摘要>`。两个数字 ID 与 Issue 编号分开填写。修订摘要使用独立留存的材料计算，格式为 `sha256:` 加 64 位小写十六进制字符，不能全零。保留原始材料和计算方式以便复核。来源只代表操作者声明。

在 `delivery-check` 中先保存离线候选的 `binding_digest`。要复核完整冻结来源，另加 `--offline --issue-repository-id 123 --issue-id 456 --expect-binding <候选摘要>`。缺少 `--offline` 的旧复查请求会被拒绝。该检查不查询 Issue 当前状态，不能与 `--projected-base` 同用。

未冻结来源时，`pr-snapshot-check` 需要 `--expect-repository owner/repo`。任务已冻结来源时，使用严格模式的五项来源和全部 PR、CI 参数，仓库由 `--issue-repository` 指定。还可从先前 `delivery-check --json` 的结果独立留存 `task_digest`，作为 `--expect-task-digest` 提交。不要从待验快照抄取，或混用 `binding_digest`。

投影计划仅适用于受保护文件从未落盘的独立副本。预览和保存时须指定同一 `--projected-base`。复核后在此停止：投影执行尚未开放，当前副本也不能证明过去的执行环境。

即使 CI 全绿且离线材料一致，也不能据此认定 CI 实际检出了预期的合并提交。未独立核实检出时，不放行。接受本地交付与合并 PR 是两次独立的人工决定，以上命令都不会自动批准或合并。
