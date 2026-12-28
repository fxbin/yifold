/**
 * [INPUT]: Studio Go 请求和响应合同。
 * [OUTPUT]: 个人关注清单、传输 DTO、旁路会话与选段回执、实例状态、Host 只读观察、目标交接核验及阻塞项复查线索和任务历史分页及显式创建回执。
 * [POS]: WebView 透传 Journal 和实例视图。
 */

export interface AttentionItem {
  id: string;
  title: string;
  detail: string;
  status: string;
  priority?: string;
  review_revision?: number;
  /** 仅已创建的精确本机提醒的显示/导航线索，不授予已阅或执行权限。 */
  reminder_locator?: { mandate_id: string; reminder_id: string };
}

export interface AttentionView {
  at: string;
  agenda: AttentionItem[];
  mandates: AttentionItem[];
  opportunities: AttentionItem[];
  issues: AttentionItem[];
  gaps: string[];
}

/** 仅原生桌面可见的已核对候选摘要，不带路径或其他角色材料。 */
export interface NativeSignalReviewChoice {
  id: string;
  text: string;
  created_at: string;
  expires_at: string;
  truncated?: boolean;
}

export interface NativeSignalReviewChoices {
  id: string;
  revision: number;
  until: string;
  intents: NativeSignalReviewChoice[];
  constraints: NativeSignalReviewChoice[];
  signals: NativeSignalReviewChoice[];
}

export interface NativeSignalReviewRequest {
  id: string;
  revision: number;
  intent_id: string;
  signal_id: string;
  constraint_id?: string;
}

export interface NativeSignalReviewRecord {
  id: string;
  kind: string;
  text: string;
  source?: string;
  category?: string;
  created_at: string;
  expires_at: string;
}

export interface NativeSignalReview {
  id: string;
  revision: number;
  agent_digest: string;
  at: string;
  intent: NativeSignalReviewRecord;
  constraint?: NativeSignalReviewRecord;
  original: NativeSignalReviewRecord;
  signal: NativeSignalReviewRecord;
  change: {
    signal?: string;
    at: string;
    status: string;
    digest: string;
    count: number;
    changed: boolean;
  };
  baseline_digest: string;
  assessment: string;
  evidence: string;
  next_check: string;
  gaps: string[];
}

export type NativeSignalDecisionChoice = "follow_up" | "defer" | "irrelevant" | "mistaken" | "withdraw";

export interface NativeSignalDecisionRequest extends NativeSignalReviewRequest {
  choice: NativeSignalDecisionChoice;
  until?: string;
  expected_version: number;
  confirm?: string;
}

export interface NativeSignalDecisionStatus {
  state: string;
  version: number;
  choice?: NativeSignalDecisionChoice;
  until: string;
}

export interface NativeSignalDecisionPreview extends NativeSignalReviewRequest {
  choice: NativeSignalDecisionChoice;
  until: string;
  version: number;
  digest: string;
  saved: boolean;
}

/** 仅报告当前待审变化已绑定的公开来源；不从前端接收地址。 */
export interface NativeSignalSourceHint {
  id: string;
  revision: number;
  url: string;
  match: string;
  check_started_at: string;
  digest: string;
  until: string;
}

export interface NativeBoundSignalSourceRequest {
  id: string;
  revision: number;
  confirm?: string;
}

export interface NativeBoundSignalSourceExcerpt {
  observed_at: string;
  entry: { kind: string; text: string; source: string };
  digest: string;
  record_id?: string;
}

export interface NativeSignalFollowupRequest extends NativeSignalReviewRequest {
  decision_version: number;
  text: string;
  due: string;
  confirm?: string;
}

export interface NativeSignalFollowupView {
  id: string;
  digest: string;
  decision_version: number;
  due: string;
  text?: string;
  state: string;
  todo_id?: string;
  todo_status?: string;
}

export type DiscoveryChoiceReason = "irrelevant" | "not_now" | "mistaken";

/** 原生报告的窄核对视图：不返回运行会话、选择内部摘要或本地路径。 */
export interface DiscoveryReviewView {
  id: string;
  phase: string;
  choice_revision: number;
  choice_reason?: DiscoveryChoiceReason;
  report_digest?: string;
  input: {
    trial: string;
    evidence: {
      id: string;
      kind: string;
      text: string;
      source?: string;
      recorded_at: string;
    }[] | null;
  };
  options: {
    title: string;
    customer: string;
    claim: string;
    experiment: string;
    success: string;
    stop: string;
    case_id: string;
    signal_id: string;
  }[] | null;
  reviews: {
    title: string;
    verdict: string;
    objection: string;
    gap: string;
    counterexample_id: string;
  }[] | null;
  eligibility: "current" | "stale" | "historical" | "incomplete";
  can_dismiss: boolean;
  can_reopen: boolean;
}

export interface NativeDiscoveryChoiceRequest {
  id: string;
  action: "dismiss" | "reopen";
  reason?: DiscoveryChoiceReason;
  expected_revision: number;
  confirm: string;
}

/** 独立立项确认与原回执查询，仅明确选中的工作区和候选。 */
export interface NativeDiscoveryAdoptionRequest {
  id: string;
  workspace: string;
  pick: 1 | 2;
  expected_revision: number;
  report_digest: string;
}

export interface NativeDiscoveryAdoptionConfirmRequest extends NativeDiscoveryAdoptionRequest {
  confirm: string;
}

export interface NativeDiscoveryAdoptionStatusRequest {
  id: string;
  workspace: string;
}

export interface DiscoveryAdoptionPreview {
  id: string;
  pick: number;
  choice_revision: number;
  report_digest: string;
  workspace: string;
  workspace_hash: string;
  goal: string;
  acceptance: string[];
  confirm_digest: string;
}

export interface DiscoveryAdoptionView {
  id: string;
  workspace: string;
  workspace_hash: string;
  report_digest: string;
  state: "not_applied" | "pending" | "created" | "changed";
  pick: number;
  choice_revision: number;
  task_id?: string;
  task_revision?: number;
  task_state?: string;
  plan_digest?: string;
}

/** 明确当前原工作区，只读查询已采用实验的有界历史。 */
export interface NativeDiscoveryAdoptionHistoryRequest {
  workspace: string;
}

export type DiscoveryAdoptionHistoryGap = "root_limit" | "study_limit" | "invalid_receipt" | "root_changed"
  | "root_unavailable" | "verification_failed" | "results_limit";

export interface DiscoveryAdoptionHistoryEntry {
  study_id: string;
  task_id: string;
  pick: 1 | 2;
  choice_revision: number;
  report_digest: string;
  title: string;
  task_revision: number;
  task_state: TaskState;
}

/** 仅已核采用来源与原任务当前状态；不代表实验成功、验收或后续执行许可。 */
export interface DiscoveryAdoptionHistory {
  workspace: string;
  workspace_hash: string;
  coverage: "complete" | "partial" | "unavailable";
  entries: DiscoveryAdoptionHistoryEntry[];
  gaps: DiscoveryAdoptionHistoryGap[];
}

export type ExperimentOutcomeDecision = "continue" | "hold" | "stop";

export interface NativeDiscoveryOutcomeStatusRequest {
  id: string;
  workspace: string;
}

/** 明确绑定原任务修订与当前复盘身份，空字符串表示用户看到没有当前复盘。 */
export interface NativeDiscoveryOutcomeReviewRequest extends NativeDiscoveryOutcomeStatusRequest {
  report_digest: string;
  task_id: string;
  expected_task_revision: number;
  expected_report_id: string;
  decision: ExperimentOutcomeDecision;
  minutes: number;
  text: string;
  source: string;
}

export interface NativeDiscoveryOutcomeConfirmRequest extends NativeDiscoveryOutcomeReviewRequest {
  confirm: string;
}

export interface ExperimentOutcomeNativeView {
  study_id: string;
  pick: number;
  report_digest: string;
  workspace: string;
  workspace_hash: string;
  task_id: string;
  task_revision: number;
  task_state: string;
  report_state: "no_current_report" | "reported";
  report_authority: "user_reported_unverified";
  report?: {
    id: string;
    kind: string;
    text: string;
    created_at: string;
    expires_at: string;
  };
  saved_record_id?: string;
}

export interface ExperimentOutcomeReviewPreview extends ExperimentOutcomeNativeView {
  expected_report_id: string;
  decision: ExperimentOutcomeDecision;
  minutes: number;
  entry_kind: "signal" | "counterexample";
  entry_text: string;
  confirm_digest: string;
}

/** 已人工核对的 follow_up 决定与三项资料身份；不能授予模型使用权限。 */
export interface NativeDiscoverySelectionChoicesRequest {
  id: string;
  revision: number;
  intent_id: string;
  signal_id: string;
  constraint_id: string;
  decision_version: number;
}

export interface NativeSelectedDiscoveryPreviewRequest extends NativeDiscoverySelectionChoicesRequest {
  trial: string;
  case_id: string;
  counterexample_id: string;
}

export interface DiscoveryEvidenceChoices extends NativeDiscoverySelectionChoicesRequest {
  until: string;
  cases: NativeSignalReviewChoice[];
  counterexamples: NativeSignalReviewChoice[];
}

/** 离线选材视图只包含明确五条证据，不提供模型执行确认摘要。 */
export interface DiscoveryOfflinePreview {
  id: string;
  mandate_id: string;
  revision: number;
  decision_version: number;
  input: {
    trial: string;
    evidence: NonNullable<DiscoveryReviewView["input"]["evidence"]>;
  };
  input_digest: string;
  review_digest: string;
}

/** 两份离线摘要绑定发送计划的核对，不构成发送授权。 */
export interface NativeDiscoverySendPlanRequest extends NativeSelectedDiscoveryPreviewRequest {
  input_digest: string;
  review_digest: string;
}

export interface DiscoverySendPlanStage {
  role_id: string;
  max_turns: number;
  input_token_budget: number;
  output_token_budget: number;
  generation_max_output_tokens?: number;
  effective_output_cap: number;
  max_wall_time: string;
  max_cost_usd: number;
  tools: 0;
}

export interface DiscoverySendPlan {
  id: string;
  mandate_id: string;
  revision: number;
  decision_version: number;
  input_digest: string;
  review_digest: string;
  status: "blocked" | "reviewable";
  reason?: "missing_connector" | "invalid_connector" | "invalid_budget" | "admission_required" | "admission_invalid";
  connector_configured: boolean;
  provider_id?: string;
  model?: string;
  protocol?: string;
  endpoint_origin?: string;
  endpoint_digest?: string;
  credential_status: "not_checked";
  admission_mode?: "optional" | "required";
  admission_state?: "admitted" | "missing" | "rejected" | "invalid";
  stages: DiscoverySendPlanStage[];
  total_input_token_budget?: number;
  total_output_token_budget?: number;
  total_effective_output_cap?: number;
  outer_max_wall_time?: string;
  total_max_cost_usd: number;
  plan_review_digest?: string;
}

/** 明确五类资料发送同意及独立发送计划摘要，不复用旧 CLI 确认。 */
export interface NativeSelectedDiscoveryRunRequest extends NativeDiscoverySendPlanRequest {
  plan_review_digest: string;
  allow_selected_memory: true;
}

/** 只请求停止匹配的本机发送上下文；确认回应不证明远程终止。 */
export interface NativeSelectedDiscoveryStopRequest {
  study_id: string;
  plan_review_digest: string;
}

export interface DiscoveryNativeStopView extends NativeSelectedDiscoveryStopRequest {
  state: "stop_requested" | "not_running";
}

export interface DiscoveryNativeResourceStage {
  role_id: string;
  ordinal: number;
  input_token_cap: number;
  output_token_cap: number;
  usage_status: "verified" | "unknown";
  actual_input_tokens?: number;
  actual_output_tokens?: number;
  actual_total_tokens?: number;
  request_elapsed_ms?: number;
}

/** 仅投影原阶段已核实的观察；没有两程证据就不返回合计，费用未知。 */
export interface DiscoveryNativeResources {
  stages: DiscoveryNativeResourceStage[];
  verified_stage_count: number;
  total_input_tokens?: number;
  total_output_tokens?: number;
  total_tokens?: number;
  cost_status: "unknown";
}

/** 只投影原生发送凭据和原领取状态；手动冷读报告是独立入口。 */
export interface DiscoveryNativeRunView {
  study_id: string;
  input_digest: string;
  review_digest?: string;
  plan_review_digest?: string;
  state: "not_started" | "unconfirmed" | "awaiting_choice" | "stopped" | "historical" | "foreign_receipt";
  phase?: string;
  report_digest?: string;
  resources?: DiscoveryNativeResources;
}

/** 明确创建一次本机用户级模型配置。仅记录环境变量名，不读取凭据或探测模型。 */
export interface NativeAssistantUserSetupRequest {
  base_url: string;
  model: string;
  protocol: "openai-chat-completions" | "openai-responses" | "anthropic-messages" | "gemini-generate-content";
  api_key_env: string;
  max_input_tokens: number;
  max_output_tokens: number;
  max_wall_seconds: number;
  max_cost_usd: number;
  input_usd_per_million: number;
  output_usd_per_million: number;
}

export interface NativeAssistantUserSetupConfirmRequest extends NativeAssistantUserSetupRequest {
  config_digest: string;
  review_digest: string;
  reviewed_at: string;
  valid_until: string;
  allow_local_setup: true;
}

export interface NativeAssistantUserSetupStatusRequest {
  config_digest: string;
}

