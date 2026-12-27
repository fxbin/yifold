# 经验复用与评测

[← 返回 YiFold 首页](../README.md)

任务验收后的经验可用于审阅后续任务。需要先找回任务进度时，请看[任务交接与恢复](tasks.md)。

## 选择已验收的经验

- 已验收任务用 `yifold task get <任务ID> --memory-status` 查当前修订、已通过标准和本地候选。能区分未捕获、有效、已撤销、已替代、已过期，以及尚无可用验收来源。不需要先查候选 ID；不会创建、恢复或续期候选。普通 `task get` 不读取记忆。
- 需要把某项已通过标准对应的审查 Run 留作本地记忆时，先执行 `yifold memory capture-task <任务ID> --task-revision <已验收修订> --criterion-id <标准ID> --workspace <工作区> --state-dir <状态目录> --json`，核对审查证据、候选 ID 和到期时间。原命令加 `--confirm-digest <预览摘要>` 才会写入。可按同一工作区用 `memory inspect <候选ID>` 查证或 `memory revoke` 撤回。库中仅存该次 Run 的结构化结果；同 Run 的不同标准不会生成多条记忆，标准正文不会进入记忆，也不会自动推荐或注入。
- 冷续审阅目标时，在原有 `task review-goal-next` 加 `--evaluate-predecessor-memory`，可自动找出同一目标清单最近已验收项的有效本地候选，逐条对照下一计划中的标准 ID、原文、必需性与检查标识。不匹配、到期或撤销不产生可用引用；不显示标准正文、不假定检查语义等价。对照成功后，可把给出的 `--expect-memory-review <摘要>` 传给同一审阅命令（保留显式开启选项），或传给 `task prepare-goal-next`，在准备绑定前持锁重核并拒绝变化。省略记忆选项仍可按原流程独立审阅和准备；不会写记忆、改计划、注入模型、执行任务或替代人工验收。 如需实际复用做事标准，用同一审阅命令加 `--show-memory-guidance --expect-memory-review <预览摘要>`，查看精确匹配的原句、必需性和检查标识，作为下一项人工复验清单。失效摘要不会显示正文；不携带历史提示、日志或运行输出，也不能沿用历史合格结论。 另加 `--memory-criterion <标准ID>` 可只检查该项为何匹配或不匹配（例如原句、必需性或检查列表改变）；显式展示复验清单时只揭示该项正文，摘要仍固定整份审阅。

## 准备对照计划

- 想在另一项任务中参考旧验收标准时，先用 `yifold benchmark recall-experience "marker" --source a.json --source b.json --workspace <目录> --state-dir <目录>`。只在这些导出的来源中检索标准原文，不区分大小写；重复来源只返回一次。需要读原话时再加 `--show-statement`。命中项的正文摘要与用该标准准备比较计划时的建议摘要一致；命中不是采纳建议，不会写入记忆或发送给模型。
- `benchmark prepare-experience` 以已验收任务、案例清单、评估器和建议文件生成待冻结的对照计划；不运行案例或模型。可用 `--advice-from-criterion` 替代 `--advice <file>`，冻结所选且已通过验收的标准原文；这只证明输入来源，不证明采纳它会改善结果。比较时可选 `--case-results` 查看每个案例的分类和两臂决定。`--decision-errors` 补充应建议样本数以及两臂各自的错误暂缓数（应建议却选择暂缓），配合默认的错误推荐数区分漏荐与错荐。两类样本分别计数，不推断真实执行效果。 案例清单是 `{"version":1,"cases":[{"id":"c1","input_path":"cases/c1.json","expected_decision":"hold_action"}]}`。把计划标准输出重定向到文件，标准错误给出计划文件的精确 SHA-256。 已有 `experience-source` 导出的来源时，用 `prepare-experience <source.json> --from-source` 代替任务 ID、修订及标准 ID，其余参数不变。工具从同一工作区重新核对全部验收字段；导出文件本身不代表授权。

## 填写与核对观测结果

