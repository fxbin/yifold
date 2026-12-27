# 长期委托与提醒

[← 返回 YiFold 首页](../README.md)

先用 [今日清单](assistant.md#今日清单) 录入事项。如果只想看一眼当前进度，运行 `./yifold assistant brief` 即可。需要定期跟踪网页时，请看[公开信号](discovery.md#关掉终端后继续跟踪)。

## 工作接续与长期委托

`brief` 离线查看工作接续。它显示待办、已到期的提醒、今天尚未结束的活动、冲突编号以及一项优先处理建议。默认检查 `organizer` 的三类日程。用 `--allow` 缩小范围。查看已有任务时，传入 `--goal <任务编号> --workspace <原目录>`。只指定任务时，不附带个人日程。任务视图可呈现关联工作流的审批、对账和启动记录，不推断宿主仍在运行。

```bash
./yifold assistant brief
./yifold assistant brief --allow todo,reminder --json
./yifold assistant mandate create --title "跟进访谈承诺" --allow todo,reminder --every 24h --for 168h --checks 7
./yifold assistant mandate list
```

标题说明职责，实际读取范围由类别和指定任务决定。上例授权读取这两类全部本地记录。创建时可同时绑定一个目标任务。首次检查立即到期，创建本身不开始值守。下列命令中的编号和修订来自创建结果、`list` 或 `status`。若绑定任务，`tick`、`watch` 和 `start` 还要传入原 `--workspace`。

```bash
./yifold assistant mandate tick --id <委托编号>
./yifold assistant mandate status --id <委托编号> --json
./yifold assistant mandate watch --id <委托编号> --duration 1h
./yifold assistant mandate pause --id <委托编号> --revision <当前修订>
./yifold assistant mandate resume --id <委托编号> --revision <当前修订>
./yifold assistant mandate revoke --id <委托编号> --revision <当前修订>
```

- `tick` 到期时检查一次。未到期不扣次数，错过多个周期只查当前情况。检查和控制都会推进修订。暂停后可恢复，撤销不可恢复。
- `watch` 只在前台运行，首份观察及结果变化时输出。关闭进程即停止。单次值守最多 24 小时，委托最多有效 90 天、512 次检查。检查间隔从 1 秒到 30 天。只读检查不会调用模型、执行任务或安装定时服务。
- 来源分别标记为 `checked`、`missing`、`unavailable`、`not_requested`。缺失或不可用时返回 `unknown`，仍展示已知事项。只有已核对的范围内没有需处理项才返回 `clear`。过期、撤销、未检查或已错过下次检查时间都不能拿旧结论当现状。
- 委托检查只保存时间、结果、数量与摘要。用 `status --json` 核对历史。委托不会复制被删除的日程正文。需要重新查看当前事项时运行 `brief`。

## 为逾期待办创建一次提醒

委托默认只读。创建时加上 `--remind-todo`，只授权在这条待办逾期且仍未完成时写一条本地提醒。请选择在委托到期前有明确截止时间的待办。该动作仅接受 `--allow todo`，不能与工作区任务或其他类别混用。

```bash
./yifold assistant todo list
./yifold assistant mandate create --title "访谈回访" --allow todo --remind-todo <待办编号> --every 1h --for 24h --checks 24
./yifold assistant mandate tick --id <委托编号>
./yifold assistant reminder list --all
```

`tick`、`watch`、`start` 共用期限和次数。提醒只引用待办编号，不复制待办正文，不向外发送。每份委托最多写一次。撤销委托不会删除已有提醒。删除提醒也不会触发补发。

写入前检查失败时，`blocked` 表示已经扣除本次检查，下一次到期才能再查。写入中断且结果不明时，`status` 显示 `needs_review` 和 `pending`，值守停止。按提醒编号核对 `reminder list --all`，再撤销该委托。核对前不要另建重复委托。

## 关闭终端后继续检查

在 macOS 或 Linux 上，用已核对的修订启动一个独立进程。它只检查这一项委托。首次查询 `host` 显示 `not_started`，启动后显示 `leased`。持锁只表示宿主占用值守位置。请用 `status` 核对实际检查和最新修订。

```bash
./yifold assistant mandate start --id <委托编号> --revision <当前修订>
./yifold assistant mandate host --id <委托编号> --json
./yifold assistant mandate status --id <委托编号> --json
```

关闭终端后继续运行，到期或用完次数即结束。`pause` 或 `revoke` 使旧值守失效。暂停后先 `resume`，再用新修订 `start`。撤销不可恢复。没有收到启动确认时，先查 `host` 和 `status`。若显示 `interrupted` 或 `failed`，核对原因和剩余额度后手动 `start`。进程保留已记录的历史，不补跑错过的周期。重启电脑后不会自启。其他平台可用前台 `watch`。

## 只查看需要处理的委托

运行 `./yifold assistant mandate inbox` 可离线汇总需要核对的事项。加 `--json` 输出结构化清单。该命令和原生 Studio 的「今日关注」共用判断规则。清单只读取委托与宿主回执，不联网、不启动值守、不扣检查次数。

这里会列出未核对的网页变化、失效或暂时不可用的来源、写入结果不明的提醒、后台异常，以及已到期且没有后台持锁的检查。前台 `watch` 不占用后台宿主锁。清单为空只表示没有发现上述情况，无法证明所有来源正常。

## Studio 今日关注

原生 Studio 默认打开「今日关注」。左栏集中显示当前工作区的审批、异常和待选实验。点击会话或工作流查看原始记录。右栏显示今日安排、委托和未覆盖来源。点击「刷新」重新核对。首页不批准操作、不立项、不调用模型。

个人清单读取默认用户状态根。自选 `--state-dir` 的资料仍用 CLI 查询。最多核对最近更新的 12 份报告。材料已撤回、到期或变化时，只提示复查。HTTP 和演示界面不读取个人清单。