export type AssistantUserSetupPreview =
  | { status: "blocked"; reason: "existing" | "invalid" | "unsupported" }
  | { status: "reviewable"; config_digest: string; review_digest: string; reviewed_at: string; valid_until: string; endpoint_origin: string };

/** 仅本机配置创建回执，不是凭据可用或模型准入。 */
export interface AssistantUserSetupReceipt {
  status: "created" | "unconfirmed";
  config_digest: string;
}

/** 按原摘要手动核对当前观察，不推定创建者或准入状态。 */
export interface AssistantUserSetupStatus {
  status: "matching" | "other" | "absent" | "unconfirmed";
  config_digest: string;
}

/** 用户级合成探测的独立预览；不读取个人材料或隐式准入。 */
export interface AssistantProbePlan {
  probe_id: string;
  status: "blocked" | "reviewable";
  reason?: "missing_connector" | "invalid_connector" | "invalid_budget" | "pricing_unavailable" | "insufficient_budget";
  preview_digest?: string;
  provider_id?: string;
  model?: string;
  protocol?: string;
  endpoint_origin?: string;
  endpoint_identity?: string;
  credential_status: "not_checked";
  max_requests: 0 | 2;
  per_request_max_output_tokens: number;
  total_max_output_tokens: number;
  per_request_max_input_tokens: number;
  total_max_input_tokens: number;
  max_wall_seconds: number;
  total_max_cost_usd: number;
}

export interface NativeAssistantProbeConfirmRequest {
  probe_id: string;
  preview_digest: string;
}

export interface AssistantProbeLeg {
  request: number;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  usage_known: boolean;
}

export interface AssistantProbeObservation {
  result: "pass" | "fail" | "inconclusive";
  request_count: number;
  legs: AssistantProbeLeg[];
  evidence_fingerprint?: string;
}

export interface AssistantProbeReceipt {
  probe_id: string;
  preview_digest: string;
  state: "not_started" | "unconfirmed" | "completed" | "failed";
  /** 持久领取次数，不代表已发送或已计费。 */
  reserved_legs: number;
  observation?: AssistantProbeObservation;
}

/** 对明确原探测的独立人工准入核对；不代表探测或任务执行授权。 */
export interface AssistantAdmissionPreview {
  probe_id: string;
  probe_preview_digest?: string;
  evidence_fingerprint?: string;
  status: "blocked" | "reviewable" | "already_admitted";
  reason?: "missing_connector" | "invalid_connector" | "probe_not_completed" | "probe_changed" | "admission_invalid" | "admission_consumed";
  provider_id?: string;
  model?: string;
  protocol?: string;
  endpoint_origin?: string;
  endpoint_identity?: string;
  admission_mode?: "optional" | "required";
  current_decision?: "none" | "admitted" | "rejected";
  supersedes?: string;
  review_digest?: string;
}

export interface NativeAssistantAdmissionConfirmRequest {
  probe_id: string;
  review_digest: string;
}

/** 指定原探测的决定冷读，不依赖当前连接配置。 */
export interface AssistantAdmissionView {
  probe_id: string;
  review_digest?: string;
  state: "not_applied" | "admitted" | "superseded" | "unconfirmed";
  decision_fingerprint?: string;
  head_fingerprint?: string;
  head_decision?: "none" | "admitted" | "rejected";
}

export type NativePublicSourceKind = "case" | "signal" | "counterexample";

export interface NativePublicSourceRequest {
  url: string;
  match: string;
  kind: NativePublicSourceKind;
  allow_public_read: true;
}
export interface NativePublicSourceConfirmRequest extends NativePublicSourceRequest {
  base_digest: string;
  source_digest: string;
  review_digest: string;
}
export interface NativePublicSourcePreview {
  url: string;
  match: string;
  kind: NativePublicSourceKind;
  base_digest: string;
  source_digest: string;
  observed_at: string;
  excerpt: string;
  status: "reviewable" | "existing";
  review_digest?: string;
  record_id?: string;
  expires_at?: string;
}
export interface NativePublicSourceReceipt {
  record_id: string;
  kind: NativePublicSourceKind;
  url: string;
  base_digest: string;
  new_digest: string;
  source_digest: string;
  review_digest: string;
  observed_at: string;
  expires_at: string;
  state: "applied";
}
export interface NativeSignalTrackRequest {
  base_digest: string;
  record_id: string;
  title: string;
  match: string;
  every_minutes: number;
  duration_hours: number;
  checks: number;
}
export interface NativeSignalTrackConfirmRequest extends NativeSignalTrackRequest {
  mandate_id: string;
  created_at: string;
  until: string;
  valid_until: string;
  review_digest: string;
}
export interface NativeSignalTrackPreview {
  status: "existing" | "reviewable";
  base_digest: string;
  record_id?: string;
  title?: string;
  url?: string;
  match?: string;
  every_minutes?: number;
  duration_hours?: number;
  checks?: number;
  mandate_id?: string;
  created_at?: string;
  until?: string;
  valid_until?: string;
  review_digest?: string;
  existing?: NativeSignalTrackView;
}
export interface NativePersonalChatRequest {
  role: "organizer" | "explorer";
  question: string;
}
export interface NativePersonalChatConfirmRequest extends NativePersonalChatRequest {
  chat_id: string;
  run_id: string;
  created_at: string;
  valid_until: string;
  review_digest: string;
  allow_model_send: true;
}
export interface NativePersonalChatStopRequest {
  chat_id: string;
  review_digest: string;
}
export interface NativePersonalChatPreview extends NativePersonalChatRequest {
  chat_id?: string;
  run_id?: string;
  status: "reviewable" | "blocked";
  reason?: string;
  provider_id?: string;
  model?: string;
  protocol?: string;
  endpoint_origin?: string;
  endpoint_digest?: string;
  admission_mode?: string;
  admission_state?: string;
  credential_status: "not_checked";
  max_requests?: number;
  max_input_tokens?: number;
  max_prompt_tokens?: number;
  max_output_tokens?: number;
  max_wall_seconds?: number;
  max_cost_usd: number;
  created_at?: string;
  valid_until?: string;
  review_digest?: string;
}
export interface NativePersonalChatView {
  chat_id: string;
  status: "not_found" | "unconfirmed" | "completed" | "running" | "stopping";
  role?: NativePersonalChatRequest["role"];
  review_digest?: string;
  run_id?: string;
  question?: string;
  answer?: string;
  provider_id?: string;
  model?: string;
  protocol?: string;
  verification?: "synthetic" | "physical";
  memory_id?: string;
  memory_digest?: string;
  usage?: {
    prompt_tokens: number;
    completion_tokens: number;
    total_tokens: number;
  };
}

export interface NativePersonalChatWithMemoryRequest extends NativePersonalChatRequest {
  memory_id: string;
  base_digest: string;
}
export interface NativePersonalChatWithMemoryConfirmRequest extends NativePersonalChatWithMemoryRequest {
  chat_id: string;
  run_id: string;
  created_at: string;
  valid_until: string;
  review_digest: string;
  memory_digest: string;
  allow_model_send: true;
  allow_memory_send: true;
}
export interface NativePersonalChatSelectedMemory {
  id: string;
  kind: "preference" | "intent" | "constraint";
  text: string;
  source: string;
  created_at: string;
  expires_at: string;
}
export interface NativePersonalChatWithMemoryPreview extends NativePersonalChatPreview {
  memory_id: string;
  base_digest: string;
  memory_digest?: string;
  memory?: NativePersonalChatSelectedMemory;
  memory_text?: string;
}

export interface NativePersonalChatMemoryRequest {
  chat_id: string;
  run_id: string;
  role: "organizer" | "explorer";
  history_digest: string;
}
export interface NativePersonalChatMemoryCandidate {
  kind: "preference" | "intent" | "constraint";
  text: string;
  source: string;
  ttl_hours: 720;
}
export interface NativePersonalChatMemoryPreview extends NativePersonalChatMemoryRequest {
  status: "reviewable" | "blocked";
  reason?: "history_invalid" | "not_statement" | "role_drift" | "already_reviewed" | "state_unavailable" | "limit";
  base_digest?: string;
  record_id?: string;
  review_digest?: string;
  reviewed_at?: string;
  valid_until?: string;
  candidate?: NativePersonalChatMemoryCandidate;
}
export interface NativePersonalChatMemoryConfirmRequest extends NativePersonalChatMemoryRequest {
  base_digest: string;
  record_id: string;
  review_digest: string;
  reviewed_at: string;
  valid_until: string;
  allow_memory_save: true;
}
export interface NativePersonalChatMemoryReceipt extends NativePersonalChatMemoryRequest {
  base_digest: string;
  record_id: string;
  review_digest: string;
  state: "applied" | "unconfirmed";
  new_digest?: string;
  created_at?: string;
  expires_at?: string;
}

/** 会话目录只证明原始领取元数据，不能据此判断任何一轮已完成。 */
export interface NativePersonalChatHistoryItem {
  chat_id: string;
  role: "organizer" | "explorer";
  first_run_id: string;
  created_at: string;
  status: "claimed";
}
export interface NativePersonalChatHistory {
  coverage: "complete" | "partial" | "unavailable";
  items: NativePersonalChatHistoryItem[];
  gaps: string[];
}

export interface NativePersonalChatConversationView {
  chat_id: string;
  status: "verified" | "not_found" | "unconfirmed" | "blocked";
  role?: NativePersonalChatRequest["role"];
  tail_run_id?: string;
  history_digest?: string;
  reason?: string;
  turns: NativePersonalChatTurnView[];
}
export interface NativePersonalChatContinuationRequest {
  chat_id: string;
  tail_run_id: string;
  question: string;
}
export interface NativePersonalChatContinuationConfirmRequest extends NativePersonalChatContinuationRequest {
  run_id: string;
  history_digest: string;
  review_digest: string;
  created_at: string;
  valid_until: string;
  allow_model_send: true;
  allow_history_send: true;
}
export interface NativePersonalChatContinuationPreview extends NativePersonalChatPreview {
  tail_run_id?: string;
  history_digest?: string;
  history_text?: string;
  history_turns?: number;
}
export interface NativePersonalChatTurnReadRequest {
  chat_id: string;
  run_id: string;
}
export interface NativePersonalChatTurnStopRequest extends NativePersonalChatTurnReadRequest {
  review_digest: string;
}
export interface NativePersonalChatTurnView extends NativePersonalChatView {
  previous_run_id?: string;
  history_digest?: string;
}

export interface NativeCalendarItem {
  id: string;
  text?: string;
  /** 不含取消时间的原记录身份摘要。旧原生绑定可能未返回。 */
  identity_digest?: string;
  created_at: string;
  start_at: string;
  end_at: string;
  cancelled_at?: string;
  state: "open" | "cancelled";
  displayable: boolean;
  can_cancel: boolean;
  conflicts: string[];
}
export interface NativeCalendarList {
  base_digest: string;
  status: "checked" | "missing";
  items: NativeCalendarItem[];
}
export interface NativeCalendarStatusView {
  record_id: string;
  status: "found" | "not_found" | "unconfirmed";
  base_digest?: string;
  record?: NativeCalendarItem;
}
export interface NativeCalendarAddRequest {
  base_digest: string;
  text: string;
  start_at: string;
  end_at: string;
}
export interface NativeCalendarAddPreview {
  base_digest: string;
  status: "reviewable" | "existing";
  record_id: string;
  created_at?: string;
  valid_until?: string;
  review_digest?: string;
  candidate?: NativeCalendarItem;
  existing?: NativeCalendarItem;
}
export interface NativeCalendarAddConfirmRequest extends NativeCalendarAddRequest {
  record_id: string;
  created_at: string;
  valid_until: string;
  review_digest: string;
  allow_local_calendar: true;
}
export interface NativeCalendarCancelRequest {
  base_digest: string;
  record_id: string;
}
export interface NativeCalendarCancelPreview extends NativeCalendarCancelRequest {
  status: "reviewable" | "existing";
  record: NativeCalendarItem;
  reviewed_at?: string;
  valid_until?: string;
  review_digest?: string;
}
export interface NativeCalendarCancelConfirmRequest extends NativeCalendarCancelRequest {
  reviewed_at: string;
  valid_until: string;
  review_digest: string;
  allow_local_calendar: true;
}
export interface NativeCalendarChangeReceipt {
  action: "add" | "cancel";
  record_id: string;
  base_digest: string;
  review_digest: string;
  status: "applied" | "unconfirmed";
  new_digest?: string;
  record?: NativeCalendarItem;
}

/** 只改明确原开放日程的时间；原内容由本机读取，不由调用者覆盖。 */
export interface NativeCalendarRescheduleRequest {
  base_digest: string;
  record_id: string;
  identity_digest: string;
  start_at: string;
  end_at: string;
}

export interface NativeCalendarReschedulePreview {
  base_digest: string;
  record_id: string;
  replacement_id: string;
  status: "reviewable";
  reviewed_at: string;
  valid_until: string;
  review_digest: string;
  record: NativeCalendarItem;
  candidate: NativeCalendarItem;
}

export interface NativeCalendarRescheduleConfirmRequest extends NativeCalendarRescheduleRequest {
  replacement_id: string;
  reviewed_at: string;
  valid_until: string;
  review_digest: string;
  allow_local_calendar: true;
}

