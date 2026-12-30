// [INPUT]: 根命令分发和公开参数。
// [OUTPUT]: YiFold 公开命令帮助及退出码。
// [POS]: 交互与脚本共用命令目录。

package cli

import "fmt"

// usage 向错误输出写入 CLI 使用说明与退出码语义。
func (command Command) usage() {
	fmt.Fprint(command.Stderr, `YiFold — an event-sourced agent for coding and personal tasks

快速开始:
  yifold              交互界面（未配置时进入配置向导；已配置时进入单任务运行）
  yifold run <task>   非交互运行一个任务
  yifold acp list --workspace <absolute-path> [--json]
  yifold acp probe --workspace <absolute-path> --agent <id> --confirm <digest> [--json]
  yifold acp prompt --workspace <absolute-path> --agent <id> --confirm <digest> [--session <id>] [--network [--use-key]] [--json]
    prompt 从标准输入读取文本。只读沙箱，默认断网。先用 list 核对启动项。probe 仅协商协议。
  yifold assistant    个人助手。输入 yifold assistant --help 查看问答、续聊和模型准入。

AGENTS.md 规约:
  编码运行冻结可见的 AGENTS.md。先注入用户与根规约，成功访问路径后按目录加载局部规约。项目规则优先。
  子目录规则仅适用于所在目录及后代。
  文件修改从下一次新运行生效；恢复运行沿用开始时的规约。

Usage:
  yifold run <task> [--workspace <path>] [--state-dir <path>] [--config <path>] [--base-url <url>] [--model <name>] [--api-key-env <name>] [--max-turns <n>] [--max-tool-calls <n>] [--max-input-tokens <n>] [--max-output-tokens <n>] [--max-wall-time <duration>] [--max-cost-usd <n>] [--trial-activation] [--new-session] [--json]
  yifold resume <run-id> [--approve <fingerprint> | --deny <fingerprint> | --resolve <op-id>=<verdict> --note <text> --evidence <ref> | --abort-run --reason <text>] [--trial-activation] [--json]
  yifold resume <run-id> --approve <fingerprint> --workspace <absolute> --state-dir <source-state> --config <source-config> --json --learn-candidate-name <name> --learn-target-state-dir <distinct-target-state> --learn-target-config <target-config> --learn-check-id <fixed-check> --learn-max-model-requests <n>
  yifold inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--trial-activation] [--events] [--json] <run-id>
  yifold inspect --skill-stage-publication --workspace <absolute> --state-dir <absolute> --config <absolute-file> --operation-id <op> --started-event-hash <64hex> --json <run>
  yifold runtime-host service run <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>]
  yifold runtime-host service run-goal <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> --goal-handoff <file> --sequence-digest <digest> [--config <path>]
  yifold runtime-host service supervise --workspace <path> --state-dir <path> --task <id:revision:workflow:definition-revision> [--task ...] [--config <path>] [--timeout <duration>] [--check-only] [--wait-accepted] [--record-launch-witness]
  yifold runtime-host service supervisor-witness <host-id> --workspace <absolute> --state-dir <absolute> [--json]
  yifold runtime-host service stop <control-id> --workspace <path> --state-dir <path> [--expect-slot <n>]
  yifold runtime-host recovery status <run-id> --operation <id> (--started-hash <sha256> | --locate-start) --workspace <path> --state-dir <path> [--json]
  yifold runtime-host service wait <host-id> --workspace <path> --state-dir <path> --timeout <duration> [--json]
  yifold runtime-host service status <host-id> --workspace <path> --state-dir <path> [--expect-slot <n> | --readback-slot <n> [--config <original-path>]] [--json]
  yifold runtime-host service start <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <absolute> --state-dir <absolute> --config <absolute> [--watch-recovery <duration> | --watch-safe-turn-recovery <duration>]
  yifold runtime-host service resident-status <host-id> --workspace <absolute-path> --state-dir <absolute-path> [--json]
  yifold runtime-host service goal-watch-start <original-v3-review.json> --expect-review-digest <sha256> --confirm-grant-digest <sha256> --allow-background-goal-watch --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold runtime-host service goal-watch-status <original-v3-review.json> --expect-review-digest <sha256> --confirm-grant-digest <sha256> [--launch-digest <sha256>] --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold runtime-host service goal-watch-stop <original-v3-review.json> --expect-review-digest <sha256> --confirm-grant-digest <sha256> --launch-digest <sha256> --allow-stop-background-goal-watch --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold runtime-host service goal-watch-takeover <original-v3-review.json> --expect-review-digest <sha256> --confirm-grant-digest <sha256> --launch-digest <sha256> --allow-stopped-goal-watch-takeover --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold runtime-host service recover <host-id> --workspace <physical-abs-path> --state-dir <physical-abs-path> --config <original-path> [--through-program] [--json]
  yifold runtime-host attend --workspace <path> --state-dir <path> [--config <path>]
  yifold runtime-host run <task-id> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold inspect --host-observation [--operation-id <id> --started-event-hash <hash>] [scope flags] [--json] <run-id>
  yifold evidence [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <run-id>
  yifold doctor [--workspace <path>] [--state-dir <path>] [--trial-activation]
  yifold memory capture --run <run-id> [--ttl <duration>] [--supersedes <candidate-id>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory review-task <task-id> --task-revision <n> --criterion-id <id> --workspace <path> --state-dir <path> [--check-digest <sha256:...> | --show-digest <sha256:...>] [--json]
  yifold memory recall [--limit <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory explain [--task-digest <sha256>] [--outcome <value>] [--failure-class <value>] [--trusted-verification any|required|not_required] [--created-from <UTC-RFC3339>] [--created-until <UTC-RFC3339>] [--limit <n>] [--precision compact|trace] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  yifold memory revoke --reason evidence_invalid|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  yifold memory consolidate [--min-support <n>] [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory reject --reason insufficient_evidence|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] <derived-id>
  yifold memory candidate create --source-derived <id> --source-consolidation <id> --baseline-fingerprint <sha256> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--eval-set-fingerprint <sha256>] [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold benchmark run --local-config <yaml> [--task <id> ...] [directory overrides] [--prepare-only] [--json]
  yifold benchmark experience-source <task-id> --criterion-id <id> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold benchmark recall-experience <query> --source <source.json> [--source <source2.json> ...] --workspace <path> --state-dir <path> [--config <path>] [--show-statement] [--json]
  yifold benchmark prepare-experience <task-id> --criterion-id <id> --task-revision <n> --cases <manifest.json> --evaluator <local-file> --advice <local-file> --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold benchmark experience-review-sheet --plan <plan.json> --expect-plan-sha256 <sha256:...> [--arm baseline|variant] [--progress <sheet-or-arm.json>] [--json]
  yifold benchmark experience-review-sheet --plan <plan.json> --expect-plan-sha256 <sha256:...> --mask-key <private.json> --expect-mask-key-sha256 <sha256:...> --progress <masked.json>
  yifold benchmark prepare-experience-observations --plan <plan.json> --expect-plan-sha256 <sha256:...> (--review-sheet <filled.json> | --baseline <baseline.json> --variant <variant.json>) [--json]
  yifold benchmark compare-experience --plan <json> --expect-plan-sha256 <sha256:hex> (--observations <json> | --review-sheet <filled.json> | --baseline <json> --variant <json>) --workspace <path> --state-dir <path> [--config <path>] [--case-results] [--decision-errors] [--json]
  yifold benchmark freeze-eval-set --local-config <yaml> --policy-profile-id <id> --suite-max-wall <duration> --comparator-version <label> --out-dir <dir> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--task <id> ...] [--attempts-per-task <n>] [--yifold-root <path>] [--json]
  yifold memory candidate reject --reason insufficient_evidence|evaluation_failed|safety_violation|human_request [--cooldown <duration>] [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  yifold memory candidate invalidate [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  yifold memory candidate expire [--workspace <path>] [--state-dir <path>] [--config <path>] <candidate-id>
  yifold memory candidate inspect [--workspace <path>] [--state-dir <path>] [--config <path>] [--json] <candidate-id>
  yifold memory candidate evaluate --candidate <id> --local-config <yaml> --eval-set <json> --lease <json> --policy <json> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--dry-run] [--yifold-root <path>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory candidate evidence --candidate <id> --eval-set <json> --suite-state-dir <dir> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory candidate promote --candidate <id> --approver <label> --approval-nonce <sha256> --approval-fingerprint <sha256> --suite-state-dir <dir> --max-prompt-tokens <n> --max-summary-bytes <n> --inventory-percent <n> --reserve-percent <n> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory promotion activate --version <id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory promotion rollback --reason insufficient_evidence|evaluation_failed|safety_violation|human_request [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory promotion list [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold memory telemetry [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold benchmark run --local-config <path> [--task <id>] [--attempts <n>] [--manifest <path>] [--config <path>] [--prepare-timeout <duration>] [--prepare-proxy <url>] [--results-dir <path>] [--workspaces-dir <path>] [--state-dir <path>] [--private-dir <path>]
  yifold check-provider [--workspace <path>] [--config <path>] [--state-dir <path>] [--probe-tools] [--json]
  yifold provider list [--json]
  yifold provider presets [--workspace <path>] [--config <path>] [--json]
  yifold provider presets save <name> --base-url <url> --model <name> --api-key-env <name> [--admission optional|required] [--overwrite] [--workspace <path>] [--json]
  yifold provider presets remove <name> [--workspace <path>] [--config <path>] [--json]
  yifold provider presets show <name> [--workspace <path>] [--config <path>] [--json]
  yifold provider use <name> [--workspace <path>] [--config <path>] [--json]
  yifold mcp list [--workspace <path>] [--config <path>] [--json]
  yifold mcp inspect-contained-run <run-id> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> [--json]
  yifold mcp login <server> [--workspace <path>] [--config <path>] [--timeout <duration>] [--json]
  yifold mcp logout <server> [--workspace <path>] [--config <path>] [--json]
  yifold skills list [--workspace <path>] [--shared] [--json]
  yifold skills show <name> [--workspace <path>] [--shared] [--json]
  yifold skills list-configured --workspace <absolute-directory> [--config <absolute-path>] [--json]
  yifold skills show-configured <name> --workspace <absolute-directory> [--config <absolute-path>] [--json]
  yifold skills review-accepted-reuse <name> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --task-id <id> --task-revision <n> --criterion-id <id> [--json]
  yifold skills review-accepted-reference-reuse <name> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --task-id <id> --task-revision <n> --criterion-id <id> [--json]
  yifold skills review-failed-reuse <name> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --task-id <id> --task-revision <n> --criterion-id <id> [--json]
  yifold skills review-failed-reference-reuse <name> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --task-id <id> --task-revision <n> --criterion-id <id> [--json]
  yifold skills review-accepted-transfer <name> --expect-package-digest <sha256> --source-workspace <absolute> --source-state-dir <absolute> --source-workspace-hash <sha256> --source-task-id <id> --source-task-revision <n> --source-criterion-id <id> --target-workspace <absolute> --target-state-dir <absolute> --target-workspace-hash <sha256> --target-task-id <id> --target-task-revision <n> --target-criterion-id <id> [--json]
  yifold skills review-learning-opportunities <run-id> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> [--task-id <id> --task-revision <n> --criterion-id <id>] [--include-documented-practice] [--include-mcp] [--json]
  yifold skills compare-observed-reuse --baseline-run <id> --variant-run <id> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --skill <name> --skill-sha256 <sha256> --skill-source-digest <sha256> [--json]
  yifold skills review-author-draft <run-id> --workspace <absolute-directory> --source-state-dir <absolute-directory> --state-dir <absolute-directory> --config <absolute-file> --expect-workspace-hash <sha256> --command-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <n> [--json]
  yifold skills review-mcp-author-draft <run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute> --expect-workspace-hash <sha256> --mcp-observation-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <n> [--json]
  yifold skills create-reviewed-author-task <run-id> --workspace <absolute-directory> --source-state-dir <absolute-directory> --state-dir <absolute-directory> --config <absolute-file> --expect-workspace-hash <sha256> --command-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <n> --expect-review-digest <sha256> --accepted-at <UTC> --reason <text> [--json]
  yifold skills create-reviewed-author-task --review-file <absolute-file> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute-file> --expect-review-digest <sha256> --accepted-at <UTC> --reason <text> --json
  yifold skills read-reviewed-author-task --review-file <absolute-file> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --expect-review-digest <sha256> --accepted-at <UTC> --reason <text> --json
  yifold skills create-reviewed-mcp-author-task <run-id> --workspace <absolute-directory> --source-state-dir <absolute-directory> --state-dir <absolute-directory> --config <absolute-file> --expect-workspace-hash <sha256> --mcp-observation-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <n> --expect-review-digest <sha256> --accepted-at <UTC> --reason <text> [--json]
  yifold skills read-reviewed-author-task <run-id> --workspace <absolute-directory> --source-state-dir <absolute-directory> --state-dir <absolute-directory> --command-digest <sha256> --expect-review-digest <sha256> --accepted-at <UTC> --reason <text> [--json]
  yifold skills read-reviewed-mcp-author-task <run-id> --workspace <absolute-directory> --source-state-dir <absolute-directory> --state-dir <absolute-directory> --mcp-observation-digest <sha256> --expect-review-digest <sha256> --accepted-at <UTC> --reason <text> [--json]
  yifold skills review-author-plan <run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute> --expect-workspace-hash <sha256> --command-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <original-n> --expect-review-digest <original-sha256> --accepted-at <original-UTC> --reason <original-reason> [--json]
  yifold skills prepare-reviewed-author-plan <run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute> --expect-workspace-hash <sha256> --command-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <original-n> --expect-review-digest <original-sha256> --accepted-at <original-UTC> --reason <original-reason> --expect-plan-review-digest <sha256> [--json]
  yifold skills read-author-plan <run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute> --command-digest <sha256> --expect-review-digest <original-sha256> --accepted-at <original-UTC> --reason <original-reason> --expect-plan-digest <sha256> [--json]
  yifold skills review-mcp-author-plan <run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute> --expect-workspace-hash <sha256> --mcp-observation-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <original-n> --expect-review-digest <original-sha256> --accepted-at <original-UTC> --reason <original-reason> [--json]
  yifold skills prepare-reviewed-mcp-author-plan <run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --config <absolute> --expect-workspace-hash <sha256> --mcp-observation-digest <sha256> --candidate-name <name> --check-id <id> --max-model-requests <original-n> --expect-review-digest <original-sha256> --accepted-at <original-UTC> --reason <original-reason> --expect-plan-review-digest <sha256> [--json]
  yifold skills read-mcp-author-plan <run-id> --workspace <absolute> --source-state-dir <absolute> --state-dir <absolute> --mcp-observation-digest <sha256> --expect-review-digest <original-sha256> --accepted-at <original-UTC> --reason <original-reason> --expect-plan-digest <sha256> [--json]
  yifold skills inspect-source <local-directory> [--compare-content-package | --require-text-resource <path> ...] [--json]
  yifold skills review-source <absolute-directory> [--json]
  yifold skills review-candidate <name> --workspace <absolute-directory> [--json]
  yifold skills review-candidate-source <name> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --package-files 1 --package-bytes <n> --source-task-id <id> --source-task-revision <n> --source-criterion-id <id> [--json]
  yifold skills review-reference-candidate-source <name> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --package-files 2 --package-bytes <n> --source-task-id <id> --source-task-revision <n> --source-criterion-id <id> [--json]
  yifold skills review-accepted-author-history <name> --workspace <absolute> --state-dir <absolute> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --package-files 1 --package-bytes <n> --source-task-id <id> --source-task-revision <n> --source-criterion-id <id> [--json]
  yifold skills install-accepted-candidate <original-source-review.json> --confirm-package-digest <sha256> --workspace <absolute> --state-dir <absolute> --config <absolute> [--json]
  yifold skills install-accepted-reference-candidate <original-reference-source-review.json> --confirm-package-digest <sha256> --workspace <absolute> --state-dir <absolute> --config <absolute> [--json]
  yifold skills install-accepted-transfer <original-author-review.json> --confirm-package-digest <sha256> --source-workspace <absolute> --source-state-dir <absolute> --workspace <distinct-target> --state-dir <target-state> --config <absolute> [--json]
  yifold skills install-accepted-reference-transfer <original-reference-source-review.json> --confirm-package-digest <sha256> --source-workspace <absolute> --source-state-dir <absolute> --workspace <distinct-target> --state-dir <target-state> --config <absolute> [--json]
  yifold skills install <local-directory> [--workspace <path>] [--scope workspace|user] [--json]
  yifold skills install-reviewed <absolute-directory> --expect-package-digest <sha256> --workspace <absolute-directory> [--json]
  yifold skills enable-reviewed <name> --expect-package-digest <sha256> --workspace <absolute-directory> [--json]
  yifold skills disable-reviewed <name> --workspace <absolute-directory> --expect-workspace-hash <sha256> --expect-package-digest <sha256> --package-files <n> --package-bytes <n> [--json]
  yifold skills status-reviewed <name> --workspace <absolute-directory> [--json]
  yifold skills remove|enable|disable <name> [--workspace <path>] [--scope workspace|user] [--json]
  yifold template list [--root <path>] [--json]
  yifold template show <name> [--root <path>] [--json]
  yifold template render <name> [--root <path>] [--param name=value]...
  yifold package inspect <dir> [--json]
  yifold package install <dir> [--root <path>] [--json]
  yifold package list [--root <path>] [--json]
  yifold package enable|disable <name> [--root <path>]
  yifold session list|tree [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold session show <run-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold session context <run-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold session context-turns <run-id> [--before-seq <seq>] [--limit <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold session context-inspect <run-id> [scope flags] [--json]
  yifold session recall <run-id> <query> [--source task|assistant] [--before-seq <seq>] [--limit <n>] [scope flags] [--json]
  yifold session recall <run-id> <query> --chain [--source task|assistant] [--cursor-run <run-id> --before-seq <seq>] [--limit <n>] [scope flags] [--json]
  yifold session compact <run-id> [--preview] [scope flags] [--json]
  yifold session compact <run-id> --preview [--before-seq <seq> | --keep-last <n>] [scope flags] [--json]
  yifold session compact <run-id> --preview --range <first-close-seq:last-close-seq> [scope flags] [--json]
  yifold session compact <run-id> --range <first-close-seq:last-close-seq> --first-hash <hash> --last-hash <hash> [scope flags] [--json]
  yifold session compact <run-id> --through-seq <seq> --event-hash <hash> [scope flags] [--json]
  yifold session pin <run-id> <text> [scope flags] [--json]
  yifold session pins <run-id> [scope flags] [--json]
  yifold session unpin <run-id> <pin-id> [scope flags] [--json]
  yifold session snapshot <run-id> [--at <sequence> --event-hash <hash>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold session fork --from <run-id> <task> [run flags] [--json]
  yifold session continue [--from <run-id>] <task> [run flags] [--json]
    用 yifold run <task> --new-session 明确启动可续跑的会话。
  yifold session side start <source-run> <question> [--at <sequence> --event-hash <hash>] [scope flags] [--json]
  yifold session side ask <side-id> <prior-run> <question> [scope flags] [--json]
  yifold session side resume|show <side-id> <run> [scope flags] [--json]
  yifold session side abort <side-id> <run> <reason> [scope flags] [--json]
  yifold session side history <side-id> [scope flags] [--json]
  yifold session side list [scope flags] [--json]
  yifold session side merge-preview <side-id> <side-run> <target-run> [scope flags] [--json]
  yifold session side merge <side-id> <side-run> <target-run> --source-event-hash <hash> --excerpt <text> [--excerpt <text>] [scope flags] [--json]
  yifold session side merge-status <target-run> <receipt-id> [scope flags] [--json]
  yifold task create <goal> --accept <condition> [--check <id>] [--autonomous --rework-attempts <n>] [scope flags] [--json]
  yifold task preview-accepted-join <goal> --source-workspace <absolute> --source-state-dir <absolute> --source-launch <id> --decision-head <hash> --accept <condition> --check <id> [--criterion-id <id>] --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold task create-accepted-join <review.json> --confirm-digest <sha256> --source-workspace <absolute> --source-state-dir <absolute> --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold task read-accepted-join <review.json> --confirm-digest <sha256> --source-workspace <absolute> --source-state-dir <absolute> --workspace <absolute> --state-dir <absolute> --json
  yifold task review-goal-aggregate-acceptance <final-handoff.json> [--lineage <prior-handoff.json> ...] --integration-task <task-id> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task confirm-goal-aggregate-acceptance <review.json> --expect-review-digest <sha256> --accepted-at <UTC-RFC3339Nano> --reason <reason> --allow-complete --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task read-goal-aggregate-acceptance <parent-task-id> --result-revision 2 --expect-review-digest <sha256> --expect-decision-digest <sha256> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
    Historical aggregate read ignores optional --config; no current configuration is loaded.
    Instead of --autonomous, optionally supply all five source flags exactly once:
    --issue-repository <namespace/repo> --issue-repository-id <repository-id> --issue <number> --issue-id <id> --issue-revision <sha256:...>
    Operator-provided metadata only; no fetch, execution, verification or authorization.
  yifold task list [--limit <n>] [--cursor <cursor>] [scope flags] [--json]
  yifold task get <task-id> [--memory-status] [scope flags] [--json]
  yifold task context <task-id> [scope flags] [--json]
  yifold task plan <task-id> [--expected-revision <n>] [--max-model-requests <n>] [--worker-profile file-edit-only [--approval-wait-seconds <1..86400>] | --projected-base <sha>] [scope flags] [--json]
  yifold task planner-review <task-id> <proposal.json> --task-revision <n> [scope flags] [--json]
    Proposal: {"suggestions":[{"phase":"analysis","goal":"...","checkpoint":"..."}]}
  yifold task build-goal-sequence <goal-task-id> --task-revision <n> [--handoff] (--item <criterion:task:task-revision:definition-revision> ... | --match-plan <task:task-revision:definition-revision> ...) --workspace <path> --state-dir <path> [--config <path>]
  yifold task export-goal-handoff <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>]
  yifold task resume-goal-handoff <handoff.json> [--locate-prepared | --start-arguments | --complete-arguments | --progress | --criteria [--require-covered] | --check-remaining | --refresh-checkpoint] --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold task review-goal-next <handoff.json> --workspace <path> --state-dir <path> [--evaluate-predecessor-memory [--expect-memory-review <sha256:...>] | --show-memory-guidance --expect-memory-review <sha256:...>] [--memory-criterion <id>] [--predecessor-handoff <previous.json>] [--config <path>] [--json]
  yifold task draft-goal-next-batch <accepted-handoff.json> --max-model-requests <n> [--limit <1..8>] --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold task review-completed-goal-followup <source-parent> --result-revision <n> --expect-review-digest <sha256> --expect-decision-digest <sha256> --criterion <id> [--criterion <id> ...] --purpose <text> --max-model-requests <n> --total-model-requests <n> --workspace <path> --state-dir <path> [--config <path>] --json
  yifold task create-reviewed-completed-goal-followup <draft.json> --expect-draft-digest <sha256> --accepted-at <UTC> --reason <text> --allow-create --workspace <absolute> --state-dir <absolute> [--config <absolute-file>] --json
  yifold task read-completed-goal-followup-creation <draft.json> --expect-draft-digest <sha256> --accepted-at <UTC> --reason <text> --workspace <absolute> --state-dir <absolute> [--config <absolute-file>] --json
  yifold task review-goal-continuation <accepted-handoff.json> --next-task <task-id> --task-revision <n> --definition-revision <n> --max-model-requests <n> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task start-reviewed-goal-continuation <review.json> --expect-review-digest <sha256> --accepted-at <UTC RFC3339Nano> --reason <reason> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task read-goal-continuation <review.json> --expect-review-digest <sha256> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task review-deferred-goal-continuation <original-a-handoff.json> --next-task <id> --task-revision <n> --definition-revision <n> --max-model-requests <B> --total-model-requests <A+B> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task grant-deferred-goal-continuation <review.json> --expect-review-digest <sha256> --accepted-at <UTC> --expires-at <UTC exact +15m> --reason <text> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task advance-deferred-goal-continuation <review.json> --expect-review-digest <sha256> --expect-grant-digest <sha256> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task read-deferred-goal-continuation <review.json> --expect-review-digest <sha256> (--expect-grant-digest <sha256> | --accepted-at <UTC> --expires-at <UTC> --reason <text>) --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task wait-deferred-goal-continuation <review.json> --expect-review-digest <sha256> --expect-grant-digest <sha256> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task builder-coordinator-preview <task-id> --expected-revision <n> --preset <name> --workspace <absolute> --state-dir <absolute> --config <absolute> --json [--max-wall-seconds <20..120>] [--max-output-tokens <4000..16384>] [--preserve-reviewed-paths] [--strict-four-node-schema] [--fixed-topology-text]
    Optional wall limit must fit the configured wall and request timeout. Path option permits original reviewed relative-path text only; no new read or execution authority.
    Strict schema selects a reviewed fixed four-node graph contract; validation remains required, with no additional execution authority.
    Fixed topology text is mutually exclusive with strict schema: the model returns only two root-goal strings; the host builds the fixed graph. It grants no save or execution approval and does not retry.
    Optional output limit must fit configured budget, declared provider context/output, generation and cost limits; it does not guarantee a candidate or authorize another request.
  yifold task builder-coordinator-generate <original-review.json> --confirm-digest <sha256> --allow-task-goal-criteria-send --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold task builder-coordinator-status <original-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --json
    Read the original local observation only; no config or model request. A missing record or HTTP header is not a remote outcome or retry permission.
  yifold task builder-coordinator-save-preview <candidate.json> --candidate-digest <sha256> --draft-id <new-id> --workspace <absolute> --state-dir <absolute> --json
  yifold task builder-coordinator-save <save-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --json
  yifold task builder-coordinator-save-status <save-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --json
  yifold task review-builder-join-progress <original-launch-id> --decision-head <64hex> --save-review <absolute-file> --expect-save-review-digest <sha256> --workspace <absolute> --state-dir <absolute> --json [--include-human-review-note]
    Optionally include the original human review note separately from the model answer as historical background, not verified results or authority.
  yifold task confirm-builder-join-progress <progress-review.json> --expect-review-digest <sha256> --allow-progress-update --save-review <absolute-file> --expect-save-review-digest <sha256> --workspace <absolute> --state-dir <absolute> --json
  yifold task read-builder-join-progress <progress-review.json> --expect-review-digest <sha256> --save-review <absolute-file> --expect-save-review-digest <sha256> --workspace <absolute> --state-dir <absolute> --json
  yifold task review-goal-bounded-sequence <original-handoff.json> --total-model-requests <exact-sum> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task grant-goal-bounded-sequence <review.json> --expect-review-digest <sha256> --accepted-at <UTC> --expires-at <UTC exact +15m> --reason <text> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task watch-goal-bounded-sequence <review.json> --expect-review-digest <sha256> --expect-grant-digest <sha256> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task read-goal-bounded-sequence <review.json> --expect-review-digest <sha256> (--expect-grant-digest <sha256> | --accepted-at <UTC> --expires-at <UTC> --reason <text>) --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task review-goal-bounded-sequence-plan-repair <review.json> --expect-review-digest <sha256> (--expect-grant-digest <sha256> | --accepted-at <UTC> --expires-at <UTC> --reason <text>) --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task grant-goal-repaired-tail <original-review.json> --expect-original-review-digest <sha256> --expect-original-grant-digest <sha256> --repair <repair.json> --expect-repair-digest <sha256> --tail-max-model-requests <exact-sum> --accepted-at <UTC-RFC3339Nano> --expires-at <UTC-RFC3339Nano> --reason <explicit-reason> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]
  yifold task watch-goal-repaired-tail <original-review.json> --expect-original-review-digest <sha256> --expect-original-grant-digest <sha256> --repair <repair.json> --expect-repair-digest <sha256> --expect-tail-grant-digest <sha256> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]
  yifold task read-goal-repaired-tail <original-review.json> --expect-original-review-digest <sha256> --expect-original-grant-digest <sha256> --repair <repair.json> --expect-repair-digest <sha256> (--expect-tail-grant-digest <sha256> | --tail-max-model-requests <exact-sum> --accepted-at <UTC-RFC3339Nano> --expires-at <UTC-RFC3339Nano> --reason <explicit-reason>) --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]
  yifold task review-goal-sequence-continuation <original-three-handoff.json> --b-max-model-requests <n> --c-max-model-requests <n> --total-model-requests <A+B+C> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task review-goal-sequence-plan-repair <original-v2-review.json> --expect-review-digest <sha256> --expect-grant-digest <sha256> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task review-goal-sequence-final-plan-repair <original-v2-review.json> --expect-review-digest <sha256> (--expect-grant-digest <sha256> | --accepted-at <UTC> --expires-at <UTC> --reason <text>) --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task grant-goal-sequence-continuation <review.json> --expect-review-digest <sha256> --accepted-at <UTC> --expires-at <UTC exact +15m> --reason <text> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task watch-goal-sequence-continuation <review.json> --expect-review-digest <sha256> --expect-grant-digest <sha256> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task read-goal-sequence-continuation <review.json> --expect-review-digest <sha256> (--expect-grant-digest <sha256> | --accepted-at <UTC> --expires-at <UTC> --reason <text>) --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--json]
  yifold task prepare-goal-next <handoff.json> --task-id <id> --sequence-digest <sha256:...> --plan-digest <sha256:...> --config-fingerprint <sha256:...> --workspace <path> --state-dir <path> [--expect-memory-review <sha256:...>] [--config <path>] [--json]
  yifold task goal-fanout-preview <manifest.json> [--json]
  yifold task goal-dag-preview <goal-id> <manifest.json> --task-revision <n> --workspace <absolute> --state-dir <absolute> [--config <absolute>] [--dependency-progress] --json
  yifold task start-goal-next <task-id> --goal-handoff <file> --sequence-digest <sha256:...> --revision <n> --workflow-id <id> --definition-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold task review-prepared-goal-worker-memory <handoff.json> (--predecessor-handoff <file> | --replanned-from <file>) --memory-criterion <id> --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold task start-goal-next-with-memory <task-id> --goal-handoff <file> --sequence-digest <sha256:...> --revision <n> --workflow-id <id> --definition-revision <n> (--predecessor-handoff <file> | --replanned-from <file>) --memory-criterion <id> --expect-memory-reference <sha256:...> --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold task replan-goal-sequence <handoff.json> [--extend-accepted] (--item <criterion:task:task-revision:definition-revision> ... | --match-plan <task:task-revision:definition-revision> ...) --workspace <path> --state-dir <path> [--config <path>]
  yifold task goal-criteria <goal-task-id> <ordered.json> --task-revision <n> [--require-covered] --workspace <path> --state-dir <path> [--config <path>] [--json]
  yifold task goal-progress <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--config <path>] [--resume-from <previous.json>] [--json]
  yifold task next-preview <goal-task-id> <ordered.json> --task-revision <n> --workspace <path> --state-dir <path> [--resume-from <previous.json>] [--json]
    Ordered file: {"candidates":[{"task_id":"...","criterion_id":"...","plan":{"task_revision":1,"definition_revision":1,"digest":"sha256:..."}}]}
    Read-only. Uses your ordering; does not run any task or declare the goal complete.
  yifold task save-plan <task-id> --task-revision <n> --plan-digest <sha256:...> [--expected-revision <n>] [--max-model-requests <n>] [--worker-profile file-edit-only [--approval-wait-seconds <1..86400>] | --projected-base <sha>] [scope flags] [--json]
  yifold task plan-ready <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> [--projected-status] [scope flags] [--json]
    --projected-status: require a saved projected plan. Success means a local match only;
    no remote identity verification, run view creation or execution. Projected plans are review-only.
  yifold task plan-admission <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> [scope flags] [--json]
  yifold task prepare-reviewed-plan <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> [scope flags] [--json]
  yifold task run-reviewed-plan <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> [scope flags] [--json]
  yifold task review-prepared-skill-option <task-id> --prepared-revision <n> --workflow-id <id> --definition-revision <n> --workspace <absolute-directory> --state-dir <absolute-directory> --expect-workspace-hash <sha256> --source-state-dir <absolute-directory> --source-task-id <id> --source-task-revision <n> --source-criterion-id <id> [--config <absolute-file>] [--json]
  yifold task review-prepared-skill <task-id> --prepared-revision <n> --workflow-id <id> --definition-revision <n> --skill <name> --expect-package-digest <sha256:...> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]
  yifold task start-prepared-with-skill <task-id> --prepared-revision <n> --workflow-id <id> --definition-revision <n> --skill <name> --expect-package-digest <sha256:...> --expect-review-digest <sha256:...> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]
  yifold task review-prepared-reference-skill <task-id> --prepared-revision <n> --workflow-id <id> --definition-revision <n> --skill <name> --expect-package-digest <sha256:...> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]
  yifold task start-prepared-with-reference-skill <task-id> --prepared-revision <n> --workflow-id <id> --definition-revision <n> --skill <name> --expect-package-digest <sha256:...> --expect-review-digest <sha256:...> --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] [--json]
  yifold task delivery-check <task-id> --head <full-sha1> --expect-seq <workflow-sequence> [--projected-base <full-sha1> | --reviewed-reference-skill] [scope flags] [--json]
    Read-only: compare a reviewed task at human acceptance with a clean, local single-parent candidate.
    Requires /usr/bin/git with --no-lazy-fetch, a standard SHA-1 clone and a v2 index.
    Up to 2048 workspace entries, 4 MiB per file, 16 MiB total (24 MiB with --projected-base).
    No untracked/ignored inputs, links or filters. Projected mode checks that excluded files
    are currently absent and their committed entries unchanged from the specified parent.
    Reports current materialization only; does not prove historical HEAD or grant acceptance.
    Optional offline Issue binding: --issue-repository <namespace/repo> --issue <n> --issue-revision <sha256:...>
    --task-revision <n> --plan-digest <sha256:...> [--expect-binding <sha256:...>], without --projected-base.
    With both database IDs, explicitly add --offline --issue-repository-id <id> --issue-id <id> and
    --expect-binding <sha256:...> to compare the complete frozen source locally. Never queries a remote.
  yifold task issue-plan-check <task-id> --offline --workspace <path> --state-dir <path> --task-revision <n>
    --definition-revision <n> --plan-digest <sha256:...> --issue-repository <namespace/repo>
    --issue-repository-id <repository-id> --issue <n> --issue-id <id> --issue-revision <sha256:...> [--config <path>] [--json]
    Compare declarations against an unassigned task and its saved plan. No remote check or execution.
    Exit 0 for offline_source_matches_plan, 4 for stale or blocked.
  yifold task pr-checkout-inspect --expect-repository <namespace/repo> --pr <n> --run <n> --attempt <n> --expect-base <sha1> --expect-head <sha1> --expect-integration <sha1> [--json]
    Offline YiFold receipt format, main branch only. Supply independent full lowercase SHA-1 anchors.
    Stdin: one JSON object (256 KiB max), schema="yifold-pr-checkout-bundle-v2", jobs[4], artifacts[4].
    Job: id, run_id, run_attempt, head_sha, name, status, conclusion, check_run_id, steps.
    Step: number, name, status, conclusion. Artifact: id, name, digest, zip_base64 (16 KiB decoded).
    Untrusted consistency only. Never authenticates checkout, approves or authorizes a merge.
    Combined mode adds --expect-workflow <id> and --reviewed-workflow-sha256 <sha256:...> (both required).
    Supply the approved SHA-256 independently, not from the evidence. Stdin then uses one JSON object
    (2 MiB max), schema="yifold-pr-checkout-source-v1", with checkout (the v2 object above),
    check_runs (saved PRCheckRunObservation JSON, 16 KiB max),
    and workflow_proof (commit_base64, root_tree_base64, github_tree_base64, workflows_tree_base64,
    workflow_blob_base64; raw Git object bodies, padding required, 64 KiB for commit and 256 KiB each for others).
    --require-catalog --expect-repository-id <id>: combined mode with attempt 1 only; schema="yifold-pr-checkout-source-catalog-v1".
    Replace top-level check_runs with catalog (saved check_runs and artifacts, 32 KiB max); keep checkout
    and workflow_proof. The four ZIPs must match catalog IDs, names, lengths and digests.
    Direct alternative schema="yifold-pr-checkout-source-capture-v1": capture (unmodified
    check_runs, artifacts and jobs JSON, 32 KiB max), archives (four id and zip_base64 pairs, 128 KiB
    total JSON and 16 KiB per decoded ZIP), workflow_proof (same as above). No paths, URLs or copied names/digests.
    All inputs are offline; does not authenticate their origin or prove what GitHub selected or executed.
  yifold task pr-snapshot-check <task-id> --expect-repository <namespace/repo> --head <full-sha1> --expect-seq <n> [scope flags] [--json]
    Stdin: one offline Anchor/Pull/Run JSON object (64 KiB max). No remote action or approval.
    Tasks with a frozen Issue source require strict mode. It replaces --expect-repository with all flags below with independently obtained values, not copied from the snapshot:
      --issue-repository <namespace/repo> --issue-repository-id <repository-id> --issue <n> --issue-id <id>
      --issue-revision <sha256:hex> --expect-pull <n> --expect-workflow <id> --expect-run <id>
      --expect-attempt <n> --expect-integration <full-sha1>
    Optional in strict mode: --expect-task-digest <sha256:hex> pins task_digest retained independently
    from Issue-bound delivery-check --json. Not binding_digest or proof of the GitHub link.
  yifold task progress <task-id> --revision <n> [--summary <text>] [--remaining <item> ...] [scope flags] [--json]
  yifold task run <task-id> --revision <n> --assignment <id> --session <id> [--previous-run <run-id>] [scope flags] [--json]
  yifold task automate <task-id> --revision <n> [--rework-attempts <n>] [scope flags] [--json]
  yifold task continue <task-id> [--goal-handoff <file> --sequence-digest <digest> --workspace <path> --state-dir <path>] [scope flags] [--json]
    With a goal handoff, continue only the already-started current task; never start it for the first time.
  yifold task pause|resume|cancel <task-id> --revision <n> [scope flags] [--json]
  yifold task complete <task-id> --revision <n> --run <run-id> [--goal-handoff <file> --sequence-digest <digest> --workspace <path> --state-dir <path>] [scope flags] [--json]
  yifold workflow project-verify <local-create|local-plan|local-save-plan|preview|run|review|status> --stdin  # explicit version 1 typed JSON; no configuration or credential loading
  yifold workflow project-verify-single <preview|run|review|status> --stdin  # explicit version 1 single-check evidence; no configuration or credential loading
    Requires a preprovisioned canonical private state directory layout; see the subcommand usage.
  yifold workflow isolated-rehearse --retain --candidate [--json]
  yifold workflow isolated-candidate-status <launch-id>
  yifold workflow builder-preview <proposal.json> --intent <text> [scope flags] [--json]
  yifold workflow builder-agent-series-preview <series-id> <draft-id> --revision <n> --preset <name> --first-at <RFC3339> --interval <duration> --window <duration> --count <n>
  yifold workflow builder-agent-series-run <series-id> <draft-id> --revision <n> --preset <name> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> --confirm-digest <sha256:...>
  yifold workflow memory-preview <workflow-id> --step <id> [--ttl <duration>] [--workspace <path>] [--state-dir <path>] [--json]
  yifold workflow memory-capture <workflow-id> --step <id> [--ttl <duration>] --confirm-digest <sha256:...> [--workspace <path>] [--state-dir <path>] [--json]
  yifold workflow builder-agent-series-status <series-id> [--workspace <path>] [--state-dir <path>] [--json]
  yifold workflow builder-agent-template dual-review --intent <text> [scope flags] --json
  yifold workflow builder-agent-template case-assignment --roles <file> --intent <text> --workspace <path> --state-dir <path> [--config <path>] --json
    Offline template: two independent reviews, then synthesis and a human gate. Does not save, schedule or run.
  yifold workflow builder-agent-role-inspect <draft-id> --revision <n> --draft-digest <sha256:...> --role <role-a|role-b> --workspace <path> --state-dir <path> [--json]
    Read one frozen case role and static limits; no configuration or runtime access (does not take --config).
  yifold workflow builder-agent-draft-preview --preset <name> --intent <text> [scope flags] [--json]
  yifold workflow builder-agent-draft-generate --preset <name> --intent <text> --confirm-digest <sha256:...> [scope flags] --json
  yifold workflow builder-agent-preview <draft-id> --revision <n> --preset <name> --launch-id <id> [scope flags] [--json]
  yifold workflow builder-agent-root-pair <draft-id> --fixtures <file> --revision <n> --draft-digest <sha256:...> --launch-id <id> [--confirm-digest <sha256:...>] [--workspace <path>] [--state-dir <path>] [--json]
  yifold workflow builder-agent-root-pair <launch-id> --status [--workspace <path>] [--state-dir <path>] [--json]
  yifold workflow builder-agent-root-pair <launch-id> --join-preview --fixtures <file> [--show-output] [--workspace <path>] [--state-dir <path>] [--json]
  yifold workflow builder-agent-parallel-roots-preview <draft-id> --revision <n> --preset <name> --launch-id <id> --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold workflow builder-agent-parallel-roots-start <original-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold workflow builder-agent-parallel-roots-status <launch-id> --workspace <absolute> --state-dir <absolute> --json
  yifold workflow builder-agent-parallel-auto-join-preview <draft-id> --revision <n> --preset <name> --launch-id <id> --workspace <absolute> --state-dir <absolute> --config <absolute> --json [--root-max-turns <1..4> --root-max-tool-calls <1..6> --total-max-model-requests <1..9> [--budget-aware]]
    Optional budget flags are all-or-none; total reserves both root limits plus one Join (>= 2 * root-max-turns + 1). --budget-aware requires the explicit budget and adds a reviewed model cue, not authority. Start takes the original reviewed budget only.
  yifold workflow builder-agent-parallel-auto-join-start <original-review.json> --confirm-digest <sha256> --allow-original-root-answers --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold workflow builder-agent-parallel-roots-settle <launch-id> --run-id <original> --expected-seq <n> --expected-event-hash <hash> --workspace <absolute> --state-dir <absolute> --config <absolute> --json [--from-finished-response]
  yifold workflow builder-agent-parallel-roots-cancel <launch-id> --run-id <original> --expected-seq <n> --expected-event-hash <hash> --reason <text> --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold workflow builder-agent-parallel-join-preview <launch-id> --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold workflow builder-agent-parallel-join-start <launch-id> <original-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold workflow builder-agent-parallel-join-status <launch-id> --workspace <absolute> --state-dir <absolute> --json
  yifold workflow builder-agent-parallel-join-cancel <launch-id> --run-id <original> --expected-seq <n> --expected-event-hash <hash> --reason <text> --workspace <absolute> --state-dir <absolute> --config <absolute> --json
  yifold workflow builder-agent-parallel-human-preview <launch-id> --decision accepted|rejected --note <text> --workspace <absolute> --state-dir <absolute> --json
  yifold workflow builder-agent-parallel-human-decide <launch-id> <original-review.json> --confirm-digest <sha256> --workspace <absolute> --state-dir <absolute> --json
  yifold workflow builder-agent-parallel-accepted-handoff <launch-id> --decision-head <original-accepted-hash> --workspace <absolute> --state-dir <absolute> --json [--include-human-review-note]
  yifold workflow builder-agent-parallel-evidence <launch-id> --expect-head <original-event-hash> --workspace <absolute> --state-dir <absolute> --json
    Optionally include the original human review note separately from the model answer as historical background, not verified results or authority.
  yifold workflow builder-agent-join-target-preview <target-draft-id> <bindings.json> --launch-id <id> --fixtures <file> --revision <n> --draft-digest <sha256:...> --target-node <id> --workspace <path> --state-dir <path> [--json]
    Inspect provenance for one empty normalize_text root. No import, execution or confirmation digest.
  yifold workflow builder-agent-status <launch-id> [--ready-wave] [--workspace <path>] [--state-dir <path>] [--json]
  yifold workflow builder-data-bindings <draft-id> <root-inputs.json> --revision <n> --draft-digest <sha256:...> --workspace <path> --state-dir <path> [--config <path>] --json
    root-inputs uses {"inputs":[{"node_id":"root","text":"..."}]}; outputs bindings only, not a review or run (8 KiB file limit).
  yifold workflow builder-data-preview <draft-id> <bindings.json> --revision <n> --draft-digest <sha256:...> [--max-parallel <1–6>] [scope flags] [--json]
  yifold workflow builder-data-run <draft-id> <bindings.json> --revision <n> --draft-digest <sha256:...> --confirm-digest <sha256:...> [--max-parallel <1–6>] [--record-receipt] [--require-review-ready] [scope flags] [--json]
  yifold workflow builder-data-receipt <sha256:...> [--explain-node <id> | --blocked-by <id> | --review-blockers] [--require-review-ready] [scope flags] [--json]
  yifold workflow builder-agent-cancel-pending <launch-id> --seq <n> --reason <text> [--workspace <path>] [--state-dir <path>] [--json]
  yifold workflow builder-agent-start <draft-id> --revision <n> --preset <name> --launch-id <id> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow builder-save <draft-id> <proposal.json> --intent <text> --expected-revision <n> --confirm-digest <sha256:...> [--from-agent-candidate] [scope flags] [--json]
    --from-agent-candidate reads the unchanged template or model candidate JSON line; confirm its review.digest separately.
  yifold workflow builder-get <draft-id> [--revision <n>] [scope flags] [--json]
  yifold workflow builder-schedule-preview <draft-id> --revision <n> --draft-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> [scope flags] [--json]
  yifold workflow builder-schedule-simulate <draft-id> [same preview flags] --preview-digest <sha256:...> --observe-at <RFC3339> [scope flags] [--json]
  yifold workflow builder-schedule-dry-run <draft-id> [same simulation flags] --fixture <mock-results.json> [scope flags] [--json]
  yifold workflow status <workflow-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold workflow run <task> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold workflow resume <workflow-id> [--seq <n>] [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold workflow accept <workflow-id> [--workspace <path>] [--state-dir <path>] [--config <path>] [--json]
  yifold workflow definitions|history [scope flags] [--json]
  yifold workflow evidence <instance|data-receipt|model-attempt> <id> [--expected-seq <n>] [scope flags] [--json]
  yifold workflow builder-artifact-save <attempt-id> <exact-output-file> [scope flags] [--json]
  yifold workflow builder-artifact-input-preview <draft-id> <bindings.json> --revision <n> --draft-digest <sha256> --target-node <id> (--artifact-digest <sha256> [--source-field <field>] | --from-workflow <id> --from-node <id> --from-attempt <n> --from-ref <sha256>) [scope flags] [--json]
  yifold workflow builder-artifact-input-run <draft-id> <bindings.json> --revision <n> --draft-digest <sha256> --target-node <id> (--artifact-digest <sha256> [--source-field <field>] | --from-workflow <id> --from-node <id> --from-attempt <n> --from-ref <sha256>) --confirm-digest <sha256> [scope flags] [--json]
  yifold workflow artifact-ref <instance|data-receipt|model-attempt> <id> <node-id> [--attempt <n>] [--expected-ref <sha256>] [scope flags] [--json]
  yifold workflow save-definition <draft.json> [--expected-revision <n>] [scope flags] [--json]
  yifold workflow schedule-register <schedule-id> <task-id> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --config-fingerprint <sha256:...> --first-at <RFC3339> --interval <duration> [--miss skip|run_once|fail] [scope flags] [--json]
  yifold workflow schedule-registration <schedule-id> [scope flags] [--json]
  yifold workflow schedule-check <schedule-id> [scope flags] [--json]
  yifold workflow schedule-tail-opt-in-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  yifold workflow schedule-tail-opt-in-confirm <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-tail-opt-in-status <schedule-id> [scope flags] [--json]
  yifold workflow schedule-tail-opt-in-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-authorization-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  yifold workflow schedule-authorize <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-authorization <schedule-id> [scope flags] [--json]
  yifold workflow schedule-continuation-preview <schedule-id> --expires-at <RFC3339> [scope flags] [--json]
  yifold workflow schedule-continuation-confirm <schedule-id> --expires-at <RFC3339> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-continuation-status <schedule-id> [scope flags] [--json]
  yifold workflow schedule-continuation-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-continuation-run <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-await <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-await-with-tail <schedule-id> --confirm-digest <sha256:...> --tail-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-host-preview <manifest.json> [scope flags] [--json]
  yifold workflow schedule-host-run <manifest.json> --plan-digest <sha256:...> [scope flags] [--json]
    Host manifest: {"entries":[{"schedule_id":"id","start_digest":"sha256:...","tail_digest":"sha256:..."}]}
  yifold workflow recurring-preview <series-id> <recipe-task> --task-revision <n> --definition-revision <n> --plan-digest <sha256:...> --first-at <RFC3339> --interval <duration> --window <duration> --count <n> [--sequential] [--max-model-requests-per-slot <n>] [scope flags] [--json]
  yifold workflow recurring-confirm <series-id> <recipe-task> [same preview flags] --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow recurring-cycle-export <series-id> --slot <n> [--slot <n> ...] --workspace <path> --state-dir <path> [--config <path>] [--expect-digest <sha256:...>]
  yifold workflow recurring-next <series-id> --workspace <path> --state-dir <path> [--config <path>] [--for-continue] [--json]
  yifold workflow recurring-status <series-id> [--results] [scope flags] [--json]
  yifold workflow recurring-revoke <series-id> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow recurring-slot-prepare <series-id> --index <n> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow recurring-slot-status <series-id> --index <n> [scope flags] [--json]
  yifold workflow recurring-run <series-id> --confirm-digest <sha256:...> [--first-only] [scope flags] [--json]
    --first-only runs slot 1 of a sequential series and returns; later slots require explicit continuation.
  yifold workflow recurring-continue <series-id> --confirm-digest <sha256:...> --slot <n> [scope flags] [--json]
    Run one future sequential slot after explicit acceptance of every preceding slot.
  yifold workflow schedule-wake-status <schedule-id> [scope flags] [--json]
  yifold workflow schedule-watch <schedule-id> --workspace <path> --state-dir <path> --timeout <duration> [--config <path>] [--json]
  yifold workflow schedule-dispatch-status <schedule-id> [scope flags] [--json]
  yifold workflow schedule-revoke <schedule-id> --confirm-digest <sha256:...> [scope flags] [--json]
  yifold workflow schedule-preview --at <RFC3339> --due <RFC3339> --interval <duration> [--miss skip|run_once|fail] [--paused] [--assume-runtime] [--assume-owner] [--json]
  yifold workflow start <definition-id> --revision <n> [scope flags] [--json]
  yifold workflow pause|continue|cancel <workflow-id> --seq <n> --reason <text> [scope flags] [--json]
  yifold workflow approve|reject <workflow-id> <step-id> --seq <n> --reason <text> [--run <id> --operation <id> --fingerprint <digest>] [scope flags] [--json]
  yifold workflow retry <workflow-id> <step-id> --seq <n> --reason <text> [scope flags] [--json]
  yifold workflow reconcile <workflow-id> <step-id> --seq <n> --reason <text> --run <id> --operation <id> --verdict <value> [--evidence <ref>] [scope flags] [--json]

  yifold provider models [--query <name>] [--provider <id>] [--tool-call] [--reasoning] [--refresh] [--catalog-url <url>] [--catalog-cache <path>] [--limit <n>] [--json]
  yifold provider probe [--workspace <path>] [--config <path>] [--state-dir <path>] [--probe-tools] [--json]
  yifold provider configure --base-url <url> --model <name> --api-key-env <name> [--admission optional|required] [--save-preset <name>] [--overwrite-preset] [--user] [--overwrite] [--catalog-url <url>] [--catalog-cache <path>] [--workspace <path>] [--json]
  yifold provider admit --evidence <sha256> --decision admitted|rejected --reason <text> [--supersedes <sha256>] [--workspace <path>] [--config <path>] [--state-dir <path>]
  yifold provider status [--workspace <path>] [--config <path>] [--state-dir <path>] [--json]
  yifold init [--base-url <url>] [--model <name>] [--api-key-env <name>] [--catalog-url <url>] [--workspace <path>]
  yifold tui [--workspace <path>] [--local] [--admission optional|required] [--catalog-url <url>] [--catalog-cache <path>]

Scope flags:
  --workspace <path> --state-dir <path> --config <path>

Exit status:
  0 completed   2 usage/config   3 policy denied   4 failed
  5 cancelled   6 approval required   7 reconciliation required   8 state corrupt
`)
}