- `benchmark experience-review-sheet` 按精确计划摘要生成空白评审表。用 `--arm baseline` 与 `--arm variant` 可分别交给评审者；填完再用 `prepare-experience-observations` 整理。表不包含标准答案，也不替代实际执行。
- 如需隐藏分组，用 `experience-review-sheet --mask-key-out <新私有映射.json>` 导出随机编号的表，再另行按编号提供去分组标识的评审材料。映射和其精确 SHA-256 只由操作者保存；用 `--mask-key`、`--expect-mask-key-sha256` 和 `--filled-masked-sheet` 将回填表还原为普通评审表。如需在还原前只核对缺项，把 `--filled-masked-sheet` 换成 `--progress <匿名表.json>`；只列未填的匿名票号和数量，不输出分组或决定。只发送编号表和去标识的材料；材料仍可能透露处理方式，这不是双盲或真实运行证明。
- 虚构练习材料可在本地一次配到全部票号，避免人工贴错。操作者私有 JSON 形如 `{"kind":"caller_declared_deidentified_fiction","version":1,"plan_sha256":"sha256:…","cases":{"case-1":{"baseline":"第一份虚构文本","variant":"第二份虚构文本"}}}`（列全冻结计划中的案例，填入实际已去除分组线索的文本）。在同一 `--mask-key` 和 `--expect-mask-key-sha256` 下传 `--fictional-materials <私有材料.json> --expect-materials-sha256 <sha256:完整文件摘要>`。输出只将随机票号映射到原样文本；操作者先检查文本本身没有答案、姓名或出处，再将这份输出和空编号表给评审者。不要分享输入 JSON、密钥或计划。工具不自动匿名、不联网、不证明独立执行，仍按调用者声明计分。
- `benchmark prepare-experience-observations` 读取分别带 `baseline`、`variant` 的决策文件，其格式为 `{"version":1,"plan_sha256":"sha256:…","arm":"baseline","decisions":{"c1":"hold_action"}}`；两组各案例恰一项。也可直接填写默认双臂表的两组 `decisions`，其余字段原样保留，用 `--review-sheet <filled.json>` 代替两份文件。评审表隐藏参考答案，不隐藏组别；回填内容仍是操作者声明。它输出可直接保存的观测 JSON 和精确摘要，不替操作者作决定。

只想得到经验对照报告时，回填表可直接交给 `compare-experience --review-sheet <filled.json>`；分开的两组声明用 `--baseline <baseline.json> --variant <variant.json>`。沿用同一冻结计划、摘要和本地工作区参数，可省去生成中间观测文件。仍会重核已验收任务来源，不调用模型或写入记忆。需要留档时，原 `--observations` 流程不变。 匿名回填可直接使用 `--filled-masked-sheet <filled.json> --mask-key <私有映射.json> --expect-mask-key-sha256 <sha256:…>`，不落盘还原后的分组表；私有映射仍仅由操作者持有。

## 比较结果

对照命令仅读取本地证据，不启动任务或模型。请显式指定工作区和状态目录。

- **对照一条经验**：`yifold benchmark compare-experience --plan <计划.json> --expect-plan-sha256 <sha256:...> --observations <观测.json> --workspace <目录> --state-dir <目录> --json`。收集观测前独立留存原始计划文件字节的 SHA-256（带 `sha256:` 前缀）。`version: 1` 的计划含 `source`、`evaluator_sha256`、`advice_sha256` 和 1–200 条 `cases`；每个案例填写 `id`、`input_sha256`、`expected_decision`，决定只能是 `hold_action` 或 `recommend_action`。

用 `yifold benchmark experience-source <任务ID> --criterion-id <已通过标准ID> --task-revision <已验收修订> --workspace <目录> --state-dir <目录> --json` 得到可放入计划的 `source`。字段来自同工作区的 `task get --json`：记录 `workspace_hash`、`task_id`、`task_revision`、已通过的 `criterion_id`，以及 completion 的 `run_id`、`seq`、`event_hash`、`acceptance_digest`、`evidence_ref.sha256`（在计划中分别写为 `review_run_id`、`review_sequence`、`review_event_hash`、`acceptance_digest`、`evidence_sha256`）。不接受仅完成工作流但未验收任务的记录。

观测文件含 `version: 1`、同一 `plan_sha256` 和 `records`。每案例恰有 `baseline`、`variant` 两条记录，分别填写 `case_id`、`arm`、`evaluator_sha256`、`input_sha256`、`decision`；只有 `variant` 填 `advice_sha256`，且必须与计划一致。使用精确的小写字段名，摘要和被对照的输入必须匹配，不同案例不能复用同一个输入摘要。报告只统计配对改进、退化和误建议，观测标记为 `caller_declared`，不是模型执行或因果收益的认证，不写入记忆。