export type NativeCalendarRescheduleReceipt = {
  action: "reschedule";
  record_id: string;
  replacement_id: string;
  base_digest: string;
  review_digest: string;
} & (
  | { status: "unconfirmed" }
  | { status: "applied"; new_digest: string; record: NativeCalendarItem; replacement: NativeCalendarItem }
);

export interface NativeCalendarRescheduleStatusRequest {
  record_id: string;
  replacement_id: string;
}

/** 两个原编号在同一当前快照中的观察，不推定改期归属或历史结果。 */
export type NativeCalendarRescheduleStatusView = NativeCalendarRescheduleStatusRequest & (
  | { status: "unconfirmed" }
  | { status: "checked"; base_digest: string; record?: NativeCalendarItem; replacement?: NativeCalendarItem }
);

export interface NativeTodoItem {
  id: string;
  text?: string;
  /** 不含完成时间的原记录身份摘要。旧原生绑定可能未返回。 */
  identity_digest?: string;
  created_at: string;
  due_at?: string;
  closed_at?: string;
  state: "open" | "closed";
  displayable: boolean;
  can_complete: boolean;
}
export interface NativeTodoList {
  base_digest: string;
  status: "missing" | "checked";
  items: NativeTodoItem[];
}
export interface NativeTodoAddRequest {
  base_digest: string;
  text: string;
  due_at?: string;
}
export interface NativeTodoAddConfirmRequest extends NativeTodoAddRequest {
  record_id: string;
  created_at: string;
  valid_until: string;
  review_digest: string;
}
export interface NativeTodoAddPreview {
  base_digest: string;
  status: "reviewable" | "existing";
  record_id: string;
  created_at?: string;
  valid_until?: string;
  review_digest?: string;
  candidate?: NativeTodoItem;
  existing?: NativeTodoItem;
}
export interface NativeTodoCompleteRequest {
  base_digest: string;
  record_id: string;
}
export interface NativeTodoCompleteConfirmRequest extends NativeTodoCompleteRequest {
  reviewed_at: string;
  valid_until: string;
  review_digest: string;
}
export interface NativeTodoCompletePreview {
  base_digest: string;
  status: "reviewable" | "existing";
  record: NativeTodoItem;
  reviewed_at?: string;
  valid_until?: string;
  review_digest?: string;
}
export interface NativeTodoChangeReceipt {
  action: "add" | "complete";
  record_id: string;
  base_digest: string;
  review_digest: string;
  status: "applied" | "unconfirmed";
  new_digest?: string;
  record?: NativeTodoItem;
}
export interface NativeTodoStatusView {
  record_id: string;
  status: "found" | "not_found" | "unconfirmed";
  base_digest?: string;
  record?: NativeTodoItem;
}

export interface NativeTodoReminderRequest {
  base_digest: string;
  record_id: string;
  duration_hours: number;
}
export interface NativeTodoReminderConfirmRequest extends NativeTodoReminderRequest {
  mandate_id: string;
  reminder_id: string;
  record_digest: string;
  review_digest: string;
  created_at: string;
  due_at: string;
  until: string;
  valid_until: string;
  allow_local_reminder: true;
}
export interface NativeTodoReminderPreview extends NativeTodoReminderRequest {
  status: "reviewable" | "existing";
  mandate_id?: string;
  reminder_id?: string;
  record_digest?: string;
  review_digest?: string;
  created_at?: string;
  due_at?: string;
  until?: string;
  valid_until?: string;
  record?: NativeTodoItem;
  existing?: NativeTodoReminderView;
}
export interface NativeTodoReminderCheckRequest {
  mandate_id: string;
  revision: number;
  allow_local_reminder: true;
}
export interface NativeTodoReminderControlRequest {
  mandate_id: string;
  revision: number;
  action: "pause" | "resume" | "revoke";
}
/** 已精确核对本次原控制尚未进入写入，锁等待耗尽；仅控制方法可返回。 */
export interface NativeTodoReminderControlBusy {
  mandate_id: string;
  revision: number;
  control_action: NativeTodoReminderControlRequest["action"];
  status: "control_busy";
}

export type NativeTodoReminderControlResult = NativeTodoReminderView | NativeTodoReminderControlBusy;

export interface NativeTodoReminderView {
  mandate_id: string;
  status: "checked" | "unconfirmed" | "not_found";
  record_id?: string;
  reminder_id?: string;
  revision?: number;
  created_at?: string;
  due_at?: string;
  until?: string;
  updated_at?: string;
  reminder_created_at?: string;
  state?: "armed" | "paused" | "revoked" | "pending" | "created" | "invalidated";
  phase?: "waiting" | "due" | "expired" | "clock_regressed" | "paused" | "revoked" | "pending" | "created" | "invalidated";
  reminder_observation?: "found" | "not_found" | "unconfirmed";
}

export interface NativeTodoReminderAckRequest {
  mandate_id: string;
  reminder_id: string;
}
export interface NativeTodoReminderAckView extends NativeTodoReminderAckRequest {
  status: "open" | "closed" | "not_found" | "not_created" | "unconfirmed";
  base_digest?: string;
  todo_id?: string;
  created_at?: string;
  closed_at?: string;
}
export interface NativeTodoReminderAckPreviewRequest extends NativeTodoReminderAckRequest {
  base_digest: string;
}
export interface NativeTodoReminderAckPreview extends NativeTodoReminderAckPreviewRequest {
  status: "reviewable" | "existing";
  view: NativeTodoReminderAckView;
  reviewed_at?: string;
  valid_until?: string;
  review_digest?: string;
}
export interface NativeTodoReminderAckConfirmRequest extends NativeTodoReminderAckPreviewRequest {
  reviewed_at: string;
  valid_until: string;
  review_digest: string;
  allow_local_acknowledge: true;
}
export interface NativeTodoReminderAckReceipt extends NativeTodoReminderAckPreviewRequest {
  review_digest: string;
  status: "applied" | "unconfirmed";
  new_digest?: string;
  closed_at?: string;
}

export interface NativeTodoReminderHistoryItem {
  mandate_id: string;
  record_id: string;
  reminder_id: string;
  created_at: string;
  due_at: string;
  until: string;
  status: "recorded";
}
export interface NativeTodoReminderWaitHistoryItem {
  wait_id: string;
  revision: number;
  started_at: string;
  until: string;
  status: "claimed";
}
export interface NativeTodoReminderHistory {
  coverage: "complete" | "partial" | "unavailable";
  items: NativeTodoReminderHistoryItem[];
  gaps: string[];
}
export interface NativeTodoReminderWaitHistory {
  mandate_id: string;
  coverage: "complete" | "partial" | "unavailable";
  items: NativeTodoReminderWaitHistoryItem[];
  gaps: string[];
}

export interface NativeTodoReminderWaitRequest {
  mandate_id: string;
  revision: number;
  duration_minutes: number;
}
export interface NativeTodoReminderWaitPreview extends NativeTodoReminderWaitRequest {
  status: "reviewable";
  wait_id: string;
  record_id: string;
  reminder_id: string;
  review_digest: string;
  due_at: string;
  mandate_until: string;
  created_at: string;
  until: string;
  valid_until: string;
}
export interface NativeTodoReminderWaitStartRequest extends NativeTodoReminderWaitRequest {
  wait_id: string;
  created_at: string;
  until: string;
  valid_until: string;
  review_digest: string;
  allow_local_reminder: true;
}
export interface NativeTodoReminderWaitStopRequest {
  wait_id: string;
  review_digest: string;
}
export interface NativeTodoReminderWaitView {
  wait_id: string;
  status: "running" | "stopping" | "ended" | "unconfirmed" | "not_found";
  mandate_id?: string;
  revision?: number;
  record_id?: string;
  reminder_id?: string;
  review_digest?: string;
  due_at?: string;
  started_at?: string;
  until?: string;
  ended_at?: string;
  reason?: "created" | "invalidated" | "stopped" | "elapsed" | "mandate_changed" | "todo_changed" | "clock_regressed";
  check_attempted?: boolean;
  result?: NativeTodoReminderView;
}

/** 独立的有限后台授权，不可复用前台等待的确认摘要。 */
export type NativeTodoReminderBackgroundWaitRequest = NativeTodoReminderWaitRequest;

export interface NativeTodoReminderBackgroundWaitPreview extends NativeTodoReminderWaitPreview {
  mode: "background";
}

export interface NativeTodoReminderBackgroundWaitStartRequest extends NativeTodoReminderWaitRequest {
  wait_id: string;
  created_at: string;
  until: string;
  valid_until: string;
  review_digest: string;
  mode: "background";
  allow_background_local_reminder: true;
}

export interface NativeTodoReminderBackgroundWaitStatusRequest {
  mandate_id: string;
  revision: number;
  wait_id: string;
}

/** 仅请求启动的回执，不表示进程存活、等待正在执行或提醒已生成。 */
export interface NativeTodoReminderBackgroundWaitReceipt extends NativeTodoReminderBackgroundWaitStatusRequest {
  mode: "background";
  review_digest: string;
  status: "launch_requested" | "unconfirmed";
}

/** 原三字段耐久历史观察；所有非终态都不代表当前进程状况。 */
export interface NativeTodoReminderBackgroundWaitView extends NativeTodoReminderBackgroundWaitStatusRequest {
  status: "not_found" | "unconfirmed" | "launch_reserved" | "child_claimed" | "wait_claimed" | "ended";
  mode?: "background";
  review_digest?: string;
  record_id?: string;
  reminder_id?: string;
  due_at?: string;
  until?: string;
  launched_at?: string;
  started_at?: string;
  ended_at?: string;
  reason?: NativeTodoReminderWaitView["reason"];
  check_attempted?: boolean;
  result?: NativeTodoReminderView;
}

export interface NativeTodoReminderBackgroundWaitHistoryItem {
  revision: number;
  wait_id: string;
  launched_at: string;
  until: string;
  status: "launch_reserved";
}

export interface NativeTodoReminderBackgroundWaitHistory {
  mandate_id: string;
  coverage: "complete" | "partial" | "unavailable";
  items: NativeTodoReminderBackgroundWaitHistoryItem[];
  gaps: string[];
}

export interface NativeSignalWatchRequest {
  mandate_id: string;
  revision: number;
  duration_minutes: number;
  max_checks: number;
}
export interface NativeSignalWatchStartRequest extends NativeSignalWatchRequest {
  watch_id: string;
  created_at: string;
  until: string;
  valid_until: string;
  review_digest: string;
  allow_public_read: true;
}
export interface NativeSignalWatchStopRequest {
  watch_id: string;
  review_digest: string;
}
export interface NativeSignalWatchPreview extends NativeSignalWatchRequest {
  watch_id: string;
  record_id: string;
  source_url: string;
  match: string;
  created_at: string;
  until: string;
  valid_until: string;
  review_digest: string;
  status: "reviewable";
  checks: number;
  checks_performed: number;
  next_at: string;
  interval_ns: number;
  mandate_until: string;
}
export interface NativeSignalWatchView {
  watch_id: string;
  status: "not_found" | "ended" | "unconfirmed" | "running" | "stopping";
  mandate_id?: string;
  review_digest?: string;
  base_revision?: number;
  last_revision?: number;
  started_at?: string;
  until?: string;
  max_checks?: number;
  checks_attempted?: number;
  checks_confirmed?: number;
  reason?: "elapsed" | "budget" | "changed" | "source_lost" | "unavailable" | "control_changed" | "pending" | "cancelled" | "unknown";
  last_result?: "same" | "changed" | "source_lost" | "unavailable";
}

/** 值守历史仅回显窄回执，不带原证明或公开地址。 */
export interface NativeSignalWatchHistoryItem {
  watch_id: string;
  status: "unconfirmed" | "ended";
  mandate_id?: string;
  base_revision?: number;
  last_revision?: number;
  started_at?: string;
  until?: string;
  max_checks?: number;
  checks_attempted?: number;
  checks_confirmed?: number;
  reason?: NativeSignalWatchView["reason"];
  last_result?: NativeSignalWatchView["last_result"];
}
export interface NativeSignalWatchHistory {
  coverage: "complete" | "partial" | "unavailable";
  observed_count?: number;
  scanned_count?: number;
  unconfirmed_count?: number;
  ended_count?: number;
  unconfirmed: NativeSignalWatchHistoryItem[];
  ended: NativeSignalWatchHistoryItem[];
  gaps: string[];
}

/** 有限一次后台公开检查。独立模式与同意，不沿用前台许可。 */
export interface NativeSignalBackgroundWatchRequest extends NativeSignalWatchRequest {
  max_checks: 1;
}
export interface NativeSignalBackgroundWatchPreview extends NativeSignalWatchPreview {
  mode: "background";
  max_checks: 1;
}
export interface NativeSignalBackgroundWatchStartRequest extends NativeSignalBackgroundWatchRequest {
  watch_id: string;
  created_at: string;
  until: string;
  valid_until: string;
  review_digest: string;
  mode: "background";
  allow_background_public_read: true;
}
export interface NativeSignalBackgroundWatchStatusRequest {
  mandate_id: string;
  revision: number;
  watch_id: string;
}
export interface NativeSignalBackgroundWatchReceipt extends NativeSignalBackgroundWatchStatusRequest {
  mode: "background";
  review_digest: string;
  status: "launch_requested" | "unconfirmed";
}
/** 耐久观察不是进程存活状态，也不重新授予读取权限。 */
export interface NativeSignalBackgroundWatchView extends NativeSignalBackgroundWatchStatusRequest {
  status: "not_found" | "unconfirmed" | "launch_reserved" | "child_claimed" | "watch_claimed" | "ended";
  mode?: "background";
  review_digest?: string;
  launched_at?: string;
  until?: string;
  max_checks?: 1;
  started_at?: string;
  last_revision?: number;
  checks_attempted?: number;
  checks_confirmed?: number;
  reason?: NativeSignalWatchView["reason"];
  last_result?: NativeSignalWatchView["last_result"];
}
export interface NativeSignalBackgroundWatchHistoryItem extends NativeSignalBackgroundWatchStatusRequest {
  launched_at: string;
  until: string;
  status: "launch_reserved";
}
export interface NativeSignalBackgroundWatchHistory {
  coverage: "complete" | "partial" | "unavailable";
  items: NativeSignalBackgroundWatchHistoryItem[];
  gaps: string[];
}

