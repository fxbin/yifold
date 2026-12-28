/**
 * [INPUT]: 生成绑定与传输 DTO。
 * [OUTPUT]: 仅在原生端读取个人清单。统一调用工作台宿主方法，包括显式目标交接查询与持久任务创建。
 * [POS]: 组件通过此处连接 App 和事件出口。
 */
import { Bindings as DesktopAPI, bridgeMode, nativeBindingsAvailable, nativeTodoReminderHistoryBindingsAvailable, nativeCalendarBindingsAvailable } from "./wails-api";
import type {
  AttentionView,
  NativeTaskDeliveryCheckRequest,
  NativeTaskDeliveryCheck,
  NativeTaskDeliveryManagedSkillsRequest,
  NativeTaskDeliveryManagedSkillsCheck,
  NativeGoalWorkerMemoryReceiptRequest,
  GoalWorkerMemoryReceipt,
  NativeGoalWorkerMemoryStartRequest,
  NativeGoalWorkerMemoryStartConfirmRequest,
  GoalWorkerMemoryStartReview,
  NativeGoalWorkerMemoryStartAck,
  NativePreparedTaskSkillStartRequest,
  PreparedTaskSkillStartReview,
  NativePreparedTaskSkillStartConfirmRequest,
  NativePreparedTaskSkillStartAck,
  NativeWorkspaceSkillCandidateReviewRequest,
  WorkspaceSkillCandidateReview,
  NativeWorkspaceSkillCandidateInstallRequest,
  NativeWorkspaceSkillCandidateInstallReadRequest,
  NativeWorkspaceSkillCandidateInstallAck,
  WorkspaceSkillCandidateInstallObservation,
  NativeWorkspaceSkillCandidateEnableRequest,
  NativeWorkspaceSkillCandidateEnableAck,
  NativeWorkspaceSkillCandidateSourceReviewRequest,
  WorkspaceSkillCandidateSourceReview,
  NativeWorkspaceSkillCandidateDisableRequest,
  NativeWorkspaceSkillCandidateDisableAck,
  NativeSignalReviewChoices,
  NativeSignalReviewRequest,
  NativeSignalReview,
  NativeSignalDecisionRequest,
  NativeSignalDecisionStatus,
  NativeSignalDecisionPreview,
  NativeSignalSourceHint,
  NativeBoundSignalSourceRequest,
  NativeBoundSignalSourceExcerpt,
  NativeSignalFollowupRequest,
  NativeSignalFollowupView,
  DiscoveryReviewView,
  NativeDiscoveryChoiceRequest,
  NativeDiscoveryAdoptionRequest,
  NativeDiscoveryAdoptionConfirmRequest,
  NativeDiscoveryAdoptionStatusRequest,
  NativeDiscoveryAdoptionHistoryRequest,
  DiscoveryAdoptionHistory,
  DiscoveryAdoptionPreview,
  DiscoveryAdoptionView,
  NativeDiscoveryOutcomeStatusRequest,
  NativeDiscoveryOutcomeReviewRequest,
  NativeDiscoveryOutcomeConfirmRequest,
  ExperimentOutcomeNativeView,
  ExperimentOutcomeReviewPreview,
  NativeDiscoverySelectionChoicesRequest,
  NativeSelectedDiscoveryPreviewRequest,
  DiscoveryEvidenceChoices,
  DiscoveryOfflinePreview,
  NativeDiscoverySendPlanRequest,
  DiscoverySendPlan,
  NativeSelectedDiscoveryRunRequest,
  DiscoveryNativeRunView,
  NativeSelectedDiscoveryStopRequest,
  DiscoveryNativeStopView,
  NativeAssistantUserSetupRequest,
  NativeAssistantUserSetupConfirmRequest,
  NativeAssistantUserSetupStatusRequest,
  AssistantUserSetupPreview,
  AssistantUserSetupReceipt,
  AssistantUserSetupStatus,
  AssistantProbePlan,
  AssistantProbeReceipt,
  NativeAssistantProbeConfirmRequest,
  AssistantAdmissionPreview,
  AssistantAdmissionView,
  NativeAssistantAdmissionConfirmRequest,
  NativePublicSourceRequest,
  NativePublicSourceConfirmRequest,
  NativePublicSourcePreview,
  NativePublicSourceReceipt,
  NativeSignalTrackRequest,
  NativeSignalTrackConfirmRequest,
  NativeSignalTrackPreview,
  NativeSignalTrackView,
  NativePersonalChatRequest,
  NativePersonalChatConfirmRequest,
  NativePersonalChatStopRequest,
  NativePersonalChatPreview,
  NativePersonalChatView,
  NativePersonalChatWithMemoryRequest,
  NativePersonalChatWithMemoryConfirmRequest,
  NativePersonalChatWithMemoryPreview,
  NativePersonalChatMemoryRequest,
  NativePersonalChatMemoryPreview,
  NativePersonalChatMemoryConfirmRequest,
  NativePersonalChatMemoryReceipt,
  NativePersonalChatHistory,
  NativePersonalChatConversationView,
  NativePersonalChatContinuationRequest,
  NativePersonalChatContinuationConfirmRequest,
  NativePersonalChatContinuationPreview,
  NativePersonalChatTurnReadRequest,
  NativePersonalChatTurnStopRequest,
  NativePersonalChatTurnView,
  NativeCalendarList,
  NativeCalendarStatusView,
  NativeCalendarAddRequest,
  NativeCalendarAddPreview,
  NativeCalendarAddConfirmRequest,
  NativeCalendarCancelRequest,
  NativeCalendarCancelPreview,
  NativeCalendarCancelConfirmRequest,
  NativeCalendarChangeReceipt,
  NativeCalendarRescheduleRequest,
  NativeCalendarReschedulePreview,
  NativeCalendarRescheduleConfirmRequest,
  NativeCalendarRescheduleReceipt,
  NativeCalendarRescheduleStatusRequest,
  NativeCalendarRescheduleStatusView,
  NativeTodoList,
  NativeTodoAddRequest,
  NativeTodoAddConfirmRequest,
  NativeTodoAddPreview,
  NativeTodoCompleteRequest,
  NativeTodoCompleteConfirmRequest,
  NativeTodoCompletePreview,
  NativeTodoChangeReceipt,
  NativeTodoStatusView,
  NativeTodoReminderRequest,
  NativeTodoReminderConfirmRequest,
  NativeTodoReminderPreview,
  NativeTodoReminderCheckRequest,
  NativeTodoReminderControlRequest,
  NativeTodoReminderControlResult,
  NativeTodoReminderView,
  NativeTodoReminderAckRequest,
  NativeTodoReminderAckView,
  NativeTodoReminderAckPreviewRequest,
  NativeTodoReminderAckPreview,
  NativeTodoReminderAckConfirmRequest,
  NativeTodoReminderAckReceipt,
  NativeTodoReminderHistory,
  NativeTodoReminderBackgroundWaitRequest,
  NativeTodoReminderBackgroundWaitPreview,
  NativeTodoReminderBackgroundWaitStartRequest,
  NativeTodoReminderBackgroundWaitStatusRequest,
  NativeTodoReminderBackgroundWaitReceipt,
  NativeTodoReminderBackgroundWaitView,
  NativeTodoReminderBackgroundWaitHistory,
  NativeTodoReminderWaitHistory,
  NativeTodoReminderWaitRequest,
  NativeTodoReminderWaitPreview,
  NativeTodoReminderWaitStartRequest,
  NativeTodoReminderWaitStopRequest,
  NativeTodoReminderWaitView,
  NativeSignalWatchRequest,
  NativeSignalWatchStartRequest,
  NativeSignalWatchStopRequest,
  NativeSignalWatchPreview,
  NativeSignalWatchView,
  NativeSignalWatchHistory,
  NativeSignalBackgroundWatchRequest,
  NativeSignalBackgroundWatchPreview,
  NativeSignalBackgroundWatchStartRequest,
  NativeSignalBackgroundWatchStatusRequest,
  NativeSignalBackgroundWatchReceipt,
  NativeSignalBackgroundWatchView,
  NativeSignalBackgroundWatchHistory,
  NativeSignalBaselineRequest,
  NativeSignalBaselineConfirmRequest,
  NativeSignalBaselinePreview,
  NativeSignalBaselineReceipt,
  NativeSignalChangeSourceRequest,
  NativeSignalChangeSourceConfirmRequest,
  NativeSignalChangeSourcePreview,
  NativeSignalChangeSourceReceipt,
  NativeSignalTrackCheckRequest,
  NativeSignalTrackControlRequest,
  NativeSignalTrackActionReceipt,
  PersonalMemoryRole,
  PersonalMemoryList,
  PersonalMemoryDetailRequest,
  PersonalMemoryDetail,
  PersonalMemoryChangeRequest,
  PersonalMemoryChangePreview,
  NativePersonalMemoryConfirmRequest,
  PersonalMemoryChangeReceipt,
  ModelCatalogRequest,
  ModelCatalogView,
  ProviderPresetView,
  ProviderProbeView,
  ProviderAdmissionRequest,
  ProviderSetupRequest,
  ProviderSetupView,
  SaveProviderPresetRequest,
  AbortRequest,
  SteeringRequest,
  CancelRequest,
  ChangeSet,
  ErrorBody,
  EvidenceView,
  FileNode,
  FilePreview,
  HealthResult,
  ContextCompactAck,
  ContextCompactPreview,
  ContextCompactRequest,
  ContextInspection,
  RuntimeHostObservation,
  RuntimeHostObservationRequest,
  ContextPinRecord,
  ContextPinRequest,
  ContextRecallPage,
  ContextRecallRequest,
  InspectRequest,
  OKResult,
  QueueActionRequest,
  QueueItem,
  QueueSubmitRequest,
  RecentProject,
  ResolveRequest,
  ResumeRequest,
  RunDetail,
  SideDiscussionRequest,
  SideDiscussionJob,
  SideDiscussionRun,
  SideDiscussionMergePreview,
  SideDiscussionMergeStatus,
  RunHistoryView,
  SessionTreeView,
  StartRunAck,
  StartRunRequest,
  StreamEvent,
  WorkflowDefinitionItem,
  WorkflowStepSpec,
  WorkflowStartRequest,
  WorkflowRunAck,
  WorkflowInstanceView,
  TaskContextReadRequest,
  TaskControlRequest,
  PreparedTaskFirstStartRequest,
  TaskControlResult,
  TaskRecurringReviewReadAck,
  TaskRecurringReviewReadRequest,
  DecisionAcceptanceBundleRequest,
  DecisionAcceptanceCommitRequest,
  DecisionAcceptanceView,
  BoundedConsentView,
  NativeBoundedAcceptanceRequest,
  NativeBoundedAcceptanceView,
  NativeBoundedRunReadRequest,
  NativeBoundedRunStartRequest,
  NativeBoundedRunAck,
  NativeBoundedRunView,
  NativeBoundedPreparationRequest,
  NativeBoundedPreparationCommitRequest,
  NativeBoundedPreparationView,
  NativeBoundedConsentBundleRequest,
  NativeBoundedConsentChoiceRequest,
  TaskDetail,
  RecurringSlotResultRequest,
  RecurringSlotResultView,
  BuilderSourceReviewRequest,
  BuilderSourceReviewView,
  BuilderSourceGenerateRequest,
  BuilderSourceGenerateView,
  BuilderCandidatePreviewRequest,
  BuilderCandidateSaveRequest,
  BuilderCandidateView,
  BuilderRehearsalRequest,
  BuilderRehearsalView,
  BuilderReviewLookup,
  BuilderReviewView,
  BuilderDataRunRequest,
  BuilderDataRunConfirmation,
  BuilderDataReview,
  BuilderDataExecution,
  BuilderDataSeriesRunRequest,
  BuilderDataSeriesRunConfirmation,
  BuilderDataSeriesRunPreview,
  BuilderDataSeriesControlRequest,
  BuilderDataSeriesControlView,
  BuilderAgentSeriesRequest,
  BuilderAgentSeriesConfirmation,
  BuilderAgentSeriesPreview,
  BuilderAgentSeriesControlRequest,
  BuilderAgentSeriesStatus,
  BuilderAgentRequest,
  BuilderAgentConfirmation,
  BuilderAgentReview,
  StudioBuilderAgentResult,
  BuilderModelDataConfirmation,
  BuilderModelDataReview,
  SaveBuilderModelArtifactRequest,
  ReadBuilderModelArtifactRequest,
  BuilderModelArtifactRef,
  BuilderModelArtifact,
  BuilderArtifactInputRequest,
  BuilderArtifactInputConfirmation,
  BuilderArtifactModelReview,
  BuilderArtifactInputReview,
  BuilderArtifactInputExecution,
  BuilderModelAttemptRequest,
  BuilderModelAttemptPreviewRequest,
  BuilderModelAttemptReview,
  BuilderModelAttemptConfirmation,
  BuilderModelAttemptResult,
  BuilderModelDataExecution,
  BuilderDataSeriesRequest,
  BuilderDataSeriesDesktopView,
  BuilderTimingReviewRequest,
  BuilderTimingReviewView,
  RecurringScheduleLookup,
  RecurringAutomationStartRequest,
  RecurringAutomationControlView,
  RecurringStartReview,
  RecurringScheduleRequest,
  RecurringScheduleDesktopView,
  ScheduleCatalogPage,
  ScheduleCatalogRequest,
  ScheduleContinuationRequest,
  ScheduleContinuationView,
  ScheduleDetailRequest,
  ScheduleDetailView,
  TaskListPage,
  TaskPlannerCandidateRequest,
  TaskPlannerCandidateView,
  TaskPlanRevisionPreviewRequest,
  TaskPlanPreviewView,
  InitialGoalHandoffRequest,
  InitialGoalHandoffView,
  GoalHandoffInspectionRequest,
  GoalHandoffInspection,
  GoalHandoffRemainingView,
  GoalBatchDraftRequest,
  GoalBatchDraftView,
  PreparedTaskBindingReviewRequest,
  PreparedTaskBindingReview,
  SavedTaskPlanReviewRequest,
  SavedTaskPlanReviewView,
  ReviewedTaskPlanPrepareRequest,
  ReviewedTaskPlanPrepareReceipt,
  ReviewedTaskPlanSaveRequest,
  ReviewedTaskPlanSaveReceipt,
  TaskCreateRequest,
  TaskCreateReceipt,
  TaskListRequest,
  TaskTimelinePage,
  TaskTimelineRequest,
  TaskContextResponse,
  WorkflowControlRequest,
  WorkflowControlResult,
  WorkspaceRequest,
  WorkspaceStatus,
} from "./types";
import { subscribeStream } from "./events";

