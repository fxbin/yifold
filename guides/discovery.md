# 公开信号与实验

[← 返回 YiFold 首页](../README.md)

你可以只[查看网页变化](#跟踪一条公开信号)，也可以[用材料设计实验](#从案例和反例到一项可执行的实验)。取材无需模型。涉及个人资料时，先了解[角色与授权](assistant.md#角色与授权)。

## 选取公开材料和授权导出

用 `discover source` 预览一条 `case`、`signal` 或 `counterexample`。可用 `--match` 指定摘录起点。先看输出的文字和出处，再用同一输入追加 `--confirm <摘录摘要>`。确认时重新读取，只有角色、类别、出处和摘录一致才写入 `explorer`。重复确认同一有效条目不会增加记录或延长有效期。

```bash
./yifold assistant discover source --kind case --url 'https://example.org/'
./yifold assistant discover source --kind signal --stdin --source "已授权访谈 12 月" --match "反馈" < export.txt
./yifold assistant discover source --kind signal --stdin --source "已授权访谈 12 月" --match "反馈" --confirm <摘录摘要> < export.txt
```

仅提交可公开访问且不含密钥的 HTTPS 地址。程序直连公开 IPv4 的标准端口，不用代理、登录信息或重定向，不接受查询参数和片段。若网络使用保留网段，请改用获授权的文本导出。单次读取上限 256 KiB，接受 UTF-8 纯文本、Markdown、CSV、JSON 和静态网页。导出按纯文本处理。合并空白后从首次匹配处取最多 512 字节。确认范围只覆盖显示的摘录和出处。网页内容未经事实核查，保存不会触发模型请求。

## 跟踪一条公开信号

```bash
./yifold assistant discover watch --url 'https://example.org/' --every 1h --for 8h --checks 8
./yifold assistant discover source --kind signal --url 'https://example.org/' --confirm <摘录摘要>
```

首次立即读取，随后按间隔重新读取同一地址，仅首次和摘录变化时输出。可选 `--match`，确认时保留同一定位词。输出时间是读取时间，不能证明原文发布时间或内容真实。只比较选中摘录，页面其他部分的变化不会报告。

间隔至少 1 分钟，总时长须长于间隔且不超过 24 小时，次数为 2 至 96 次。任一限制先到、取材失败或关闭前台进程都会停止。未确认的摘录不写入资料，不调用模型，不跟随网页链接。

## 关掉终端后继续跟踪

只需临时观察时使用 `discover watch`。若要跨日跟踪，先用 `discover source --kind signal` 预览并确认一条公开摘录，再用 `mandate track` 明确授予定期读取该地址的权限。已手工记录的信号也可作为对照，前提是出处为同一公开 HTTPS 地址。

```bash
./yifold assistant memory list --agent explorer
./yifold assistant mandate track --title "关注报名时间" --signal <信号编号> --url '<原公开地址>' --match '报名' --every 6h --for 168h --checks 28
./yifold assistant mandate start --id <委托编号> --revision <创建修订>
./yifold assistant mandate inbox
./yifold assistant mandate status --id <委托编号>
```

1. 创建只登记，不联网。跟踪间隔至少 15 分钟，最多 512 次，期限不能超过原信号有效期。网址必须与信号来源一致。原摘录没有定位词时省略 `--match`，否则沿用原词。信号委托不能附带本地日程、提醒写入或工作区任务。
2. `tick`、`watch`、`start` 才会读取地址。每次读取前扣一次额度。未变化显示 `same`。不可用显示 `unavailable`，等待下一周期。检查中断时 `pending` 表示该次结果未知。更正、替换或删除原信号后，再次检查会停止，不再从原地址取材。
3. 发现变化后进入 `review_change` 并停止。前台可看到新摘录。后台只留摘要，委托检查点不复制网址、定位词或网页正文。用下列命令重新取材并核对正文与摘要。若两次摘要不同，说明页面又有变化，请撤销旧委托并按新材料重新登记。

```bash
./yifold assistant discover source --kind signal --url '<原公开地址>' --match '报名'
./yifold assistant discover source --kind signal --url '<原公开地址>' --match '报名' --confirm <本次变化摘要> --mandate <委托编号> --revision <当前修订>
./yifold assistant mandate review --id <委托编号> --revision <当前修订> --intent <意愿编号> --signal <新信号编号> --constraint <约束编号>
./yifold assistant mandate ack --id <委托编号> --revision <当前修订> --confirm <核对过的变化摘要>
```

`review` 离线核对用户显式选定的 explorer 意愿、可选约束和本次确认的新信号（新信号编号见上条确认命令的输出）。只接受待审的当前修订、原绑定来源及与本次变化摘要一致、检查时间之后录入且仍有效的记录。若页面再次出现先前完全相同的内容，带委托编号和修订的 source 确认真正重新取材，并记录本次观察；同次变化重复确认仍复用本次有效记录，不能用旧编号证明当次变化。多次 ack 后只展示上次比较摘要，原绑定摘录不冒充前一次正文。核对区分用户陈述、已匹配的摘录和仍缺的目标相关性证据，不联网、不调用模型、不创建跟进、不写资料、不扣额度。

核对后可显式记录当前事件的选择。先预览，再用输出的确认摘要重复参数。下列截止时间为带时区的 RFC3339 占位值，必须在未来且不超过委托与所选资料的有效期。

```bash
./yifold assistant mandate decide --id <委托编号> --revision <当前修订> --intent <意愿编号> --signal <新信号编号> --constraint <约束编号> --choice follow_up --until <RFC3339截止时间>
./yifold assistant mandate decide --id <委托编号> --revision <当前修订> --intent <意愿编号> --signal <新信号编号> --constraint <约束编号> --choice follow_up --until <RFC3339截止时间> --confirm <决定摘要>
./yifold assistant mandate decision-status --id <委托编号> --revision <当前修订> --intent <意愿编号> --signal <新信号编号> --constraint <约束编号>
```

选择可为 `follow_up`、`defer`、`irrelevant` 或 `mistaken`。更正须用当前决定版本 `--version` 重新预览并确认；撤回用 `--choice withdraw --version <当前决定版本>`（不带截止时间）。决定只绑定当前修订与明确选择的资料，不改变长期偏好，不自动创建实验或授权执行，也不自动 ack。已保存决定的状态可显示有效、到期、撤回或失效；没有选定决定时显示缺失。人工重新取材是单独显式动作，不属于后台检查次数；若读取期间委托变化，确认不会落盘，但不承诺已启动的 HTTP 请求立即终止。

**原生桌面核对。** Studio 的「今日关注」中，只有当前有效的公开信号待审行提供「核对公开信号」。打开后才读取本机候选，意愿、约束和本次新信号的选择不自动填充；未选约束不等于没有限制。若尚无确认过的同源新摘录，可手动查看绑定的公开来源及定位词；点击读取公开摘录仅作一次联网预览，单独点击确认才重新读取并保存匹配摘录，然后手动刷新候选。来源过期、变化或读取失败时不自动重试。CLI 仍可用上面的 source 命令。用户明确选择并核对后，可在界面预览事件选择；核对摘要与版本后再次确认才保存，失败或状态未知时先刷新核对，不自动重试。保存事件选择本身不确认变化、不创建待办、不调用模型、不执行任务。只有当前有效的跟进选择才提供独立的本地待办预览；明确填写文字、截止时间并再次确认才创建。若回执未知，手动冷读原编号，不自动重派。HTTP 或演示端不能读取此个人资料或写入决定。

如果当前决定是有效的 `follow_up`，还可独立明确一条本地待办（内容由用户输入，截止不得晚于决定期限）。先预览，再用同样参数和摘要确认。此步骤不会访问外部服务，也不会执行该待办。

```bash
./yifold assistant mandate follow-up --id <委托编号> --revision <当前修订> --intent <意愿编号> --signal <新信号编号> --constraint <约束编号> --version <决定版本> --text "人工核对报名条件" --due <RFC3339截止时间>
./yifold assistant mandate follow-up --id <委托编号> --revision <当前修订> --intent <意愿编号> --signal <新信号编号> --constraint <约束编号> --version <决定版本> --text "人工核对报名条件" --due <RFC3339截止时间> --confirm <跟进摘要>
./yifold assistant mandate follow-up-status --id <跟进回执编号>
```

本次变化最多创建一条跟进待办；预览不写入。待办存入本机 organizer，回执只存最小摘要和编号。若创建时中断，`pending` 回执仅用于冷读原待办是否存在或已完成，不自动补跑或判定执行完成。删除待办或修改决定不使原事件重新领取，已创建待办也不会因此自动删除。仍可用正常 todo 命令人工收尾。原生今日关注只显示经核对的精简决定状态，可能失效、到期、撤回、存在歧义或不可用，未增加行动授权。

`ack` 只更新比较基准，不更改个人记忆。需要保存材料时另行使用 `discover source --confirm`。确认后原期限和次数不变；过期待审记录可查询但不能再 ack 更新基准。仍有效且有剩余额度时，可按新修订再次 `start`。暂停、撤销和查询仍使用同一组委托命令。正在读取时如遇锁占用，等本次读取结束后重新核对修订。

## 从案例和反例到一项可执行的实验

先核对材料，再授权模型提案与审查。由用户决定是否立项，执行小试后记录结果。所有命令使用同一 `--state-dir`。如果未指定，则都使用默认状态根。

**1. 离线核对材料。** 先录入上文的意愿和约束。若已通过取材命令保存案例、信号和反例，直接运行预览。手工录入时把以下占位文字替换为自己的观察和出处。请在出处中写明观察日期。系统记录的是录入时间，无法自动核实原始内容。

```bash
./yifold assistant memory add --agent explorer --kind case --text "实际交付了什么，谁为它付费" --source "对标账号、原帖和观察日期"
./yifold assistant memory add --agent explorer --kind signal --text "买家反复提到的一个具体问题" --source "讨论链接和观察日期"
./yifold assistant memory add --agent explorer --kind counterexample --text "一个不愿意付费的相反案例" --source "访谈编号和日期"
./yifold assistant discover preview --trial week1
```

默认预览仍每类只选最近一条未过期记录；五类资料不全时只列缺口。若已核对一条变化并明确选择跟进，可指定对应委托、决定版本及五条材料，避免同类新资料替换自己选择的信号、意愿或反例。以下八项参数须同时提供：

```bash
./yifold assistant discover preview --trial week1 --mandate <委托编号> --revision <当前修订> --intent <意愿编号> --constraint <约束编号> --signal <新信号编号> --decision-version <决定版本> --case <案例编号> --counterexample <反例编号> --json
```

两种预览均不加载模型配置，不引入履历、偏好或历史对话。明确选择路径需要当前有效 follow_up 决定（它不授权模型），并给出材料摘要 `digest` 与独立的材料确认摘要 `confirm_digest`。只有这五条已选择资料进入本次输入；其他更新记录不能替代。确认材料不含不应发送给模型的内容后，明确选择路径复制材料**确认**摘要，默认路径仍复制普通材料摘要。

**2. 显式启动两次独立运行。** 此步骤使用已准入的同一模型，可能产生费用。程序为两个角色分别建立无工具会话。第一个角色提出两项有不同假设和实验动作的方案。第二个角色核对原材料和提案，逐项指出反例、证据缺口及 `test` 或 `hold` 建议。每个角色限一轮，输入、输出和已配置的费用上限分别均分，受总时长约束。

```bash
./yifold assistant discover run --trial week1 --allow memory --confirm <材料摘要>
./yifold assistant discover report --id <探索编号> --json
```

如果使用上述八项明确选材参数，运行时仍须完整指定同一组参数，并独立确认模型资料授权：

```bash
./yifold assistant discover run --trial week1 --mandate <委托编号> --revision <当前修订> --intent <意愿编号> --constraint <约束编号> --signal <新信号编号> --decision-version <决定版本> --case <案例编号> --counterexample <反例编号> --allow memory --confirm <材料确认摘要>
```

原生 Studio 的信号核对面板中，明确选择约束并保存有效跟进决定后，可以手动打开「准备精确探索材料」，手动读取案例与反例候选，然后明确选择两条记录与试验名。只读预览显示完整五类资料及记录时间、来源。材料摘要是输入身份，独立核对摘要不是发送授权；本面板没有发送、保存或执行入口。

选择与确认会在每次模型发起前和人工采用前重新核对，任一资料失效、决定撤回或版本变化就停止后续动作。同试验身份不得重复派发；已发出的模型请求不能保证立即终止。历史报告保留当时的输入、摘要与事实，不因后来撤回而篡改；撤回只阻止新的派发和采用。

引用错误、结构不全、材料撤销或过期时，后续动作停止。重复使用同一份材料和试验名不会再次派发。中断后先用 `report` 查看阶段，不能把未确认结果当成失败后可重试。确需另做一次试验时使用新试验名并重新预览。审查只代表第二个模型会话的意见，仍须核实真实需求。

如果当前报告暂不值得继续，可以搁置整个报告。先查看 report 的当前选择修订（首次为 0）和报告摘要，再明确指定原因：

```bash
./yifold assistant discover dismiss --id <探索编号> --revision 0 --reason irrelevant --confirm <当前报告摘要>
./yifold assistant discover report --id <探索编号> --json
./yifold assistant discover reopen --id <探索编号> --revision <搁置后的修订> --confirm <搁置后的报告摘要>
```

搁置原因可为 `irrelevant`（与本次目标无关）、`not_now`（暂缓）、`mistaken`（判断错误）。搁置后的报告仍保留历史，但不再反复出现在待选机会中。重开必须是明确操作且原资料及所选决定仍有效；每次转换更换报告摘要，旧采用确认不能重放。搁置或重开不调用模型、不创建任务、不改变长期偏好。若资料已过期或撤回，仍可以搁置历史报告，但不能重开为可采用方案。

原生 Studio 的「今日关注」可点开「值得探索」中的具体报告，也可通过「按编号查看历史报告」手动输入完整 study_id 找回已搁置报告。历史证据与当前资格分别展示，未完整报告仅显示阶段；历史审查不表示当前允许立项。搁置必须明确选择原因，预览之后再次确认，重开则须当前资料仍匹配。若写入回执未知，只能手动核对原报告；不会自动重试或调用模型。

**3. 选择一项小试。** 仅对 `test` 项明确选择序号 1 或 2。使用报告摘要，不能使用材料摘要。工作区要与状态目录隔离。该动作把选定方案、成功与停止条件、反例和证据缺口写入目标工作区的任务库，返回任务编号和工作流计划预览。一份报告至多立项一次。创建任务不会自动保存或执行工作流，也不会对外联系用户。

原生 Studio 打开当前资料仍匹配的探索报告后，先明确选择并核实当前工作区，再手动选择建议人工小试（test）的方案。预览显示规范工作区、任务目标和成功/停止等验收标准；独立确认才创建普通任务。立项本身不启动任务或保存工作流。暂停或结果未知时，按原报告与原工作区手动冷读回执，不能靠猜测任务编号或再次提交来恢复。历史报告也可显式查询已采用的原任务。

```bash
./yifold assistant discover adopt --id <探索编号> --pick 1 --confirm <报告摘要> --workspace <目标目录>
./yifold assistant brief --goal <任务编号> --workspace <目标目录>
./yifold assistant mandate create --title "跟进实验" --goal <任务编号> --workspace <目标目录> --every 24h --for 168h --checks 7
```

**4. 记录小试结果。** 对照报告中的成功和停止条件，填入真实观察、出处和耗时。以下仅为格式示例。

```bash
./yifold assistant discover outcome --id <探索编号> --workspace <原目录> --decision stop --minutes 45 --text "两次访谈均未获得试用承诺" --source "访谈记录 01、02"
```

核对预览后，用相同输入加 `--confirm <候选摘要>`。选择 `continue` 或 `hold` 将复盘记作信号，`stop` 记作反例。再次复盘同一实验时，确认后替换旧复盘，保留到期时间。使用 `memory forget --agent explorer --id <记忆编号>` 可撤回。

用以下命令冷读已采纳实验和当前复盘，原工作区必须与立项时一致：

```bash
./yifold assistant discover outcome-status --id <探索编号> --workspace <原目录> --json
```

返回实际任务状态、修订及明确标为 `user_reported_unverified` 的原用户陈述，`no_current_report` 指当前无有效复盘（含过期或撤回，不猜历史状态）。不会把旧复盘或自述解释为任务验收，不自动改任务。

原生 Studio 打开已立项报告并选择原工作区，可点击「核对原试验复盘」，看到实际任务状态与当前用户自述。明确填写决定、投入分钟、观察及出处后预览，再单独确认；更正时列出原记录和新候选，并保持原有效期限。记录为未独立核实的用户自述，不能代表实际收益或任务验收。若保存结果未知，手动核对原复盘，不自动重复提交。

原生 Studio 在当前明确工作区的「今日关注」中，也可手动点击「查看本工作区已立项实验」找回原编号。索引只显示经原报告及原任务核对的候选标题、原选择和任务状态，最多 12 项；不自动展开报告或复盘、不检查实际收益，也不执行任务。结果区分完整空列表、部分覆盖及不可用。需要了解实验时，明确选择「查看原报告」，再按原编号和工作区手动核对原试验复盘；原手工编号入口仍保留。其他工作区不混入，已撤回或过期的个人资料不影响历史已立项身份的原样查阅，但不能因此授权新动作。网页和演示端不开放。

在下一轮明确选材时，可把已确认的停止复盘编号作为 `--counterexample` 之一，和新的信号、决定、明确意愿约束及案例一起核对。这是用户主动复用经验，不是未经允许的自动长期学习或收益证明。`discover preview --trial week2` 默认仍按最新有效资料重新选取证据。复盘只记录用户陈述，不验证成交、不变更任务验收状态，也不会自动继续实验或产生费用。

原生 Studio 完成明确选材的离线核对后，还可手点「核对模型发送计划」。它仅检查当前 YiFold 用户级连接元数据、两角色实际有效预算及在档模型准入；不读取密钥、不探测、不调用模型或创建任务。缺配置、缺准入或预算无效时阻断；静态可核对不代表连接可用、发送授权或实际费用，成本上限为 0 表示未配置上限。计划摘要与离线材料身份及 CLI 真正发送的确认不同。改变选材、来源、决定或期限后重新核对。

原生 Studio 的明确五类材料核对与静态模型计划均通过后，还须手动同意将所选资料发送至界面列出的模型供应商，并明确确认一次探索。两阶段分别生成提案、独立审查提案，实际请求每阶段最多一次；当前选材/连接/准入或预算变化、首程无可核验用量等会阻止后续请求。只有两个阶段的原始实际收据均通过才呈现待人工选择结果。确认返回不明、停止或已有旧CLI同编号时，保存原探索编号，手动查看原发送回执/原报告，不自动重发或采用。成本上限/本机发送意图不等于实际外部费用，输入用量核验不是事前精确分词。

实际探索请求在途时，原生 Studio 提供「停止后续请求」。停止只向这个原编号和计划发出本机取消，不证明已发请求未被处理或未收费；待原确认结束或手动冷读原回执后判断状态，不自动重发。资源观察仅展示能从原 Journal 和实际请求证据核验的各阶段 token、有效上限和本机记录请求耗时；任一阶段未知不记为零，两阶段均核实才显示总量。历史费率未冻结，不估算真实费用。