export interface NativeSignalBaselineRequest {
  mandate_id: string;
  revision: number;
  change_digest: string;
  signal_id: string;
}
export interface NativeSignalBaselineConfirmRequest extends NativeSignalBaselineRequest {
  base_digest: string;
  review_digest: string;
}
export interface NativeSignalBaselinePreview extends NativeSignalBaselineConfirmRequest {
  status: "reviewable";
  check_started_at: string;
  until: string;
  signal_created_at: string;
  signal_expires_at: string;
  previous_baseline_digest: string;
  original_record_id: string;
  source_url: string;
  match: string;
  excerpt: string;
  checks: number;
  checks_performed: number;
  next_at: string;
  mandate_until: string;
}
export interface NativeSignalBaselineReceipt {
  mandate_id: string;
  signal_id: string;
  change_digest: string;
  base_revision: number;
  new_revision?: number;
  base_digest: string;
  review_digest: string;
  status: "applied" | "unconfirmed";
  view?: NativeSignalTrackView;
}

export interface NativeSignalChangeSourceRequest {
  mandate_id: string;
  revision: number;
  change_digest: string;
  allow_public_read: true;
}
export interface NativeSignalChangeSourceConfirmRequest extends NativeSignalChangeSourceRequest {
  base_digest: string;
  review_digest: string;
}
export interface NativeSignalChangeSourcePreview {
  mandate_id: string;
  revision: number;
  change_digest: string;
  base_digest: string;
  url: string;
  match: string;
  excerpt: string;
  check_started_at: string;
  until: string;
  status: "reviewable" | "existing";
  observed_at?: string;
  created_at?: string;
  review_digest?: string;
  record_id?: string;
  expires_at?: string;
}
export interface NativeSignalChangeSourceReceipt {
  mandate_id: string;
  revision: number;
  change_digest: string;
  base_digest: string;
  new_digest: string;
  review_digest: string;
  record_id: string;
  observed_at: string;
  expires_at: string;
  state: "applied";
}

export interface NativeSignalTrackCheckRequest {
  mandate_id: string;
  revision: number;
  allow_public_read: true;
}
export type NativeSignalTrackControlAction = "pause" | "resume" | "revoke";
export interface NativeSignalTrackControlRequest {
  mandate_id: string;
  revision: number;
  action: NativeSignalTrackControlAction;
}
export interface NativeSignalTrackLastCheck {
  at: string;
  result: "pending" | "unavailable" | "source_lost" | "same" | "changed" | "acknowledged";
  digest: string;
}
export interface NativeSignalTrackActionReceipt {
  mandate_id: string;
  action: "tick" | NativeSignalTrackControlAction;
  base_revision: number;
  new_revision?: number;
  status: "applied" | "unconfirmed";
  view?: NativeSignalTrackView;
}
export interface NativeSignalTrackView {
  mandate_id: string;
  status: "created" | "not_found" | "unconfirmed";
  state?: string;
  phase?: string;
  revision?: number;
  title?: string;
  record_id?: string;
  interval_ns?: number;
  checks?: number;
  checks_performed?: number;
  created_at?: string;
  until?: string;
  next_at?: string;
  last_check?: NativeSignalTrackLastCheck;
  source_url?: string;
  match?: string;
  tick_allowed?: boolean;
}

export type PersonalMemoryRole = "explorer" | "organizer";
export type PersonalMemoryState = "active" | "expired" | "future";
export type PersonalMemoryAction = "add" | "correct" | "withdraw";
export type PersonalMemoryKind = "intent" | "constraint" | "preference" | "background" | "case" | "signal" | "counterexample";
export type PersonalMemoryManualKind = Exclude<PersonalMemoryKind, "signal">;

/** 列表仅含明确角色中的有限摘要，而非完整原文或来源。 */
export interface PersonalMemoryListItem {
  id: string;
  kind: PersonalMemoryKind;
  text_preview: string;
  truncated: boolean;
  created_at: string;
  expires_at: string;
  state: PersonalMemoryState;
  displayable: boolean;
}

export interface PersonalMemoryList {
  role: PersonalMemoryRole;
  base_digest: string;
  add_kinds: PersonalMemoryManualKind[];
  items: PersonalMemoryListItem[];
}

export interface PersonalMemoryDetailRequest {
  role: PersonalMemoryRole;
  base_digest: string;
  id: string;
}

export interface PersonalMemoryRecordView {
  id: string;
  kind: PersonalMemoryKind;
  text?: string;
  source?: string;
  created_at: string;
  expires_at: string;
  state: PersonalMemoryState;
  displayable: boolean;
  can_correct: boolean;
}

export interface PersonalMemoryDetail {
  role: PersonalMemoryRole;
  base_digest: string;
  record: PersonalMemoryRecordView;
}

/** 每个动作只允许自身所需字段。更正不接受出处或 TTL，撤回仅接受原 ID。 */
export type PersonalMemoryChangeRequest = {role: PersonalMemoryRole; base_digest: string} & (
  | {action: "add"; kind: PersonalMemoryManualKind; text: string; source?: string; ttl_hours: number}
  | {action: "correct"; id: string; text: string}
  | {action: "withdraw"; id: string}
);
export type NativePersonalMemoryConfirmRequest = PersonalMemoryChangeRequest & {review_digest: string};

export interface PersonalMemoryCandidate {
  kind: PersonalMemoryManualKind;
  text: string;
  source?: string;
  ttl_hours?: number;
  expires_at?: string;
}

export interface PersonalMemoryChangePreview {
  role: PersonalMemoryRole;
  base_digest: string;
  action: PersonalMemoryAction;
  status: "reviewable" | "existing";
  review_digest?: string;
  previous?: PersonalMemoryRecordView;
  candidate?: PersonalMemoryCandidate;
  existing_id?: string;
}

export interface PersonalMemoryChangeReceipt {
  role: PersonalMemoryRole;
  action: PersonalMemoryAction;
  record_id: string;
  replaced_id?: string;
  base_digest: string;
  new_digest: string;
  review_digest: string;
  state: "applied";
}

export interface ErrorBody {
  code: string;
  message: string;
  run_id?: string;
  operation_id?: string;
  fingerprint?: string;
  summary?: string;
}

export interface OKResult {
  ok: boolean;
}

export interface HealthResult {
  ok: boolean;
  app_name: string;
  version: string;
  go_version: string;
  user_root?: string;
}

export interface WorkspaceStatus {
  path: string;
  exists: boolean;
  is_workspace: boolean;
  has_agent_dir: boolean;
  has_config: boolean;
  git_root?: string;
  branch?: string;
  dirty: boolean;
  state_dir: string;
  config_path: string;
  config_loaded: boolean;
  config_error?: string;
  config_source?: string;
  config_fingerprint?: string;
  active_run_id?: string;
  active_run_note?: string;
}

export interface RecentProject {
  path: string;
  name: string;
  last_used: string;
  pinned: boolean;
  archived: boolean;
}

export interface RunHistoryView {
  run_id: string;
  session_id?: string;
  prev_run_id?: string;
  task: string;
  state: string;
  phase: string;
  created_at: string;
  updated_at: string;
  title: string;
  pinned: boolean;
  archived: boolean;
  waiting_approval: boolean;
  waiting_reconcile: boolean;
  operation_liveness?: "in_flight" | "unknown" | "owner_lost";
  /** 阶段展示词，由 Go 侧统一词表下发；前端只渲染。 */
  phase_label?: string;
  batch_workflow_read_only?: boolean;
}

export interface SideDiscussionRequest {
  workspace: string;
  side_session_id?: string;
  side_run_id?: string;
  target_run_id?: string;
  source_event_hash?: string;
  excerpts?: string[];
  question?: string;
  action?: "start" | "continue" | "resume" | "abort";
  job_id?: string;
  merge_id?: string;
}

export interface SideDiscussionJob {
  id: string;
  status: "" | "running" | "cancelling" | "finished" | "failed";
  action?: SideDiscussionRequest["action"];
  side_session_id?: string;
  side_run_id?: string;
  error?: string;
}

export interface SideDiscussionRun {
  history: RunHistoryView;
  response?: string;
}

export interface SideDiscussionMergePreview {
  source_event_hash: string;
  source_run_id: string;
  target_run_id: string;
  response: string;
}

export interface SideDiscussionMergeStatus {
  id: string;
  status: "queued" | "applied" | "rejected";
  reason?: string;
}

export interface StartRunRequest {
  workspace: string;
  state_dir?: string;
  task: string;
  model?: string;
  session_id?: string;
  prev_run_id?: string;
  fork_source?: string;
  fork_source_run_id?: string;
  mode?: string;
  require_session_tail?: boolean;
}

export interface StartRunAck {
  run_id: string;
  session_id?: string;
  state: string;
}

export interface ResumeRequest {
  workspace: string;
  state_dir?: string;
  run_id: string;
  approve: boolean;
  fingerprint: string;
  reason?: string;
  model?: string;
  mode?: string;
}

export interface AbortRequest {
  workspace: string;
  state_dir?: string;
  run_id: string;
  reason: string;
}

export interface ResolveRequest {
  workspace: string;
  state_dir?: string;
  run_id: string;
  operation_id: string;
  verdict: string;
  note: string;
  evidence: string;
}

export interface CancelRequest {
  run_id: string;
  reason?: string;
}

export interface WorkspaceRequest {
  workspace: string;
  state_dir?: string;
  query?: string;
  include_archived?: boolean;
}

export interface ContextPinRequest {
  workspace: string;
  run_id: string;
  pin_id?: string;
  text?: string;
}

export interface ContextPinRecord {
  pin_id: string;
  content_ref: { sha256: string; media_type: string; bytes: number };
  source_seq: number;
}

export interface ContextCompactRequest {
  workspace: string;
  run_id: string;
  before_seq?: number;
  keep_last?: number;
  through_seq?: number;
  through_hash?: string;
  first_seq?: number;
  last_seq?: number;
  first_hash?: string;
  last_hash?: string;
}

interface CompactionEnd {
  closed_seq: number;
  closed_event_hash: string;
}

export interface ContextCompactPreview {
  prefix?: {
    run_id: string;
    through_seq: number;
    through_event_hash?: string;
    new_closed_turns: number;
    retained_closed_turns: number;
    can_request: boolean;
  };
  range?: { first: CompactionEnd; last: CompactionEnd; inside: number; outside: number; can_request: boolean };
}

export interface ContextCompactAck {
  request_seq: number;
}

export interface RuntimeHostObservationRequest {
  workspace: string;
  run_id: string;
}

export interface RuntimeHostObservation {
  run_id: string;
  phase_label: string;
  run_terminal: boolean;
  journal_sequence: number;
  pending_approval: boolean;
  workflow_binding: string;
  workflow_basis: string;
  host_liveness: string;
  pending_operation?: {
    id: string;
    started_event_hash: string;
    liveness: string;
    basis: string;
  };
}

export interface ContextInspectionSource {
  seq: number;
  event_hash: string;
}

export interface ContextPromptMeasurement extends ContextInspectionSource {
  tokens: number;
}

export interface ContextCheckpointInspection extends ContextInspectionSource {
  first_seq: number;
  last_seq: number;
  estimated_before: number;
  estimated_after: number;
  units_source?: string;
}

export interface ContextInspection {
  run_id: string;
  observed_at: ContextInspectionSource;
  last_provider?: ContextPromptMeasurement;
  last_estimated?: ContextPromptMeasurement;
  prefix?: ContextCheckpointInspection;
  range?: ContextCheckpointInspection;
  active_pins: number;
  pending_compaction_seq?: number;
}

export interface ContextRecallCursor {
  run_id: string;
  before_seq?: number;
}

export interface ContextRecallRequest {
  workspace: string;
  run_id: string;
  query: string;
  include_chain?: boolean;
  cursor?: ContextRecallCursor;
}

export interface ContextRecallHit extends ContextInspectionSource {
  run_id: string;
  source: "task" | "assistant";
  excerpt: string;
}

export interface ContextRecallPage {
  run_id: string;
  hits: ContextRecallHit[];
  next?: ContextRecallCursor;
  chain_limited?: boolean;
}

export interface InspectRequest {
  workspace: string;
  state_dir?: string;
  run_id: string;
  include_events?: boolean;
}

export interface RunStatusView {
  run_id: string;
  session_id?: string;
  state: string;
  phase?: string;
  waiting_approval: boolean;
  waiting_reconcile: boolean;
  response_preview?: string;
  error_code?: string;
  error_message?: string;
  /** 阶段与状态的展示词，由 Go 侧统一词表下发；前端只渲染。 */
  phase_label?: string;
  state_label?: string;
}