export class DesktopError extends Error {
  readonly body: ErrorBody;

  constructor(body: ErrorBody) {
    super(body.message || body.code);
    this.name = "DesktopError";
    this.body = body;
  }
}

function toErrorBody(error: unknown): ErrorBody {
  if (error && typeof error === "object") {
    const anyErr = error as Record<string, unknown>;
    if (typeof anyErr.code === "string" && typeof anyErr.message === "string") {
      return anyErr as unknown as ErrorBody;
    }
    if (typeof anyErr.message === "string") {
      return { code: "internal", message: anyErr.message };
    }
  }
  return { code: "internal", message: String(error) };
}

async function call<T>(fn: () => Promise<T>): Promise<T> {
  try {
    return await fn();
  } catch (error) {
    throw new DesktopError(toErrorBody(error));
  }
}

function nativeSignalReviewCall<T>(fn: () => Promise<T>): Promise<T> {
  return bridgeMode() === "wails" ? call(fn)
    : Promise.reject(new Error("个人信号审阅与决定仅在原生桌面端提供。"));
}

function nativeDiscoveryReviewCall<T>(fn: () => Promise<T>): Promise<T> {
  return bridgeMode() === "wails" ? call(fn)
    : Promise.reject(new Error("个人探索报告仅在原生桌面端提供。"));
}

function nativeAssistantProbeCall<T>(fn: () => Promise<T>): Promise<T> {
  return bridgeMode() === "wails" ? call(fn)
    : Promise.reject(new Error("助手准入探测仅在原生桌面端提供。"));
}

function nativeAssistantAdmissionCall<T>(fn: () => Promise<T>): Promise<T> {
  return bridgeMode() === "wails" ? call(fn)
    : Promise.reject(new Error("助手人工准入仅在原生桌面端提供。"));
}

function nativePersonalChatCall<T>(fn: () => Promise<T>): Promise<T> {
  return bridgeMode() === "wails" ? call(fn)
    : Promise.reject(new Error("个人首轮对话仅在原生桌面端提供。"));
}

function nativePersonalRecordsCall<T>(fn: () => Promise<T>): Promise<T> {
  return bridgeMode() === "wails" ? call(fn)
    : Promise.reject(new Error("个人资料管理仅在原生桌面端提供。"));
}

import type { ACPRequest } from "./acp";

