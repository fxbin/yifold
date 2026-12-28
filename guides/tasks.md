# 任务交接与恢复

[← 返回 YiFold 首页](../README.md)

如果任务意外中断，先看[如何判断能否重发](#恢复首次派发前中断的任务)。核对计划和 GitHub 记录请看[人工验收](coding.md#从-issue-到-pr-的人工验收)。

## 查看任务顺序

下列预览仅读取本地证据。请显式指定工作区和状态目录。

- **查看下一项**：`yifold task next-preview <目标任务 ID> <清单.json> --task-revision <目标修订> --workspace <目录> --state-dir <目录> --json`。清单是 `{"candidates":[...]}`，最多 8 项，依操作者指定的顺序。每项填写 `task_id`、目标的 `criterion_id`，以及 `plan` 的 `task_revision`、`definition_revision`、`digest`，使用已留存的计划审阅值。仅跳过能重验原计划的已验收项。返回 `review_required`、`blocked` 或 `listed_tasks_accepted`；最后一种不等于目标已完成，也不授权调度。保存一次 `--json` 输出，新进程以同一目标修订、工作区和清单加 `--resume-from <上次输出.json>`，重查证据并拒绝清单或已验收进度漂移。

- **为单事项明确分工**：`yifold workflow builder-agent-template case-assignment --roles <roles.json> --intent <一行事项目标> --workspace <目录> --state-dir <目录> --json`。文件最多 4 KiB，格式为 `{"roles":[{"name":"接口复核","responsibility":"查接口字段和错误码","deliverable":"接口兼容清单"},{"name":"上线复核","responsibility":"查回滚前提和配置变动","deliverable":"发布注意事项"}]}`。恰好两个不同角色及职责，只预览这次分工；不保存角色表，不派发或调用模型。核对候选以后，才可通过现有 `builder-save --from-agent-candidate`，以同一目标和明确确认的 `review.digest` 冻结草案。
- `task build-goal-sequence` 依据指定任务和定义修订生成有序清单。若要跨进程续查，可在组批时加 `--handoff`，直接把输出保存为交接 JSON，再交给 `task resume-goal-handoff`，不用保存中间清单或再次输入目标修订。把输出重定向到文件后，`task goal-progress` 可查看已验收、当前待复核或阻塞、后续尚未检查的各项。当前阻塞项会给出原因，以及可供只读检查的工作流 ID（若已保存）。

## 交接与复核

- `task export-goal-handoff` 把同一工作区的有序清单与当前已核验位置输出为一个 JSON 文件；用 `task resume-goal-handoff` 打开时重验现有证据。加 `--progress` 可直接查看逐项状态与首个阻塞原因，不必另找原始清单和目标修订。加 `--criteria` 检查清单漏列的目标标准；即使所有已列子任务通过，也不等于整个目标获验收。文件不是审批或执行授权，也不代表可换到另一工作区继续。
- `task prepare-goal-next` 只准备交接文件当前可复核且由操作者明确选中的一项。用 `task review-goal-next <交接.json> --workspace <目录> --state-dir <目录>` 一次只读核对当前可审项的位置、任务、清单与计划摘要、配置指纹和请求上限。仍须由操作者独立审阅所选计划；核对不授予准备或执行权限。确认后，将任务 ID、清单摘要、计划摘要和配置指纹分别传入 `--task-id`、`--sequence-digest`、`--plan-digest`、`--config-fingerprint`。准备完成不会创建运行，也不会代为验收。 重启后如需找回尚未挂接或已挂接、尚未派发的首启参数，使用 `task resume-goal-handoff <handoff.json> --locate-prepared --workspace <path> --state-dir <path>`；这一步只读。

## 启动和监督任务

- **本机单任务 Host**：在独立终端用 `yifold runtime-host run <任务ID> --revision <已准备修订> --workflow-id <工作流ID> --definition-revision <定义修订> --workspace <路径> --state-dir <路径>`，显式首启一个已审阅、已准备且有模型请求上限的本地任务。此入口要求现有模型准入模式为 `required`，Worker 和独立审查角色都须已准入。它独立于 Studio 运行，只到既有终态或人工门；用 Ctrl+C 或 SIGTERM 请求停止。另开终端，用相同的工作区、状态目录和配置运行 `yifold workflow status <工作流ID> --workspace <路径> --state-dir <路径>`；从 `current run` 取得经核验的当前编号后，再用同一作用域运行 `yifold inspect --host-observation --workspace <路径> --state-dir <路径> <Run ID>`。若启动时用了 `--config`，这两条也传同一个配置，且 `inspect` 的 Run ID 放在最后。如没有已核验的当前编号，不把历史或预留编号当作当前运行；进程失联不等于执行结束。中断后也不要把重新输入首启命令当成续跑。这个入口不安装系统服务、不接收其他任务、不代办审批或重派。
- **可选前台启动记录**：只在单任务 `yifold runtime-host service run` 显式加 `--record-launch` 时，在原工作流创建事件内附上本次启动摘要与准备修订。默认关闭，不补写旧实例。中断后先在同一工作区、状态目录查 `runtime-host service status <控制ID>`，再查原 `workflow status <工作流ID> --json`（沿用原作用域和配置）。只见私有选择但未读到创建事件，只能确认曾选择；工作流存在但无 `host_launch_v1` 表示创建来源未记录。若有记录，须同时匹配工作区、任务、工作流、定义修订、`prepared_revision` 和 `launch_sha256`：后者为 `sha256:` 加上 `printf 'yifold-host-launch-v1:%s' "$HOST_ID" | shasum -a 256` 给出的哈希（控制 ID 不含换行）。不匹配就不能归给这次启动。匹配也仅证明创建事件已提交，不证明挂接、首步执行、外部效果、所有权或可重派。
- **独立进程启停（macOS/Linux）**：将单任务命令改为 `yifold runtime-host service run`，仍提供同样的已准备锚点和作用域。它可以由操作者直接启动或由外部监督器前台启动，只运行已明确选定的一项；可在另一个终端，用同样的工作区、状态目录与原进程显示的控制 ID 执行 `yifold runtime-host service stop <控制ID> --workspace <路径> --state-dir <路径>`。单任务首启前会同步检查已写入的停止请求。之后，停止回执仅表示已提交请求，不证明任务已终止。若宿主无法记录自己的关闭回执，即使任务成功也不返回成功；原有取消、待审批或待对账退出码不被覆盖。若只记得控制 ID，可用同一作用域的 `yifold runtime-host service status <控制ID> --workspace <路径> --state-dir <路径>` 查新宿主登记的原任务、工作流与修订；只表示原选择，不证明启动或终止，旧记录可能未登记。不会通过 PID 强杀、不安装系统服务，也不自动接管或重派。
- **冷核独立宿主原领取**：`yifold runtime-host service resident-status <原Host ID> --workspace <物理绝对路径> --state-dir <物理绝对路径> --json` 只核对原启动、全局领取、实际派发请求和返回结果的耐久事实。历史原owner记录不代表当前存活或所有权；只有全局领取而无本地派发回执、异序或损坏均不应重派；未观察到记录不表示从未执行。返回码是原执行器记录，不是进程 exit/liveness 或任务验收。此入口不试取原锁、不观察PID、不读取当前provider配置、不授权重新执行；旧service status仍独立。
- **恢复已绑定的原居留Worker**：`yifold runtime-host service recover <原Host ID> --workspace <物理绝对路径> --state-dir <物理绝对路径> --config <原配置路径> --json` 是明确单次调用，仅在原宿主身份及实体租约、原双领取回执、原已绑定Worker的完整Journal、安全已结算的继续边界和剩余原预算均匹配时继续同一Run。未知首派发、现存owner、未结算模型/工具、待审批、原控制停止、过期或预算耗尽一律拒绝。不重放旧工具结果、不创建新Run、不派发后续Program/Review或自动审批。新原Run模型请求沿原配置与限额，仍受原正常工具/人工审批控制；不宣称只产生一次物理请求。原失败或未知只读冷核，不能自动重试。
- **原Worker已真实完成但宿主在回填前退出**：仅在上述原宿主与冻结身份精确、原完成Journal安全、未结算原Workflow及原时间/预算仍有效时，可明确选择 `runtime-host service recover ... --through-program` 回填原Worker并进入原固定Program正常Ask。首版保守限制无副作用的已完成Worker，不重发模型、不执行Program命令、不自动通过审批、不进入Review/人工验收。在原时限、停止或其他不确定状态下保守拒绝，旧无flag恢复行为不变。
- **同次明确首启后有限等待终态**：普通 macOS resident首启可显式加 `--watch-recovery <时长>`，最长2小时且不增加原Worker时限。原子进程真实ACK后在前台有限等待，收到真实退出仅作唤醒，重新原owner/lease/scope/terminal证明后最多走一次上述终态收口到原Program Ask；正常关闭、活owner超时、未知或停止均不恢复，不杀原进程、不退回普通续跑、不自动批准。默认首启旧detach保持。
- **手动监督小批次**：`yifold runtime-host service supervise --workspace <路径> --state-dir <路径> --task <任务ID:已准备修订:工作流ID:定义修订>`，可重复提供最多四个明确已准备的任务。可先加 `--check-only`：只读检查整批任务的绑定、原工作流是否已创建和模型准入，列出每项请求上限，不开宿主、不调模型。预检不授予执行许可。实际运行也先核对同一整批，已知不可首启的后项会挡住整批，不会先启动前项；通过后仍在每项首启锁内重核，不读取待办目录、不会重派；不确定结果或停止请求会挡住下一项。各任务仍保有原有独立人工验收。 显式添加 `--wait-accepted` 时，仅普通明确 ask/ask 的已准备任务可由同一有界前台监督器等待原工作流及 Task 独立验收；它不会自动批准、替用户恢复或执行动作，也不将权限或上下文跨任务转移。已知等待状态期间只做原实例和工作区受限观察，遇未知、暂停、超时或漂移停止。`--check-only --wait-accepted` 仍只读；省略新参数保持原监督行为。
- **保持单进程处理新任务**：在本机交互终端运行 `yifold runtime-host attend --workspace <路径> --state-dir <路径>`。每次按屏幕显示的新票号和原准备锚点显式输入 `start <票号> <任务ID> <已准备修订> <工作流ID> <定义修订>`；一次只处理一个任务。有明确结果才发下一张票；未决状态应结束本次会话并先核对原记录。输入 `quit` 或发出中断信号停止。此模式不接受管道、网络或后台队列，不自动重跑，不随系统登录启动。

## 继续执行与验收

- 只首次运行已经准备的当前项，用 `task start-goal-next <任务ID> --goal-handoff <交接.json> --sequence-digest <清单摘要> --revision <准备后的任务修订> --workflow-id <工作流ID> --definition-revision <定义修订> --workspace <路径> --state-dir <路径>`。从定位结果读取这些值。命令须与原计划和原配置匹配；不会创建另一项计划，也不代为审批或启动下一项。
- 中断后续跑已起跑的当前项，用 `task continue <任务ID> --goal-handoff <交接.json> --sequence-digest <已核对的清单摘要> --workspace <路径> --state-dir <路径>`。它只进入原工作流，不作首次启动、不代为审批、不推进下一任务；已结束的工作流按验收或终态处理。
- **从已验收前批明确授权原下一项**：`task review-goal-continuation <已验收交接.json> --next-task <原任务编号> --task-revision <修订> --definition-revision <定义修订> --max-model-requests <有限上限> --workspace <物理绝对目录> --state-dir <物理绝对目录> --json` 输出原目标、选中后续计划、原预算和有时限的审阅摘要；只读，不启动。保存原单条review JSON后，独立明确执行 `task start-reviewed-goal-continuation <review.json> --expect-review-digest <原摘要> --accepted-at <UTC RFC3339Nano> --reason <明确原因> --workspace <原绝对目录> --state-dir <原状态目录> --json`，只允许原绑定的有限一次选择/首启，不批准模型工具或任务验收、不自动开始下一项。未知结果用 `task read-goal-continuation <review.json> --expect-review-digest <原摘要> --workspace <原绝对目录> --state-dir <原状态目录> --json` 冷核原领取及原运行；不得重复该专属首启。若原路径曾独立获授权且使用普通明确首启/恢复，仍仅按其原核对和审批路径，不从本领取推导额外授权。以上可选用原明确配置 `--config <绝对路径>`。
- **在A完成前冻结下一项B的有限授权**：`task review-deferred-goal-continuation <原A交接.json> --next-task <原B编号> --task-revision <B修订> --definition-revision <B定义修订> --max-model-requests <B上限> --total-model-requests <A+B上限> --workspace <原绝对目录> --state-dir <原绝对目录> --json` 只核原已启动A、独立未启动B及原目标/计划/配置和请求限额；另行明确 `task grant-deferred-goal-continuation <review.json> --expect-review-digest <原摘要> --accepted-at <UTC> --expires-at <UTC原接受时间+15分钟> --reason <明确理由> --workspace ... --state-dir ... --json` 冻结一次不可覆盖的有限授权。仅在A实际独立Task验收通过且原工作区复验稳定后，用同一review与grant摘要明确 `task advance-deferred-goal-continuation <review.json> --expect-review-digest <原摘要> --expect-grant-digest <原授权摘要> --workspace ... --state-dir ... --json` 首启原B，不需要重新输入B的原限额。不延长原15分钟期限、不替操作者批准工具/Workflow/Task、不自动循环或重派。未知时 `task read-deferred-goal-continuation` 同原review与grant摘要冷查（若原领取响应未知，可按完整原accepted-at/expires-at/reason重算原grant身份，不重新授权），不得以新审阅绕过已领取。均可明确传原 `--config <绝对配置文件>`。
- **在原授权期限内明确启动前台有限等待**：`task wait-deferred-goal-continuation <review.json> --expect-review-digest <原摘要> --expect-grant-digest <原授权摘要> --workspace <原绝对目录> --state-dir <原绝对目录> [--config <原配置>] --json`。观察期间只读原Task权威事实，不自动验收、不持执行锁、不推断存活；A完成独立人工Task验收且仍符合原有限授权后，只进入原Advance一次，重新核配置与原证据。过期、取消、漂移、未知、已领取均停止；不延长或重授预算，不自动重派。
- **固定三项原始顺序目标的有限自动推进**：对已明确真实首启A的原三项交接，`task review-goal-sequence-continuation` 明确B、C各自有界请求及A+B+C总限额，随后 `grant-goal-sequence-continuation` 冻结原15分钟许可；显式 `watch-goal-sequence-continuation` 同一前台窗口等待A独立Task验收，然后一次原B，再等待实际B独立验收后一次原C。即时前驱的当前程序/独审与原历史A来源分别核验，原scope/计划/标准/预算不变；失败、未知、漂移、过期或退出停止剩余尾项，不重试、重授权或代审批。用 `read-goal-sequence-continuation` 同一原审阅/授权只读冷核，不把已领取意图当已派发。
- **原 2–8 项顺序目标的有界推进**：用独立的 `task review-goal-bounded-sequence` 审阅同一原始交接、逐项计划及精确请求总限额，首项仍须原独立显式启动。用 `grant-goal-bounded-sequence` 冻结一次原15分钟许可，`watch-goal-bounded-sequence` 仅在原即时前驱实际独立任务验收且全部未来未启计划仍匹配时，领取并首启下一项。每项工具审批、独立审核和任务验收仍受原规则；未知、漂移、过期停止，不重派。`read-goal-bounded-sequence` 只冷核同一原授权，不把领取当成功，也不自动验收父目标。旧三阶段入口不变。
- **原过期目标计划修订审阅**：`task review-goal-bounded-sequence-plan-repair` 只核对同一原已过期许可、实际独立验收连续前缀及未领取尾部；保存计划修订限于精确身份和不增加请求上限的变化。只输出待审交接，不续期、不领任务、不执行。
- **已过期原目标修订后的新尾部授权**：以同一原审阅、原已过期授权及精确修订审阅，另行明确 `task grant-goal-repaired-tail` 的未领取尾部同意、期限和精确请求上限，原已验收前缀与原claim不变。只有新的 `watch-goal-repaired-tail` 能在独立验收每个即时前驱、所有未启计划仍精确时按顺序首启后续；仍独立工具审批、程序/Review和人工任务验收。 `read-goal-repaired-tail` 对新尾部只冷核（新授权输出丢失时可用原新决定及准确上限只读定位同一许可，不能据此再次授权）；不续期旧授权、不重领未知或已完成项、不增原总额、不自动验收父目标。旧后台原启动状态存在时此新入口拒绝。
- **macOS 原目标后台值守**：明确用 `runtime-host service goal-watch-start` 提供同一 V3 原审阅、原授权及独立后台同意，首启父进程离开后，由独立子进程只在原期限内观察真实前驱验收并领取未启后续项。用 `goal-watch-status` 冷核同一原启动（首次回执丢失时可凭原审阅及授权定位）；`goal-watch-stop` 需明确原启动摘要和独立停止同意，只阻断未领取尾项，不杀已执行任务。未知停、无自动重启、无自动批准或扩大预算。Linux/Windows 本入口暂不支持。
- **macOS 已停止原值守的显式前台接管**：`runtime-host service goal-watch-takeover` 指定原V3审阅、原授权、原启动摘要和 `--allow-stopped-goal-watch-takeover`。仅在原授权仍有效、原A已单独验收、原后台停止记录可核、全部尾部均证明没有领取/准备/附着时一次接管，由当前前台继续观察，可用 Ctrl-C 停止；不代表旧进程死亡，不重启、不取消未知运行、不续期或增加预算。原独立工具与人工验收门仍须保留。
- **只读找回当前已准备验收的原任务参数**：`task resume-goal-handoff <交接.json> --complete-arguments --workspace <路径> --state-dir <路径> --json` 仅在当前项的原工作流已获人工批准、独立审查和固定核验仍匹配时，返回可供操作者审阅的原 `task complete` 参数，包括当前任务修订、原独立审查 Run、交接路径和清单摘要。不会执行所返回的命令、完成任务、批准工作流或启动下一项；遇到旧修订、未知状态、验收尚未就绪，不产生可用参数。操作者需再明确执行已核对的命令。
- 多个目标并行时，把验收限定在手上的交接文件：`task complete <任务ID> --revision <当前任务修订> --run <独立审查Run> --goal-handoff <交接.json> --sequence-digest <已核对的清单摘要> --workspace <路径> --state-dir <路径>`。与普通验收一样，须先由人批准工作流；即便另一个任务的修订与 Run 都真实，只要不是本清单当前项就拒绝，也不会启动下一项。
- `task replan-goal-sequence` 从旧交接文件重新核验已经验收的前缀，再用明确的同工作区任务修订替换未启动的后缀。命令输出新的交接文件，不覆盖旧文件，不改变验收标准或启动任务。已有验收前缀时，可用 `--match-plan <任务:任务修订:定义修订>` 按原顺序为整个未启动后缀逐项匹配同一冻结验收标准，替代手填标准映射。新旧任何后缀计划已准备、起跑、修订变化或匹配不唯一时均拒绝。
- `task goal-criteria` 显示哪些验收标准仍未列进清单，以及每个标准对应的子项进度。子项验收不等同于标准或目标已验收。

## 恢复首次派发前中断的任务

如果目标任务已挂接、Worker 还没开始就退出，可在同一工作区和状态目录重发原来的 `task start-goal-next`，保留原交接文件。如不记得原参数，用 `task resume-goal-handoff <handoff.json> --locate-prepared --workspace <目录> --state-dir <目录>` 只读找回清单摘要、首启所用任务修订、工作流 ID 与定义修订。不要换清单，也不要把当前任务修订填成原准备修订。只有原目标摘要与工作流的创建链头仍完全匹配、尚无启动记录时，才会接回同一个工作流。

Worker 已起跑则走原目标的显式继续入口；若有待对账操作，先核对已有操作记录，不重发首启。这个恢复不跳过人工验收，不会自动开始下一项。缺少原目标摘要的旧绑定、换目标，以及已创建但未完成挂接的实例，都不适用。

## 周期任务

- 对已经确认的顺序周期，`workflow recurring-run --first-only` 仅运行第一个未来时隙并返回前台。验收第一期任务后，再按已冻结的时隙用 `workflow recurring-continue --slot 2` 显式续跑；不守候或补跑逾期时隙。
- `workflow recurring-next` 查看首个阻塞或下一可审阅的已授权周期时隙，只读提示，不启动任务。显式加 `--for-continue --json` 时，有完整的前序 Task 验收且下一有限时隙仍在未来、未观察到领取，才输出 `wake`。可按 `event_key` 合并同一作用域、同一窗口、同一验收证据的重复观察；这是审阅提醒，不是已接入的事件源、领取凭据或原子执行保证。
- **原生 Studio 前台审阅提示试点**：在当前周期子任务的验收控件手动打开（默认关闭、离页失效）。仅原手动验收成功并先收到回执后，才单独复核同系列下一未来时隙；只读提示不授予领取、启动或恢复权限。离页、过时或核验失败均省略提示，不改变验收结果。复核沿用 SQLite 只读打开方式，可能维护辅助文件，不写任务、领取或工作流记录。
- `workflow recurring-cycle-export` 导出操作者选定的已验收周期；任一指定周期无法核实则不输出部分交接。

## 双轮续跑验收（隔离工作区）

1. 用同一目标和固定顺序保存两项独立计划，分别记录任务修订、定义修订和计划摘要。用 `task next-preview` 确认第一项待复核；只有操作者另行确认时，才用 `task plan-admission` 核对配置，然后用交接文件依次执行 `task prepare-goal-next` 和 `task start-goal-next`。不要混用通用单任务准备或启动入口；预览不作授权。
2. 停在第一项待验收时退出进程。用新进程、同一工作区和状态目录重跑预览，必须仍在第一项 `blocked`。真实验收由操作者按 `workflow status` 显示的步骤和序号完成；只有工作流批准、但还未用准确任务修订和独立审查 Run 执行 `task complete` 时，预览也必须继续阻塞。
3. 第一项验收完成后，再次从新进程读取同一份清单，预期第二项 `review_required`。按相同边界执行并验收第二项后，最终预览应显示 `listed_tasks_accepted`。保留两次任务验收证据和四次以上预览输出，分别记录程序退出和重启；不能用单一任务的重复执行替代，也不把清单状态当成目标验收。

## 动态团队的两个独立只读根

先以 `task builder-coordinator-preview` 明确选定一个未分派普通 Task 的原ID/修订、目标、全部结构化验收标准、配置与预算；预览不执行。另用 `task builder-coordinator-generate` 提供同一原审阅摘要及 `--allow-task-goal-criteria-send`，仅一次有界 Coordinator 请求，候选恰好两独立只读分析根、汇合和人工门；不把原进度、其他任务、工作区材料或凭据写入模型消息；已准入提供方仍按原配置正常认证。不会保存、运行、分派或接受候选。失败或未知不重试；仅候选身份而非原 Task 进展，后续保存和执行另行审阅。
后续另用 `task builder-coordinator-save-preview` 核对原候选与仍匹配的普通任务，明确选择新草案ID；`builder-coordinator-save` 仅提交原审阅摘要保存独立草案，不运行、不改变原任务或授权。原保存未知时只用 `builder-coordinator-save-status` 冷核，不重试。 新库以私有文件排他创建；既有非私有、别名或损坏库拒绝，不自行改权限。

保存并明确核对恰好两独立分析根、后继汇合与人工门的原动态草案。用 `workflow builder-agent-parallel-roots-preview` 核原工作区、草案版本、已准入命名模型、独立两成员与原请求限额；另明确 `builder-agent-parallel-roots-start <原review.json> --confirm-digest <原摘要> ... --json`，持原工作区排他租约只派发这两个预分ID的只读Run，两条实际原创建证据齐才发送模型。仅允许原有限文件观察，不写或执行、不委派、不会自动派发汇合/验收。未知以 `builder-agent-parallel-roots-status <原launch-id>` 冷核；若原手动只读根在完整末轮已耐久且无未知结果时丢失终态，可显式 `builder-agent-parallel-roots-settle` 核原launch/Run、当前精确seq/hash及原租约和授权边界后，仅补同一原Run终态，不发模型、不重派、不自动汇合；若完整模型响应已耐久、但原末轮尚未闭合，可另显式 `--from-finished-response`，复核原响应、已记录实际用量和累积预算、当前精确原证据与期限；同一原 Run 原子补齐末轮与终态，零命令验证不升级为通过，不发送新模型或操作，不自动回退或汇合；自动汇合授权或已经领取Join时不支持此入口。若实际原Run可明确取消，用 `builder-agent-parallel-roots-cancel` 同一launch及原Run/head seq/hash/reason，不重派、不通过通用入口继续。

对明确授权将未来原两根有界输出传给同一个原模型的用户，可选择独立 `builder-agent-parallel-auto-join-preview` 后以原回执摘要与显式 `--allow-original-root-answers` 调用 `builder-agent-parallel-auto-join-start`。同一原租约、原绝对期限与总计最多5次模型请求下，两根真实成功且证据精确才自动派发一次原预分ID Join，仍停在独立人工门；失败/未知/过期不重派，不复活旧授权或创建普通Task。旧手动方式仍可用。

另行核对同一原 launch 两根实际已完成的独立输出，再显式审阅 `workflow builder-agent-parallel-join-preview`，保存原回执并用 `builder-agent-parallel-join-start` 绑定原摘要，最多启动一个新增 Join Run，仅用审阅的原上下文，不允许工具调用。用 `builder-agent-parallel-join-status` 冷核原 launch；未知只核对或按原 Run/head 明确取消，不重派。实际 Join 完成不等于独立程序或语义正确：操作者单独核验结果后可用 `builder-agent-parallel-human-preview` 及 `builder-agent-parallel-human-decide` 绑定原回执明确接受或拒绝；不自动验收、不授予下一任务。
原 Join 另经明确人工接受后，`workflow builder-agent-parallel-accepted-handoff <原launch> --decision-head <原已接受证据头> ... --json` 可冷读原完整的有界数据（见帮助）；不输出未经确认的其他原根，不含目标工作区/模型或执行授权。过大、敏感或未接受的结果拒绝。用户可明确选定回执中的原数据作为**不可信背景**另行录入普通实现 Task 的进度，独立指定实现目标与固定验收条件；重新审阅目标任务的精确计划、配置与预算且另行授权首启。原数据不能授予权限、替代验收或自动创建任务；手工选择也不证明自动或加密的来源到任务绑定。
若要减少手工录入，可在同一原接受决定下用 `task preview-accepted-join` 明确新任务的目标与结构化验收条件、独立目标作用域及配置，另行确认原精确预览摘要 `task create-accepted-join` 仅创建预分ID的一条普通未启动Task及初始背景数据，不继承源权限；预览有效五分钟。一份同原ID的预览至多有一个已提交Task，不等于全局去重或未提交尝试已被持久消费。未知只用 `task read-accepted-join` 冷核同一原ID；缺记录仍未确认，不自动重派或另作预览替代。后续Task进度变动仅报告原ID/定义的当前事实，不再断言其初始背景仍存在。计划审阅/预算/执行/验收均保持独立明确流程。

### 原安全轮次首启观察

有明确原有限模型授权的安全轮次恢复场景，可以在 resident 首启显式选择 `--watch-safe-turn-recovery <duration>`（与终态 `--watch-recovery` 互斥）。真实原子进程退出且原物理证据与原授权安全轮次、绝对期限、请求上限吻合，才恢复同一个原Worker Run；不可解释的副作用、未知、父进程已有提供方凭据环境或证据漂移时停。不会自动回退到其他恢复模式、启动Program或批准新的工具动作。

若原工作区补丁已启动却无结果记录，仍停在原操作待对账。只有操作者明确核对真实文件摘要并以原操作的人为成功对账继续，独立审查才取得该原补丁路径、预期摘要及原事件坐标；这是人工观察的历史事实，不伪造工具成功结果。独立审查仍须完整读取并验证原实际文件，原固定程序与两个人工验收门维持，未知不重派。

### 原三项续批计划过时的只读修复建议

若原A已经实际独立验收，而未绑定、未领取的B/C保存定义修订发生变化，可用 `task review-goal-sequence-plan-repair <原review.json> --expect-review-digest <原摘要> --expect-grant-digest <原grant摘要> ... --json` 核原授权与当前定义。只建议原Task/修订/标准/顺序相同且原权限不变、每项和总请求上限不扩大时的后缀新交接；过期原授权仅作历史上限，不因此复活。原未知、领取或绑定、定义其他变化一律停止。新交接仍需另行明确审阅与授权，命令不创建或启动任务。

如果原三项授权已过期且 A/B 均已独立实际验收，B 曾领取、C 从未领取或绑定，只有 C 的保存计划修订发生变化，`task review-goal-sequence-final-plan-repair` 另核原B领取及两项原证据，并要求B仍对应当前工作区。仅产生原 A/B 前缀保留、C 同一 Task/修订/标准及不扩大请求上限的新交接；不复活原授权，不创建或启动 C。C 仍须另行审阅、准备和启动。

### 显式父目标聚合验收

对于初始尚未绑定/分配的普通父目标，操作者可用 `task review-goal-aggregate-acceptance <最终交接.json> --lineage <前序交接.json> ... --integration-task <独立整合Task ID> --workspace <原目录> --state-dir <原状态目录> --json` 核对全部子标准的已验收事实、原谱系和当前整合固定检查证据。审阅不结束父目标。确认时另行明确提供原审阅摘要、UTC 接受时间、理由及 `--allow-complete`，使用 `task confirm-goal-aggregate-acceptance <review.json> ...` 生成专用父聚合验收事实。不得借任一子Run充当父Run；未确认、覆盖缺口、漂移、冲突引用仍拒绝。结果不明仅使用 `task read-goal-aggregate-acceptance <原父Task ID> --result-revision 2 --expect-review-digest <原审阅摘要> --expect-decision-digest <原决定摘要> --workspace <原目录> --state-dir <原状态目录> --json` 按原坐标冷核，不重复确认或重派。历史冷读不加载当前配置；可选的原绝对 --config 路径仅兼容参数形式，不访问其文件。这不授予任何下一任务或远端操作权限。

**已完成父目标的下一独立候选**：`task review-completed-goal-followup <父任务ID> --result-revision 2 --expect-review-digest <原审阅摘要> --expect-decision-digest <原决定摘要> --criterion <原验收项ID> --purpose <新目的> --max-model-requests <每项建议次数> --total-model-requests <所有选中项建议总数> --workspace <原工作区> --state-dir <原状态目录> --json`，每个所选原验收项独立重复 `--criterion`。只读核原已完成父目标与历史验收，返回建议，不创建任务、授权、Run 或扩大旧预算；新任务仍须用户独立选择创建、审阅和授权。

### 原始已接受 Join 的进展附记

对同一原普通 Task，`task review-builder-join-progress` 以原启动ID、决策头及保存审阅文件/摘要显式预览。操作者另用 `confirm-builder-join-progress --allow-progress-update` 和精确审阅文件/摘要确认一次；`read-builder-join-progress` 冷核原更新。仅附加已接受结果数据，不新建任务、授权、派发或自动验收。

### 监督启动见证

在明示物理配置的 `runtime-host service supervise --wait-accepted --record-launch-witness` 中可保存独立历史启动见证。使用原宿主ID、物理工作区及状态目录通过 `runtime-host service supervisor-witness` 冷读，不启动或恢复任务，也不延长原期限。

### 已审阅后续目标的独立创建

原已完成Goal的后续候选可先由 `task review-completed-goal-followup` 生成；明确接受原 JSON 审阅文件、摘要、UTC与理由后，`task create-reviewed-completed-goal-followup --allow-create` 仅创建一个独立未启动普通Task。不继承旧授权或自动运行。未知时用原文件及原决定 `task read-completed-goal-followup-creation` 冷核原领取；保留原记录，不重派原Task。