export interface DomainEvent {
  schema_version: number;
  event_id: string;
  run_id: string;
  workspace_hash: string;
  seq: number;
  occurred_at: string;
  type: string;
  turn_id?: string;
  operation_id?: string;
  attempt_id?: string;
  payload: unknown;
  prev_hash: string;
  event_hash: string;
}

export interface StreamEvent {
  workflow_id?: string;
  workflow?: WorkflowInstanceView;
  next_action?: string;
  workspace?: string;
  kind: string;
  run_id?: string;
  session_id?: string;
  seq?: number;
  occurred_at?: string;
  event?: DomainEvent;
  status?: RunStatusView;
  error?: ErrorBody;
}

export interface FileNode {
  name: string;
  relative: string;
  path: string;
  kind: string;
  size?: number;
  children?: FileNode[];
  reason?: string;
}

export interface FilePreview {
  relative: string;
  path: string;
  language?: string;
  size: number;
  truncated: boolean;
  binary: boolean;
  text?: string;
  reason?: string;
}

export interface ChangeEntry {
  relative: string;
  status: string;
  agent_owned: boolean;
  evidence?: string;
  additions?: number;
  deletions?: number;
}

export interface ChangeSet {
  root: string;
  branch?: string;
  base_branch?: string;
  entries: ChangeEntry[];
  added: number;
  deleted: number;
  modified: number;
  untracked: number;
  total_additions?: number;
  total_deletions?: number;
}

export interface QueueItem {
  input_id: string;
  state: string;
  target_run_id?: string;
  reason?: string;
  content_preview?: string;
}

export interface QueueSubmitRequest {
  workspace: string;
  state_dir?: string;
  content: string;
  input_id?: string;
}

export interface QueueActionRequest {
  model?: string;
  mode?: string;
  workspace: string;
  state_dir?: string;
  input_id: string;
  reason?: string;
}

export interface SessionNode {
  run_id: string;
  session_id?: string;
  prev_run_id?: string;
  task: string;
  state: string;
  phase?: string;
  children?: string[];
}

export interface SessionTreeView {
  nodes: Record<string, SessionNode>;
  roots: string[];
}

export interface EvidenceVerification {
  verification_seq?: number;
  verification_ok: boolean;
}

export interface EvidenceMetrics {
  turns: number;
  tool_calls: number;
  input_tokens: number;
  output_tokens: number;
  usage_estimated: boolean;
  context_compactions: number;
  wall_time_ms: number;
}

export interface EvidenceView {
  state: string;
  outcome: string;
  failure_class?: string;
  stop_reason?: string;
  trusted: boolean;
  verification: EvidenceVerification;
  metrics: EvidenceMetrics;
  /** 状态、结果与完成证据可信度的展示词，由 Go 侧统一词表下发；前端只渲染。 */
  state_label?: string;
  outcome_label?: string;
  trust_label?: string;
}

export interface RunSummary {
  // 与 app.RunSummary 对齐的宽松投影；未知字段在桥接层省略。
  [key: string]: unknown;
}

export interface RunDetail {
  run_id: string;
  session_id?: string;
  state: string;
  phase?: string;
  task?: string;
  summary: RunSummary;
  events?: DomainEvent[];
  /** 阶段与状态的展示词，由 Go 侧统一词表下发；前端只渲染。 */
  phase_label?: string;
  state_label?: string;
}

export interface SteeringRequest {
  run_id: string;
  input_id?: string;
  content: string;
}

/** Provider 探测回执保留非敏感身份绑定，供用户明确确认准入。 */
export interface ProviderProbeView {
 result: string;
 provider_kind?: string;
 model?: string;
 error?: string;
 evidence_fingerprint?: string;
 config_fingerprint?: string;
 request_profile_fingerprint?: string;
 tool_roundtrip?: string;
 usage_streamed: boolean;
}

/** 准入确认必须携带所见配置与证据，不能由模型或展示状态推导授权。 */
export interface ProviderAdmissionRequest {
 workspace: string;
 state_dir?: string;
 evidence_fingerprint: string;
 config_fingerprint: string;
 request_profile_fingerprint: string;
 reason: string;
 supersedes?: string;
}

/**
 * models.dev 模型目录查询与过滤条件。
 */
export interface ModelCatalogRequest {
  provider?: string;
  query?: string;
  tool_call_only?: boolean;
  reasoning_only?: boolean;
  refresh?: boolean;
  limit?: number;
}

/**
 * models.dev 目录中单个供应商的非敏感摘要投影；仅供预填参考。
 */
export interface ModelCatalogProviderView {
  id: string;
  name: string;
  api_base_url?: string;
  env_names?: string[];
  model_count: number;
}

/**
 * models.dev 目录中单个模型的元数据建议投影；目录建议不构成已验证能力。
 */
export interface ModelCatalogEntryView {
  provider: string;
  id: string;
  name: string;
  family?: string;
  tool_call: boolean;
  reasoning: boolean;
  temperature: boolean;
  context_tokens: number;
  output_tokens: number;
  input_usd_per_million: number;
  output_usd_per_million: number;
}

/**
 * models.dev 模型目录查询的完整返回结果。
 */
export interface ModelCatalogView {
  providers: ModelCatalogProviderView[];
  models: ModelCatalogEntryView[];
  fetched_at?: string;
  from_stale_cache: boolean;
  total_providers: number;
  total_models: number;
}

/**
 * 已保存命名 Provider 连接预设的非敏感投影。
 */
export interface ProviderPresetView {
  name: string;
  protocol: string;
  model: string;
  base_url: string;
  api_key_env: string;
  admission: string;
  active: boolean;
}

/**
 * 保存命名 Provider 连接预设的显式请求；仅携带环境变量标识符。
 */
export interface SaveProviderPresetRequest {
  workspace: string;
  name: string;
  base_url: string;
  model: string;
  api_key_env: string;
  protocol?: string;
  admission?: string;
  overwrite?: boolean;
  user_scope?: boolean;
}

/**
 * Provider 连接配置向导的显式输入；可选同步保存为命名预设。
 */
export interface ProviderSetupRequest {
  base_url: string;
  model: string;
  api_key_env: string;
  workspace: string;
  admission?: string;
  overwrite?: boolean;
  user_scope?: boolean;
  catalog_url?: string;
  catalog_cache?: string;
  save_preset?: string;
  overwrite_preset?: boolean;
}

/**
 * Provider 连接配置向导生成结果的非敏感投影。
 */
export interface ProviderSetupView {
  config_path: string;
  api_key_env: string;
  catalog_matched: boolean;
  probe_ran: boolean;
  notes?: string[];
}

export type WorkflowNodeKind = "execute" | "script" | "verify" | "accept";

export interface WorkflowStepSpec {
  task: string;
  id?: string;
  kind?: WorkflowNodeKind;
  model?: string;
  mode?: string;
  argv?: string[];
  inputs?: string[];
  max_attempts?: number;
  retry_from?: string;
}

export interface WorkflowDefinitionItem {
  id: string;
  workspace?: string;
  name: string;
  steps: WorkflowStepSpec[];
  max_steps?: number;
  revision?: number;
  legacy?: boolean;
}

export interface WorkflowAttemptView {
  number: number;
  started_seq: number;
  run_id?: string;
  state: string;
  error_class?: string;
  decision?: string;
  reason?: string;
  terminal?: { seq: number; event_hash: string };
  output?: { ref?: string };
}

export interface WorkflowInstanceStep {
  id: string;
  index?: number;
  kind: string;
  state: string;
  input?: unknown;
  output?: unknown;
  started_at?: string;
  ended_at?: string;
  run_id?: string;
  run_phase?: string;
  attempts?: WorkflowAttemptView[];
}

export interface WorkflowVerificationView {
  worker_run_id: string;
  program_run_id?: string;
  review_run_id?: string;
  evaluation: {
    acceptance_digest?: string;
    verdict: string;
    criteria: Array<{ criterion_id: string; verdict: string; reason?: string }>;
  };
  coverage: {
    entries: Array<{ object_id: string; status: string; reason?: string }>;
  };
  findings: {
    confirmed?: WorkflowFindingView[] | null;
    inconclusive?: WorkflowFindingView[] | null;
  };
}

interface WorkflowFindingView {
  id: string;
  status: string;
  description: string;
}

export type TaskState = "active" | "paused" | "completed" | "cancelled";

export interface ScheduleCatalogRequest extends WorkspaceRequest {
  limit?: number;
  cursor?: string;
}

export interface ScheduleCatalogItem {
  id: string;
  task_id: string;
  task_revision: number;
  first_at: string;
}

export interface ScheduleCatalogPage {
  registrations: ScheduleCatalogItem[];
  next_cursor?: string;
}

export interface ScheduleDetailRequest extends WorkspaceRequest {
  schedule_id: string;
}

export interface ScheduleDetailView {
  registration: ScheduleCatalogItem;
  confirmation?: {
    state: string;
    confirmed_at: string;
    expires_at: string;
    revoked_at?: string;
  };
  dispatch?: {
    slot: string;
    claimed_at: string;
    state: string;
    reason?: string;
    first_run_id?: string;
    run_id?: string;
    run_phase?: string;
  };
}

export interface ScheduleContinuationRequest extends ScheduleDetailRequest {
  digest: string;
  expires_at?: string;
}

export interface ScheduleContinuationView {
  can_run?: boolean;
  state: string;
  digest?: string;
  first_run_id?: string;
  task_id?: string;
  task_revision?: number;
  steps?: { id: string; kind: string }[];
  expires_at?: string;
}

export interface BuilderReviewLookup {
  workspace: string;
  draft_id: string;
  revision: number;
}

export interface BuilderCandidateView {
  digest: string;
  review_only: boolean;
  dependency_waves: string[][];
  draft: { name: string; nodes: Array<{ id: string; kind: string; goal: string; depends_on?: string[] }> };
}

export interface BuilderSourceReviewRequest {
  workspace: string;
  intent: string;
}

export interface BuilderSourceReviewView {
  destination: string;
  model: string;
  intent: string;
  digest: string;
}

export interface BuilderSourceGenerateRequest extends BuilderSourceReviewRequest {
  confirmed_digest: string;
}

export interface BuilderSourceGenerateView {
  review: BuilderCandidateView;
  proposal: string;
}

export interface BuilderCandidateRequest {
  workspace: string;
  intent: string;
  proposal: string;
}

// Only preview may interpret the single proposal payload as temporary role input.
export interface BuilderCandidatePreviewRequest extends BuilderCandidateRequest {
  preview_mode?: "case-assignment";
}

export interface BuilderCandidateSaveRequest extends BuilderCandidateRequest {
  draft_id: string;
  expected_revision: number;
  confirmed_digest: string;
}

export interface BuilderReviewView {
  id: string;
  revision: number;
  review: BuilderCandidateView;
}

export interface BuilderDataRunRequest extends BuilderReviewLookup {
  draft_digest: string;
  bindings: { node_id: string; operation: string; text?: string }[];
}

export interface BuilderDataRunConfirmation extends BuilderDataRunRequest {
  confirmed_digest: string;
  record_receipt: boolean;
}

export interface BuilderDataReview {
  draft_id: string;
  draft_revision: number;
  draft_digest: string;
  digest: string;
  steps: { node_id: string; operation?: string; depends_on?: string[]; input_bytes?: number; input_digest?: string }[];
}

export interface BuilderDataExecution {
  review: BuilderDataReview;
  receipt_digest?: string;
  results: { node_id: string; state: string; output?: string; output_digest?: string; blocked_by?: string[]; reason?: string }[];
}

export interface BuilderDataSeriesRunRequest extends BuilderDataRunRequest {
  series_id: string;
  first_at: string;
  interval_minutes: number;
  window_minutes: number;
  count: number;
}

export interface BuilderDataSeriesRunConfirmation extends BuilderDataSeriesRunRequest {
  confirmed_digest: string;
}

export interface BuilderDataSeriesRunPreview {
  series_id: string;
  review: BuilderDataReview;
  slots: BuilderTimingReviewView["slots"];
  digest: string;
}

export interface BuilderDataSeriesControlRequest extends BuilderDataSeriesRequest {
  digest: string;
}

export interface BuilderDataSeriesControlView {
  series_id: string;
  digest?: string;
  state: string;
}

export interface BuilderAgentSeriesRequest extends BuilderReviewLookup {
  series_id: string;
  first_at: string;
  interval_minutes: number;
  window_minutes: number;
  count: number;
}

export interface BuilderAgentSeriesConfirmation extends BuilderAgentSeriesRequest {
  confirmed_digest: string;
}

export interface BuilderAgentSeriesPreview {
  series_id: string;
  review: BuilderAgentReview;
  digest: string;
  slots: { index: number; at: string; expires_at: string }[];
}

export interface BuilderAgentSeriesControlRequest {
  workspace: string;
  series_id: string;
  digest: string;
}

export interface BuilderAgentSeriesStatus {
  series_id: string;
  digest?: string;
  state: string;
  slots?: { index: number; workflow_id?: string; run_ids?: string[]; waiting_for_human: boolean }[];
  skipped?: number[];
}

export interface BuilderAgentRequest extends BuilderReviewLookup {
  launch_id: string;
}

export interface BuilderAgentConfirmation extends BuilderAgentRequest {
  confirmed_digest: string;
}