export const desktop = {
  acpAvailable: () => nativeBindingsAvailable("ListACPAgentsNative", "StartACPNative", "ReadACPNative", "StopACPNative"),
  acpAgents: (workspace: string) => call(() => DesktopAPI.ListACPAgentsNative(workspace)),
  acpStart: (request: ACPRequest) => call(() => DesktopAPI.StartACPNative(request)),
  acpRead: (id: string) => call(() => DesktopAPI.ReadACPNative(id)),
  acpStop: (id: string) => call(() => DesktopAPI.StopACPNative(id)),
  readAttention: (...args: []): Promise<AttentionView> =>
    nativeBindingsAvailable("ReadAttention") ? call(() => DesktopAPI.ReadAttention(...args))
      : Promise.reject(new Error("个人关注清单仅在原生桌面端提供。")),
  nativeSignalReviewAvailable: (): boolean => bridgeMode() === "wails",
  readSignalReviewChoices: (id: string): Promise<NativeSignalReviewChoices> =>
    nativeSignalReviewCall(() => DesktopAPI.ReadSignalReviewChoices(id)),
  reviewSignalNative: (request: NativeSignalReviewRequest): Promise<NativeSignalReview> =>
    nativeSignalReviewCall(() => DesktopAPI.ReviewSignalNative(request)),
  signalDecisionStatusNative: (request: NativeSignalReviewRequest): Promise<NativeSignalDecisionStatus> =>
    nativeSignalReviewCall(() => DesktopAPI.SignalDecisionStatusNative(request)),
  decideSignalNative: (request: NativeSignalDecisionRequest): Promise<NativeSignalDecisionPreview> =>
    nativeSignalReviewCall(() => DesktopAPI.DecideSignalNative(request)),
  readSignalSourceHintNative: (id: string, revision: number): Promise<NativeSignalSourceHint> =>
    nativeSignalReviewCall(() => DesktopAPI.ReadSignalSourceHintNative(id, revision)),
  readBoundSignalSourceNative: (request: NativeBoundSignalSourceRequest): Promise<NativeBoundSignalSourceExcerpt> =>
    nativeSignalReviewCall(() => DesktopAPI.ReadBoundSignalSourceNative(request)),
  prepareSignalFollowupNative: (request: NativeSignalFollowupRequest): Promise<NativeSignalFollowupView> =>
    nativeSignalReviewCall(() => DesktopAPI.PrepareSignalFollowupNative(request)),
  readSignalFollowupStatusNative: (id: string): Promise<NativeSignalFollowupView> =>
    nativeSignalReviewCall(() => DesktopAPI.ReadSignalFollowupStatusNative(id)),
  nativeDiscoveryReviewAvailable: (): boolean => bridgeMode() === "wails",
  readDiscoveryReportNative: (id: string): Promise<DiscoveryReviewView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ReadDiscoveryReportNative(id)),
  chooseDiscoveryNative: (request: NativeDiscoveryChoiceRequest): Promise<DiscoveryReviewView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ChooseDiscoveryNative(request)),
  previewDiscoveryAdoptionNative: (request: NativeDiscoveryAdoptionRequest): Promise<DiscoveryAdoptionPreview> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.PreviewDiscoveryAdoptionNative(request)),
  confirmDiscoveryAdoptionNative: (request: NativeDiscoveryAdoptionConfirmRequest): Promise<DiscoveryAdoptionView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ConfirmDiscoveryAdoptionNative(request)),
  readDiscoveryAdoptionStatusNative: (request: NativeDiscoveryAdoptionStatusRequest): Promise<DiscoveryAdoptionView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ReadDiscoveryAdoptionStatusNative(request)),
  nativeDiscoveryAdoptionHistoryAvailable: () => nativeBindingsAvailable("NativeDiscoveryAdoptionHistoryAvailable", "ListDiscoveryAdoptionHistoryNative"),
  discoveryAdoptionHistoryAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeDiscoveryAdoptionHistoryAvailable", "ListDiscoveryAdoptionHistoryNative")
      ? call(() => DesktopAPI.NativeDiscoveryAdoptionHistoryAvailable()) : Promise.resolve(false),
  listDiscoveryAdoptionHistoryNative: (...args: [NativeDiscoveryAdoptionHistoryRequest]): Promise<DiscoveryAdoptionHistory> =>
    call(() => DesktopAPI.ListDiscoveryAdoptionHistoryNative(...args)),
  readDiscoveryOutcomeNative: (request: NativeDiscoveryOutcomeStatusRequest): Promise<ExperimentOutcomeNativeView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ReadDiscoveryOutcomeNative(request)),
  previewDiscoveryOutcomeNative: (request: NativeDiscoveryOutcomeReviewRequest): Promise<ExperimentOutcomeReviewPreview> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.PreviewDiscoveryOutcomeNative(request)),
  confirmDiscoveryOutcomeNative: (request: NativeDiscoveryOutcomeConfirmRequest): Promise<ExperimentOutcomeNativeView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ConfirmDiscoveryOutcomeNative(request)),
  readSelectedDiscoveryChoicesNative: (request: NativeDiscoverySelectionChoicesRequest): Promise<DiscoveryEvidenceChoices> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ReadSelectedDiscoveryChoicesNative(request)),
  previewSelectedDiscoveryNative: (request: NativeSelectedDiscoveryPreviewRequest): Promise<DiscoveryOfflinePreview> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.PreviewSelectedDiscoveryNative(request)),
  reviewSelectedDiscoverySendPlanNative: (request: NativeDiscoverySendPlanRequest): Promise<DiscoverySendPlan> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ReviewSelectedDiscoverySendPlanNative(request)),
  nativeSelectedDiscoveryRunAvailable: (): boolean => bridgeMode() === "wails",
  confirmSelectedDiscoveryRunNative: (...args: [NativeSelectedDiscoveryRunRequest]): Promise<DiscoveryNativeRunView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ConfirmSelectedDiscoveryRunNative(...args)),
  readSelectedDiscoveryRunStatusNative: (...args: [string]): Promise<DiscoveryNativeRunView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.ReadSelectedDiscoveryRunStatusNative(...args)),
  requestSelectedDiscoveryRunStopNative: (...args: [NativeSelectedDiscoveryStopRequest]): Promise<DiscoveryNativeStopView> =>
    nativeDiscoveryReviewCall(() => DesktopAPI.RequestSelectedDiscoveryRunStopNative(...args)),
  nativeAssistantUserSetupAvailable: (): boolean => nativeBindingsAvailable("NativeAssistantUserSetupAvailable", "PreviewAssistantUserSetupNative", "ConfirmAssistantUserSetupNative", "ReadAssistantUserSetupStatusNative"),
  assistantUserSetupAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeAssistantUserSetupAvailable", "PreviewAssistantUserSetupNative", "ConfirmAssistantUserSetupNative", "ReadAssistantUserSetupStatusNative")
      ? call(() => DesktopAPI.NativeAssistantUserSetupAvailable()) : Promise.resolve(false),
  previewAssistantUserSetupNative: (...args: [NativeAssistantUserSetupRequest]): Promise<AssistantUserSetupPreview> =>
    call(() => DesktopAPI.PreviewAssistantUserSetupNative(...args)),
  confirmAssistantUserSetupNative: (...args: [NativeAssistantUserSetupConfirmRequest]): Promise<AssistantUserSetupReceipt> =>
    call(() => DesktopAPI.ConfirmAssistantUserSetupNative(...args)),
  readAssistantUserSetupStatusNative: (...args: [string]): Promise<AssistantUserSetupStatus> =>
    call(() => DesktopAPI.ReadAssistantUserSetupStatusNative(...args.map(config_digest => ({ config_digest })) as [NativeAssistantUserSetupStatusRequest])),
  nativeAssistantProbeAvailable: (): boolean => bridgeMode() === "wails",
  previewAssistantProbeNative: (...args: []): Promise<AssistantProbePlan> =>
    nativeAssistantProbeCall(() => DesktopAPI.PreviewAssistantProbeNative(...args)),
  confirmAssistantProbeNative: (...args: [NativeAssistantProbeConfirmRequest]): Promise<AssistantProbeReceipt> =>
    nativeAssistantProbeCall(() => DesktopAPI.ConfirmAssistantProbeNative(...args)),
  readAssistantProbeStatusNative: (...args: [string]): Promise<AssistantProbeReceipt> =>
    nativeAssistantProbeCall(() => DesktopAPI.ReadAssistantProbeStatusNative(...args)),
  nativeAssistantAdmissionAvailable: (): boolean => bridgeMode() === "wails",
  previewAssistantAdmissionNative: (...args: [string]): Promise<AssistantAdmissionPreview> =>
    nativeAssistantAdmissionCall(() => DesktopAPI.PreviewAssistantAdmissionNative(...args)),
  confirmAssistantAdmissionNative: (...args: [NativeAssistantAdmissionConfirmRequest]): Promise<AssistantAdmissionView> =>
    nativeAssistantAdmissionCall(() => DesktopAPI.ConfirmAssistantAdmissionNative(...args)),
  readAssistantAdmissionStatusNative: (...args: [string]): Promise<AssistantAdmissionView> =>
    nativeAssistantAdmissionCall(() => DesktopAPI.ReadAssistantAdmissionStatusNative(...args)),
  nativePublicSourceAvailable: (): boolean => nativeBindingsAvailable("PreviewPublicSourceNative", "ConfirmPublicSourceNative"),
  nativeSignalMandateAvailable: (): boolean => nativeBindingsAvailable("PreviewSignalMandateNative", "ConfirmSignalMandateNative", "ReadSignalMandateStatusNative"),
  nativePersonalChatWithMemoryAvailable: (): boolean => nativeBindingsAvailable("PreviewPersonalChatWithMemoryNative", "ConfirmPersonalChatWithMemoryNative", "ReadPersonalMemoryListNative", "ReadPersonalMemoryDetailNative", "ReadPersonalChatStatusNative", "RequestPersonalChatStopNative"),
  previewPersonalChatWithMemoryNative: (...args: [NativePersonalChatWithMemoryRequest]): Promise<NativePersonalChatWithMemoryPreview> =>
    nativePersonalChatCall(() => DesktopAPI.PreviewPersonalChatWithMemoryNative(...args)),
  confirmPersonalChatWithMemoryNative: (...args: [NativePersonalChatWithMemoryConfirmRequest]): Promise<NativePersonalChatView> =>
    nativePersonalChatCall(() => DesktopAPI.ConfirmPersonalChatWithMemoryNative(...args)),
  nativePersonalChatMemoryAvailable: (): boolean => nativeBindingsAvailable("PreviewPersonalChatMemoryNative", "ConfirmPersonalChatMemoryNative"),
  previewPersonalChatMemoryNative: (...args: [NativePersonalChatMemoryRequest]): Promise<NativePersonalChatMemoryPreview> =>
    nativePersonalChatCall(() => DesktopAPI.PreviewPersonalChatMemoryNative(...args)),
  confirmPersonalChatMemoryNative: (...args: [NativePersonalChatMemoryConfirmRequest]): Promise<NativePersonalChatMemoryReceipt> =>
    nativePersonalChatCall(() => DesktopAPI.ConfirmPersonalChatMemoryNative(...args)),
  nativePersonalChatHistoryAvailable: (): boolean => nativeBindingsAvailable("ListPersonalChatHistoryNative"),
  listPersonalChatHistoryNative: (...args: []): Promise<NativePersonalChatHistory> =>
    nativePersonalChatCall(() => DesktopAPI.ListPersonalChatHistoryNative(...args)),
  nativePersonalChatContinuationAvailable: (): boolean => nativeBindingsAvailable("ReadPersonalChatConversationNative", "PreviewPersonalChatContinuationNative", "ConfirmPersonalChatContinuationNative", "ReadPersonalChatTurnStatusNative", "RequestPersonalChatTurnStopNative"),
  readPersonalChatConversationNative: (...args: [string]): Promise<NativePersonalChatConversationView> =>
    nativePersonalChatCall(() => DesktopAPI.ReadPersonalChatConversationNative(...args)),
  previewPersonalChatContinuationNative: (...args: [NativePersonalChatContinuationRequest]): Promise<NativePersonalChatContinuationPreview> =>
    nativePersonalChatCall(() => DesktopAPI.PreviewPersonalChatContinuationNative(...args)),
  confirmPersonalChatContinuationNative: (...args: [NativePersonalChatContinuationConfirmRequest]): Promise<NativePersonalChatTurnView> =>
    nativePersonalChatCall(() => DesktopAPI.ConfirmPersonalChatContinuationNative(...args)),
  readPersonalChatTurnStatusNative: (...args: [NativePersonalChatTurnReadRequest]): Promise<NativePersonalChatTurnView> =>
    nativePersonalChatCall(() => DesktopAPI.ReadPersonalChatTurnStatusNative(...args)),
  requestPersonalChatTurnStopNative: (...args: [NativePersonalChatTurnStopRequest]): Promise<NativePersonalChatTurnView> =>
    nativePersonalChatCall(() => DesktopAPI.RequestPersonalChatTurnStopNative(...args)),
  nativePersonalChatAvailable: (): boolean => nativeBindingsAvailable("PreviewPersonalChatNative", "ConfirmPersonalChatNative", "ReadPersonalChatStatusNative", "RequestPersonalChatStopNative"),
  previewPersonalChatNative: (...args: [NativePersonalChatRequest]): Promise<NativePersonalChatPreview> =>
    nativePersonalChatCall(() => DesktopAPI.PreviewPersonalChatNative(...args)),
  confirmPersonalChatNative: (...args: [NativePersonalChatConfirmRequest]): Promise<NativePersonalChatView> =>
    nativePersonalChatCall(() => DesktopAPI.ConfirmPersonalChatNative(...args)),
  readPersonalChatStatusNative: (...args: [string]): Promise<NativePersonalChatView> =>
    nativePersonalChatCall(() => DesktopAPI.ReadPersonalChatStatusNative(...args)),
  requestPersonalChatStopNative: (...args: [NativePersonalChatStopRequest]): Promise<NativePersonalChatView> =>
    nativePersonalChatCall(() => DesktopAPI.RequestPersonalChatStopNative(...args)),
  nativePersonalTodoReminderAckAvailable: (): boolean => nativeBindingsAvailable("ReadPersonalTodoReminderAckStatusNative", "PreviewPersonalTodoReminderAckNative", "ConfirmPersonalTodoReminderAckNative", "ReadPersonalTodoReminderStatusNative"),
  readPersonalTodoReminderAckStatusNative: (...args: [NativeTodoReminderAckRequest]): Promise<NativeTodoReminderAckView> =>
    nativePersonalRecordsCall(() => DesktopAPI.ReadPersonalTodoReminderAckStatusNative(...args)),
  previewPersonalTodoReminderAckNative: (...args: [NativeTodoReminderAckPreviewRequest]): Promise<NativeTodoReminderAckPreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPersonalTodoReminderAckNative(...args)),
  confirmPersonalTodoReminderAckNative: (...args: [NativeTodoReminderAckConfirmRequest]): Promise<NativeTodoReminderAckReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmPersonalTodoReminderAckNative(...args)),
  nativePersonalTodoReminderHistoryAvailable: (): boolean => nativeTodoReminderHistoryBindingsAvailable(false),
  listPersonalTodoReminderHistoryNative: (...args: []): Promise<NativeTodoReminderHistory> =>
    nativePersonalRecordsCall(() => DesktopAPI.ListPersonalTodoReminderHistoryNative(...args)),
  nativePersonalTodoReminderWaitHistoryAvailable: (): boolean => nativeTodoReminderHistoryBindingsAvailable(true),
  listPersonalTodoReminderWaitHistoryNative: (...args: [string]): Promise<NativeTodoReminderWaitHistory> =>
    nativePersonalRecordsCall(() => DesktopAPI.ListPersonalTodoReminderWaitHistoryNative(...args)),
  nativePersonalTodoReminderBackgroundWaitAvailable: (): boolean =>
    nativeBindingsAvailable("NativePersonalTodoReminderBackgroundWaitAvailable", "PreviewPersonalTodoReminderBackgroundWaitNative", "StartPersonalTodoReminderBackgroundWaitNative", "ReadPersonalTodoReminderBackgroundWaitStatusNative", "ListPersonalTodoReminderBackgroundWaitHistoryNative", "ReadPersonalTodoReminderStatusNative"),
  personalTodoReminderBackgroundWaitAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativePersonalTodoReminderBackgroundWaitAvailable", "PreviewPersonalTodoReminderBackgroundWaitNative", "StartPersonalTodoReminderBackgroundWaitNative", "ReadPersonalTodoReminderBackgroundWaitStatusNative", "ListPersonalTodoReminderBackgroundWaitHistoryNative", "ReadPersonalTodoReminderStatusNative")
      ? call(() => DesktopAPI.NativePersonalTodoReminderBackgroundWaitAvailable()) : Promise.resolve(false),
  previewPersonalTodoReminderBackgroundWaitNative: (...args: [NativeTodoReminderBackgroundWaitRequest]): Promise<NativeTodoReminderBackgroundWaitPreview> =>
    call(() => DesktopAPI.PreviewPersonalTodoReminderBackgroundWaitNative(...args)),
  startPersonalTodoReminderBackgroundWaitNative: (...args: [NativeTodoReminderBackgroundWaitStartRequest]): Promise<NativeTodoReminderBackgroundWaitReceipt> =>
    call(() => DesktopAPI.StartPersonalTodoReminderBackgroundWaitNative(...args)),
  readPersonalTodoReminderBackgroundWaitStatusNative: (...args: [NativeTodoReminderBackgroundWaitStatusRequest]): Promise<NativeTodoReminderBackgroundWaitView> =>
    call(() => DesktopAPI.ReadPersonalTodoReminderBackgroundWaitStatusNative(...args)),
  listPersonalTodoReminderBackgroundWaitHistoryNative: (...args: [string]): Promise<NativeTodoReminderBackgroundWaitHistory> =>
    call(() => DesktopAPI.ListPersonalTodoReminderBackgroundWaitHistoryNative(...args)),
  nativePersonalTodoReminderWaitAvailable: (): boolean => nativeBindingsAvailable("PreviewPersonalTodoReminderWaitNative", "StartPersonalTodoReminderWaitNative", "ReadPersonalTodoReminderWaitStatusNative", "RequestPersonalTodoReminderWaitStopNative", "ReadPersonalTodoReminderStatusNative"),
  previewPersonalTodoReminderWaitNative: (...args: [NativeTodoReminderWaitRequest]): Promise<NativeTodoReminderWaitPreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPersonalTodoReminderWaitNative(...args)),
  startPersonalTodoReminderWaitNative: (...args: [NativeTodoReminderWaitStartRequest]): Promise<NativeTodoReminderWaitView> =>
    nativePersonalRecordsCall(() => DesktopAPI.StartPersonalTodoReminderWaitNative(...args)),
  readPersonalTodoReminderWaitStatusNative: (...args: [string]): Promise<NativeTodoReminderWaitView> =>
    nativePersonalRecordsCall(() => DesktopAPI.ReadPersonalTodoReminderWaitStatusNative(...args)),
  requestPersonalTodoReminderWaitStopNative: (...args: [NativeTodoReminderWaitStopRequest]): Promise<NativeTodoReminderWaitView> =>
    nativePersonalRecordsCall(() => DesktopAPI.RequestPersonalTodoReminderWaitStopNative(...args)),
  nativePersonalTodoReminderAvailable: (): boolean => nativeBindingsAvailable("PreviewPersonalTodoReminderNative", "ConfirmPersonalTodoReminderNative", "ReadPersonalTodoReminderStatusNative", "CheckPersonalTodoReminderNative", "ControlPersonalTodoReminderNative", "ListPersonalTodosNative", "ReadPersonalTodoStatusNative"),
  previewPersonalTodoReminderNative: (...args: [NativeTodoReminderRequest]): Promise<NativeTodoReminderPreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPersonalTodoReminderNative(...args)),
  confirmPersonalTodoReminderNative: (...args: [NativeTodoReminderConfirmRequest]): Promise<NativeTodoReminderView> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmPersonalTodoReminderNative(...args)),
  readPersonalTodoReminderStatusNative: (...args: [string]): Promise<NativeTodoReminderView> =>
    nativePersonalRecordsCall(() => DesktopAPI.ReadPersonalTodoReminderStatusNative(...args)),
  checkPersonalTodoReminderNative: (...args: [NativeTodoReminderCheckRequest]): Promise<NativeTodoReminderView> =>
    nativePersonalRecordsCall(() => DesktopAPI.CheckPersonalTodoReminderNative(...args)),
  controlPersonalTodoReminderNative: (...args: [NativeTodoReminderControlRequest]): Promise<NativeTodoReminderControlResult> =>
    nativePersonalRecordsCall(() => DesktopAPI.ControlPersonalTodoReminderNative(...args)),
  nativePersonalCalendarAvailable: (): boolean => nativeCalendarBindingsAvailable(),
  listPersonalCalendarNative: (...args: []): Promise<NativeCalendarList> =>
    nativePersonalRecordsCall(() => DesktopAPI.ListPersonalCalendarNative(...args)),
  readPersonalCalendarStatusNative: (...args: [string]): Promise<NativeCalendarStatusView> =>
    nativePersonalRecordsCall(() => DesktopAPI.ReadPersonalCalendarStatusNative(...args)),
  previewPersonalCalendarAddNative: (...args: [NativeCalendarAddRequest]): Promise<NativeCalendarAddPreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPersonalCalendarAddNative(...args)),
  confirmPersonalCalendarAddNative: (...args: [NativeCalendarAddConfirmRequest]): Promise<NativeCalendarChangeReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmPersonalCalendarAddNative(...args)),
  previewPersonalCalendarCancelNative: (...args: [NativeCalendarCancelRequest]): Promise<NativeCalendarCancelPreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPersonalCalendarCancelNative(...args)),
  confirmPersonalCalendarCancelNative: (...args: [NativeCalendarCancelConfirmRequest]): Promise<NativeCalendarChangeReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmPersonalCalendarCancelNative(...args)),
  nativePersonalCalendarRescheduleAvailable: (): boolean =>
    nativeBindingsAvailable("NativePersonalCalendarRescheduleAvailable", "PreviewPersonalCalendarRescheduleNative", "ConfirmPersonalCalendarRescheduleNative", "ReadPersonalCalendarRescheduleStatusNative", "ListPersonalCalendarNative"),
  personalCalendarRescheduleAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativePersonalCalendarRescheduleAvailable", "PreviewPersonalCalendarRescheduleNative", "ConfirmPersonalCalendarRescheduleNative", "ReadPersonalCalendarRescheduleStatusNative", "ListPersonalCalendarNative")
      ? call(() => DesktopAPI.NativePersonalCalendarRescheduleAvailable()) : Promise.resolve(false),
  previewPersonalCalendarRescheduleNative: (...args: [NativeCalendarRescheduleRequest]): Promise<NativeCalendarReschedulePreview> =>
    call(() => DesktopAPI.PreviewPersonalCalendarRescheduleNative(...args)),
  confirmPersonalCalendarRescheduleNative: (...args: [NativeCalendarRescheduleConfirmRequest]): Promise<NativeCalendarRescheduleReceipt> =>
    call(() => DesktopAPI.ConfirmPersonalCalendarRescheduleNative(...args)),
  readPersonalCalendarRescheduleStatusNative: (...args: [NativeCalendarRescheduleStatusRequest]): Promise<NativeCalendarRescheduleStatusView> =>
    call(() => DesktopAPI.ReadPersonalCalendarRescheduleStatusNative(...args)),
  nativePersonalTodosAvailable: (): boolean => nativeBindingsAvailable("ListPersonalTodosNative", "PreviewPersonalTodoAddNative", "ConfirmPersonalTodoAddNative", "PreviewPersonalTodoCompleteNative", "ConfirmPersonalTodoCompleteNative", "ReadPersonalTodoStatusNative"),
  listPersonalTodosNative: (...args: []): Promise<NativeTodoList> =>
    nativePersonalRecordsCall(() => DesktopAPI.ListPersonalTodosNative(...args)),
  previewPersonalTodoAddNative: (...args: [NativeTodoAddRequest]): Promise<NativeTodoAddPreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPersonalTodoAddNative(...args)),
  confirmPersonalTodoAddNative: (...args: [NativeTodoAddConfirmRequest]): Promise<NativeTodoChangeReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmPersonalTodoAddNative(...args)),
  previewPersonalTodoCompleteNative: (...args: [NativeTodoCompleteRequest]): Promise<NativeTodoCompletePreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPersonalTodoCompleteNative(...args)),
  confirmPersonalTodoCompleteNative: (...args: [NativeTodoCompleteConfirmRequest]): Promise<NativeTodoChangeReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmPersonalTodoCompleteNative(...args)),
  readPersonalTodoStatusNative: (...args: [string]): Promise<NativeTodoStatusView> =>
    nativePersonalRecordsCall(() => DesktopAPI.ReadPersonalTodoStatusNative(...args)),
  nativeSignalBackgroundWatchAvailable: (): boolean =>
    nativeBindingsAvailable("NativeSignalBackgroundWatchAvailable", "PreviewSignalBackgroundWatchNative", "StartSignalBackgroundWatchNative", "ReadSignalBackgroundWatchStatusNative", "ListSignalBackgroundWatchHistoryNative", "ReadSignalMandateStatusNative"),
  signalBackgroundWatchAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeSignalBackgroundWatchAvailable", "PreviewSignalBackgroundWatchNative", "StartSignalBackgroundWatchNative", "ReadSignalBackgroundWatchStatusNative", "ListSignalBackgroundWatchHistoryNative", "ReadSignalMandateStatusNative")
      ? call(() => DesktopAPI.NativeSignalBackgroundWatchAvailable()) : Promise.resolve(false),
  previewSignalBackgroundWatchNative: (...args: [NativeSignalBackgroundWatchRequest]): Promise<NativeSignalBackgroundWatchPreview> =>
    call(() => DesktopAPI.PreviewSignalBackgroundWatchNative(...args)),
  startSignalBackgroundWatchNative: (...args: [NativeSignalBackgroundWatchStartRequest]): Promise<NativeSignalBackgroundWatchReceipt> =>
    call(() => DesktopAPI.StartSignalBackgroundWatchNative(...args)),
  readSignalBackgroundWatchStatusNative: (...args: [NativeSignalBackgroundWatchStatusRequest]): Promise<NativeSignalBackgroundWatchView> =>
    call(() => DesktopAPI.ReadSignalBackgroundWatchStatusNative(...args)),
  listSignalBackgroundWatchHistoryNative: (...args: []): Promise<NativeSignalBackgroundWatchHistory> =>
    call(() => DesktopAPI.ListSignalBackgroundWatchHistoryNative(...args)),
  nativeSignalWatchHistoryAvailable: (): boolean => nativeBindingsAvailable("ListSignalWatchHistoryNative", "ReadSignalWatchStatusNative"),
  listSignalWatchHistoryNative: (...args: []): Promise<NativeSignalWatchHistory> =>
    nativeSignalReviewCall(() => DesktopAPI.ListSignalWatchHistoryNative(...args)),
  nativeSignalWatchAvailable: (): boolean => nativeBindingsAvailable("PreviewSignalWatchNative", "StartSignalWatchNative", "RequestSignalWatchStopNative", "ReadSignalWatchStatusNative", "ReadSignalMandateStatusNative"),
  previewSignalWatchNative: (...args: [NativeSignalWatchRequest]): Promise<NativeSignalWatchPreview> =>
    nativeSignalReviewCall(() => DesktopAPI.PreviewSignalWatchNative(...args)),
  startSignalWatchNative: (...args: [NativeSignalWatchStartRequest]): Promise<NativeSignalWatchView> =>
    nativeSignalReviewCall(() => DesktopAPI.StartSignalWatchNative(...args)),
  requestSignalWatchStopNative: (...args: [NativeSignalWatchStopRequest]): Promise<NativeSignalWatchView> =>
    nativeSignalReviewCall(() => DesktopAPI.RequestSignalWatchStopNative(...args)),
  readSignalWatchStatusNative: (...args: [string]): Promise<NativeSignalWatchView> =>
    nativeSignalReviewCall(() => DesktopAPI.ReadSignalWatchStatusNative(...args)),
  nativeSignalBaselineAvailable: (): boolean => nativeBindingsAvailable("ReadSignalSourceHintNative", "ReadSignalMandateStatusNative", "PreviewSignalBaselineNative", "ConfirmSignalBaselineNative"),
  previewSignalBaselineNative: (...args: [NativeSignalBaselineRequest]): Promise<NativeSignalBaselinePreview> =>
    nativeSignalReviewCall(() => DesktopAPI.PreviewSignalBaselineNative(...args)),
  confirmSignalBaselineNative: (...args: [NativeSignalBaselineConfirmRequest]): Promise<NativeSignalBaselineReceipt> =>
    nativeSignalReviewCall(() => DesktopAPI.ConfirmSignalBaselineNative(...args)),
  nativeSignalChangeSourceAvailable: (): boolean => nativeBindingsAvailable("ReadSignalSourceHintNative", "PreviewSignalChangeSourceNative", "ConfirmSignalChangeSourceNative"),
  previewSignalChangeSourceNative: (...args: [NativeSignalChangeSourceRequest]): Promise<NativeSignalChangeSourcePreview> =>
    nativeSignalReviewCall(() => DesktopAPI.PreviewSignalChangeSourceNative(...args)),
  confirmSignalChangeSourceNative: (...args: [NativeSignalChangeSourceConfirmRequest]): Promise<NativeSignalChangeSourceReceipt> =>
    nativeSignalReviewCall(() => DesktopAPI.ConfirmSignalChangeSourceNative(...args)),
  nativeSignalMandateControlAvailable: (): boolean => nativeBindingsAvailable("TickSignalMandateNative", "ControlSignalMandateNative", "ReadSignalMandateStatusNative"),
  tickSignalMandateNative: (...args: [NativeSignalTrackCheckRequest]): Promise<NativeSignalTrackActionReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.TickSignalMandateNative(...args)),
  controlSignalMandateNative: (...args: [NativeSignalTrackControlRequest]): Promise<NativeSignalTrackActionReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.ControlSignalMandateNative(...args)),
  previewPublicSourceNative: (...args: [NativePublicSourceRequest]): Promise<NativePublicSourcePreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPublicSourceNative(...args)),
  confirmPublicSourceNative: (...args: [NativePublicSourceConfirmRequest]): Promise<NativePublicSourceReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmPublicSourceNative(...args)),
  previewSignalMandateNative: (...args: [NativeSignalTrackRequest]): Promise<NativeSignalTrackPreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewSignalMandateNative(...args)),
  confirmSignalMandateNative: (...args: [NativeSignalTrackConfirmRequest]): Promise<NativeSignalTrackView> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmSignalMandateNative(...args)),
  readSignalMandateStatusNative: (...args: [string]): Promise<NativeSignalTrackView> =>
    nativePersonalRecordsCall(() => DesktopAPI.ReadSignalMandateStatusNative(...args)),
  nativePersonalRecordsAvailable: (): boolean => bridgeMode() === "wails",
  readPersonalMemoryListNative: (...args: [PersonalMemoryRole]): Promise<PersonalMemoryList> =>
    nativePersonalRecordsCall(() => DesktopAPI.ReadPersonalMemoryListNative(...args)),
  readPersonalMemoryDetailNative: (...args: [PersonalMemoryDetailRequest]): Promise<PersonalMemoryDetail> =>
    nativePersonalRecordsCall(() => DesktopAPI.ReadPersonalMemoryDetailNative(...args)),
  previewPersonalMemoryChangeNative: (...args: [PersonalMemoryChangeRequest]): Promise<PersonalMemoryChangePreview> =>
    nativePersonalRecordsCall(() => DesktopAPI.PreviewPersonalMemoryChangeNative(...args)),
  confirmPersonalMemoryChangeNative: (...args: [NativePersonalMemoryConfirmRequest]): Promise<PersonalMemoryChangeReceipt> =>
    nativePersonalRecordsCall(() => DesktopAPI.ConfirmPersonalMemoryChangeNative(...args)),
  listSideDiscussions: (request: SideDiscussionRequest): Promise<string[]> =>
    call(() => DesktopAPI.ListSideDiscussions(request)),
  sideDiscussionHistory: (request: SideDiscussionRequest): Promise<RunHistoryView[]> =>
    call(() => DesktopAPI.SideDiscussionHistory(request)),
  inspectSideDiscussion: (request: SideDiscussionRequest): Promise<SideDiscussionRun> =>
    call(() => DesktopAPI.InspectSideDiscussion(request)),
  startSideDiscussion: (request: SideDiscussionRequest): Promise<SideDiscussionJob> =>
    call(() => DesktopAPI.StartSideDiscussion(request)),
  sideDiscussionJobStatus: (request: SideDiscussionRequest): Promise<SideDiscussionJob> =>
    call(() => DesktopAPI.SideDiscussionJobStatus(request)),
  cancelSideDiscussion: (request: SideDiscussionRequest): Promise<SideDiscussionJob> =>
    call(() => DesktopAPI.CancelSideDiscussion(request)),
  previewSideDiscussionMerge: (request: SideDiscussionRequest): Promise<SideDiscussionMergePreview> =>
    call(() => DesktopAPI.PreviewSideDiscussionMerge(request)),
  mergeSideDiscussion: (request: SideDiscussionRequest): Promise<SideDiscussionMergeStatus> =>
    call(() => DesktopAPI.MergeSideDiscussion(request)),
  sideDiscussionMergeReceipt: (request: SideDiscussionRequest): Promise<SideDiscussionMergeStatus> =>
    call(() => DesktopAPI.SideDiscussionMergeReceipt(request)),
  readScheduleDetail: (request: ScheduleDetailRequest): Promise<ScheduleDetailView> =>
    call(() => DesktopAPI.ReadScheduleDetail(request)),
  readScheduleContinuation: (request: ScheduleDetailRequest): Promise<ScheduleContinuationView> =>
    call(() => DesktopAPI.ReadScheduleContinuation(request)),
  confirmScheduleContinuation: (request: ScheduleContinuationRequest): Promise<ScheduleContinuationView> =>
    call(() => DesktopAPI.ConfirmScheduleContinuation(request)),
  revokeScheduleContinuation: (request: ScheduleContinuationRequest): Promise<ScheduleContinuationView> =>
    call(() => DesktopAPI.RevokeScheduleContinuation(request)),
  runScheduleContinuation: (request: ScheduleContinuationRequest): Promise<WorkflowControlResult> =>
    call(() => DesktopAPI.RunScheduleContinuation(request)),
  previewWorkflowBuilderSource: (request: BuilderSourceReviewRequest): Promise<BuilderSourceReviewView> =>
    call(() => DesktopAPI.PreviewWorkflowBuilderSource(request)),
  generateWorkflowBuilderSource: (request: BuilderSourceGenerateRequest): Promise<BuilderSourceGenerateView> =>
    call(() => DesktopAPI.GenerateWorkflowBuilderSource(request)),
  previewWorkflowBuilderCandidate: (request: BuilderCandidatePreviewRequest): Promise<BuilderCandidateView> =>
    call(() => DesktopAPI.PreviewWorkflowBuilderCandidate(request)),
  saveWorkflowBuilderCandidate: (request: BuilderCandidateSaveRequest): Promise<BuilderReviewView> =>
    call(() => DesktopAPI.SaveWorkflowBuilderCandidate(request)),
  readWorkflowBuilderReview: (request: BuilderReviewLookup): Promise<BuilderReviewView> =>
    call(() => DesktopAPI.ReadWorkflowBuilderReview(request)),
  rehearseWorkflowBuilderTiming: (request: BuilderRehearsalRequest): Promise<BuilderRehearsalView> =>
    call(() => DesktopAPI.RehearseWorkflowBuilderTiming(request)),
  previewWorkflowBuilderTiming: (request: BuilderTimingReviewRequest): Promise<BuilderTimingReviewView> =>
    call(() => DesktopAPI.PreviewWorkflowBuilderTiming(request)),
  previewStudioBuilderData: (request: BuilderDataRunRequest): Promise<BuilderDataReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderData(request)),
  runStudioBuilderData: (request: BuilderDataRunConfirmation): Promise<BuilderDataExecution> =>
    call(() => DesktopAPI.RunStudioBuilderData(request)),
  previewStudioBuilderDataSeries: (request: BuilderDataSeriesRunRequest): Promise<BuilderDataSeriesRunPreview> =>
    call(() => DesktopAPI.PreviewStudioBuilderDataSeries(request)),
  startStudioBuilderDataSeries: (request: BuilderDataSeriesRunConfirmation): Promise<BuilderDataSeriesControlView> =>
    call(() => DesktopAPI.StartStudioBuilderDataSeries(request)),
  observeStudioBuilderDataSeries: (request: BuilderDataSeriesRequest): Promise<BuilderDataSeriesControlView> =>
    call(() => DesktopAPI.ObserveStudioBuilderDataSeries(request)),
  cancelStudioBuilderDataSeries: (request: BuilderDataSeriesControlRequest): Promise<BuilderDataSeriesControlView> =>
    call(() => DesktopAPI.CancelStudioBuilderDataSeries(request)),
  previewStudioBuilderAgentSeries: (request: BuilderAgentSeriesRequest): Promise<BuilderAgentSeriesPreview> =>
    call(() => DesktopAPI.PreviewStudioBuilderAgentSeries(request)),
  startStudioBuilderAgentSeries: (request: BuilderAgentSeriesConfirmation): Promise<BuilderAgentSeriesStatus> =>
    call(() => DesktopAPI.StartStudioBuilderAgentSeries(request)),
  observeStudioBuilderAgentSeries: (workspace: string): Promise<BuilderAgentSeriesStatus> =>
    call(() => DesktopAPI.ObserveStudioBuilderAgentSeries({ workspace })),
  cancelStudioBuilderAgentSeries: (request: BuilderAgentSeriesControlRequest): Promise<BuilderAgentSeriesStatus> =>
    call(() => DesktopAPI.CancelStudioBuilderAgentSeries(request)),
  previewStudioBuilderAgent: (request: BuilderAgentRequest): Promise<BuilderAgentReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderAgent(request)),
  startStudioBuilderAgent: (request: BuilderAgentConfirmation): Promise<StudioBuilderAgentResult> =>
    call(() => DesktopAPI.StartStudioBuilderAgent(request)),
  previewStudioBuilderModelData: (request: BuilderDataRunRequest): Promise<BuilderModelDataReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderModelData(request)),
  previewStudioStructuredBuilderModelData: (request: BuilderDataRunRequest): Promise<BuilderModelDataReview> =>
    call(() => DesktopAPI.PreviewStudioStructuredBuilderModelData(request)),
  runStudioStructuredBuilderModelData: (request: BuilderModelDataConfirmation): Promise<BuilderModelDataExecution> =>
    call(() => DesktopAPI.RunStudioStructuredBuilderModelData(request)),
  runStudioBuilderModelData: (request: BuilderModelDataConfirmation): Promise<BuilderModelDataExecution> =>
    call(() => DesktopAPI.RunStudioBuilderModelData(request)),
  previewStudioBuilderModelAttempt: (request: BuilderModelAttemptPreviewRequest): Promise<BuilderModelAttemptReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderModelAttempt(request)),
  runStudioBuilderModelAttempt: (request: BuilderModelAttemptConfirmation): Promise<BuilderModelDataExecution> =>
    call(() => DesktopAPI.RunStudioBuilderModelAttempt(request)),
  saveStudioBuilderModelArtifact: (request: SaveBuilderModelArtifactRequest): Promise<BuilderModelArtifactRef> =>
    call(() => DesktopAPI.SaveStudioBuilderModelArtifact(request)),
  readStudioBuilderModelArtifact: (request: ReadBuilderModelArtifactRequest): Promise<BuilderModelArtifact> =>
    call(() => DesktopAPI.ReadStudioBuilderModelArtifact(request)),
  previewStudioBuilderArtifactInput: (request: BuilderArtifactInputRequest): Promise<BuilderArtifactInputReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderArtifactInput(request)),
  runStudioBuilderArtifactInput: (request: BuilderArtifactInputConfirmation): Promise<BuilderArtifactInputExecution> =>
    call(() => DesktopAPI.RunStudioBuilderArtifactInput(request)),
  previewStudioBuilderArtifactModelInput: (request: BuilderArtifactInputRequest): Promise<BuilderArtifactModelReview> =>
    call(() => DesktopAPI.PreviewStudioBuilderArtifactModelInput(request)),
  runStudioBuilderArtifactModelInput: (request: BuilderArtifactInputConfirmation): Promise<BuilderModelDataExecution> =>
    call(() => DesktopAPI.RunStudioBuilderArtifactModelInput(request)),
  readStudioBuilderModelAttempt: (request: BuilderModelAttemptRequest): Promise<BuilderModelAttemptResult> =>
    call(() => DesktopAPI.ReadStudioBuilderModelAttempt(request)),
  readBuilderDataSeriesStatus: (request: BuilderDataSeriesRequest): Promise<BuilderDataSeriesDesktopView> =>
    call(() => DesktopAPI.ReadBuilderDataSeriesStatus(request)),
  previewRecurringAutomation: (request: RecurringScheduleRequest): Promise<RecurringScheduleDesktopView> =>
    call(() => DesktopAPI.PreviewRecurringAutomation(request)),
  confirmRecurringAutomation: (request: RecurringScheduleRequest): Promise<RecurringScheduleDesktopView> =>
    call(() => DesktopAPI.ConfirmRecurringAutomation(request)),
  readRecurringAutomation: (request: RecurringScheduleLookup): Promise<RecurringScheduleDesktopView> =>
    call(() => DesktopAPI.ReadRecurringAutomation(request)),
  reviewRecurringAutomationStart: (request: RecurringScheduleLookup): Promise<RecurringStartReview> =>
    call(() => DesktopAPI.ReviewRecurringAutomationStart(request)),
  startRecurringAutomationForeground: (request: RecurringAutomationStartRequest): Promise<RecurringAutomationControlView> =>
    call(() => DesktopAPI.StartRecurringAutomationForeground(request)),
  observeRecurringAutomationForeground: (request: RecurringScheduleLookup): Promise<RecurringAutomationControlView> =>
    call(() => DesktopAPI.ObserveRecurringAutomationForeground(request)),
  cancelRecurringAutomationForeground: (request: RecurringAutomationStartRequest): Promise<RecurringAutomationControlView> =>
    call(() => DesktopAPI.CancelRecurringAutomationForeground(request)),
  readRecurringAutomationSlot: (request: RecurringSlotResultRequest): Promise<RecurringSlotResultView> =>
    call(() => DesktopAPI.ReadRecurringAutomationSlot(request)),
  revokeRecurringAutomation: (request: RecurringScheduleLookup): Promise<RecurringScheduleDesktopView> =>
    call(() => DesktopAPI.RevokeRecurringAutomation(request)),
  listScheduleRegistrations: (request: ScheduleCatalogRequest): Promise<ScheduleCatalogPage> =>
    call(() => DesktopAPI.ListScheduleRegistrations(request)),
  prepareReviewedTaskPlan: (request: ReviewedTaskPlanPrepareRequest): Promise<ReviewedTaskPlanPrepareReceipt> =>
    call(() => DesktopAPI.PrepareReviewedTaskPlan(request)),
  nativeInitialGoalHandoffAvailable: () => bridgeMode() === "wails",
  buildInitialGoalHandoff: (request: InitialGoalHandoffRequest): Promise<InitialGoalHandoffView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.BuildInitialGoalHandoff(request))
      : Promise.reject(new Error("生成目标交接仅在原生 Studio 可用。")),
  inspectGoalHandoff: (request: GoalHandoffInspectionRequest): Promise<GoalHandoffInspection> =>
    call(() => DesktopAPI.InspectGoalHandoff(request)),
  nativeGoalRemainingCheckAvailable: () => bridgeMode() === "wails",
  checkGoalHandoffRemaining: (request: GoalHandoffInspectionRequest): Promise<GoalHandoffRemainingView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.CheckGoalHandoffRemaining(request))
      : Promise.reject(new Error("后续计划锚点核对仅在原生 Studio 可用。")),
  nativeGoalDraftAvailable: () => bridgeMode() === "wails",
  previewGoalBatchDraft: (request: GoalBatchDraftRequest): Promise<GoalBatchDraftView> =>
    call(() => DesktopAPI.PreviewGoalBatchDraft(request)),
  readPreparedTaskBinding: (request: PreparedTaskBindingReviewRequest): Promise<PreparedTaskBindingReview> =>
    call(() => DesktopAPI.ReadPreparedTaskBinding(request)),
  readSavedTaskPlanReview: (request: SavedTaskPlanReviewRequest): Promise<SavedTaskPlanReviewView> =>
    call(() => DesktopAPI.ReadSavedTaskPlanReview(request)),
  saveReviewedTaskPlan: (request: ReviewedTaskPlanSaveRequest): Promise<ReviewedTaskPlanSaveReceipt> =>
    call(() => DesktopAPI.SaveReviewedTaskPlan(request)),
  previewPlannerCandidate: (request: TaskPlannerCandidateRequest): Promise<TaskPlannerCandidateView> =>
    call(() => DesktopAPI.PreviewPlannerCandidate(request)),
  previewTaskPlan: (request: TaskPlanRevisionPreviewRequest): Promise<TaskPlanPreviewView> =>
    call(() => DesktopAPI.PreviewTaskPlan(request)),
  taskCreationAvailable: () => bridgeMode() === "wails" || bridgeMode() === "http",
  createTask: (request: TaskCreateRequest): Promise<TaskCreateReceipt> =>
    bridgeMode() === "wails" || bridgeMode() === "http" ? call(() => DesktopAPI.CreateTask(request))
      : Promise.reject(new Error("当前连接不支持创建持久任务。")),
  listTasks: (request: TaskListRequest): Promise<TaskListPage> =>
    call(() => DesktopAPI.ListTasks(request)),
  getTask: (request: TaskContextReadRequest): Promise<TaskDetail> => {
    // 保留发出请求时的原编号和路径。工作区规范路径只由 App 解析，
    // 此处不对路径猜测哈希，也不把合法的新修订当成错对象。
    const original = { ...request };
    const expectedID = original.task_id;
    return call(async () => {
      const detail = await DesktopAPI.GetTask(original);
      if (!detail || typeof detail !== "object" || typeof detail.id !== "string" ||
          !expectedID || detail.id !== expectedID ||
          !Number.isSafeInteger(detail.revision) || detail.revision < 1 ||
          (Object.prototype.hasOwnProperty.call(detail, "workspace_hash") &&
            (typeof detail.workspace_hash !== "string" || detail.workspace_hash.length !== 71 ||
              !/^sha256:[a-f0-9]{64}$/u.test(detail.workspace_hash)))) {
        throw new Error("任务回执与原编号不一致或格式无法核对。");
      }
      return detail;
    });
  },
  // 可用性探测只核宿主与平台，不读取任何工作区；核对调用另行点击。
  nativeTaskDeliveryCheckAvailable: () => nativeBindingsAvailable("NativeTaskDeliveryCheckAvailable", "CheckTaskDeliveryNative"),
  taskDeliveryCheckAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeTaskDeliveryCheckAvailable", "CheckTaskDeliveryNative")
      ? call(() => DesktopAPI.NativeTaskDeliveryCheckAvailable()) : Promise.resolve(false),
  checkTaskDeliveryNative: (...args: [NativeTaskDeliveryCheckRequest]): Promise<NativeTaskDeliveryCheck> =>
    call(() => DesktopAPI.CheckTaskDeliveryNative(...args)),
  nativeTaskDeliveryManagedSkillsAvailable: () => nativeBindingsAvailable("NativeTaskDeliveryManagedSkillsAvailable", "CheckTaskDeliveryManagedSkillsNative"),
  taskDeliveryManagedSkillsAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeTaskDeliveryManagedSkillsAvailable", "CheckTaskDeliveryManagedSkillsNative")
      ? call(() => DesktopAPI.NativeTaskDeliveryManagedSkillsAvailable()) : Promise.resolve(false),
  checkTaskDeliveryManagedSkillsNative: (...args: [NativeTaskDeliveryManagedSkillsRequest]): Promise<NativeTaskDeliveryManagedSkillsCheck> =>
    call(() => DesktopAPI.CheckTaskDeliveryManagedSkillsNative(...args)),
  // 仅本机原始创建事件的历史记录，不读取当前记忆或触发执行。
  nativeGoalWorkerMemoryReceiptAvailable: () => nativeBindingsAvailable("NativeGoalWorkerMemoryReceiptAvailable", "ReadGoalWorkerMemoryReceiptNative"),
  goalWorkerMemoryReceiptAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeGoalWorkerMemoryReceiptAvailable", "ReadGoalWorkerMemoryReceiptNative")
      ? call(() => DesktopAPI.NativeGoalWorkerMemoryReceiptAvailable()) : Promise.resolve(false),
  readGoalWorkerMemoryReceiptNative: (...args: [NativeGoalWorkerMemoryReceiptRequest]): Promise<GoalWorkerMemoryReceipt> =>
    call(() => DesktopAPI.ReadGoalWorkerMemoryReceiptNative(...args)),
  nativeGoalWorkerMemoryStartAvailable: () => nativeBindingsAvailable("NativeGoalWorkerMemoryStartAvailable", "PreviewGoalWorkerMemoryStartNative", "ConfirmGoalWorkerMemoryStartNative"),
  goalWorkerMemoryStartAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeGoalWorkerMemoryStartAvailable", "PreviewGoalWorkerMemoryStartNative", "ConfirmGoalWorkerMemoryStartNative")
      ? call(() => DesktopAPI.NativeGoalWorkerMemoryStartAvailable()) : Promise.resolve(false),
  previewGoalWorkerMemoryStartNative: (...args:[NativeGoalWorkerMemoryStartRequest]): Promise<GoalWorkerMemoryStartReview> =>
    call(() => DesktopAPI.PreviewGoalWorkerMemoryStartNative(...args)),
  confirmGoalWorkerMemoryStartNative: (...args:[NativeGoalWorkerMemoryStartConfirmRequest]): Promise<NativeGoalWorkerMemoryStartAck> =>
    call(() => DesktopAPI.ConfirmGoalWorkerMemoryStartNative(...args)),
  nativePreparedTaskSkillStartAvailable: () => nativeBindingsAvailable("ListSkills", "NativePreparedTaskSkillStartAvailable", "PreviewPreparedTaskSkillStartNative", "ConfirmPreparedTaskSkillStartNative"),
  preparedTaskSkillStartAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("ListSkills", "NativePreparedTaskSkillStartAvailable", "PreviewPreparedTaskSkillStartNative", "ConfirmPreparedTaskSkillStartNative")
      ? call(() => DesktopAPI.NativePreparedTaskSkillStartAvailable()) : Promise.resolve(false),
  previewPreparedTaskSkillStartNative: (...args: [NativePreparedTaskSkillStartRequest]): Promise<PreparedTaskSkillStartReview> =>
    call(() => DesktopAPI.PreviewPreparedTaskSkillStartNative(...args)),
  confirmPreparedTaskSkillStartNative: (...args: [NativePreparedTaskSkillStartConfirmRequest]): Promise<NativePreparedTaskSkillStartAck> =>
    call(() => DesktopAPI.ConfirmPreparedTaskSkillStartNative(...args)),
  nativeWorkspaceSkillCandidateReviewAvailable: () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateReviewAvailable", "ReviewWorkspaceSkillCandidateNative"),
  workspaceSkillCandidateReviewAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeWorkspaceSkillCandidateReviewAvailable", "ReviewWorkspaceSkillCandidateNative")
      ? call(() => DesktopAPI.NativeWorkspaceSkillCandidateReviewAvailable()) : Promise.resolve(false),
  reviewWorkspaceSkillCandidateNative: (...args: [NativeWorkspaceSkillCandidateReviewRequest]): Promise<WorkspaceSkillCandidateReview> =>
    call(() => DesktopAPI.ReviewWorkspaceSkillCandidateNative(...args)),
  nativeWorkspaceSkillCandidateInstallAvailable: () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateInstallAvailable", "InstallWorkspaceSkillCandidateDisabledNative", "ReadWorkspaceSkillCandidateInstallNative"),
  workspaceSkillCandidateInstallAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeWorkspaceSkillCandidateInstallAvailable", "InstallWorkspaceSkillCandidateDisabledNative", "ReadWorkspaceSkillCandidateInstallNative")
      ? call(() => DesktopAPI.NativeWorkspaceSkillCandidateInstallAvailable()) : Promise.resolve(false),
  installWorkspaceSkillCandidateDisabledNative: (...args: [NativeWorkspaceSkillCandidateInstallRequest]): Promise<NativeWorkspaceSkillCandidateInstallAck> =>
    call(() => DesktopAPI.InstallWorkspaceSkillCandidateDisabledNative(...args)),
  readWorkspaceSkillCandidateInstallNative: (...args: [NativeWorkspaceSkillCandidateInstallReadRequest]): Promise<WorkspaceSkillCandidateInstallObservation> =>
    call(() => DesktopAPI.ReadWorkspaceSkillCandidateInstallNative(...args)),
  nativeWorkspaceSkillCandidateEnableAvailable: () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateEnableAvailable", "EnableWorkspaceSkillCandidateNative", "ReadWorkspaceSkillCandidateInstallNative"),
  workspaceSkillCandidateEnableAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeWorkspaceSkillCandidateEnableAvailable", "EnableWorkspaceSkillCandidateNative", "ReadWorkspaceSkillCandidateInstallNative")
      ? call(() => DesktopAPI.NativeWorkspaceSkillCandidateEnableAvailable()) : Promise.resolve(false),
  enableWorkspaceSkillCandidateNative: (...args: [NativeWorkspaceSkillCandidateEnableRequest]): Promise<NativeWorkspaceSkillCandidateEnableAck> =>
    call(() => DesktopAPI.EnableWorkspaceSkillCandidateNative(...args)),
  nativeWorkspaceSkillCandidateSourceReviewAvailable: () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateSourceReviewAvailable", "ReviewWorkspaceSkillCandidateSourceNative"),
  workspaceSkillCandidateSourceReviewAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeWorkspaceSkillCandidateSourceReviewAvailable", "ReviewWorkspaceSkillCandidateSourceNative")
      ? call(() => DesktopAPI.NativeWorkspaceSkillCandidateSourceReviewAvailable()) : Promise.resolve(false),
  reviewWorkspaceSkillCandidateSourceNative: (...args: [NativeWorkspaceSkillCandidateSourceReviewRequest]): Promise<WorkspaceSkillCandidateSourceReview> =>
    call(() => DesktopAPI.ReviewWorkspaceSkillCandidateSourceNative(...args)),
  nativeWorkspaceSkillCandidateDisableAvailable: () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateDisableAvailable", "DisableWorkspaceSkillCandidateNative", "ReadWorkspaceSkillCandidateInstallNative"),
  workspaceSkillCandidateDisableAvailable: (): Promise<boolean> =>
    nativeBindingsAvailable("NativeWorkspaceSkillCandidateDisableAvailable", "DisableWorkspaceSkillCandidateNative", "ReadWorkspaceSkillCandidateInstallNative")
      ? call(() => DesktopAPI.NativeWorkspaceSkillCandidateDisableAvailable()) : Promise.resolve(false),
  disableWorkspaceSkillCandidateNative: (...args: [NativeWorkspaceSkillCandidateDisableRequest]): Promise<NativeWorkspaceSkillCandidateDisableAck> =>
    call(() => DesktopAPI.DisableWorkspaceSkillCandidateNative(...args)),
  startPreparedTask: (request: PreparedTaskFirstStartRequest): Promise<TaskControlResult> =>
    call(() => DesktopAPI.StartPreparedTask(request)),
  nativeDecisionAcceptanceAvailable: () => bridgeMode() === "wails",
  decisionAcceptanceAvailable: (): Promise<boolean> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.DecisionAcceptanceAvailable()) : Promise.resolve(false),
  readDecisionAcceptance: (request: DecisionAcceptanceBundleRequest): Promise<DecisionAcceptanceView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadDecisionAcceptance(request))
      : Promise.reject(new Error("当前连接不支持团队专属验收。")),
  acceptDecisionAndComplete: (request: DecisionAcceptanceCommitRequest): Promise<DecisionAcceptanceView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.AcceptDecisionAndComplete(request))
      : Promise.reject(new Error("当前连接不支持团队专属验收。")),
  nativeBoundedConsentAvailable: () => bridgeMode() === "wails",
  readNativeBoundedAcceptance: (request: NativeBoundedRunReadRequest): Promise<NativeBoundedAcceptanceView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadNativeBoundedAcceptance(request)) : Promise.reject(new Error("当前连接不支持本机限定验收。")),
  acceptNativeBoundedTask: (request: NativeBoundedAcceptanceRequest): Promise<NativeBoundedAcceptanceView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.AcceptNativeBoundedTask(request)) : Promise.reject(new Error("当前连接不支持本机限定验收。")),
  readNativeBoundedRun: (request: NativeBoundedRunReadRequest): Promise<NativeBoundedRunView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadNativeBoundedRun(request)) : Promise.reject(new Error("当前连接不支持本机限定运行。")),
  startNativeBoundedRun: (request: NativeBoundedRunStartRequest): Promise<NativeBoundedRunAck> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.StartNativeBoundedRun(request)) : Promise.reject(new Error("当前连接不支持本机限定运行。")),
  stopNativeBoundedRun: (request: NativeBoundedRunReadRequest): Promise<NativeBoundedRunAck> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.StopNativeBoundedRun(request)) : Promise.reject(new Error("当前连接不支持本机限定运行。")),
  boundedConsentAvailable: (): Promise<boolean> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.NativeBoundedConsentAvailable()) : Promise.resolve(false),
  reviewNativeBoundedPreparation: (request: NativeBoundedPreparationRequest): Promise<NativeBoundedPreparationView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReviewNativeBoundedPreparation(request)) : Promise.reject(new Error("当前连接不支持本机限定准备。")),
  prepareNativeBoundedTask: (request: NativeBoundedPreparationCommitRequest): Promise<NativeBoundedPreparationView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.PrepareNativeBoundedTask(request)) : Promise.reject(new Error("当前连接不支持本机限定准备。")),
  readNativeBoundedPreparation: (request: NativeBoundedPreparationRequest): Promise<NativeBoundedPreparationView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadNativeBoundedPreparation(request)) : Promise.reject(new Error("当前连接不支持本机限定准备。")),
  readNativeBoundedConsent: (request: NativeBoundedConsentBundleRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  prepareNativeBoundedConsent: (request: NativeBoundedConsentBundleRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.PrepareNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  requestNativeBoundedConsent: (request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.RequestNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  cancelNativeBoundedConsent: (request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.CancelNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  revokeNativeBoundedConsent: (request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.RevokeNativeBoundedConsent(request)) : Promise.reject(new Error("当前连接不支持本机限定授权。")),
  nativeTaskRecurringReviewAvailable: () => bridgeMode() === "wails",
  readTaskRecurringReviewHint: (request: TaskRecurringReviewReadRequest): Promise<TaskRecurringReviewReadAck> =>
    bridgeMode() === "wails" ? call(() => DesktopAPI.ReadTaskRecurringReviewHint(request)) : Promise.resolve({}),
  controlTask: (request: TaskControlRequest): Promise<TaskControlResult> =>
    call(() => DesktopAPI.ControlTask(request)),
  taskTimeline: (request: TaskTimelineRequest): Promise<TaskTimelinePage> =>
    call(() => DesktopAPI.TaskTimeline(request)),
  taskContext: (request: TaskContextReadRequest): Promise<TaskContextResponse> =>
    call(() => DesktopAPI.TaskContext(request)),
  health: (): Promise<HealthResult> => call(() => DesktopAPI.Health()),
  observeWorkspace: (workspace: string): Promise<WorkspaceStatus> =>
    call(() => DesktopAPI.ObserveWorkspace(workspace)),
  pickDirectory: (title: string, defaultPath = ""): Promise<string> =>
    call(() => DesktopAPI.PickDirectory(title, defaultPath)),
  listRecentProjects: (includeArchived = false): Promise<RecentProject[]> =>
    call(() => DesktopAPI.ListRecentProjects(includeArchived)),
  rememberProject: (workspace: string): Promise<OKResult> =>
    call(() => DesktopAPI.RememberProject(workspace)),
  archiveProject: (workspace: string, archived: boolean): Promise<OKResult> =>
    call(() => DesktopAPI.ArchiveProject(workspace, archived)),
  listRuns: (request: WorkspaceRequest): Promise<RunHistoryView[]> =>
    call(() => DesktopAPI.ListRuns(request)),
  renameSession: (sessionId: string, title: string): Promise<OKResult> =>
    call(() => DesktopAPI.RenameSession(sessionId, title)),
  setSessionFlags: (sessionId: string, pinned: boolean, archived: boolean): Promise<OKResult> =>
    call(() => DesktopAPI.SetSessionFlags(sessionId, pinned, archived)),
  inspectRun: (request: InspectRequest): Promise<RunDetail> =>
    call(() => DesktopAPI.InspectRun(request)),
  inspectRuntimeHost: (request: RuntimeHostObservationRequest): Promise<RuntimeHostObservation> =>
    call(() => DesktopAPI.InspectRuntimeHost(request)),
  inspectContext: (request: InspectRequest): Promise<ContextInspection> =>
    call(() => DesktopAPI.InspectContext(request)),
  listContextPins: (request: ContextPinRequest): Promise<ContextPinRecord[]> =>
    call(() => DesktopAPI.ListContextPins(request)),
  addContextPin: (request: ContextPinRequest): Promise<ContextPinRecord> =>
    call(() => DesktopAPI.AddContextPin(request)),
  removeContextPin: (request: ContextPinRequest): Promise<OKResult> =>
    call(() => DesktopAPI.RemoveContextPin(request)),
  previewContextCompaction: (request: ContextCompactRequest): Promise<ContextCompactPreview> =>
    call(() => DesktopAPI.PreviewContextCompaction(request)),
  queueContextCompaction: (request: ContextCompactRequest): Promise<ContextCompactAck> =>
    call(() => DesktopAPI.QueueContextCompaction(request)),
  recallContext: (request: ContextRecallRequest): Promise<ContextRecallPage> =>
    call(() => DesktopAPI.RecallContext(request)),
  evidence: (request: InspectRequest): Promise<EvidenceView> =>
    call(() => DesktopAPI.Evidence(request)),
  startRun: (request: StartRunRequest): Promise<StartRunAck> =>
    call(() => DesktopAPI.StartRun(request)),
  resumeRun: (request: ResumeRequest): Promise<StartRunAck> =>
    call(() => DesktopAPI.ResumeRun(request)),
  abortRun: (request: AbortRequest): Promise<unknown> =>
    call(() => DesktopAPI.AbortRun(request)),
  resolveReconcile: (request: ResolveRequest): Promise<unknown> =>
    call(() => DesktopAPI.ResolveReconcile(request)),
  cancelRun: (request: CancelRequest): Promise<OKResult> =>
    call(() => DesktopAPI.CancelRun(request)),
  listQueue: (request: WorkspaceRequest): Promise<QueueItem[]> =>
    call(() => DesktopAPI.ListQueue({ workspace: request.workspace, state_dir: request.state_dir })),
  submitQueue: (request: QueueSubmitRequest): Promise<QueueItem> =>
    call(() => DesktopAPI.SubmitQueue(request)),
  confirmQueue: (request: QueueActionRequest): Promise<StartRunAck> =>
    call(() => DesktopAPI.ConfirmQueue(request)),
  cancelQueue: (request: QueueActionRequest): Promise<QueueItem> =>
    call(() => DesktopAPI.CancelQueue(request)),
  sessionTree: (request: WorkspaceRequest): Promise<SessionTreeView> =>
    call(() => DesktopAPI.SessionTree({ workspace: request.workspace, state_dir: request.state_dir })),
  doctor: (request: WorkspaceRequest): Promise<unknown> =>
    call(() => DesktopAPI.Doctor(request)),
  mcpStatus: (request: WorkspaceRequest): Promise<unknown> =>
    call(() => DesktopAPI.MCPStatus(request)),
  listSkills: (request: WorkspaceRequest): Promise<unknown> =>
    call(() => DesktopAPI.ListSkills(request)),
  listFileTree: (workspace: string): Promise<FileNode> =>
    call(() => DesktopAPI.ListFileTree(workspace)),
  previewFile: (workspace: string, relative: string): Promise<FilePreview> =>
    call(() => DesktopAPI.PreviewFile(workspace, relative)),
  listChanges: (workspace: string): Promise<ChangeSet> =>
    call(() => DesktopAPI.ListChanges(workspace)),
  diffFile: (workspace: string, relative: string, scope = "all"): Promise<string> =>
    call(() => DesktopAPI.DiffFile(workspace, relative, scope)),
  openPathInEditor: (workspace: string, relative: string): Promise<OKResult> =>
    call(() => DesktopAPI.OpenPathInEditor(workspace, relative)),
  listOpenLocations: (workspace: string): Promise<Array<{ id: string; label: string; available: boolean }>> =>
    call(() => DesktopAPI.ListOpenLocations(workspace)),
  openInLocation: (workspace: string, relative: string, target: string): Promise<OKResult> =>
    call(() => DesktopAPI.OpenInLocationWithTarget(workspace, relative, target)),
  submitSteering: (request: SteeringRequest): Promise<OKResult> =>
    call(() => DesktopAPI.SubmitSteering(request)),
  listHooks: (workspace: string): Promise<Array<{ id: string; event: string; enabled: boolean; actions: Array<{ kind: string; content?: string }> }>> =>
    call(() => DesktopAPI.ListHooks(workspace)),
  upsertHook: (rule: { id?: string; workspace: string; event?: string; enabled?: boolean; actions: Array<{ kind: string; content?: string }> }): Promise<OKResult> =>
    call(() => DesktopAPI.UpsertHook(rule)),
  disableHook: (id: string): Promise<OKResult> =>
    call(() => DesktopAPI.DisableHook(id)),
  listProjectInstructions: (workspace: string): Promise<{ documents: Array<{ source?: string; path: string; sha256?: string; bytes?: number; excerpt?: string }> }> =>
    call(() => DesktopAPI.ListProjectInstructions(workspace)),
  listWorkflows: (workspace: string): Promise<WorkflowDefinitionItem[]> =>
    call(() => DesktopAPI.ListWorkflows(workspace)),
  saveWorkflow: (def: { id?: string; workspace: string; name: string; revision?: number; steps: WorkflowStepSpec[] }): Promise<OKResult & { definition?: WorkflowDefinitionItem }> =>
    call(() => DesktopAPI.SaveWorkflow(def)),
  runWorkflow: (workspace: string, workflowID: string, dryRun: boolean): Promise<WorkflowRunAck> =>
    call(() => DesktopAPI.RunWorkflow(workspace, workflowID, dryRun)),
  startWorkflowInstance: (request: WorkflowStartRequest): Promise<WorkflowRunAck> =>
    call(() => DesktopAPI.StartWorkflowInstance(request)),
  listWorkflowInstances: (request: WorkspaceRequest): Promise<WorkflowInstanceView[]> =>
    call(() => DesktopAPI.ListWorkflowInstances(request)),
  controlWorkflow: (request: WorkflowControlRequest): Promise<WorkflowControlResult> =>
    call(() => DesktopAPI.ControlWorkflow(request)),
  listMemories: (request: WorkspaceRequest): Promise<Array<{ id: string; kind: string; run_id?: string; outcome: string; status: string; trusted_verification: boolean; created_at?: string }>> =>
    call(() => DesktopAPI.ListMemories(request)),
  listModelCatalog: (request: ModelCatalogRequest = {}): Promise<ModelCatalogView> =>
    call(async () => {
      const view = await DesktopAPI.ListModelCatalog(request);
      return {
        ...view,
        providers: view.providers ?? [],
        models: view.models ?? [],
      };
    }),
  listProviderPresets: (request: WorkspaceRequest): Promise<ProviderPresetView[]> =>
    call(async () => (await DesktopAPI.ListProviderPresets(request)) ?? []),
  useProviderPreset: (workspace: string, name: string): Promise<OKResult> =>
    call(() => DesktopAPI.UseProviderPreset(workspace, name)),
  saveProviderPreset: (request: SaveProviderPresetRequest): Promise<OKResult> =>
    call(() => DesktopAPI.SaveProviderPreset(request)),
  removeProviderPreset: (workspace: string, name: string): Promise<OKResult> =>
    call(() => DesktopAPI.RemoveProviderPreset(workspace, name)),
  runProviderSetup: (request: ProviderSetupRequest): Promise<ProviderSetupView> =>
    call(() => DesktopAPI.RunProviderSetup(request)),
  revokeMemory: (request: { workspace: string; candidate_id: string; reason: string }): Promise<unknown> =>
    call(() => DesktopAPI.RevokeMemory(request)),
  listCommands: (): Promise<Array<{ name: string; description: string; scope: string }>> =>
    call(() => DesktopAPI.ListCommands()),
  installSkill: (workspace: string, scope: string, source: string): Promise<{ name: string }> =>
    call(() => DesktopAPI.InstallSkill(workspace, scope, source)),
  setSkillEnabled: (workspace: string, scope: string, name: string, enabled: boolean): Promise<OKResult> =>
    call(() => DesktopAPI.SetSkillEnabled(workspace, scope, name, enabled)),
  removeSkill: (workspace: string, scope: string, name: string): Promise<OKResult> =>
    call(() => DesktopAPI.RemoveSkill(workspace, scope, name)),
  consolidateMemories: (request: WorkspaceRequest): Promise<number> =>
    call(() => DesktopAPI.ConsolidateMemories(request)),
  saveReviewNote: (note: { workspace: string; relative: string; line?: string; body: string }): Promise<OKResult> =>
    call(() => DesktopAPI.SaveReviewNote(note)),
  listReviewNotes: (workspace: string, relative: string): Promise<Array<{ id: string; relative: string; line?: string; body: string }>> =>
    call(() => DesktopAPI.ListReviewNotes(workspace, relative)),
  probeProvider: (request: WorkspaceRequest): Promise<ProviderProbeView> =>
    call(() => DesktopAPI.ProbeProvider(request)),
  confirmProviderAdmission: (request: ProviderAdmissionRequest): Promise<OKResult> =>
    call(() => DesktopAPI.ConfirmProviderAdmission(request)),
  writeProjectInstructions: (workspace: string, content: string): Promise<OKResult> =>
    call(() => DesktopAPI.WriteProjectInstructions(workspace, content)),
  inspectMemory: (workspace: string, candidateID: string): Promise<{ candidate: { id: string; run_id?: string; outcome: string; status: string }; audit?: string[] }> =>
    call(() => DesktopAPI.InspectMemory(workspace, candidateID)),
  onStream: (handler: (event: StreamEvent) => void): (() => void) => subscribeStream(handler),
};

export type DesktopClient = typeof desktop;