export interface BuilderAgentReview {
  selection: { draft_id: string; revision: number; launch_id: string; preset: string };
  workspace: string;
  draft_digest: string;
  destination: string;
  model: string;
  data_scope: string;
  nodes: { id: string; kind: string; prompt?: string; inputs?: string[] }[];
  digest: string;
}

export interface StudioBuilderAgentResult {
  outcome: {
    view: {
      workflow_id: string;
      finish_state?: string;
      phase?: string;
      steps: { id: string; state: string; run_id?: string }[];
    };
  };
  interrupted: boolean;
}

export interface BuilderModelDataConfirmation extends BuilderDataRunRequest {
  confirmed_digest: string;
}

export interface BuilderModelDataReview {
  data: BuilderDataReview;
  preset: string;
  destination: string;
  model: string;
  instruction: string;
  payload: string;
  digest: string;
  output_format?: string;
}

export interface BuilderArtifactInputRequest extends BuilderDataRunRequest {
  artifact_digest: string;
  target_node_id: string;
  source_field?: string;
}

export interface BuilderArtifactInputConfirmation extends BuilderArtifactInputRequest {
  confirmed_digest: string;
}

export interface BuilderArtifactInputReview {
  data: BuilderDataReview;
  artifact_digest: string;
  source_attempt_id: string;
  source_draft_id: string;
  source_draft_revision: number;
  source_node_id: string;
  source_output_digest: string;
  target_node_id: string;
  digest: string;
  source_field?: string;
  projected_input_digest?: string;
}

export interface BuilderArtifactModelReview extends BuilderArtifactInputReview {
  preset: string;
  destination: string;
  model: string;
  instruction: string;
  payload: string;
}

export interface BuilderArtifactInputExecution {
  review_digest: string;
  results: BuilderDataExecution["results"];
}

export interface BuilderModelAttemptRequest {
  workspace: string;
  attempt_id: string;
}

export interface SaveBuilderModelArtifactRequest extends BuilderModelAttemptRequest {
  text: string;
}

export interface ReadBuilderModelArtifactRequest extends BuilderModelAttemptRequest {
  digest: string;
}

export interface BuilderModelArtifactRef {
  digest: string;
  attempt_id: string;
  output_digest: string;
}

export interface BuilderModelArtifact {
  version: number;
  attempt_id: string;
  draft_id: string;
  draft_revision: number;
  draft_digest: string;
  node_id: string;
  output_digest: string;
  text: string;
  output_format?: string;
}

export interface BuilderModelAttemptPreviewRequest extends BuilderDataRunRequest {
  attempt_id: string;
  output_format?: string;
}

export interface BuilderModelAttemptReview {
  model: BuilderModelDataReview;
  attempt_id: string;
  digest: string;
}

export interface BuilderModelAttemptConfirmation extends BuilderModelDataConfirmation {
  attempt_id: string;
  output_format?: string;
}

export interface BuilderModelAttemptResult {
  attempt_id: string;
  draft_id: string;
  draft_revision: number;
  model_node_id: string;
  state: string;
  started_at: string;
  finished_at?: string;
  nodes?: { node_id: string; state: string; output_digest?: string; blocked_by?: string[]; reason?: string }[];
  output_format?: string;
}

export interface BuilderModelDataExecution {
  review_digest: string;
  results: BuilderDataExecution["results"];
}

export interface BuilderDataSeriesRequest {
  workspace: string;
  series_id: string;
}

export interface BuilderDataSeriesDesktopView {
  series_id: string;
  state: string;
  slots: { index: number; at: string; expires_at: string; state: string; receipt_digest?: string }[];
}

export interface BuilderTimingReviewRequest extends BuilderReviewLookup {
  draft_digest: string;
  first_at: string;
  interval_minutes: number;
  window_minutes: number;
  count: number;
}

export interface BuilderTimingReviewView {
  digest: string;
  slots: Array<{ index: number; at: string; expires_at: string }>;
}

export interface BuilderRehearsalRequest extends BuilderTimingReviewRequest {
  preview_digest: string;
  observe_at: string;
  results: Array<{ node_id: string; outcome: "passed" | "failed" }>;
}

export interface BuilderRehearsalView {
  slot_index: number;
  graph: {
    simulated: boolean;
    human_state: string;
    nodes: Array<{ id: string; state: string; blocked_by?: string[] }>;
  };
}

export interface RecurringScheduleLookup extends WorkspaceRequest {
  series_id: string;
  task_id: string;
  digest?: string;
}

export interface RecurringScheduleRequest extends RecurringScheduleLookup {
  task_revision: number;
  definition_revision: number;
  plan_digest: string;
  draft_id?: string;
  draft_revision?: number;
  draft_digest?: string;
  first_at: string;
  interval_minutes: number;
  window_minutes: number;
  count: number;
}

export interface RecurringScheduleDesktopView {
  series_id: string;
  task_id: string;
  state: string;
  digest: string;
  draft_id?: string;
  draft_revision?: number;
  draft_digest?: string;
  slots: { index: number; at: string; expires_at: string }[];
}

export interface RecurringStartReview {
  series_id: string;
  consent_digest: string;
  task_id: string;
  task_revision: number;
  definition_id: string;
  definition_revision: number;
  definition_digest: string;
  draft_id?: string;
  draft_revision?: number;
  draft_digest?: string;
  slots: RecurringScheduleDesktopView["slots"];
  start_blockers?: string[];
  providers: {
    step_id: string;
    base_url: string;
    model: string;
    protocol: string;
    admitted: boolean;
    data_categories: string[];
  }[];
  digest: string;
}

export interface RecurringAutomationStartRequest extends RecurringScheduleLookup {
  review_digest: string;
}

export interface RecurringAutomationControlView {
  series_id: string;
  task_id: string;
  review_digest?: string;
  state: string;
}

export interface RecurringSlotResultRequest extends RecurringScheduleLookup {
  index: number;
}

export interface RecurringSlotResultView {
  index: number;
  state: string;
  task_id?: string;
  workflow_id?: string;
  workflow_phase?: string;
}

export interface TaskPlanPreviewRequest extends WorkspaceRequest {
  task_id: string;
  task_revision: number;
}

export interface TaskPlanBudgetSelection {
  mode: "preserve" | "set" | "remove";
  expected_definition_revision: number;
  prior_limit: string;
  proposed_limit: string;
}

export interface TaskPlanRevisionPreviewRequest extends TaskPlanPreviewRequest {
  budget_selection?: TaskPlanBudgetSelection;
}

export interface TaskPlanBudgetReview {
  editable: boolean;
  mode: "" | TaskPlanBudgetSelection["mode"];
  prior_limit: string;
  proposed_limit: string;
}

export interface TaskPlannerCandidateRequest extends TaskPlanPreviewRequest {
  baseline_digest: string;
  proposal: string;
}

export interface TaskPlannerCandidateView {
  task_id: string;
  task_revision: number;
  baseline_digest: string;
  candidate_digest: string;
  review_only: boolean;
  suggestions: { phase: string; goal: string; checkpoint: string }[];
}

export interface ReviewedTaskPlanSaveRequest extends TaskPlanPreviewRequest {
  expected_definition_revision: number;
  digest: string;
  budget_selection?: TaskPlanBudgetSelection;
}

export interface ReviewedTaskPlanSaveReceipt {
  task_id: string;
  definition_revision: number;
}

export interface InitialGoalPlanSelection {
  task_id: string;
  task_revision: string;
  definition_revision: string;
}

export interface InitialGoalHandoffRequest {
  workspace: string;
  goal_task_id: string;
  goal_revision: string;
  children: InitialGoalPlanSelection[];
}

export interface InitialGoalHandoffView {
  handoff_json: string;
}

export interface GoalHandoffInspectionRequest {
  workspace: string;
  handoff: string;
}

/** 以当前原生工作区和已选交接查询草案，预算保持十进制字符串。 */
export interface GoalBatchDraftRequest extends GoalHandoffInspectionRequest {
  proposed_max_model_requests: string;
}

/** 仅显示可交给人工复核的简报和未配置检查，不含运行或审批命令。 */
export interface GoalBatchDraftRow {
  criterion_id: string;
  statement: string;
  goal: string;
  deliverable: string;
  stop_condition: string;
  proposed_max_model_requests: string;
  missing_checks?: string[];
}

/** 宿主重验的已验收前缀及建议，不用于启动或批准。 */
export interface GoalBatchDraftView {
  status: "drafted" | "no_required_gaps";
  review_only: boolean;
  accepted_prefix: number;
  remaining_required: number;
  items: GoalBatchDraftRow[];
}

/** 后续冻结计划的只读检查，仅包含与原核验对齐的标识和观察。 */
export interface GoalHandoffRemainingView {
  sequence_digest: string;
  accepted_prefix: number;
  total: number;
  current_task_id: string;
  current_status: string;
  remaining_plan_checks: { position: number; task_id: string; criterion_id: string; observation: string }[];
}

export interface GoalHandoffInspection {
  progress: {
    preview: {
      goal_task_id: string; goal_revision: number; accepted_prefix: number; total: number; status: string;
      task_id?: string; criterion_id?: string; review_only: boolean; sequence_version?: number; sequence_digest?: string;
    };
    items: {
      position: number; task_id: string; criterion_id: string; status: string;
      blocker?: {
        reason: string; task_state: string; workflow_id?: string;
        next_review?: { kind: string; step_id?: string; run_id?: string };
      };
    }[];
  };
  coverage: {
    // 当前生成 ABI 提供同次目标核验锚点；旧宿主缺省时仅可展示摘要，不授权新定位。
    goal_task_id?: string;
    goal_revision?: number;
    sequence_version?: number;
    sequence_digest?: string;
    review_only?: boolean;
    uncovered_criteria: number;
    uncovered_required_criteria?: number;
    criteria: {
      criterion_id: string; statement: string; listed: number; verified_accepted: number; uncovered: boolean;
      required?: boolean; pending_in_view?: number; review_required?: number; blocked?: number; not_evaluated?: number;
    }[];
  };
}

export interface SavedTaskPlanReviewRequest extends TaskPlanPreviewRequest {
  definition_revision: number;
}

export interface ReviewedTaskPlanPrepareRequest extends SavedTaskPlanReviewRequest {
  digest: string;
  config_fingerprint: string;
}

export interface ReviewedTaskPlanPrepareReceipt {
  task_id: string;
  definition_revision: number;
  workflow_id: string;
}

export interface SavedTaskPlanReviewView {
  config_fingerprint?: string;
  frozen_limit?: string;
  plan: TaskPlanPreviewView;
  ready: boolean;
  reason?: string;
}

export interface TaskPlanPreviewView {
  task_id: string;
  budget_review?: TaskPlanBudgetReview;
  task_revision: number;
  expected_definition_revision: number;
  acceptance: string[] | null;
  definition: {
    revision: number;
    nodes: Array<{ id: string; kind: string; prompt?: string; inputs?: string[] }>;
    verification?: { criteria: Array<{ id: string; statement: string; required: boolean; checks: string[] | null }> };
  };
  digest: string;
}

export interface TaskCreationCriterion {
  id: string;
  statement: string;
  required: boolean;
  checks: string[];
}

export interface TaskCreateRequest extends WorkspaceRequest {
  goal: string;
  acceptance: string[];
  criteria?: TaskCreationCriterion[];
}

export interface TaskCreateReceipt {
  id: string;
  workspace_hash: string;
  revision: number;
  state: TaskState;
  definition: { goal: string; acceptance: string[]; criteria?: TaskCreationCriterion[] };
}

export interface TaskListRequest extends WorkspaceRequest {
  limit?: number;
  cursor?: string;
}

export interface TaskListItem {
  id: string;
  goal?: string;
  state?: TaskState;
  revision?: number;
  source_state: "known" | "unknown" | "blocked";
  reason?: string;
  latest_run?: { run_id: string; state?: string; verification_failed?: boolean };
  workflow_id?: string;
}

export interface TaskListPage {
  tasks: TaskListItem[];
  next_cursor?: string;
}

export interface TaskAssignment {
  run_id: string;
  session_id: string;
  run_state?: string;
  phase: string;
  verification: { trusted?: boolean; verification_seq?: number; verification_ok?: boolean };
  evidence?: { run_id: string; evidence_ref?: { sha256: string } };
}

/** Batch-v1 第一项准备绑定的独立制品引用；不从普通 V2 字段推断。 */
export interface BatchArtifactRefV1 { sha256: string; bytes: number; media_type: string; truncated_preview: string }

/** 第二项准备绑定保存的原来源坐标；不等于当前 Goal/前项状态或执行授权。 */
export interface GoalParallelBatchSecondSourceBindingV1 {
  version: number;
  goal_task_id: string;
  goal_revision: number;
  source_task_id: string;
  source_task_revision: number;
  source_workflow_id: string;
  source_receipt_ref: BatchArtifactRefV1;
  source_review_domain_digest: string;
  accepted_proof_digest: string;
  material_ref: BatchArtifactRefV1;
  material_domain_digest: string;
  recipient: string;
  recipient_prompt_sha256: string;
}
export interface GoalParallelBatchBindingV1 {
  version: number;
  batch_plan_ref: { sha256: string; bytes: number; media_type: string; truncated_preview: string };
  batch_plan_domain_digest: string;
  ordinal: number;
  target_pin_digest: string;
  /** 第二项已准备时的限定来源坐标；第一项不允许残留。 */
  second_source?: GoalParallelBatchSecondSourceBindingV1;
}

export interface TaskDetail {
  id: string;
  schema_version?: number;
  workspace_hash?: string;
  state: TaskState;
  revision: number;
  definition: { goal: string; acceptance: string[]; criteria?: TaskCreationCriterion[]; acceptance_digest?: string };
  progress?: { summary?: string; remaining?: string[] };
  created_at?: string;
  updated_at?: string;
  assignments: TaskAssignment[];
  workflow_binding?: {
    workflow_id: string;
    attached: boolean;
    plan_mode?: string;
    goal_parallel_batch_v1?: GoalParallelBatchBindingV1;
    max_model_requests?: number;
    authorized_revision?: number;
    rework_attempts?: number;
    definition_id?: string;
    definition_artifact?: { sha256: string; bytes: number; media_type: string; truncated_preview: string };
    prepared_goal_sequence_digest?: string;
    goal_sequence_digest?: string;
    config_fingerprint?: string;
    reviewed_plan_digest?: string;
    definition_revision?: number;
    recurring_series_id?: string;
    recurring_slot_index?: number;
  };
  workflow?: WorkflowInstanceView;
  completion?: { run_id: string; workflow_id?: string; sequence?: number; seq?: number; event_hash?: string; acceptance_digest?: string; evidence_ref?: Partial<BatchArtifactRefV1> };
}

export interface PreparedTaskBindingReviewRequest {
  workspace: string;
  task_id: string;
  task_revision: number;
  workflow_id: string;
  definition_revision: number;
}

export interface PreparedTaskBindingFacts extends Omit<PreparedTaskBindingReviewRequest, "workspace"> {
  reviewed_task_revision: number;
  definition_id: string;
  reviewed_plan_digest: string;
  frozen_artifact_digest: string;
  max_model_requests?: number;
  instance_observation: string;
  config_matches: boolean;
  stages: { id: string; kind: string }[];
}

export interface PreparedTaskBindingReview {
  status: "verified" | "missing" | "stale";
  facts?: PreparedTaskBindingFacts;
}

export interface PreparedTaskFirstStartRequest extends TaskContextReadRequest {
  revision: number;
  workflow_id: string;
  definition_revision: number;
}

export interface TaskControlRequest extends TaskContextReadRequest {
  action: "run" | "pause" | "resume" | "complete";
  revision: number;
  run_id?: string;
  assignment_id?: string;
  session_id?: string;
  review_recurring_series_id?: string;
}

export interface TaskRecurringReviewHint {
  task_id: string;
  accepted_revision: string;
  workflow_id: string;
  series_id: string;
  event_key: string;
  slot_index: number;
  at: string;
  review_only: boolean;
}

export interface TaskControlResult {
  error?: ErrorBody;
  recurring_review_observation_id?: string;
}

export interface TaskRecurringReviewReadRequest {
  workspace: string;
  task_id: string;
  series_id: string;
  accepted_revision: string;
  observation_id: string;
}

export interface TaskRecurringReviewReadAck {
  hint?: TaskRecurringReviewHint;
}

export interface TaskContextReadRequest {
  workspace: string;
  task_id: string;
  state_dir?: string;
}

/** 仅核对明确选择的普通原生 Task 与用户给出的实际本地 Git 候选。 */
export interface NativeTaskDeliveryCheckRequest {
  workspace: string;
  workspace_hash: string;
  task_id: string;
  task_revision: number;
  workflow_id: string;
  sequence: number;
  head: string;
}

/** 本次本地只读一致性观察，既非提交回执、远端验证，也非人工验收。 */
export interface NativeTaskDeliveryCheck {
  head: string;
  tree: string;
  parent: string;
  workspace_observation: string;
  files: number;
  bytes: number;
  task_id: string;
  task_revision: number;
  workflow_id: string;
  sequence: number;
  phase: "waiting_human" | "completed";
  workspace_hash: string;
  config_fingerprint: string;
  reviewed_plan_digest: string;
  definition_sha256: string;
  worker_run_id: string;
  program_run_id: string;
  review_run_id: string;
  program_evidence_sha256: string;
  review_evidence_sha256: string;
  verification_digest: string;
  rework_attempts_used?: number;
  projection?: "reviewed_manual_skill_v1";
}

/** 明确列出已安装的伴随受管技能；原首派选定技能由 App 根据既有记录核对。 */
export interface TaskDeliveryManagedSkillCompanion {
  name: string;
  package_digest: string;
  package_files: 1;
  package_bytes: number;
  enabled: boolean;
}

export interface NativeTaskDeliveryManagedSkillsRequest extends NativeTaskDeliveryCheckRequest {
  companions: TaskDeliveryManagedSkillCompanion[];
}

/** 本地待人验的受管技能集合观察，不是远端、Git 提交或人工验收证明。 */
export interface NativeTaskDeliveryManagedSkillsCheck extends Omit<NativeTaskDeliveryCheck, "projection" | "phase" | "rework_attempts_used"> {
  phase: "waiting_human";
  projection: "reviewed_manual_skills_v2";
  managed_skill_count: number;
  managed_skill_set_digest: string;
}

/** 仅按原 Run 创建事件读取本机历史参考记录，不接受材料路径、授权或目标选择。 */
export interface NativeGoalWorkerMemoryReceiptRequest {
  workspace: string;
  workspace_hash: string;
  run_id: string;
  creation_seq: number;
  creation_event_hash: string;
}

export interface GoalWorkerMemoryReceiptReference {
  source_task_id: string;
  source_task_revision: number;
  source_review_run_id: string;
  source_criterion_id: string;
  source_evidence_sha256: string;
  target_task_id: string;
  target_workflow_id: string;
  target_prepared_revision: number;
  candidate_id: string;
  expires_at: string;
  reference_digest: string;
  material_sha256: string;
  material_bytes: number;
  previous_sequence_digest: string;
  current_sequence_digest: string;
  accepted_prefix: number;
  statement_sha256: string;
  wire_proof: "not_bound_to_material";
}

/** 核实历史记录的原创建锚和窄元数据；不代表真实发送或当前候选状态。 */
export interface GoalWorkerMemoryReceipt {
  status: "recorded" | "not_applicable";
  workspace_hash: string;
  run_id: string;
  creation_seq: number;
  creation_event_hash: string;
  reference?: GoalWorkerMemoryReceiptReference;
}

/** 原生明确历史参考首启：两份用户选定交接原字节和一个历史标准。 */
export interface NativeGoalWorkerMemoryStartRequest {
  workspace: string;
  handoff: string;
  predecessor_handoff: string;
  criterion_id: string;
}

export interface GoalWorkerMemoryReference {
  digest: string;
  lineage: {
    previous_sequence_digest: string; current_sequence_digest: string; accepted_prefix: number;
    predecessor: { task_id:string; task_revision:number; workflow_id:string; review_run_id:string; review_sequence:number;
      review_event_hash:string; acceptance_digest:string; evidence_sha256:string };
  };
  source: { workspace_hash:string; task_id:string; task_revision:number; criterion_id:string; review_run_id:string;
    review_sequence:number; review_event_hash:string; acceptance_digest:string; evidence_sha256:string };
  candidate_id:string;
  expires_at:string;
  source_reference_digest:string;
  criterion_id:string;
  statement_sha256:string;
  target_task_id:string;
  target_prepared_revision:number;
  target_workflow_id:string;
  target_plan:{ task_revision:number; definition_revision:number; digest:string };
  target_definition_sha256:string;
  target_acceptance_digest:string;
  target_config_fingerprint:string;
}

export interface GoalWorkerMemoryStartReview {
  review_digest:string;
  review_only:true;
  workspace_hash:string;
  reference:GoalWorkerMemoryReference;
  material_sha256:string;
  material_bytes:number;
  guidance:{criterion_id:string; statement:string; required:boolean; check_ids:string[]};
  max_model_requests:number;
  provider_origin:string;
  provider_model:string;
  provider_protocol:string;
  provider_admission:"required"|"optional";
  provider_admission_status:"admitted"|"not_admitted";
  max_input_tokens:number;
  max_output_tokens:number;
  max_wall_time:string;
}

export interface NativeGoalWorkerMemoryStartConfirmRequest extends NativeGoalWorkerMemoryStartRequest {
  workspace_hash:string;
  task_id:string;
  prepared_revision:number;
  workflow_id:string;
  definition_revision:number;
  sequence_digest:string;
  reference_digest:string;
  material_sha256:string;
  review_digest:string;
  allow_memory_send:true;
  allow_model_send:true;
}

/** 原调用回执，与执行成功、模型送达或任务验收无关。 */
export interface NativeGoalWorkerMemoryStartAck {
  status:"returned"|"unconfirmed";
  workspace_hash:string;
  task_id:string;
  prepared_revision:number;
  workflow_id:string;
  definition_revision:number;
  sequence_digest:string;
  reference_digest:string;
  material_sha256:string;
  review_digest:string;
  error_code?:string;
}

/** 仅明确原已准备 Task 及选定的本机受审技能名称；不接受状态目录或模型覆盖。 */
export interface NativePreparedTaskSkillStartRequest {
  workspace: string;
  workspace_hash: string;
  task_id: string;
  prepared_revision: number;
  workflow_id: string;
  definition_revision: number;
  name: string;
}

interface PreparedTaskSkillStartProof {
  package_digest: string;
  skill_sha256: string;
  content_digest: string;
  source_digest: string;
  review_digest: string;
}

/** 原受审包和已冻结计划的只读信息，不含技能正文、凭据或授权。 */
export interface PreparedTaskSkillStartReview extends Omit<NativePreparedTaskSkillStartRequest, "workspace">, PreparedTaskSkillStartProof {
  review_only: true;
  reviewed_task_revision: number;
  reviewed_plan_digest: string;
  definition_sha256: string;
  config_fingerprint: string;
  acceptance_digest: string;
  package_files: 1;
  package_bytes: number;
  max_model_requests: number;
  provider_origin: string;
  provider_model: string;
  provider_protocol: string;
  provider_admission: "required" | "optional";
  provider_admission_status: "admitted" | "not_admitted";
  max_input_tokens: number;
  max_output_tokens: number;
  max_wall_time: string;
}

export interface NativePreparedTaskSkillStartConfirmRequest extends NativePreparedTaskSkillStartRequest, PreparedTaskSkillStartProof {
  allow_skill_send: true;
  allow_model_send: true;
}

/** 仅回显原 Task 与明确选择，不能作为模型送达或任务验收证明。 */
export interface NativePreparedTaskSkillStartAck extends Omit<NativePreparedTaskSkillStartRequest, "workspace">, PreparedTaskSkillStartProof {
  status: "returned" | "unconfirmed";
  error_code?: string;
}

/** 仅读取当前工作区固定 candidate-skill 下明确名称的候选，不接受任意来源路径。 */
export interface NativeWorkspaceSkillCandidateReviewRequest {
  workspace: string;
  name: string;
}

/** 候选包的结构及内容身份，只读核对不是安装、启用、效果验收或执行许可。 */
export interface WorkspaceSkillCandidateReview {
  workspace_hash: string;
  name: string;
  package_digest: string;
  package_files: number;
  package_bytes: number;
  review_only: true;
}

/** 已核对候选包的确切本机身份；只能明确安装为停用。 */
export interface NativeWorkspaceSkillCandidateInstallReadRequest extends NativeWorkspaceSkillCandidateReviewRequest {
  workspace_hash: string;
  package_digest: string;
}

export interface NativeWorkspaceSkillCandidateInstallRequest extends NativeWorkspaceSkillCandidateInstallReadRequest {
  package_files: number;
  package_bytes: number;
  allow_install_disabled: true;
}

interface WorkspaceSkillCandidateInstallIdentity {
  workspace_hash: string;
  name: string;
  package_digest: string;
}

/** 安装未知保留原身份与原确认规模，不推断目标状态。 */
export type NativeWorkspaceSkillCandidateInstallAck = WorkspaceSkillCandidateInstallIdentity & {
  package_files: number;
  package_bytes: number;
} & (
  { status: "installed_disabled"; error_code?: never }
  | { status: "unconfirmed"; error_code: "workspace_skill_candidate_install_unconfirmed" }
);

/** 只读当前原目标包，不推断安装操作归属或目标不存在。 */
export type WorkspaceSkillCandidateInstallObservation = WorkspaceSkillCandidateInstallIdentity & (
  { status: "present"; package_files: number; package_bytes: number; enabled: boolean }
  | { status: "unconfirmed"; package_files?: never; package_bytes?: never; enabled?: never }
);

/** 用户另行确认原已停用候选的实际包身份，仅启用、不调用技能。 */
export interface NativeWorkspaceSkillCandidateEnableRequest extends NativeWorkspaceSkillCandidateInstallReadRequest {
  package_files: number;
  package_bytes: number;
  allow_enable: true;
}

/** 启用未知保留原确认字段，只能由用户冷读原目标；不代表技能已执行。 */
export type NativeWorkspaceSkillCandidateEnableAck = WorkspaceSkillCandidateInstallIdentity & {
  package_files: number;
  package_bytes: number;
} & (
  { status: "enabled"; error_code?: never }
  | { status: "unconfirmed"; error_code: "workspace_skill_candidate_enable_unconfirmed" }
);

/** 明确原候选及同一原工作区已验收 Task 的指定标准，只读检查来源。 */
export interface NativeWorkspaceSkillCandidateSourceReviewRequest extends NativeWorkspaceSkillCandidateInstallReadRequest {
  package_files: 1;
  package_bytes: number;
  source_task_id: string;
  source_task_revision: number;
  source_criterion_id: string;
}

/** 只投影原已验收标准和实际作业/检查/读取证据，不返回正文或授予安装与运行权限。 */
export interface WorkspaceSkillCandidateSourceReview extends WorkspaceSkillCandidateInstallIdentity {
  review_only: true;
  package_files: 1;
  package_bytes: number;
  source: GoalWorkerMemoryReference["source"];
  worker_run_id: string;
  program_run_id: string;
  program_evidence_sha256: string;
  check_ids: string[];
  skill_sha256: string;
  worker_patch_sequence: number;
  worker_patch_event_hash: string;
  review_read_sequence: number;
  review_read_event_hash: string;
}

/** 用户明确确认原已启用候选的精确身份，只停用原包、不终止或改写已有 Run。 */
export interface NativeWorkspaceSkillCandidateDisableRequest extends NativeWorkspaceSkillCandidateInstallReadRequest {
  package_files: number;
  package_bytes: number;
  allow_disable: true;
}

/** 停用未知保留原确认字段，只能手动冷读原目标，不代表 Run 已停止。 */
export type NativeWorkspaceSkillCandidateDisableAck = WorkspaceSkillCandidateInstallIdentity & {
  package_files: number;
  package_bytes: number;
} & (
  { status: "disabled"; error_code?: never }
  | { status: "unconfirmed"; error_code: "workspace_skill_candidate_disable_unconfirmed" }
);

export interface TaskTimelineRequest extends TaskContextReadRequest {
  cursor?: string;
}

export interface TaskTimelineEntry {
  id: string;
  source: "task" | "workflow" | "run";
  kind: string;
  at: string;
  sequence: number;
  event_hash?: string;
  workflow_id?: string;
  run_id?: string;
  session_id?: string;
  operation_id?: string;
  step?: string;
  attempt?: number;
  state?: string;
  artifact_sha256?: string;
}

export interface TaskTimelinePage {
  entries: TaskTimelineEntry[];
  gaps: Array<{ source: string; reason: string }>;
  next_cursor?: string;
}

export interface TaskContextResponse {
  context: {
    digest: string;
    runs: {
      status: "known" | "unknown" | "blocked";
      value?: Array<{ run_id: string; role: string }>;
    };
  };
  summary: string;
}

/** V2 原 Run 锚点沿用 App JSON 的 seq 字段。 */
export interface TaskParallelRunAnchorV2 {
  seq: number;
  event_hash: string;
}

export interface TaskParallelNodeStatusV2 {
  step_id: string;
  state: string;
  run_id?: string;
  claim_event_hash?: string;
  creation_event_id?: string;
  session_id?: string;
  creation_anchor?: TaskParallelRunAnchorV2;
  run_head?: TaskParallelRunAnchorV2;
  allowance?: number;
  model_requests?: number;
  output?: { sha256: string; bytes: number; media_type: string; truncated_preview?: string };
  run_phase?: string;
}

export interface TaskParallelStatusV2 {
  head_hash: string;
  ready_nodes: string[];
  active_nodes: string[];
  nodes: TaskParallelNodeStatusV2[];
  verification_digest?: string;
  research_provenance_digest?: string;
  workspace_observation?: string;
}

/** JSON 独立批次投影，不借旧单任务并行的身份。 */
export interface TaskParallelBatchStatusV1 extends TaskParallelStatusV2 {
  execution_digest: string;
  batch: {
    version: number;
    batch_plan_ref: BatchArtifactRefV1;
    batch_plan_domain_digest: string;
    ordinal: number;
    target: {
      path: string;
      expected_before_sha256: string;
      expected_after_sha256: string;
      expected_after_bytes: number;
      check_id: string;
      verification_arguments_sha256: string;
    };
    target_pin_digest: string;
    row_cap: number;
    total_cap: number;
    predecessor_source_ref: BatchArtifactRefV1 | null;
    root_prompts: { research_a: string; research_b: string };
  };
}
/** 第二项专属投影：当前仅同一真实 Task 绑定的 head1（原始 Created）可正向展示。 */
export interface TaskParallelBatchSecondStatusV2 extends TaskParallelStatusV2 {
  execution_digest: string;
  batch: {
    version: number;
    batch_plan_ref: BatchArtifactRefV1;
    batch_plan_domain_digest: string;
    ordinal: number;
    target: TaskParallelBatchStatusV1["batch"]["target"];
    target_pin_digest: string;
    row_cap: number;
    total_cap: number;
    source: GoalParallelBatchSecondSourceBindingV1;
    root_prompts: { research_a: string; research_b: string };
  };
}
export interface WorkflowInstanceView {
  workflow_id: string;
  plan_mode?: string;
  parallel_v2?: TaskParallelStatusV2;
  parallel_batch_v1?: TaskParallelBatchStatusV1;
  /** 第二项专属投影；不完整时仍保留负向标记及已知 Run 防护。 */
  parallel_batch_second_v2?: TaskParallelBatchSecondStatusV2;
  config_fingerprint?: string;
  plan_sha256?: string;
  authorization_source?: string;
  host_launch_v1?: { launch_sha256: string; prepared_revision: number };
  /** 仅由已冷核的原工作流投影确认；缺省表示没有受审手动技能选择事实。 */
  reviewed_manual_skill_selected_v1?: true;
  workspace_hash?: string;
  task_id?: string;
  task_state?: string;
  verification?: WorkflowVerificationView;
  verification_criteria?: Array<{ id: string; statement: string }>;
  definition?: { id: string; revision: number; artifact?: BatchArtifactRefV1 };
  definition_name?: string;
  session_id?: string;
  sequence?: number;
  phase?: string;
  created_at: string;
  finished: boolean;
  finish_state?: string;
  finish_reason?: string;
  resume_index: number;
  paused?: boolean;
  retry_targets?: string[];
  pending_approval?: { run_id: string; operation_id: string; fingerprint: string; summary?: string };
  operation_liveness?: "in_flight" | "unknown" | "owner_lost";
  pending_reconcile?: { run_id: string; operation_id: string; tool_name: string; side_effect_class: string };
  steps: WorkflowInstanceStep[];
}

export type WorkflowAction = "advance" | "pause" | "resume" | "cancel" | "retry" | "approve" | "reject" | "reconcile";

export interface WorkflowControlRequest extends WorkspaceRequest {
  workflow_id: string;
  action: WorkflowAction;
  sequence: number;
  step_id?: string;
  run_id?: string;
  operation_id?: string;
  fingerprint?: string;
  reason?: string;
  verdict?: string;
  evidence?: string;
}

export interface WorkflowStartRequest extends WorkspaceRequest {
  definition_id: string;
  revision: number;
  dry_run?: boolean;
}

export interface WorkflowRunAck {
  workflow_id: string;
  state: string;
  run_ids?: string[];
  session_id?: string;
  status?: WorkflowInstanceView;
}

export interface WorkflowControlResult {
  view: WorkflowInstanceView;
  next_action?: string;
  error?: ErrorBody;
}

/** 独立团队：用户明确提供的本地冻结包，工作区必须与本页选择一致。 */
export interface DecisionAcceptanceBundleRequest {
  workspace: string;
  bundle_json: string;
}

/** 再次明确人工接受同一原审阅，只完成已核验 Task。 */
export interface DecisionAcceptanceCommitRequest extends DecisionAcceptanceBundleRequest {
  review_json: string;
  review_digest: string;
  task_id: string;
  task_revision: number;
  accept_and_complete: true;
}

export interface DecisionAcceptanceRunView {
  step_id: string;
  run_id: string;
  creation_anchor: { seq: number; event_hash: string };
  run_head: { seq: number; event_hash: string };
  model_requests: number;
  physical_requests: number;
  output_ref: { sha256: string; bytes: number; media_type: string };
}

/** 专属实际冷核或完成回执；缺少证据时宿主拒绝，不能回退普通控制。 */
export interface DecisionAcceptanceView {
  version: number;
  status: "waiting_human" | "completed";
  task_id: string;
  task_revision: number;
  reviewed_task_revision: number;
  goal_id: string;
  goal_revision: number;
  workflow_id: string;
  workspace_hash: string;
  workflow_head_sequence: number;
  workflow_head_hash: string;
  review_digest: string;
  acceptance_digest: string;
  verification_digest: string;
  research_provenance_digest: string;
  workspace_observation: string;
  marker_sha256: string;
  marker_bytes: number;
  actual_model_requests: number;
  report_ref: { sha256: string; bytes: number; media_type: string };
  report: WorkflowVerificationView;
  runs: DecisionAcceptanceRunView[];
  human_accepted: boolean;
  task_completed: boolean;
  goal_advanced: boolean;
  workflow_finished: boolean;
  review_json?: string;
  task_digest?: string;
}

/** 仅原生明确提供的 schema7 非密钥冻结包；不接受外部 Host 标识。 */
export interface NativeBoundedConsentBundleRequest {
  workspace: string;
  bundle_json: string;
}

/** 明确既有准入、原交接与独立工作区的非密钥准备包。 */
export interface NativeBoundedPreparationRequest {
  workspace: string;
  packet_json: string;
}
/** 只提交同进程真实准备审阅摘要。 */
export interface NativeBoundedPreparationCommitRequest extends NativeBoundedPreparationRequest {
  review_digest: string;
}
/** 实际 Task1 审阅或 Task2 冷读回执，不授予运行许可。 */
export interface NativeBoundedPreparationView {
  version: 3;
  state: "reviewed"|"prepared";
  workspace: string;
  task_id: string;
  task_revision: 1|2;
  goal_id: string;
  goal_revision: 1;
  workflow_id: string;
  review_digest: string;
  provider_model: string;
  provider_review_digest: string;
  bundle_json?: string;
  launch_review_digest?: string;
  cold_only: boolean;
}

/** 同进程原挑战定位，不承载同意值、认证证明或执行权限。 */
export interface NativeBoundedConsentChoiceRequest {
  workspace: string;
  challenge_id: string;
  review_digest: string;
}

/** 两个已冻结操作槽的只读元数据。 */
export interface BoundedConsentSlotView {
  index: number;
  step_id: string;
  attempt: number;
  tool_name: string;
  arguments_sha256: string;
  arguments_bytes: number;
  approval_scope_digest: string;
  expected_before: string;
  expected_target_sha256: string;
  expected_target_bytes: number;
}

/** 原生控制器可见状态的只读元数据，不承载许可。 */
export interface BoundedConsentView {
  version: 3;
  state: "unselected" | "unconfirmed" | "pending" | "authenticating" | "issued" | "cancelled" | "revoked" | "burned" | "revoking" | "expired";
  workspace: string;
  challenge_id?: string;
  review_digest?: string;
  host_id?: string;
  workflow_id?: string;
  task_id?: string;
  task_revision?: number;
  goal_id?: string;
  goal_revision?: number;
  workspace_hash?: string;
  host_launch_sha256?: string;
  process_epoch_digest?: string;
  launch_review_digest?: string;
  prepared_task_digest?: string;
  goal_digest?: string;
  grant_digest?: string;
  start_attempted?: boolean;
  issued_at?: string;
  expires_at?: string;
  slots?: BoundedConsentSlotView[];
}

// 专属原宿主定位只用于冷读；不承载权限。
export interface NativeBoundedRunReadRequest {
  workspace: string;
  bundle_json: string;
  host_id: string;
}
export interface NativeBoundedRunStartRequest extends NativeBoundedRunReadRequest {
  challenge_id: string;
  review_digest: string;
  grant_digest: string;
}
export interface NativeBoundedRunAck {
  workspace: string;
  host_id: string;
  workflow_id: string;
  task_id: string;
  state: "attempt_registered" | "stop_requested";
}
/** 持久宿主回执与本进程回调分别展示，不推断实际进程状态。 */
export interface NativeBoundedRunView {
  version: 3;
  workspace: string;
  host_id: string;
  workflow_id: string;
  task_id: string;
  goal_id: string;
  launch_review_digest: string;
  state: "host_receipt_only" | "waiting_human";
  stop_request_recorded: boolean;
  close_recorded: boolean;
  local_start_attempted: boolean;
  local_callback_active: boolean;
  local_stop_available: boolean;
  grant_digest?: string;
  grant_event_hashes?: string[];
  workflow_head_sequence?: number;
  workflow_head_hash?: string;
  verified_runs?: DecisionAcceptanceRunView[];
  actual_model_requests?: number;
  report_ref?: {sha256:string;bytes:number;media_type:string};
}

// 专属人工验收报告，独立于授权和运行回执。
export interface NativeBoundedAcceptanceRequest extends NativeBoundedRunReadRequest {
  task_id: string;
  review_digest: string;
  accept_and_complete: boolean;
}
export interface NativeBoundedAcceptanceView {
  version: 3;
  workspace: string;
  host_id: string;
  task_id: string;
  task_revision: number;
  goal_id: string;
  goal_revision: number;
  workflow_id: string;
  launch_review_digest: string;
  state: "waiting_human" | "completed";
  review_digest: string;
  grant_digest: string;
  grant_event_hashes: [string,string];
  workflow_head_sequence: number;
  workflow_head_hash: string;
  report_ref: {sha256:string;bytes:number;media_type:string};
  report: WorkflowVerificationView;
  acceptance_attempted: boolean;
  human_accepted: boolean;
  task_completed: boolean;
  goal_advanced: boolean;
  workflow_finished: boolean;
  task_digest?: string;
}
