/**
 * [INPUT]: Wails 生成方法与显式演示桥。
 * [OUTPUT]: 原生个人清单、宿主服务绑定和传输选择，目标交接检查只提供查询，持久任务创建沿用显式服务方法。
 * [POS]: 原生与 HTTP 通过同一服务接口。
 */
// @ts-ignore 生成的 JS bindings 无独立声明文件
import * as RawAPI from "../../bindings/github.com/fxbin/yifold/studio/backend/service.js";
import type {
  AttentionView,
  NativeTaskDeliveryCheckRequest,
  NativeTaskDeliveryCheck,
  NativeTaskDeliveryManagedSkillsRequest,
  NativeTaskDeliveryManagedSkillsCheck,
  TaskDeliveryManagedSkillCompanion,
  NativeGoalWorkerMemoryReceiptRequest,
  GoalWorkerMemoryReceipt,
  GoalWorkerMemoryReceiptReference,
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
  DiscoveryAdoptionHistoryEntry,
  DiscoveryAdoptionHistoryGap,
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
  NativeCalendarItem,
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
  NativeTodoItem,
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
  CancelRequest,
  ChangeSet,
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
import { bindBrowserBridge, isDemoBridgeActive } from "./browserBridge";

import type { ACPAgent, ACPRequest, ACPView } from "./acp";

interface DesktopBindings {
  ListACPAgentsNative(workspace: string): Promise<ACPAgent[]>;
  StartACPNative(request: ACPRequest): Promise<ACPView>;
  ReadACPNative(id: string): Promise<ACPView>;
  StopACPNative(id: string): Promise<void>;
  ReadAttention(): Promise<AttentionView>;
  ReadSignalReviewChoices(id: string): Promise<NativeSignalReviewChoices>;
  ReviewSignalNative(request: NativeSignalReviewRequest): Promise<NativeSignalReview>;
  SignalDecisionStatusNative(request: NativeSignalReviewRequest): Promise<NativeSignalDecisionStatus>;
  DecideSignalNative(request: NativeSignalDecisionRequest): Promise<NativeSignalDecisionPreview>;
  ReadSignalSourceHintNative(id: string, revision: number): Promise<NativeSignalSourceHint>;
  ReadBoundSignalSourceNative(request: NativeBoundSignalSourceRequest): Promise<NativeBoundSignalSourceExcerpt>;
  PrepareSignalFollowupNative(request: NativeSignalFollowupRequest): Promise<NativeSignalFollowupView>;
  ReadSignalFollowupStatusNative(id: string): Promise<NativeSignalFollowupView>;
  ReadDiscoveryReportNative(id: string): Promise<DiscoveryReviewView>;
  ChooseDiscoveryNative(request: NativeDiscoveryChoiceRequest): Promise<DiscoveryReviewView>;
  PreviewDiscoveryAdoptionNative(request: NativeDiscoveryAdoptionRequest): Promise<DiscoveryAdoptionPreview>;
  ConfirmDiscoveryAdoptionNative(request: NativeDiscoveryAdoptionConfirmRequest): Promise<DiscoveryAdoptionView>;
  ReadDiscoveryAdoptionStatusNative(request: NativeDiscoveryAdoptionStatusRequest): Promise<DiscoveryAdoptionView>;
  NativeDiscoveryAdoptionHistoryAvailable(): Promise<boolean>;
  ListDiscoveryAdoptionHistoryNative(request: NativeDiscoveryAdoptionHistoryRequest): Promise<DiscoveryAdoptionHistory>;
  ReadDiscoveryOutcomeNative(request: NativeDiscoveryOutcomeStatusRequest): Promise<ExperimentOutcomeNativeView>;
  PreviewDiscoveryOutcomeNative(request: NativeDiscoveryOutcomeReviewRequest): Promise<ExperimentOutcomeReviewPreview>;
  ConfirmDiscoveryOutcomeNative(request: NativeDiscoveryOutcomeConfirmRequest): Promise<ExperimentOutcomeNativeView>;
  ReadSelectedDiscoveryChoicesNative(request: NativeDiscoverySelectionChoicesRequest): Promise<DiscoveryEvidenceChoices>;
  PreviewSelectedDiscoveryNative(request: NativeSelectedDiscoveryPreviewRequest): Promise<DiscoveryOfflinePreview>;
  ReviewSelectedDiscoverySendPlanNative(request: NativeDiscoverySendPlanRequest): Promise<DiscoverySendPlan>;
  ConfirmSelectedDiscoveryRunNative(request: NativeSelectedDiscoveryRunRequest): Promise<DiscoveryNativeRunView>;
  ReadSelectedDiscoveryRunStatusNative(studyID: string): Promise<DiscoveryNativeRunView>;
  RequestSelectedDiscoveryRunStopNative(request: NativeSelectedDiscoveryStopRequest): Promise<DiscoveryNativeStopView>;
  NativeAssistantUserSetupAvailable(): Promise<boolean>;
  PreviewAssistantUserSetupNative(request: NativeAssistantUserSetupRequest): Promise<AssistantUserSetupPreview>;
  ConfirmAssistantUserSetupNative(request: NativeAssistantUserSetupConfirmRequest): Promise<AssistantUserSetupReceipt>;
  ReadAssistantUserSetupStatusNative(request: NativeAssistantUserSetupStatusRequest): Promise<AssistantUserSetupStatus>;
  PreviewAssistantProbeNative(): Promise<AssistantProbePlan>;
  ConfirmAssistantProbeNative(request: NativeAssistantProbeConfirmRequest): Promise<AssistantProbeReceipt>;
  ReadAssistantProbeStatusNative(probeID: string): Promise<AssistantProbeReceipt>;
  PreviewAssistantAdmissionNative(probeID: string): Promise<AssistantAdmissionPreview>;
  ConfirmAssistantAdmissionNative(request: NativeAssistantAdmissionConfirmRequest): Promise<AssistantAdmissionView>;
  ReadAssistantAdmissionStatusNative(probeID: string): Promise<AssistantAdmissionView>;
  PreviewPublicSourceNative(request: NativePublicSourceRequest): Promise<NativePublicSourcePreview>;
  ConfirmPublicSourceNative(request: NativePublicSourceConfirmRequest): Promise<NativePublicSourceReceipt>;
  PreviewSignalMandateNative(request: NativeSignalTrackRequest): Promise<NativeSignalTrackPreview>;
  ConfirmSignalMandateNative(request: NativeSignalTrackConfirmRequest): Promise<NativeSignalTrackView>;
  ReadSignalMandateStatusNative(id: string): Promise<NativeSignalTrackView>;
  PreviewPersonalChatWithMemoryNative(request: NativePersonalChatWithMemoryRequest): Promise<NativePersonalChatWithMemoryPreview>;
  ConfirmPersonalChatWithMemoryNative(request: NativePersonalChatWithMemoryConfirmRequest): Promise<NativePersonalChatView>;
  PreviewPersonalChatMemoryNative(request: NativePersonalChatMemoryRequest): Promise<NativePersonalChatMemoryPreview>;
  ConfirmPersonalChatMemoryNative(request: NativePersonalChatMemoryConfirmRequest): Promise<NativePersonalChatMemoryReceipt>;
  ListPersonalChatHistoryNative(): Promise<NativePersonalChatHistory>;
  ReadPersonalChatConversationNative(id: string): Promise<NativePersonalChatConversationView>;
  PreviewPersonalChatContinuationNative(request: NativePersonalChatContinuationRequest): Promise<NativePersonalChatContinuationPreview>;
  ConfirmPersonalChatContinuationNative(request: NativePersonalChatContinuationConfirmRequest): Promise<NativePersonalChatTurnView>;
  ReadPersonalChatTurnStatusNative(request: NativePersonalChatTurnReadRequest): Promise<NativePersonalChatTurnView>;
  RequestPersonalChatTurnStopNative(request: NativePersonalChatTurnStopRequest): Promise<NativePersonalChatTurnView>;
  PreviewPersonalChatNative(request: NativePersonalChatRequest): Promise<NativePersonalChatPreview>;
  ConfirmPersonalChatNative(request: NativePersonalChatConfirmRequest): Promise<NativePersonalChatView>;
  ReadPersonalChatStatusNative(id: string): Promise<NativePersonalChatView>;
  RequestPersonalChatStopNative(request: NativePersonalChatStopRequest): Promise<NativePersonalChatView>;
  ReadPersonalTodoReminderAckStatusNative(request: NativeTodoReminderAckRequest): Promise<NativeTodoReminderAckView>;
  PreviewPersonalTodoReminderAckNative(request: NativeTodoReminderAckPreviewRequest): Promise<NativeTodoReminderAckPreview>;
  ConfirmPersonalTodoReminderAckNative(request: NativeTodoReminderAckConfirmRequest): Promise<NativeTodoReminderAckReceipt>;
  ListPersonalTodoReminderHistoryNative(): Promise<NativeTodoReminderHistory>;
  NativePersonalTodoReminderBackgroundWaitAvailable(): Promise<boolean>;
  PreviewPersonalTodoReminderBackgroundWaitNative(request: NativeTodoReminderBackgroundWaitRequest): Promise<NativeTodoReminderBackgroundWaitPreview>;
  StartPersonalTodoReminderBackgroundWaitNative(request: NativeTodoReminderBackgroundWaitStartRequest): Promise<NativeTodoReminderBackgroundWaitReceipt>;
  ReadPersonalTodoReminderBackgroundWaitStatusNative(request: NativeTodoReminderBackgroundWaitStatusRequest): Promise<NativeTodoReminderBackgroundWaitView>;
  ListPersonalTodoReminderBackgroundWaitHistoryNative(mandateID: string): Promise<NativeTodoReminderBackgroundWaitHistory>;
  ListPersonalTodoReminderWaitHistoryNative(mandateID: string): Promise<NativeTodoReminderWaitHistory>;
  PreviewPersonalTodoReminderWaitNative(request: NativeTodoReminderWaitRequest): Promise<NativeTodoReminderWaitPreview>;
  StartPersonalTodoReminderWaitNative(request: NativeTodoReminderWaitStartRequest): Promise<NativeTodoReminderWaitView>;
  ReadPersonalTodoReminderWaitStatusNative(id: string): Promise<NativeTodoReminderWaitView>;
  RequestPersonalTodoReminderWaitStopNative(request: NativeTodoReminderWaitStopRequest): Promise<NativeTodoReminderWaitView>;
  PreviewPersonalTodoReminderNative(request: NativeTodoReminderRequest): Promise<NativeTodoReminderPreview>;
  ConfirmPersonalTodoReminderNative(request: NativeTodoReminderConfirmRequest): Promise<NativeTodoReminderView>;
  ReadPersonalTodoReminderStatusNative(id: string): Promise<NativeTodoReminderView>;
  CheckPersonalTodoReminderNative(request: NativeTodoReminderCheckRequest): Promise<NativeTodoReminderView>;
  ControlPersonalTodoReminderNative(request: NativeTodoReminderControlRequest): Promise<NativeTodoReminderControlResult>;
  ListPersonalCalendarNative(): Promise<NativeCalendarList>;
  ReadPersonalCalendarStatusNative(id: string): Promise<NativeCalendarStatusView>;
  PreviewPersonalCalendarAddNative(request: NativeCalendarAddRequest): Promise<NativeCalendarAddPreview>;
  ConfirmPersonalCalendarAddNative(request: NativeCalendarAddConfirmRequest): Promise<NativeCalendarChangeReceipt>;
  PreviewPersonalCalendarCancelNative(request: NativeCalendarCancelRequest): Promise<NativeCalendarCancelPreview>;
  ConfirmPersonalCalendarCancelNative(request: NativeCalendarCancelConfirmRequest): Promise<NativeCalendarChangeReceipt>;
  NativePersonalCalendarRescheduleAvailable(): Promise<boolean>;
  PreviewPersonalCalendarRescheduleNative(request: NativeCalendarRescheduleRequest): Promise<NativeCalendarReschedulePreview>;
  ConfirmPersonalCalendarRescheduleNative(request: NativeCalendarRescheduleConfirmRequest): Promise<NativeCalendarRescheduleReceipt>;
  ReadPersonalCalendarRescheduleStatusNative(request: NativeCalendarRescheduleStatusRequest): Promise<NativeCalendarRescheduleStatusView>;
  ListPersonalTodosNative(): Promise<NativeTodoList>;
  PreviewPersonalTodoAddNative(request: NativeTodoAddRequest): Promise<NativeTodoAddPreview>;
  ConfirmPersonalTodoAddNative(request: NativeTodoAddConfirmRequest): Promise<NativeTodoChangeReceipt>;
  PreviewPersonalTodoCompleteNative(request: NativeTodoCompleteRequest): Promise<NativeTodoCompletePreview>;
  ConfirmPersonalTodoCompleteNative(request: NativeTodoCompleteConfirmRequest): Promise<NativeTodoChangeReceipt>;
  ReadPersonalTodoStatusNative(id: string): Promise<NativeTodoStatusView>;
  NativeSignalBackgroundWatchAvailable(): Promise<boolean>;
  PreviewSignalBackgroundWatchNative(request: NativeSignalBackgroundWatchRequest): Promise<NativeSignalBackgroundWatchPreview>;
  StartSignalBackgroundWatchNative(request: NativeSignalBackgroundWatchStartRequest): Promise<NativeSignalBackgroundWatchReceipt>;
  ReadSignalBackgroundWatchStatusNative(request: NativeSignalBackgroundWatchStatusRequest): Promise<NativeSignalBackgroundWatchView>;
  ListSignalBackgroundWatchHistoryNative(): Promise<NativeSignalBackgroundWatchHistory>;
  ListSignalWatchHistoryNative(): Promise<NativeSignalWatchHistory>;
  PreviewSignalWatchNative(request: NativeSignalWatchRequest): Promise<NativeSignalWatchPreview>;
  StartSignalWatchNative(request: NativeSignalWatchStartRequest): Promise<NativeSignalWatchView>;
  RequestSignalWatchStopNative(request: NativeSignalWatchStopRequest): Promise<NativeSignalWatchView>;
  ReadSignalWatchStatusNative(watchID: string): Promise<NativeSignalWatchView>;
  PreviewSignalBaselineNative(request: NativeSignalBaselineRequest): Promise<NativeSignalBaselinePreview>;
  ConfirmSignalBaselineNative(request: NativeSignalBaselineConfirmRequest): Promise<NativeSignalBaselineReceipt>;
  PreviewSignalChangeSourceNative(request: NativeSignalChangeSourceRequest): Promise<NativeSignalChangeSourcePreview>;
  ConfirmSignalChangeSourceNative(request: NativeSignalChangeSourceConfirmRequest): Promise<NativeSignalChangeSourceReceipt>;
  TickSignalMandateNative(request: NativeSignalTrackCheckRequest): Promise<NativeSignalTrackActionReceipt>;
  ControlSignalMandateNative(request: NativeSignalTrackControlRequest): Promise<NativeSignalTrackActionReceipt>;
  ReadPersonalMemoryListNative(role: PersonalMemoryRole): Promise<PersonalMemoryList>;
  ReadPersonalMemoryDetailNative(request: PersonalMemoryDetailRequest): Promise<PersonalMemoryDetail>;
  PreviewPersonalMemoryChangeNative(request: PersonalMemoryChangeRequest): Promise<PersonalMemoryChangePreview>;
  ConfirmPersonalMemoryChangeNative(request: NativePersonalMemoryConfirmRequest): Promise<PersonalMemoryChangeReceipt>;
  Health(): Promise<HealthResult>;
  ObserveWorkspace(workspace: string): Promise<WorkspaceStatus>;
  PickDirectory(title: string, defaultPath: string): Promise<string>;
  ListRecentProjects(includeArchived: boolean): Promise<RecentProject[]>;
  RememberProject(workspace: string): Promise<OKResult>;
  ArchiveProject(workspace: string, archived: boolean): Promise<OKResult>;
  ListRuns(request: WorkspaceRequest): Promise<RunHistoryView[]>;
  RenameSession(sessionID: string, title: string): Promise<OKResult>;
  SetSessionFlags(sessionID: string, pinned: boolean, archived: boolean): Promise<OKResult>;
  InspectRun(request: InspectRequest): Promise<RunDetail>;
  InspectRuntimeHost(request: RuntimeHostObservationRequest): Promise<RuntimeHostObservation>;
  InspectContext(request: InspectRequest): Promise<ContextInspection>;
  ListContextPins(request: ContextPinRequest): Promise<ContextPinRecord[]>;
  AddContextPin(request: ContextPinRequest): Promise<ContextPinRecord>;
  RemoveContextPin(request: ContextPinRequest): Promise<OKResult>;
  PreviewContextCompaction(request: ContextCompactRequest): Promise<ContextCompactPreview>;
  QueueContextCompaction(request: ContextCompactRequest): Promise<ContextCompactAck>;
  RecallContext(request: ContextRecallRequest): Promise<ContextRecallPage>;
  ListSideDiscussions(request: SideDiscussionRequest): Promise<string[]>;
  SideDiscussionHistory(request: SideDiscussionRequest): Promise<RunHistoryView[]>;
  InspectSideDiscussion(request: SideDiscussionRequest): Promise<SideDiscussionRun>;
  StartSideDiscussion(request: SideDiscussionRequest): Promise<SideDiscussionJob>;
  SideDiscussionJobStatus(request: SideDiscussionRequest): Promise<SideDiscussionJob>;
  CancelSideDiscussion(request: SideDiscussionRequest): Promise<SideDiscussionJob>;
  PreviewSideDiscussionMerge(request: SideDiscussionRequest): Promise<SideDiscussionMergePreview>;
  MergeSideDiscussion(request: SideDiscussionRequest): Promise<SideDiscussionMergeStatus>;
  SideDiscussionMergeReceipt(request: SideDiscussionRequest): Promise<SideDiscussionMergeStatus>;
  Evidence(request: InspectRequest): Promise<EvidenceView>;
  EvidenceFor(request: InspectRequest): Promise<unknown>;
  StartRun(request: StartRunRequest): Promise<StartRunAck>;
  ResumeRun(request: ResumeRequest): Promise<StartRunAck>;
  AbortRun(request: AbortRequest): Promise<unknown>;
  ResolveReconcile(request: ResolveRequest): Promise<unknown>;
  CancelRun(request: CancelRequest): Promise<OKResult>;
  ListQueue(request: WorkspaceRequest): Promise<QueueItem[]>;
  SubmitQueue(request: QueueSubmitRequest): Promise<QueueItem>;
  ConfirmQueue(request: QueueActionRequest): Promise<StartRunAck>;
  CancelQueue(request: QueueActionRequest): Promise<QueueItem>;
  SessionTree(request: WorkspaceRequest): Promise<SessionTreeView>;
  Doctor(request: WorkspaceRequest): Promise<unknown>;
  MCPStatus(request: WorkspaceRequest): Promise<unknown>;
  ListSkills(request: WorkspaceRequest): Promise<unknown>;
  ListFileTree(workspace: string): Promise<FileNode>;
  PreviewFile(workspace: string, relative: string): Promise<FilePreview>;
  ListChanges(workspace: string): Promise<ChangeSet>;
  DiffFile(workspace: string, relative: string, scope: string): Promise<string>;
  OpenPathInEditor(workspace: string, relative: string): Promise<OKResult>;
  ListOpenLocations(workspace: string): Promise<Array<{ id: string; label: string; available: boolean }>>;
  OpenInLocationWithTarget(workspace: string, relative: string, target: string): Promise<OKResult>;
  SubmitSteering(request: { run_id: string; input_id?: string; content: string }): Promise<OKResult>;
  ListHooks(workspace: string): Promise<Array<{ id: string; event: string; enabled: boolean; actions: Array<{ kind: string; content?: string }> }>>;
  UpsertHook(rule: { id?: string; workspace: string; event?: string; enabled?: boolean; actions: Array<{ kind: string; content?: string }> }): Promise<OKResult>;
  DisableHook(id: string): Promise<OKResult>;
  ListProjectInstructions(workspace: string): Promise<{ documents: Array<{ source?: string; path: string; sha256?: string; bytes?: number; excerpt?: string }> }>;
  ListWorkflows(workspace: string): Promise<WorkflowDefinitionItem[]>;
  SaveWorkflow(def: { id?: string; workspace: string; name: string; revision?: number; steps: WorkflowStepSpec[] }): Promise<OKResult & { definition?: WorkflowDefinitionItem }>;
  RunWorkflow(workspace: string, workflowID: string, dryRun: boolean): Promise<WorkflowRunAck>;
  StartWorkflowInstance(request: WorkflowStartRequest): Promise<WorkflowRunAck>;
  ListWorkflowInstances(request: WorkspaceRequest): Promise<WorkflowInstanceView[]>;
  ReadScheduleDetail(request: ScheduleDetailRequest): Promise<ScheduleDetailView>;
  ReadScheduleContinuation(request: ScheduleDetailRequest): Promise<ScheduleContinuationView>;
  ConfirmScheduleContinuation(request: ScheduleContinuationRequest): Promise<ScheduleContinuationView>;
  RevokeScheduleContinuation(request: ScheduleContinuationRequest): Promise<ScheduleContinuationView>;
  RunScheduleContinuation(request: ScheduleContinuationRequest): Promise<WorkflowControlResult>;
  PreviewWorkflowBuilderSource(request: BuilderSourceReviewRequest): Promise<BuilderSourceReviewView>;
  GenerateWorkflowBuilderSource(request: BuilderSourceGenerateRequest): Promise<BuilderSourceGenerateView>;
  PreviewWorkflowBuilderCandidate(request: BuilderCandidatePreviewRequest): Promise<BuilderCandidateView>;
  SaveWorkflowBuilderCandidate(request: BuilderCandidateSaveRequest): Promise<BuilderReviewView>;
  ReadWorkflowBuilderReview(request: BuilderReviewLookup): Promise<BuilderReviewView>;
  RehearseWorkflowBuilderTiming(request: BuilderRehearsalRequest): Promise<BuilderRehearsalView>;
  PreviewWorkflowBuilderTiming(request: BuilderTimingReviewRequest): Promise<BuilderTimingReviewView>;
  PreviewStudioBuilderData(request: BuilderDataRunRequest): Promise<BuilderDataReview>;
  RunStudioBuilderData(request: BuilderDataRunConfirmation): Promise<BuilderDataExecution>;
  PreviewStudioBuilderDataSeries(request: BuilderDataSeriesRunRequest): Promise<BuilderDataSeriesRunPreview>;
  StartStudioBuilderDataSeries(request: BuilderDataSeriesRunConfirmation): Promise<BuilderDataSeriesControlView>;
  ObserveStudioBuilderDataSeries(request: BuilderDataSeriesRequest): Promise<BuilderDataSeriesControlView>;
  CancelStudioBuilderDataSeries(request: BuilderDataSeriesControlRequest): Promise<BuilderDataSeriesControlView>;
  PreviewStudioBuilderAgentSeries(request: BuilderAgentSeriesRequest): Promise<BuilderAgentSeriesPreview>;
  StartStudioBuilderAgentSeries(request: BuilderAgentSeriesConfirmation): Promise<BuilderAgentSeriesStatus>;
  ObserveStudioBuilderAgentSeries(request: { workspace: string }): Promise<BuilderAgentSeriesStatus>;
  CancelStudioBuilderAgentSeries(request: BuilderAgentSeriesControlRequest): Promise<BuilderAgentSeriesStatus>;
  PreviewStudioBuilderAgent(request: BuilderAgentRequest): Promise<BuilderAgentReview>;
  StartStudioBuilderAgent(request: BuilderAgentConfirmation): Promise<StudioBuilderAgentResult>;
  PreviewStudioBuilderModelData(request: BuilderDataRunRequest): Promise<BuilderModelDataReview>;
  PreviewStudioStructuredBuilderModelData(request: BuilderDataRunRequest): Promise<BuilderModelDataReview>;
  RunStudioStructuredBuilderModelData(request: BuilderModelDataConfirmation): Promise<BuilderModelDataExecution>;
  RunStudioBuilderModelData(request: BuilderModelDataConfirmation): Promise<BuilderModelDataExecution>;
  PreviewStudioBuilderModelAttempt(request: BuilderModelAttemptPreviewRequest): Promise<BuilderModelAttemptReview>;
  RunStudioBuilderModelAttempt(request: BuilderModelAttemptConfirmation): Promise<BuilderModelDataExecution>;
  SaveStudioBuilderModelArtifact(request: SaveBuilderModelArtifactRequest): Promise<BuilderModelArtifactRef>;
  ReadStudioBuilderModelArtifact(request: ReadBuilderModelArtifactRequest): Promise<BuilderModelArtifact>;
  PreviewStudioBuilderArtifactInput(request: BuilderArtifactInputRequest): Promise<BuilderArtifactInputReview>;
  RunStudioBuilderArtifactInput(request: BuilderArtifactInputConfirmation): Promise<BuilderArtifactInputExecution>;
  PreviewStudioBuilderArtifactModelInput(request: BuilderArtifactInputRequest): Promise<BuilderArtifactModelReview>;
  RunStudioBuilderArtifactModelInput(request: BuilderArtifactInputConfirmation): Promise<BuilderModelDataExecution>;
  ReadStudioBuilderModelAttempt(request: BuilderModelAttemptRequest): Promise<BuilderModelAttemptResult>;
  ReadBuilderDataSeriesStatus(request: BuilderDataSeriesRequest): Promise<BuilderDataSeriesDesktopView>;
  PreviewRecurringAutomation(request: RecurringScheduleRequest): Promise<RecurringScheduleDesktopView>;
  ConfirmRecurringAutomation(request: RecurringScheduleRequest): Promise<RecurringScheduleDesktopView>;
  ReadRecurringAutomation(request: RecurringScheduleLookup): Promise<RecurringScheduleDesktopView>;
  ReviewRecurringAutomationStart(request: RecurringScheduleLookup): Promise<RecurringStartReview>;
  StartRecurringAutomationForeground(request: RecurringAutomationStartRequest): Promise<RecurringAutomationControlView>;
  ObserveRecurringAutomationForeground(request: RecurringScheduleLookup): Promise<RecurringAutomationControlView>;
  CancelRecurringAutomationForeground(request: RecurringAutomationStartRequest): Promise<RecurringAutomationControlView>;
  ReadRecurringAutomationSlot(request: RecurringSlotResultRequest): Promise<RecurringSlotResultView>;
  RevokeRecurringAutomation(request: RecurringScheduleLookup): Promise<RecurringScheduleDesktopView>;
  ListScheduleRegistrations(request: ScheduleCatalogRequest): Promise<ScheduleCatalogPage>;
  PrepareReviewedTaskPlan(request: ReviewedTaskPlanPrepareRequest): Promise<ReviewedTaskPlanPrepareReceipt>;
  BuildInitialGoalHandoff(request: InitialGoalHandoffRequest): Promise<InitialGoalHandoffView>;
  InspectGoalHandoff(request: GoalHandoffInspectionRequest): Promise<GoalHandoffInspection>;
  CheckGoalHandoffRemaining(request: GoalHandoffInspectionRequest): Promise<GoalHandoffRemainingView>;
  PreviewGoalBatchDraft(request: GoalBatchDraftRequest): Promise<GoalBatchDraftView>;
  ReadPreparedTaskBinding(request: PreparedTaskBindingReviewRequest): Promise<PreparedTaskBindingReview>;
  ReadSavedTaskPlanReview(request: SavedTaskPlanReviewRequest): Promise<SavedTaskPlanReviewView>;
  SaveReviewedTaskPlan(request: ReviewedTaskPlanSaveRequest): Promise<ReviewedTaskPlanSaveReceipt>;
  PreviewPlannerCandidate(request: TaskPlannerCandidateRequest): Promise<TaskPlannerCandidateView>;
  PreviewTaskPlan(request: TaskPlanRevisionPreviewRequest): Promise<TaskPlanPreviewView>;
  CreateTask(request: TaskCreateRequest): Promise<TaskCreateReceipt>;
  ListTasks(request: TaskListRequest): Promise<TaskListPage>;
  GetTask(request: TaskContextReadRequest): Promise<TaskDetail>;
  NativeTaskDeliveryCheckAvailable(): Promise<boolean>;
  CheckTaskDeliveryNative(request: NativeTaskDeliveryCheckRequest): Promise<NativeTaskDeliveryCheck>;
  NativeTaskDeliveryManagedSkillsAvailable(): Promise<boolean>;
  CheckTaskDeliveryManagedSkillsNative(request: NativeTaskDeliveryManagedSkillsRequest): Promise<NativeTaskDeliveryManagedSkillsCheck>;
  NativeGoalWorkerMemoryReceiptAvailable(): Promise<boolean>;
  ReadGoalWorkerMemoryReceiptNative(request: NativeGoalWorkerMemoryReceiptRequest): Promise<GoalWorkerMemoryReceipt>;
  NativeGoalWorkerMemoryStartAvailable(): Promise<boolean>;
  PreviewGoalWorkerMemoryStartNative(request: NativeGoalWorkerMemoryStartRequest): Promise<GoalWorkerMemoryStartReview>;
  ConfirmGoalWorkerMemoryStartNative(request: NativeGoalWorkerMemoryStartConfirmRequest): Promise<NativeGoalWorkerMemoryStartAck>;
  NativePreparedTaskSkillStartAvailable(): Promise<boolean>;
  PreviewPreparedTaskSkillStartNative(request: NativePreparedTaskSkillStartRequest): Promise<PreparedTaskSkillStartReview>;
  ConfirmPreparedTaskSkillStartNative(request: NativePreparedTaskSkillStartConfirmRequest): Promise<NativePreparedTaskSkillStartAck>;
  NativeWorkspaceSkillCandidateReviewAvailable(): Promise<boolean>;
  ReviewWorkspaceSkillCandidateNative(request: NativeWorkspaceSkillCandidateReviewRequest): Promise<WorkspaceSkillCandidateReview>;
  NativeWorkspaceSkillCandidateInstallAvailable(): Promise<boolean>;
  InstallWorkspaceSkillCandidateDisabledNative(request: NativeWorkspaceSkillCandidateInstallRequest): Promise<NativeWorkspaceSkillCandidateInstallAck>;
  ReadWorkspaceSkillCandidateInstallNative(request: NativeWorkspaceSkillCandidateInstallReadRequest): Promise<WorkspaceSkillCandidateInstallObservation>;
  NativeWorkspaceSkillCandidateEnableAvailable(): Promise<boolean>;
  EnableWorkspaceSkillCandidateNative(request: NativeWorkspaceSkillCandidateEnableRequest): Promise<NativeWorkspaceSkillCandidateEnableAck>;
  NativeWorkspaceSkillCandidateSourceReviewAvailable(): Promise<boolean>;
  ReviewWorkspaceSkillCandidateSourceNative(request: NativeWorkspaceSkillCandidateSourceReviewRequest): Promise<WorkspaceSkillCandidateSourceReview>;
  NativeWorkspaceSkillCandidateDisableAvailable(): Promise<boolean>;
  DisableWorkspaceSkillCandidateNative(request: NativeWorkspaceSkillCandidateDisableRequest): Promise<NativeWorkspaceSkillCandidateDisableAck>;
  StartPreparedTask(request: PreparedTaskFirstStartRequest): Promise<TaskControlResult>;
  ControlTask(request: TaskControlRequest): Promise<TaskControlResult>;
  ReadTaskRecurringReviewHint(request: TaskRecurringReviewReadRequest): Promise<TaskRecurringReviewReadAck>;
  DecisionAcceptanceAvailable(): Promise<boolean>;
  ReadDecisionAcceptance(request: DecisionAcceptanceBundleRequest): Promise<DecisionAcceptanceView>;
  AcceptDecisionAndComplete(request: DecisionAcceptanceCommitRequest): Promise<DecisionAcceptanceView>;
  ReadNativeBoundedAcceptance(request: NativeBoundedRunReadRequest): Promise<NativeBoundedAcceptanceView>;
  AcceptNativeBoundedTask(request: NativeBoundedAcceptanceRequest): Promise<NativeBoundedAcceptanceView>;
  ReadNativeBoundedRun(request: NativeBoundedRunReadRequest): Promise<NativeBoundedRunView>;
  StartNativeBoundedRun(request: NativeBoundedRunStartRequest): Promise<NativeBoundedRunAck>;
  StopNativeBoundedRun(request: NativeBoundedRunReadRequest): Promise<NativeBoundedRunAck>;
  ReviewNativeBoundedPreparation(request: NativeBoundedPreparationRequest): Promise<NativeBoundedPreparationView>;
  PrepareNativeBoundedTask(request: NativeBoundedPreparationCommitRequest): Promise<NativeBoundedPreparationView>;
  ReadNativeBoundedPreparation(request: NativeBoundedPreparationRequest): Promise<NativeBoundedPreparationView>;
  NativeBoundedConsentAvailable(): Promise<boolean>;
  ReadNativeBoundedConsent(request: NativeBoundedConsentBundleRequest): Promise<BoundedConsentView>;
  PrepareNativeBoundedConsent(request: NativeBoundedConsentBundleRequest): Promise<BoundedConsentView>;
  RequestNativeBoundedConsent(request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView>;
  CancelNativeBoundedConsent(request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView>;
  RevokeNativeBoundedConsent(request: NativeBoundedConsentChoiceRequest): Promise<BoundedConsentView>;
  TaskTimeline(request: TaskTimelineRequest): Promise<TaskTimelinePage>;
  TaskContext(request: TaskContextReadRequest): Promise<TaskContextResponse>;
  ControlWorkflow(request: WorkflowControlRequest): Promise<WorkflowControlResult>;
  ListMemories(request: WorkspaceRequest): Promise<Array<{ id: string; kind: string; run_id?: string; outcome: string; status: string; trusted_verification: boolean; created_at?: string }>>;
  ListModelCatalog(request: ModelCatalogRequest): Promise<ModelCatalogView>;
  ListProviderPresets(request: WorkspaceRequest): Promise<ProviderPresetView[]>;
  UseProviderPreset(workspace: string, name: string): Promise<OKResult>;
  SaveProviderPreset(request: SaveProviderPresetRequest): Promise<OKResult>;
  RemoveProviderPreset(workspace: string, name: string): Promise<OKResult>;
  RunProviderSetup(request: ProviderSetupRequest): Promise<ProviderSetupView>;
  RevokeMemory(request: { workspace: string; candidate_id: string; reason: string }): Promise<unknown>;
  ListCommands(): Promise<Array<{ name: string; description: string; scope: string }>>;
  InstallSkill(workspace: string, scope: string, source: string): Promise<{ name: string }>;
  SetSkillEnabled(workspace: string, scope: string, name: string, enabled: boolean): Promise<OKResult>;
  RemoveSkill(workspace: string, scope: string, name: string): Promise<OKResult>;
  ConsolidateMemories(request: WorkspaceRequest): Promise<number>;
  SaveReviewNote(note: { workspace: string; relative: string; line?: string; body: string }): Promise<OKResult>;
  ListReviewNotes(workspace: string, relative: string): Promise<Array<{ id: string; relative: string; line?: string; body: string }>>;
  ProbeProvider(request: WorkspaceRequest): Promise<ProviderProbeView>;
  ConfirmProviderAdmission(request: ProviderAdmissionRequest): Promise<OKResult>;
  WriteProjectInstructions(workspace: string, content: string): Promise<OKResult>;
  InspectMemory(workspace: string, candidateID: string): Promise<{ candidate: { id: string; run_id?: string; outcome: string; status: string }; audit?: string[] }>;
}

/**
 * 后端连接模式：原生 Wails、显式演示桥、HTTP 传输通道的浏览器客户端、或不可用。
 *
 * "http" 表示前端有真实绑定可用、经 runtime 的 HTTP 传输通道调用真实后端；
 * 该后端是否真的可达由调用结果决定，模式本身不作断言。
 */
export type BridgeMode = "wails" | "demo" | "http" | "unavailable";

interface WailsGlobals {
  _wails?: { dispatchWailsEvent?: unknown };
  wails?: { invokeAsync?: unknown };
  __YIFOLD_HOST__?: "wails" | string;
  __YIFOLD_BRIDGE__?: DesktopBindings;
  __YIFOLD_FORCE_DEMO__?: boolean;
}

function hostWindow(): (Window & typeof globalThis & WailsGlobals) | null {
  return typeof window === "undefined" ? null : (window as Window & typeof globalThis & WailsGlobals);
}

/**
 * detectWailsRuntime 判断是否运行在真实 Wails WebView。
 * 不能仅凭 window._wails：@wailsio/runtime 在纯浏览器也会写入该对象。
 * 采用宿主注入标记 __YIFOLD_HOST__ 或原生 invokeAsync 桥作为真实信号。
 */
export function detectWailsRuntime(): boolean {
  const win = hostWindow();
  if (!win) {
    return false;
  }
  if (win.__YIFOLD_HOST__ === "wails") {
    return true;
  }
  return typeof win.wails?.invokeAsync === "function";
}

/**
 * detectDemoBridge 判断是否显式启用了演示/测试桥。
 * 仅接受预注入的 __YIFOLD_BRIDGE__/__YIFOLD_FORCE_DEMO__，
 * 或 URL 查询参数 yifold-demo=1。生产桌面包不得静默落到模拟后端。
 */
export function detectDemoBridge(): boolean {
  const win = hostWindow();
  if (!win) {
    return false;
  }
  if (win.__YIFOLD_BRIDGE__ || win.__YIFOLD_FORCE_DEMO__) {
    return true;
  }
  try {
    const params = new URLSearchParams(win.location?.search || "");
    return params.get("yifold-demo") === "1";
  } catch {
    return false;
  }
}

/**
 * hasRawBindings 判断真实绑定是否可用。
 *
 * 绑定的存在只说明前端有真实调用通道；后端是否真的连得上，由调用结果决定。
 */
function hasRawBindings(): boolean {
  const raw = RawAPI as unknown as Record<string, unknown>;
  return typeof raw.Health === "function";
}

/**
 * detectHttpTransport 判断当前只能经 HTTP 传输通道访问真实后端。
 *
 * 浏览器里的客户端没有宿主注入标记，但 @wailsio/runtime 默认就走
 * POST {origin}/wails/runtime 的 fetch 通道：wails3 的 server 模式把这条传输
 * 挂在同一端口上，因此浏览器也能驱动真实后端。这里只判断「有没有真实绑定
 * 可用」，可达性交给调用结果。
 */
export function detectHttpTransport(): boolean {
  return !detectWailsRuntime() && !detectDemoBridge() && hasRawBindings();
}

/** bridgeMode 返回当前后端连接模式，供 UI 标识演示身份。 */
export function bridgeMode(): BridgeMode {
  if (detectWailsRuntime()) {
    return "wails";
  }
  if (detectDemoBridge()) {
    return "demo";
  }
  if (hasRawBindings()) {
    return "http";
  }
  return "unavailable";
}

/** 对应旧版原生绑定可能尚无新能力，不把通用 HTTP/demo 通道视为可用。 */
export function nativeBindingsAvailable(...methods: Array<keyof DesktopBindings>): boolean {
  const raw = RawAPI as unknown as Record<string, unknown>;
  return bridgeMode() === "wails" && hasRawBindings() && methods.every(method => typeof raw[method] === "function");
}

export function nativeTodoReminderHistoryBindingsAvailable(wait: boolean): boolean {
  return wait
    ? nativeBindingsAvailable("ListPersonalTodoReminderWaitHistoryNative", "PreviewPersonalTodoReminderWaitNative", "StartPersonalTodoReminderWaitNative", "ReadPersonalTodoReminderWaitStatusNative", "RequestPersonalTodoReminderWaitStopNative", "ReadPersonalTodoReminderStatusNative")
    : nativeBindingsAvailable("ListPersonalTodoReminderHistoryNative", "PreviewPersonalTodoReminderNative", "ConfirmPersonalTodoReminderNative", "ReadPersonalTodoReminderStatusNative", "CheckPersonalTodoReminderNative", "ControlPersonalTodoReminderNative", "ListPersonalTodosNative", "ReadPersonalTodoStatusNative");
}

export function nativeCalendarBindingsAvailable(): boolean {
  return nativeBindingsAvailable("ListPersonalCalendarNative", "ReadPersonalCalendarStatusNative", "PreviewPersonalCalendarAddNative", "ConfirmPersonalCalendarAddNative", "PreviewPersonalCalendarCancelNative", "ConfirmPersonalCalendarCancelNative");
}

/** BridgeUnavailableError 表示缺少真实桌面后端且未显式启用演示桥。 */
export class BridgeUnavailableError extends Error {
  readonly code = "bridge_unavailable";
  constructor(method: string, detail = "") {
    super(
      detail
        ? `桌面后端不可用：${method} ${detail}`
        : `桌面后端不可用：${method} 需要 Wails 运行时或显式演示入口（?yifold-demo=1）`,
    );
    this.name = "BridgeUnavailableError";
  }
}

function failClosed(method: string): Promise<never> {
  return Promise.reject(new BridgeUnavailableError(method));
}

/**
 * isBackendError 判断错误是否来自桌面后端自身的响应。
 *
 * @wailsio/runtime 解析后端的 JSON 错误信封时会挂上 cause 字段；响应不是
 * 协议格式时它把响应正文原样作为错误消息抛出，没有这个字段。据此把
 * 「后端答错了」与「没连上后端」分开：前者原样透传，后者转成
 * BridgeUnavailableError。
 */
function isBackendError(error: unknown): boolean {
  if (error instanceof TypeError) {
    // 网络层失败一律是 TypeError：浏览器报「Failed to fetch」，Node 报
    // 「fetch failed」（后者还带 cause，不能只看 cause 判断）。
    return false;
  }
  return typeof error === "object" && error !== null && "cause" in error;
}

/**
 * withTransportGuard 给 HTTP 传输通道的调用补上失败关闭语义。
 *
 * 传输层不可达时原始报错是浏览器的网络错误或一段非协议响应正文，对使用者
 * 没有意义；这里统一转成 BridgeUnavailableError 说明桌面后端连不上。后端
 * 自己返回的错误原样透传，不改写内容。
 */
function withTransportGuard(bindings: Record<string, unknown>): Record<string, unknown> {
  const guarded: Record<string, unknown> = {};
  for (const [name, value] of Object.entries(bindings)) {
    if (typeof value !== "function") {
      guarded[name] = value;
      continue;
    }
    const method = value as (...args: unknown[]) => unknown;
    guarded[name] = (...args: unknown[]) => {
      const result = method.apply(bindings, args);
      if (!result || typeof (result as Promise<unknown>).catch !== "function") {
        return result;
      }
      return (result as Promise<unknown>).catch((error: unknown) => {
        if (!isBackendError(error)) {
          throw new BridgeUnavailableError(String(name), "无法通过 HTTP 传输通道连接 /wails/runtime");
        }
        throw error;
      });
    };
  }
  return guarded;
}

let cachedDemo: DesktopBindings | null = null;

function resolveBindings(): DesktopBindings {
  const raw = RawAPI as unknown as Record<string, unknown>;
  const hasRaw = typeof raw.Health === "function";
  if (detectWailsRuntime() && hasRaw) {
    return raw as unknown as DesktopBindings;
  }
  if (detectDemoBridge()) {
    if (!cachedDemo) {
      const win = hostWindow();
      if (win?.__YIFOLD_BRIDGE__) {
        cachedDemo = win.__YIFOLD_BRIDGE__;
      } else {
        cachedDemo = bindBrowserBridge() as unknown as DesktopBindings;
      }
    }
    return cachedDemo;
  }
  if (hasRaw) {
    // 浏览器客户端：真实绑定经 runtime 的 HTTP 传输通道调用真实后端。
    return withTransportGuard(raw) as unknown as DesktopBindings;
  }
  return new Proxy({} as DesktopBindings, {
    get(_target, prop: string) {
      return () => failClosed(String(prop));
    },
  });
}

// 这些新入口不能由 HTTP 或演示解析器获取，且每次调用都重新核对宿主。
const nativeSignalReviewMethods = new Set([
  "ReadAttention",
  "ReadSignalReviewChoices",
  "ReviewSignalNative",
  "SignalDecisionStatusNative",
  "DecideSignalNative",
  "ReadSignalSourceHintNative",
  "ReadBoundSignalSourceNative",
  "PrepareSignalFollowupNative",
  "ReadSignalFollowupStatusNative",
  "ReadDiscoveryReportNative",
  "ChooseDiscoveryNative",
  "PreviewDiscoveryAdoptionNative",
  "ConfirmDiscoveryAdoptionNative",
  "ReadDiscoveryAdoptionStatusNative",
  "ReadDiscoveryOutcomeNative",
  "PreviewDiscoveryOutcomeNative",
  "ConfirmDiscoveryOutcomeNative",
  "ReadSelectedDiscoveryChoicesNative",
  "PreviewSelectedDiscoveryNative",
  "ReviewSelectedDiscoverySendPlanNative",
  "ConfirmSelectedDiscoveryRunNative",
  "ReadSelectedDiscoveryRunStatusNative",
  "RequestSelectedDiscoveryRunStopNative",
  "PreviewAssistantProbeNative",
  "ConfirmAssistantProbeNative",
  "ReadAssistantProbeStatusNative",
  "PreviewAssistantAdmissionNative",
  "ConfirmAssistantAdmissionNative",
  "ReadAssistantAdmissionStatusNative",
  "PreviewPublicSourceNative",
  "ConfirmPublicSourceNative",
  "PreviewSignalMandateNative",
  "ConfirmSignalMandateNative",
  "ReadSignalMandateStatusNative",
  "PreviewPersonalChatWithMemoryNative",
  "ConfirmPersonalChatWithMemoryNative",
  "PreviewPersonalChatMemoryNative",
  "ConfirmPersonalChatMemoryNative",
  "ListPersonalChatHistoryNative",
  "ReadPersonalChatConversationNative",
  "PreviewPersonalChatContinuationNative",
  "ConfirmPersonalChatContinuationNative",
  "ReadPersonalChatTurnStatusNative",
  "RequestPersonalChatTurnStopNative",
  "PreviewPersonalChatNative",
  "ConfirmPersonalChatNative",
  "ReadPersonalChatStatusNative",
  "RequestPersonalChatStopNative",
  "ReadPersonalTodoReminderAckStatusNative",
  "PreviewPersonalTodoReminderAckNative",
  "ConfirmPersonalTodoReminderAckNative",
  "ListPersonalTodoReminderHistoryNative",
  "ListPersonalTodoReminderWaitHistoryNative",
  "PreviewPersonalTodoReminderWaitNative",
  "StartPersonalTodoReminderWaitNative",
  "ReadPersonalTodoReminderWaitStatusNative",
  "RequestPersonalTodoReminderWaitStopNative",
  "PreviewPersonalTodoReminderNative",
  "ConfirmPersonalTodoReminderNative",
  "ReadPersonalTodoReminderStatusNative",
  "CheckPersonalTodoReminderNative",
  "ControlPersonalTodoReminderNative",
  "ListPersonalCalendarNative",
  "ReadPersonalCalendarStatusNative",
  "PreviewPersonalCalendarAddNative",
  "ConfirmPersonalCalendarAddNative",
  "PreviewPersonalCalendarCancelNative",
  "ConfirmPersonalCalendarCancelNative",
  "ListPersonalTodosNative",
  "PreviewPersonalTodoAddNative",
  "ConfirmPersonalTodoAddNative",
  "PreviewPersonalTodoCompleteNative",
  "ConfirmPersonalTodoCompleteNative",
  "ReadPersonalTodoStatusNative",
  "ListSignalWatchHistoryNative",
  "PreviewSignalWatchNative",
  "StartSignalWatchNative",
  "RequestSignalWatchStopNative",
  "ReadSignalWatchStatusNative",
  "PreviewSignalBaselineNative",
  "ConfirmSignalBaselineNative",
  "PreviewSignalChangeSourceNative",
  "ConfirmSignalChangeSourceNative",
  "TickSignalMandateNative",
  "ControlSignalMandateNative",
  "ReadPersonalMemoryListNative",
  "ReadPersonalMemoryDetailNative",
  "PreviewPersonalMemoryChangeNative",
  "ConfirmPersonalMemoryChangeNative",
]);

const nativeSourceFields = new Set(["id", "revision", "confirm"]);
const nativeFollowupFields = new Set(["id", "revision", "intent_id", "signal_id", "constraint_id", "decision_version", "text", "due", "confirm"]);
const nativeDiscoveryChoiceFields = new Set(["id", "action", "reason", "expected_revision", "confirm"]);
const nativeAdoptionMethods = new Set(["PreviewDiscoveryAdoptionNative", "ConfirmDiscoveryAdoptionNative", "ReadDiscoveryAdoptionStatusNative"]);
const nativeAdoptionFields = new Set(["id", "workspace", "pick", "expected_revision", "report_digest"]);
const nativeAdoptionConfirmFields = new Set([...nativeAdoptionFields, "confirm"]);
const nativeAdoptionStatusFields = new Set(["id", "workspace"]);
const nativeOutcomeMethods = new Set(["ReadDiscoveryOutcomeNative", "PreviewDiscoveryOutcomeNative", "ConfirmDiscoveryOutcomeNative"]);
const nativeOutcomeFields = new Set(["id", "workspace", "report_digest", "task_id", "expected_task_revision", "expected_report_id", "decision", "minutes", "text", "source"]);
const nativeOutcomeConfirmFields = new Set([...nativeOutcomeFields, "confirm"]);
const nativeSelectionMethods = new Set(["ReadSelectedDiscoveryChoicesNative", "PreviewSelectedDiscoveryNative", "ReviewSelectedDiscoverySendPlanNative", "ConfirmSelectedDiscoveryRunNative", "ReadSelectedDiscoveryRunStatusNative", "RequestSelectedDiscoveryRunStopNative"]);
const nativeSelectionFields = new Set(["id", "revision", "intent_id", "signal_id", "constraint_id", "decision_version"]);
const nativeSelectionPreviewFields = new Set([...nativeSelectionFields, "trial", "case_id", "counterexample_id"]);
const nativeSendPlanFields = new Set([...nativeSelectionPreviewFields, "input_digest", "review_digest"]);
const nativeRunFields = new Set([...nativeSendPlanFields, "plan_review_digest", "allow_selected_memory"]);
const nativeStopFields = new Set(["study_id", "plan_review_digest"]);
const nativeProbeMethods = new Set(["PreviewAssistantProbeNative", "ConfirmAssistantProbeNative", "ReadAssistantProbeStatusNative"]);
const nativeProbeConfirmFields = new Set(["probe_id", "preview_digest"]);
const nativeAdmissionMethods = new Set(["PreviewAssistantAdmissionNative", "ConfirmAssistantAdmissionNative", "ReadAssistantAdmissionStatusNative"]);
const nativeAdmissionConfirmFields = new Set(["probe_id", "review_digest"]);
const nativePersonalMethods = new Set(["ReadPersonalMemoryListNative", "ReadPersonalMemoryDetailNative", "PreviewPersonalMemoryChangeNative", "ConfirmPersonalMemoryChangeNative"]);
const nativePersonalDetailFields = new Set(["role", "base_digest", "id"]);
const nativePersonalChangeFields = new Set(["role", "base_digest", "action", "id", "kind", "text", "source", "ttl_hours"]);
const nativePersonalConfirmFields = new Set([...nativePersonalChangeFields, "review_digest"]);
const nativePersonalAddKinds = new Set(["intent", "constraint", "preference", "background", "case", "counterexample"]);
const publicCaptureFields = new Set(["url", "match", "kind", "allow_public_read"]);
const trackFields = new Set(["base_digest", "record_id", "title", "match", "every_minutes", "duration_hours", "checks"]);
const changeSourceFields = new Set(["mandate_id", "revision", "change_digest", "allow_public_read"]);
const baselineFields = new Set(["mandate_id", "revision", "change_digest", "signal_id"]);
const watchFields = new Set(["mandate_id", "revision", "duration_minutes", "max_checks"]);
const todoAddFields = new Set(["base_digest", "text", "due_at"]);
const todoCompleteFields = new Set(["base_digest", "record_id"]);
const reminderFields = new Set(["base_digest", "record_id", "duration_hours"]);
const reminderWaitFields = new Set(["mandate_id", "revision", "duration_minutes"]);
const reminderAckFields = new Set(["mandate_id", "reminder_id"]);
const reminderAckPreviewFields = new Set([...reminderAckFields, "base_digest"]);
const calendarAddFields = new Set(["base_digest", "text", "start_at", "end_at"]);
const calendarCancelFields = new Set(["base_digest", "record_id"]);
const calendarMethods = new Set(["ListPersonalCalendarNative", "ReadPersonalCalendarStatusNative", "PreviewPersonalCalendarAddNative", "ConfirmPersonalCalendarAddNative", "PreviewPersonalCalendarCancelNative", "ConfirmPersonalCalendarCancelNative"]);
const todoRecordMethods = new Set(["ListPersonalTodosNative", "ReadPersonalTodoStatusNative", "PreviewPersonalTodoAddNative", "ConfirmPersonalTodoAddNative", "PreviewPersonalTodoCompleteNative", "ConfirmPersonalTodoCompleteNative"]);
const todoFields = new Map<string, Set<string>>([
  ["PreviewPersonalCalendarAddNative", calendarAddFields],
  ["ConfirmPersonalCalendarAddNative", new Set([...calendarAddFields, "record_id", "created_at", "valid_until", "review_digest", "allow_local_calendar"])],
  ["PreviewPersonalCalendarCancelNative", calendarCancelFields],
  ["ConfirmPersonalCalendarCancelNative", new Set([...calendarCancelFields, "reviewed_at", "valid_until", "review_digest", "allow_local_calendar"])],
  ["ReadPersonalTodoReminderAckStatusNative", reminderAckFields],
  ["PreviewPersonalTodoReminderAckNative", reminderAckPreviewFields],
  ["ConfirmPersonalTodoReminderAckNative", new Set([...reminderAckPreviewFields, "reviewed_at", "valid_until", "review_digest", "allow_local_acknowledge"])],
  ["PreviewPersonalTodoReminderWaitNative", reminderWaitFields],
  ["StartPersonalTodoReminderWaitNative", new Set([...reminderWaitFields, "wait_id", "created_at", "until", "valid_until", "review_digest", "allow_local_reminder"])],
  ["RequestPersonalTodoReminderWaitStopNative", new Set(["wait_id", "review_digest"])],
  ["PreviewPersonalTodoReminderNative", reminderFields],
  ["ConfirmPersonalTodoReminderNative", new Set([...reminderFields, "mandate_id", "reminder_id", "record_digest", "review_digest", "created_at", "due_at", "until", "valid_until", "allow_local_reminder"])],
  ["CheckPersonalTodoReminderNative", new Set(["mandate_id", "revision", "allow_local_reminder"])],
  ["ControlPersonalTodoReminderNative", new Set(["mandate_id", "revision", "action"])],
  ["PreviewPersonalTodoAddNative", todoAddFields],
  ["ConfirmPersonalTodoAddNative", new Set([...todoAddFields, "record_id", "created_at", "valid_until", "review_digest"])],
  ["PreviewPersonalTodoCompleteNative", todoCompleteFields],
  ["ConfirmPersonalTodoCompleteNative", new Set([...todoCompleteFields, "reviewed_at", "valid_until", "review_digest"])],
]);
const personalChatFields = new Set(["role", "question"]);
const continuationFields = new Set(["chat_id", "tail_run_id", "question"]);
const chatMemoryFields = new Set(["chat_id", "run_id", "role", "history_digest"]);
const chatWithMemoryFields = new Set(["role", "question", "memory_id", "base_digest"]);
const chatFields = new Map<string, Set<string>>([
  ["PreviewPersonalChatWithMemoryNative", chatWithMemoryFields],
  ["ConfirmPersonalChatWithMemoryNative", new Set([...chatWithMemoryFields, "chat_id", "run_id", "created_at", "valid_until", "review_digest", "memory_digest", "allow_model_send", "allow_memory_send"])],
  ["PreviewPersonalChatMemoryNative", chatMemoryFields],
  ["ConfirmPersonalChatMemoryNative", new Set([...chatMemoryFields, "base_digest", "record_id", "review_digest", "reviewed_at", "valid_until", "allow_memory_save"])],
  ["PreviewPersonalChatContinuationNative", continuationFields],
  ["ConfirmPersonalChatContinuationNative", new Set([...continuationFields, "run_id", "history_digest", "review_digest", "created_at", "valid_until", "allow_model_send", "allow_history_send"])],
  ["ReadPersonalChatTurnStatusNative", new Set(["chat_id", "run_id"])],
  ["RequestPersonalChatTurnStopNative", new Set(["chat_id", "run_id", "review_digest"])],
  ["PreviewPersonalChatNative", personalChatFields],
  ["ConfirmPersonalChatNative", new Set([...personalChatFields, "chat_id", "run_id", "created_at", "valid_until", "review_digest", "allow_model_send"])],
  ["RequestPersonalChatStopNative", new Set(["chat_id", "review_digest"])],
]);
const captureTrackFields = new Map<string, Set<string>>([
  ["PreviewSignalWatchNative", watchFields],
  ["StartSignalWatchNative", new Set([...watchFields, "watch_id", "created_at", "until", "valid_until", "review_digest", "allow_public_read"])],
  ["RequestSignalWatchStopNative", new Set(["watch_id", "review_digest"])],
  ["PreviewSignalBaselineNative", baselineFields],
  ["ConfirmSignalBaselineNative", new Set([...baselineFields, "base_digest", "review_digest"])],
  ["PreviewSignalChangeSourceNative", changeSourceFields],
  ["ConfirmSignalChangeSourceNative", new Set([...changeSourceFields, "base_digest", "review_digest"])],
  ["PreviewPublicSourceNative", publicCaptureFields],
  ["ConfirmPublicSourceNative", new Set([...publicCaptureFields, "base_digest", "source_digest", "review_digest"])],
  ["PreviewSignalMandateNative", trackFields],
  ["ConfirmSignalMandateNative", new Set([...trackFields, "mandate_id", "created_at", "until", "valid_until", "review_digest"])],
  ["TickSignalMandateNative", new Set(["mandate_id", "revision", "allow_public_read"])],
  ["ControlSignalMandateNative", new Set(["mandate_id", "revision", "action"])],
]);
const nativeProbeID = /^probe_[0-9a-f]{32}$/u;
const nativePersonalChatID = /^chat_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/u;
const nativePersonalChatRunID = /^run_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/u;
const nativeTodoReminderWaitID = /^wait_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/u;
const nativeSignalWatchID = /^watch_[0-9a-f]{64}$/u;
const nativeMandateID = /^mandate_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/u;
const nativeTrialName = /^[A-Za-z0-9_-]{1,48}$/u;
const nativeTaskID = /^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/u;
const nativeMemoryID = /^item_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/u;
const nativeStudyID = /^study_[0-9a-f]{64}$/;
const nativeReportDigest = /^sha256:[0-9a-f]{64}$/;

function validNativeStudyID(value: unknown): value is string {
  return typeof value === "string" && value.length === 70 && nativeStudyID.test(value);
}

function validNativeReportDigest(value: unknown): value is string {
  return typeof value === "string" && value.length === 71 && nativeReportDigest.test(value);
}

function nonemptyNativeString(value: unknown): value is string {
  return typeof value === "string" && value.trim() !== "";
}

function positiveNativeRevision(value: unknown): value is number {
  return typeof value === "number" && Number.isSafeInteger(value) && value > 0;
}

// 只做本机路径形状核对，不归一化、不读取目录。真实规范路径/隔离由 App 验证。
function validNativeAdoptionWorkspace(value: unknown): value is string {
  if (typeof value !== "string" || value.trim() !== value
      || /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u2028-\u202e\u2066-\u2069]/u.test(value)) return false;
  const posix = value.startsWith("/") && !value.startsWith("//") && !value.startsWith("/\\");
  const drive = /^[A-Za-z]:[\\/]/u.test(value);
  if (!posix && !drive) return false;
  const parts = (posix ? value.slice(1) : value.slice(3)).split(/[\\/]/u).filter(Boolean);
  if (!parts.length || parts.some(part => part === "." || part === "..")) return false;
  if (posix && parts[0] === "dev") return false;
  if (drive && parts.some(part => /[ .]$/u.test(part) || part.includes(":")
      || /^(?:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\..*)?$/iu.test(part))) return false;
  return true;
}

function validNativeOutcomeText(value: unknown): value is string {
  if (!nonemptyNativeString(value) || /[\u0000-\u001f\u007f-\u009f\u061c\u200e\u200f\u2028-\u202e\u2066-\u2069]/u.test(value)) return false;
  // 未配对代理码点在 JSON/UTF-8 转换时会失真；合法 Unicode 文字和原始空格原样保留。
  for (const character of value) {
    const unit = character.charCodeAt(0);
    if (character.length === 1 && unit >= 0xd800 && unit <= 0xdfff) return false;
  }
  return true;
}

function validNativePersonalRole(value: unknown): value is PersonalMemoryRole {
  return value === "explorer" || value === "organizer";
}

function validNativePersonalText(value: unknown, maxBytes: number, allowEmpty = false): value is string {
  // 不替用户改写文字或出处；与 App 的单行 UTF-8 / 字节上限保持一致。
  if (allowEmpty && value === "") return true;
  return validNativeOutcomeText(value) && value.trim() === value && new TextEncoder().encode(value).length <= maxBytes;
}

function matchesNativePattern(value: unknown, pattern: RegExp): value is string {
  return typeof value === "string" && pattern.exec(value)?.[0] === value;
}

// URL 解析器会移除 :443、空查询和部分空白；先对原串做检查，不改写用户输入。
// 域名解析、地址范围及最终网络授权只由 App/运行时判定。
function validNativePublicURL(value: unknown): boolean {
  if (!validNativePersonalText(value, 512) || !value.startsWith("https://") || /[\s\\?#]/u.test(value)) return false;
  const authority = value.slice(8).split("/", 1)[0];
  if (!authority.includes(".") || /[:@%]/u.test(authority)) return false;
  try { return new URL(value).hostname.includes("."); } catch { return false; }
}

function inNativeRange(value: unknown, min: number, max: number): boolean {
  return typeof value === "number" && Number.isSafeInteger(value) && value >= min && value <= max;
}

// 保留 App 的 RFC3339 时间原串和纳秒精度，不从浏览器时钟重算授权。
function validNativeReviewTime(value: unknown): boolean {
  return matchesNativePattern(value, /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?(?:Z|[+-]\d\d:\d\d)$/u)
    && Number.isFinite(Date.parse(value));
}

// 对话允许用户原始 LF 和 tab，但不接受其他控制码、双向控制或失真的 UTF-16 代理码点。
function validNativePersonalChatQuestion(value: unknown): boolean {
  if (!nonemptyNativeString(value) || /[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u061c\u200e\u200f\u202a-\u202e\u2066-\u2069]/u.test(value)) return false;
  for (const character of value) {
    const unit = character.charCodeAt(0);
    if (character.length === 1 && unit >= 0xd800 && unit <= 0xdfff) return false;
  }
  return new TextEncoder().encode(value).length <= 8192;
}

// 只接受 Go 序列化的规范 UTC 原时间。五分钟内纳秒部分须完全相同，不用毫秒舍入扩大窗口。
function validNativeChatMemoryTime(value: unknown): value is string {
  if (typeof value !== "string" || !matchesNativePattern(value, /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,8}[1-9])?Z$/u)
      || !validNativeTodoTime(value)) return false;
  return new Date(value).toISOString().slice(0, 19) === value.slice(0, 19);
}

function validNativeChatMemoryWindow(reviewed: unknown, until: unknown): boolean {
  return validNativeChatMemoryTime(reviewed) && validNativeChatMemoryTime(until)
    && reviewed.slice(19) === until.slice(19) && Date.parse(until) - Date.parse(reviewed) === 300000;
}

// 比较规范UTC原串的完整纳秒位数；不能用毫秒舍入把截止边界前移或后移。
function nativeUTCBefore(a: string, b: string): boolean {
  const secA = a.slice(0, 19), secB = b.slice(0, 19);
  if (secA !== secB) return secA < secB;
  return a.slice(19, -1).replace(".", "").padEnd(9, "0") < b.slice(19, -1).replace(".", "").padEnd(9, "0");
}
// UTC时间均已先做规范校验，毫秒差等于上限时仍须比较完整纳秒余量。
function nativeUTCAtMostDuration(created: string, until: string, limitMs: number): boolean {
  const elapsed = Date.parse(until) - Date.parse(created);
  if (elapsed !== limitMs) return elapsed < limitMs;
  const fraction = (value: string) => value.slice(19, -1).replace(".", "").padEnd(9, "0");
  return fraction(until) <= fraction(created);
}
function validNativeTodoReminderWaitWindow(created: unknown, until: unknown, validUntil: unknown, minutes: number): boolean {
  if (!validNativeChatMemoryTime(created) || !validNativeChatMemoryTime(until) || !validNativeChatMemoryTime(validUntil)
      || !nativeUTCBefore(created, until) || !nativeUTCAtMostDuration(created, until, minutes * 60000)) return false;
  // 原委托期限可能提前裁剪，审核有效期取等待窗口与5分钟的较早者。
  return nativeUTCAtMostDuration(created, until, 300000) ? validUntil === until : validNativeChatMemoryWindow(created, validUntil);
}
function validNativeTodoReminderWindow(created: unknown, due: unknown, until: unknown, validUntil: unknown, hours: number): boolean {
  return validNativeChatMemoryTime(created) && validNativeChatMemoryTime(due) && validNativeChatMemoryTime(until)
    && validNativeChatMemoryWindow(created, validUntil)
    && created.slice(19) === until.slice(19) && Date.parse(until) - Date.parse(created) === hours * 3600000
    && nativeUTCBefore(due, until);
}

// 时区须来自用户输入；先核原始本地日期，再按显式偏移求绝对秒和完整纳秒。
function nativeCalendarInstant(value: unknown): { second: number; nano: string } | undefined {
  if (typeof value !== "string") return;
  const match = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,9}))?(Z|([+-])(\d\d):(\d\d))$/u.exec(value);
  if (!match || match[0] !== value || match[3] === "-00:00") return;
  const local = Date.parse(match[1] + "Z"), hour = Number(match[5] || 0), minute = Number(match[6] || 0);
  if (!Number.isFinite(local) || hour >= 24 || minute >= 60 || new Date(local).toISOString().slice(0, 19) !== match[1]
      || Number(match[1].slice(0, 4)) < 1) return;
  const offset = (hour * 60 + minute) * (match[4] === "-" ? -1 : 1);
  const second = local - offset * 60000;
  const year = new Date(second).getUTCFullYear(), nano = (match[2] || "").padEnd(9, "0");
  if (year < 1 || year > 9999 || second === Date.parse("0001-01-01T00:00:00Z") && nano === "000000000") return;
  return { second, nano };
}

function nativeCalendarBefore(a: unknown, b: unknown): boolean {
  const first = nativeCalendarInstant(a), last = nativeCalendarInstant(b);
  return !!first && !!last && (first.second < last.second || first.second === last.second && first.nano < last.nano);
}
function nativeCalendarSameTime(a: unknown, b: unknown): boolean {
  const first = nativeCalendarInstant(a), last = nativeCalendarInstant(b);
  return !!first && !!last && first.second === last.second && first.nano === last.nano;
}

// 原待办可能保留旧记录的明确时区；五分钟比较绝对秒与完整纳秒，非浏览器时钟。
function nativeTodoReviewWindow(reviewed: unknown, until: unknown): boolean {
  const first = nativeCalendarInstant(reviewed), last = nativeCalendarInstant(until);
  return !!first && !!last && last.second - first.second === 300000 && first.nano === last.nano;
}

function validNativeTodoTime(value: unknown): boolean {
  if (!validNativeReviewTime(value) || typeof value !== "string") return false;
  const date = new Date(value);
  if (date.getUTCFullYear() < 1 || date.getUTCFullYear() > 9999) return false;
  // Go 零时刻无效，但保留真实的亚毫秒精度，不用 Date 的毫秒精度替代用户的原串。
  return date.getTime() !== Date.parse("0001-01-01T00:00:00Z") || /\.\d*[1-9]\d*(?:Z|[+-]\d\d:\d\d)$/u.test(value);
}

/** 新个人资料入口只接收精确 DTO，不转交未知属性、访问器或未经选择的路径。 */
function nativePrivateArgs(method: string, args: unknown[]): unknown[] {
  const adoption = nativeAdoptionMethods.has(method);
  const outcome = nativeOutcomeMethods.has(method);
  const selection = nativeSelectionMethods.has(method);
  const probe = nativeProbeMethods.has(method);
  const admission = nativeAdmissionMethods.has(method);
  const personal = nativePersonalMethods.has(method);
  const captureTrack = captureTrackFields.get(method);
  const todo = todoFields.get(method);
  const chat = chatFields.get(method);
  const reject = () => {
    const detail = personal ? "原生个人资料请求字段或编号不合法"
      : admission ? "原生助手人工准入请求字段或编号不合法"
      : probe ? "原生助手探测请求字段或编号不合法"
      : adoption || outcome || selection || method === "ReadDiscoveryReportNative" || method === "ChooseDiscoveryNative"
        ? "原生探索报告请求字段或编号不合法" : "原生信号请求字段或编号不合法";
    throw new BridgeUnavailableError(method, detail);
  };
  if (method === "ReadPersonalChatStatusNative" || method === "ReadPersonalChatConversationNative") {
    if (args.length !== 1 || !matchesNativePattern(args[0], nativePersonalChatID)) reject();
    return args;
  }
  if (method === "ReadAttention" || method === "ListPersonalTodosNative" || method === "ListPersonalCalendarNative") {
    if (args.length !== 0) reject();
    return args;
  }
  if (method === "ReadPersonalTodoReminderWaitStatusNative") {
    if (args.length !== 1 || !matchesNativePattern(args[0], nativeTodoReminderWaitID)) reject();
    return args;
  }
  if (method === "ReadPersonalTodoReminderStatusNative" || method === "ListPersonalTodoReminderWaitHistoryNative") {
    if (args.length !== 1 || !matchesNativePattern(args[0], nativeMandateID)) reject();
    return args;
  }
  if (method === "ReadPersonalTodoStatusNative" || method === "ReadPersonalCalendarStatusNative") {
    if (args.length !== 1 || !matchesNativePattern(args[0], nativeMemoryID)) reject();
    return args;
  }
  if (method === "ListSignalWatchHistoryNative" || method === "ListPersonalChatHistoryNative" || method === "ListPersonalTodoReminderHistoryNative") {
    if (args.length !== 0) reject();
    return args;
  }
  if (method === "ReadSignalWatchStatusNative") {
    if (args.length !== 1 || !matchesNativePattern(args[0], nativeSignalWatchID)) reject();
    return args;
  }
  if (method === "ReadSignalMandateStatusNative") {
    if (args.length !== 1 || !matchesNativePattern(args[0], nativeMandateID)) reject();
    return args;
  }
  if (method === "ReadPersonalMemoryListNative") {
    if (args.length !== 1 || !validNativePersonalRole(args[0])) reject();
    return args;
  }
  if (method === "PreviewAssistantProbeNative") {
    if (args.length !== 0) reject();
    return args;
  }
  if (method === "ReadAssistantProbeStatusNative" || method === "PreviewAssistantAdmissionNative" || method === "ReadAssistantAdmissionStatusNative") {
    if (args.length !== 1 || !matchesNativePattern(args[0], nativeProbeID)) reject();
    return args;
  }
  if (method === "ReadDiscoveryReportNative" || method === "ReadSelectedDiscoveryRunStatusNative") {
    if (args.length !== 1 || !validNativeStudyID(args[0])) reject();
    return args;
  }
  if (method === "ReadSignalSourceHintNative") {
    if (args.length !== 2 || !nonemptyNativeString(args[0]) || !positiveNativeRevision(args[1])) reject();
    return args;
  }
  if (method === "ReadSignalFollowupStatusNative") {
    if (args.length !== 1 || !nonemptyNativeString(args[0])) reject();
    return args;
  }
  if (!adoption && !outcome && !selection && !probe && !admission && !personal && !captureTrack && !todo && !chat && method !== "ReadBoundSignalSourceNative" && method !== "PrepareSignalFollowupNative" && method !== "ChooseDiscoveryNative") return args;
  const input = args[0];
  if (args.length !== 1 || !input || typeof input !== "object") return reject();
  const prototype = Object.getPrototypeOf(input);
  if (prototype !== Object.prototype && prototype !== null) return reject();
  const allowed = chat ? chat : todo ? todo : captureTrack ? captureTrack : method === "ReadBoundSignalSourceNative" ? nativeSourceFields
    : method === "PrepareSignalFollowupNative" ? nativeFollowupFields
    : method === "ChooseDiscoveryNative" ? nativeDiscoveryChoiceFields
    : method === "PreviewDiscoveryAdoptionNative" ? nativeAdoptionFields
    : method === "ConfirmDiscoveryAdoptionNative" ? nativeAdoptionConfirmFields
    : method === "PreviewDiscoveryOutcomeNative" ? nativeOutcomeFields
    : method === "ConfirmDiscoveryOutcomeNative" ? nativeOutcomeConfirmFields
    : method === "ReadSelectedDiscoveryChoicesNative" ? nativeSelectionFields
    : method === "PreviewSelectedDiscoveryNative" ? nativeSelectionPreviewFields
    : method === "ReviewSelectedDiscoverySendPlanNative" ? nativeSendPlanFields
    : method === "ConfirmSelectedDiscoveryRunNative" ? nativeRunFields
    : method === "RequestSelectedDiscoveryRunStopNative" ? nativeStopFields
    : method === "ConfirmAssistantProbeNative" ? nativeProbeConfirmFields
    : method === "ConfirmAssistantAdmissionNative" ? nativeAdmissionConfirmFields
    : method === "ReadPersonalMemoryDetailNative" ? nativePersonalDetailFields
    : method === "PreviewPersonalMemoryChangeNative" ? nativePersonalChangeFields
    : method === "ConfirmPersonalMemoryChangeNative" ? nativePersonalConfirmFields : nativeAdoptionStatusFields;
  const request: Record<string, unknown> = {};
  for (const key of Reflect.ownKeys(input)) {
    if (typeof key !== "string" || !allowed.has(key)) return reject();
    const property = Object.getOwnPropertyDescriptor(input, key);
    if (!property?.enumerable || !("value" in property)) return reject();
    request[key] = property.value;
  }
  if (chat) {
    if ([...chat].some(key => !Object.prototype.hasOwnProperty.call(request, key))) return reject();
    if (method === "PreviewPersonalChatWithMemoryNative" || method === "ConfirmPersonalChatWithMemoryNative") {
      if (!validNativePersonalRole(request.role) || !validNativePersonalChatQuestion(request.question)
          || !matchesNativePattern(request.memory_id, nativeMemoryID) || !validNativeReportDigest(request.base_digest)) return reject();
      if (method === "ConfirmPersonalChatWithMemoryNative" && (!matchesNativePattern(request.chat_id, nativePersonalChatID)
          || !matchesNativePattern(request.run_id, nativePersonalChatRunID) || !validNativeReportDigest(request.review_digest)
          || !validNativeReportDigest(request.memory_digest) || new Set([request.base_digest, request.memory_digest, request.review_digest]).size !== 3
          || !validNativeChatMemoryWindow(request.created_at, request.valid_until)
          || request.allow_model_send !== true || request.allow_memory_send !== true)) return reject();
      return [request];
    }
    if (method === "PreviewPersonalChatMemoryNative" || method === "ConfirmPersonalChatMemoryNative") {
      if (!matchesNativePattern(request.chat_id, nativePersonalChatID) || !matchesNativePattern(request.run_id, nativePersonalChatRunID)
          || !validNativePersonalRole(request.role) || !validNativeReportDigest(request.history_digest)) return reject();
      if (method === "ConfirmPersonalChatMemoryNative" && (!validNativeReportDigest(request.base_digest)
          || !matchesNativePattern(request.record_id, nativeMemoryID) || !validNativeReportDigest(request.review_digest)
          || request.review_digest === request.base_digest || request.review_digest === request.history_digest
          || !validNativeChatMemoryWindow(request.reviewed_at, request.valid_until) || request.allow_memory_save !== true)) return reject();
      return [request];
    }
    if (method === "ReadPersonalChatTurnStatusNative" || method === "RequestPersonalChatTurnStopNative") {
      if (!matchesNativePattern(request.chat_id, nativePersonalChatID) || !matchesNativePattern(request.run_id, nativePersonalChatRunID)
          || (method === "RequestPersonalChatTurnStopNative" && !validNativeReportDigest(request.review_digest))) return reject();
      return [request];
    }
    if (method === "PreviewPersonalChatContinuationNative" || method === "ConfirmPersonalChatContinuationNative") {
      if (!matchesNativePattern(request.chat_id, nativePersonalChatID) || !matchesNativePattern(request.tail_run_id, nativePersonalChatRunID)
          || !validNativePersonalChatQuestion(request.question)) return reject();
      if (method === "ConfirmPersonalChatContinuationNative" && (!matchesNativePattern(request.run_id, nativePersonalChatRunID)
          || request.run_id === request.tail_run_id || !validNativeReportDigest(request.review_digest)
          || !validNativeReportDigest(request.history_digest) || request.history_digest === request.review_digest
          || !validNativeReviewTime(request.created_at) || !validNativeReviewTime(request.valid_until)
          || request.allow_model_send !== true || request.allow_history_send !== true)) return reject();
      return [request];
    }
    if (method === "RequestPersonalChatStopNative") {
      if (!matchesNativePattern(request.chat_id, nativePersonalChatID) || !validNativeReportDigest(request.review_digest)) return reject();
      return [request];
    }
    if (!validNativePersonalRole(request.role) || !validNativePersonalChatQuestion(request.question)) return reject();
    if (method === "ConfirmPersonalChatNative" && (!matchesNativePattern(request.chat_id, nativePersonalChatID)
        || !matchesNativePattern(request.run_id, nativePersonalChatRunID) || !validNativeReviewTime(request.created_at)
        || !validNativeReviewTime(request.valid_until) || !validNativeReportDigest(request.review_digest)
        || request.allow_model_send !== true)) return reject();
    return [request];
  }
  if (todo && ["ReadPersonalTodoReminderAckStatusNative", "PreviewPersonalTodoReminderAckNative", "ConfirmPersonalTodoReminderAckNative"].includes(method)) {
    if ([...todo].some(key => !Object.prototype.hasOwnProperty.call(request, key))
        || !nativeTodoReminderAckTargetOK(request.mandate_id, request.reminder_id)) return reject();
    if (method !== "ReadPersonalTodoReminderAckStatusNative" && !validNativeReportDigest(request.base_digest)) return reject();
    if (method === "ConfirmPersonalTodoReminderAckNative" && (!validNativeReportDigest(request.review_digest)
        || request.review_digest === request.base_digest || !validNativeChatMemoryWindow(request.reviewed_at, request.valid_until)
        || request.allow_local_acknowledge !== true)) return reject();
    return [request];
  }
  if (todo && calendarMethods.has(method)) {
    if ([...todo].some(key => !Object.prototype.hasOwnProperty.call(request, key)) || !validNativeReportDigest(request.base_digest)) return reject();
    if (todo.has("text") && (!validNativePersonalText(request.text, 1024) || !nativeCalendarBefore(request.start_at, request.end_at))) return reject();
    if (todo.has("record_id") && !matchesNativePattern(request.record_id, nativeMemoryID)) return reject();
    if (todo.has("review_digest") && (!validNativeReportDigest(request.review_digest) || request.review_digest === request.base_digest
        || !validNativeChatMemoryWindow(todo.has("created_at") ? request.created_at : request.reviewed_at, request.valid_until)
        || request.allow_local_calendar !== true)) return reject();
    return [request];
  }
  if (todo && ["PreviewPersonalTodoReminderWaitNative", "StartPersonalTodoReminderWaitNative", "RequestPersonalTodoReminderWaitStopNative"].includes(method)) {
    if ([...todo].some(key => !Object.prototype.hasOwnProperty.call(request, key))) return reject();
    if (method === "RequestPersonalTodoReminderWaitStopNative") {
      if (!matchesNativePattern(request.wait_id, nativeTodoReminderWaitID) || !validNativeReportDigest(request.review_digest)) return reject();
      return [request];
    }
    if (!matchesNativePattern(request.mandate_id, nativeMandateID) || !positiveNativeRevision(request.revision)
        || !inNativeRange(request.duration_minutes, 1, 1440)) return reject();
    if (method === "StartPersonalTodoReminderWaitNative" && (!matchesNativePattern(request.wait_id, nativeTodoReminderWaitID)
        || !validNativeReportDigest(request.review_digest) || !validNativeTodoReminderWaitWindow(request.created_at, request.until, request.valid_until, Number(request.duration_minutes))
        || request.allow_local_reminder !== true)) return reject();
    return [request];
  }
  if (todo && ["CheckPersonalTodoReminderNative", "ControlPersonalTodoReminderNative", "PreviewPersonalTodoReminderNative", "ConfirmPersonalTodoReminderNative"].includes(method)) {
    if ([...todo].some(key => !Object.prototype.hasOwnProperty.call(request, key))) return reject();
    if (method === "CheckPersonalTodoReminderNative" || method === "ControlPersonalTodoReminderNative") {
      if (!matchesNativePattern(request.mandate_id, nativeMandateID) || !positiveNativeRevision(request.revision)) return reject();
      if (method === "CheckPersonalTodoReminderNative") {
        if (request.allow_local_reminder !== true) return reject();
      } else if (!["pause", "resume", "revoke"].some(action => action === request.action)) return reject();
      return [request];
    }
    if (!validNativeReportDigest(request.base_digest) || !matchesNativePattern(request.record_id, nativeMemoryID)
        || !inNativeRange(request.duration_hours, 1, 2160)) return reject();
    if (method === "ConfirmPersonalTodoReminderNative" && (!matchesNativePattern(request.mandate_id, nativeMandateID)
        || request.mandate_id !== "mandate_" + String(request.record_id).slice(5)
        || !matchesNativePattern(request.reminder_id, nativeMemoryID) || request.reminder_id === request.record_id
        || !validNativeReportDigest(request.record_digest) || !validNativeReportDigest(request.review_digest)
        || new Set([request.base_digest, request.record_digest, request.review_digest]).size !== 3
        || !validNativeTodoReminderWindow(request.created_at, request.due_at, request.until, request.valid_until, Number(request.duration_hours))
        || request.allow_local_reminder !== true)) return reject();
    return [request];
  }
  if (todo) {
    const owns = (key: string) => Object.prototype.hasOwnProperty.call(request, key);
    if ([...todo].some(key => key !== "due_at" && !owns(key)) || !validNativeReportDigest(request.base_digest)) return reject();
    if (todo.has("text") && (!validNativePersonalText(request.text, 1024)
        || owns("due_at") && !nativeCalendarInstant(request.due_at))) return reject();
    if (todo.has("record_id") && !matchesNativePattern(request.record_id, nativeMemoryID)) return reject();
    if (todo.has("review_digest") && (!validNativeReportDigest(request.review_digest) || request.review_digest === request.base_digest
        || !nativeTodoReviewWindow(todo.has("created_at") ? request.created_at : request.reviewed_at, request.valid_until))) return reject();
    return [request];
  }
  if (captureTrack) {
    if ([...captureTrack].some(key => !Object.prototype.hasOwnProperty.call(request, key))) return reject();
    if (method === "TickSignalMandateNative" || method === "ControlSignalMandateNative") {
      if (!matchesNativePattern(request.mandate_id, nativeMandateID) || !positiveNativeRevision(request.revision)) return reject();
      if (method === "TickSignalMandateNative") {
        if (request.allow_public_read !== true) return reject();
      } else if (!["pause", "resume", "revoke"].some(action => action === request.action)) return reject();
      return [request];
    }
    if (method === "RequestSignalWatchStopNative") {
      if (!matchesNativePattern(request.watch_id, nativeSignalWatchID) || !validNativeReportDigest(request.review_digest)) return reject();
      return [request];
    }
    if (method === "PreviewSignalWatchNative" || method === "StartSignalWatchNative") {
      if (!matchesNativePattern(request.mandate_id, nativeMandateID) || !positiveNativeRevision(request.revision)
          || !inNativeRange(request.duration_minutes, 1, 1440) || !inNativeRange(request.max_checks, 1, 8)
          || Number(request.revision) > Number.MAX_SAFE_INTEGER - Number(request.max_checks)) return reject();
      if (method === "StartSignalWatchNative" && (!matchesNativePattern(request.watch_id, nativeSignalWatchID)
          || !validNativeReviewTime(request.created_at) || !validNativeReviewTime(request.until)
          || !validNativeReviewTime(request.valid_until) || !validNativeReportDigest(request.review_digest)
          || request.allow_public_read !== true)) return reject();
      return [request];
    }
    if (method === "PreviewSignalBaselineNative" || method === "ConfirmSignalBaselineNative") {
      if (!matchesNativePattern(request.mandate_id, nativeMandateID) || !positiveNativeRevision(request.revision)
          || !validNativeReportDigest(request.change_digest) || !matchesNativePattern(request.signal_id, nativeMemoryID)) return reject();
      if (method === "ConfirmSignalBaselineNative" && (!validNativeReportDigest(request.base_digest)
          || !validNativeReportDigest(request.review_digest) || new Set([request.base_digest, request.review_digest, request.change_digest]).size !== 3)) return reject();
      return [request];
    }
    if (method === "PreviewSignalChangeSourceNative" || method === "ConfirmSignalChangeSourceNative") {
      if (!matchesNativePattern(request.mandate_id, nativeMandateID) || !positiveNativeRevision(request.revision)
          || !validNativeReportDigest(request.change_digest) || request.allow_public_read !== true) return reject();
      if (method === "ConfirmSignalChangeSourceNative" && (!validNativeReportDigest(request.base_digest)
          || !validNativeReportDigest(request.review_digest) || request.review_digest === request.change_digest
          || request.review_digest === request.base_digest || request.base_digest === request.change_digest)) return reject();
      return [request];
    }
    if (captureTrack.has("allow_public_read")) {
      if (request.allow_public_read !== true || !validNativePublicURL(request.url) || !validNativePersonalText(request.match, 512)
          || !["case", "signal", "counterexample"].some(kind => kind === request.kind)) return reject();
      if (captureTrack.has("review_digest") && (!validNativeReportDigest(request.base_digest)
          || !validNativeReportDigest(request.source_digest) || !validNativeReportDigest(request.review_digest)
          || request.review_digest === request.base_digest || request.review_digest === request.source_digest)) return reject();
    } else {
      if (!validNativeReportDigest(request.base_digest) || !matchesNativePattern(request.record_id, nativeMemoryID)
          || !validNativePersonalText(request.title, 256) || !validNativePersonalText(request.match, 512)
          || !inNativeRange(request.every_minutes, 15, 43200) || !inNativeRange(request.duration_hours, 1, 2160)
          || !inNativeRange(request.checks, 1, 512)) return reject();
      if (captureTrack.has("mandate_id") && (!matchesNativePattern(request.mandate_id, nativeMandateID)
          || !validNativeReviewTime(request.created_at) || !validNativeReviewTime(request.until)
          || !validNativeReviewTime(request.valid_until) || !validNativeReportDigest(request.review_digest)
          || request.review_digest === request.base_digest)) return reject();
    }
    return [request];
  }
  if (personal) {
    const own = (key: string) => Object.prototype.hasOwnProperty.call(request, key);
    if (!own("role") || !own("base_digest") || !validNativePersonalRole(request.role) || !validNativeReportDigest(request.base_digest)) return reject();
    if (method === "ReadPersonalMemoryDetailNative") {
      if (!own("id") || !matchesNativePattern(request.id, nativeMemoryID)) return reject();
      return [request];
    }
    if (!own("action") || (method === "ConfirmPersonalMemoryChangeNative" && (!own("review_digest") || !validNativeReportDigest(request.review_digest)))) return reject();
    if (request.action === "add") {
      if (own("id") || !own("kind") || !own("text") || !own("ttl_hours")
          || typeof request.kind !== "string" || !nativePersonalAddKinds.has(request.kind)
          || (request.role === "explorer" && request.kind === "background")
          || !validNativePersonalText(request.text, 1024) || !positiveNativeRevision(request.ttl_hours) || request.ttl_hours > 2160
          || (own("source") && !validNativePersonalText(request.source, 512, true))
          || ((request.kind === "case" || request.kind === "counterexample") && (!own("source") || request.source === ""))) return reject();
    } else if (request.action === "correct") {
      if (!own("id") || !matchesNativePattern(request.id, nativeMemoryID) || !own("text") || !validNativePersonalText(request.text, 1024)
          || own("kind") || own("source") || own("ttl_hours")) return reject();
    } else if (request.action === "withdraw") {
      if (!own("id") || !matchesNativePattern(request.id, nativeMemoryID) || own("kind") || own("source") || own("ttl_hours") || own("text")) return reject();
    } else return reject();
    return [request];
  }
  if (admission) {
    if ([...allowed].some(key => !Object.prototype.hasOwnProperty.call(request, key))
        || !matchesNativePattern(request.probe_id, nativeProbeID) || !validNativeReportDigest(request.review_digest)) return reject();
    return [request];
  }
  if (probe) {
    if ([...allowed].some(key => !Object.prototype.hasOwnProperty.call(request, key))
        || !matchesNativePattern(request.probe_id, nativeProbeID) || !validNativeReportDigest(request.preview_digest)) return reject();
    return [request];
  }
  if (method === "RequestSelectedDiscoveryRunStopNative") {
    if ([...allowed].some(key => !Object.prototype.hasOwnProperty.call(request, key))
        || !validNativeStudyID(request.study_id) || !validNativeReportDigest(request.plan_review_digest)) return reject();
    return [request];
  }
  if (selection) {
    if ([...allowed].some(key => !Object.prototype.hasOwnProperty.call(request, key))
        || !matchesNativePattern(request.id, nativeMandateID)
        || !positiveNativeRevision(request.revision) || !positiveNativeRevision(request.decision_version)) return reject();
    const ids = [request.intent_id, request.signal_id, request.constraint_id];
    if (method !== "ReadSelectedDiscoveryChoicesNative") {
      if (!matchesNativePattern(request.trial, nativeTrialName)) return reject();
      ids.push(request.case_id, request.counterexample_id);
    }
    if (!ids.every(id => matchesNativePattern(id, nativeMemoryID)) || new Set(ids).size !== ids.length) return reject();
    if ((method === "ReviewSelectedDiscoverySendPlanNative" || method === "ConfirmSelectedDiscoveryRunNative")
        && (!validNativeReportDigest(request.input_digest) || !validNativeReportDigest(request.review_digest))) return reject();
    if (method === "ConfirmSelectedDiscoveryRunNative"
        && (request.allow_selected_memory !== true || !validNativeReportDigest(request.plan_review_digest)
          || new Set([request.input_digest, request.review_digest, request.plan_review_digest]).size !== 3)) return reject();
    return [request];
  }
  if (outcome) {
    // 所有该入口允许的字段均为必填，尤其是明确的空 expected_report_id。
    if ([...allowed].some(key => !Object.prototype.hasOwnProperty.call(request, key))
        || !validNativeStudyID(request.id) || !validNativeAdoptionWorkspace(request.workspace)) return reject();
    if (method === "ReadDiscoveryOutcomeNative") return [request];
    if (!validNativeReportDigest(request.report_digest) || !matchesNativePattern(request.task_id, nativeTaskID)
        || !positiveNativeRevision(request.expected_task_revision)
        || (request.expected_report_id !== "" && !matchesNativePattern(request.expected_report_id, nativeMemoryID))
        || (request.decision !== "continue" && request.decision !== "hold" && request.decision !== "stop")
        || !positiveNativeRevision(request.minutes) || !validNativeOutcomeText(request.text) || !validNativeOutcomeText(request.source)
        || (method === "ConfirmDiscoveryOutcomeNative" && !validNativeReportDigest(request.confirm))) return reject();
    return [request];
  }
  if (adoption) {
    if (!validNativeStudyID(request.id) || !validNativeAdoptionWorkspace(request.workspace)) return reject();
    if (method === "ReadDiscoveryAdoptionStatusNative") return [request];
    const revision = request.expected_revision;
    if ((request.pick !== 1 && request.pick !== 2) || !validNativeReportDigest(request.report_digest)
        || typeof revision !== "number" || !Number.isSafeInteger(revision) || revision < 0
        || (method === "ConfirmDiscoveryAdoptionNative" && !validNativeReportDigest(request.confirm))) return reject();
    return [request];
  }
  if (method === "ChooseDiscoveryNative") {
    const revision = request.expected_revision;
    const reason = request.reason;
    if (!validNativeStudyID(request.id) || !validNativeReportDigest(request.confirm)
        || typeof revision !== "number" || !Number.isSafeInteger(revision) || revision < 0 || revision === Number.MAX_SAFE_INTEGER
        || (request.action !== "dismiss" && request.action !== "reopen")
        || (request.action === "dismiss" && reason !== "irrelevant" && reason !== "not_now" && reason !== "mistaken")
        || (request.action === "reopen" && reason !== undefined)) return reject();
    return [request];
  }
  if (!nonemptyNativeString(request.id) || !positiveNativeRevision(request.revision)
      || (request.confirm !== undefined && typeof request.confirm !== "string")) return reject();
  if (method === "PrepareSignalFollowupNative"
      && (!nonemptyNativeString(request.intent_id) || !nonemptyNativeString(request.signal_id)
        || (request.constraint_id !== undefined && typeof request.constraint_id !== "string")
        || !positiveNativeRevision(request.decision_version) || !nonemptyNativeString(request.text) || !nonemptyNativeString(request.due))) return reject();
  return [request];
}

const reminderHistoryGaps = new Set(["root_unavailable", "root_limit", "candidate_limit", "candidate_unverified", "changed", "output_limit"]);

// 目录不具备授权效力。仅从原生响应复制确切自有数据字段，拒绝额外属性和访问器。
function exactNativeHistoryObject(value: unknown, keys: readonly string[]): Record<string, unknown> | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return;
  const proto = Object.getPrototypeOf(value);
  if ((proto !== Object.prototype && proto !== null) || Reflect.ownKeys(value).length !== keys.length) return;
  const result: Record<string, unknown> = {};
  for (const key of keys) {
    const property = Object.getOwnPropertyDescriptor(value, key);
    if (!property?.enumerable || !("value" in property)) return;
    result[key] = property.value;
  }
  return result;
}

function exactNativeHistoryArray(value: unknown, limit: number): unknown[] | undefined {
  if (!Array.isArray(value) || Object.getPrototypeOf(value) !== Array.prototype || value.length > limit
      || Reflect.ownKeys(value).length !== value.length + 1) return;
  const result: unknown[] = [];
  for (let i = 0; i < value.length; i++) {
    const property = Object.getOwnPropertyDescriptor(value, String(i));
    if (!property?.enumerable || !("value" in property)) return;
    result.push(property.value);
  }
  return result;
}

function nativeTodoReminderHistoryResult(method: string, args: unknown[], value: unknown): unknown {
  const wait = method === "ListPersonalTodoReminderWaitHistoryNative";
  const reject = () => { throw new BridgeUnavailableError(method, "原生提醒目录无法核对"); };
  const outer = exactNativeHistoryObject(value, wait ? ["mandate_id", "coverage", "items", "gaps"] : ["coverage", "items", "gaps"]);
  if (!outer || (wait && outer.mandate_id !== args[0])) return reject();
  const { coverage } = outer;
  const items = exactNativeHistoryArray(outer.items, 24), gaps = exactNativeHistoryArray(outer.gaps, 6);
  if (!items || !gaps || !gaps.every(gap => typeof gap === "string" && reminderHistoryGaps.has(gap)) || new Set(gaps).size !== gaps.length) return reject();
  if (coverage === "complete") {
    if (gaps.length !== 0) return reject();
  } else if (coverage === "partial") {
    if (gaps.length === 0) return reject();
  } else if (coverage === "unavailable") {
    if (gaps.length === 0 || items.length !== 0) return reject();
  } else return reject();
  const ids = new Set<string>(), reminders = new Set<string>(), projected: Record<string, unknown>[] = [];
  for (const value of items) {
    const item = exactNativeHistoryObject(value, wait
      ? ["wait_id", "revision", "started_at", "until", "status"]
      : ["mandate_id", "record_id", "reminder_id", "created_at", "due_at", "until", "status"]);
    if (!item) return reject();
    if (wait) {
      if (!matchesNativePattern(item.wait_id, nativeTodoReminderWaitID) || ids.has(item.wait_id) || item.status !== "claimed"
          || !positiveNativeRevision(item.revision) || !validNativeChatMemoryTime(item.started_at)
          || !validNativeChatMemoryTime(item.until) || !nativeUTCBefore(item.started_at, item.until)) return reject();
      ids.add(item.wait_id);
    } else {
      if (!matchesNativePattern(item.mandate_id, nativeMandateID) || !matchesNativePattern(item.record_id, nativeMemoryID)
          || item.mandate_id !== "mandate_" + item.record_id.slice(5) || ids.has(item.mandate_id)
          || !matchesNativePattern(item.reminder_id, nativeMemoryID) || item.reminder_id === item.record_id || reminders.has(item.reminder_id)
          || item.status !== "recorded" || !validNativeChatMemoryTime(item.created_at) || !validNativeChatMemoryTime(item.due_at)
          || !validNativeChatMemoryTime(item.until) || !nativeUTCBefore(item.created_at, item.until)
          || !nativeUTCBefore(item.due_at, item.until)) return reject();
      ids.add(item.mandate_id);
      reminders.add(item.reminder_id);
    }
    projected.push(item);
  }
  return wait ? { mandate_id: args[0], coverage, items: projected, gaps } : { coverage, items: projected, gaps };
}

const ackIdentityKeys = ["mandate_id", "reminder_id"];
const ackBaseKeys = [...ackIdentityKeys, "base_digest"];

function exactNativeObjectState(value: unknown, stateKey: string): unknown {
  if (typeof value !== "object" || value === null) return undefined;
  const property = Object.getOwnPropertyDescriptor(value, stateKey);
  return property?.enumerable && "value" in property ? property.value : undefined;
}

function nativeTodoReminderAckTargetOK(mandateID: unknown, reminderID: unknown): boolean {
  return matchesNativePattern(mandateID, nativeMandateID) && matchesNativePattern(reminderID, nativeMemoryID)
    && reminderID !== "item_" + mandateID.slice(8);
}

function nativeTodoReminderAckViewResult(value: unknown, request: Record<string, unknown>): Record<string, unknown> | undefined {
  const state = exactNativeObjectState(value, "status");
  const known = state === "open" || state === "closed";
  if (!known && state !== "not_found" && state !== "not_created" && state !== "unconfirmed") return;
  const keys = [...ackIdentityKeys, "status"];
  if (known) keys.push("base_digest", "todo_id", "created_at");
  if (state === "closed") keys.push("closed_at");
  const row = exactNativeHistoryObject(value, keys);
  if (!row || row.mandate_id !== request.mandate_id || row.reminder_id !== request.reminder_id) return;
  if (!known) return row;
  if (!validNativeReportDigest(row.base_digest) || !matchesNativePattern(row.todo_id, nativeMemoryID)
      || row.mandate_id !== "mandate_" + row.todo_id.slice(5) || row.todo_id === row.reminder_id
      || !validNativeChatMemoryTime(row.created_at)) return;
  if (state === "closed" && (!validNativeChatMemoryTime(row.closed_at) || nativeUTCBefore(row.closed_at, row.created_at))) return;
  return row;
}

// 已阅服务只发布原提醒的闭合证据，不接受或透传待办正文、额外权限或模糊成功状态。
function nativeTodoReminderAckResult(method: string, args: unknown[], value: unknown): unknown {
  const request = args[0] as Record<string, unknown>;
  const reject = () => { throw new BridgeUnavailableError(method, "原本机提醒已阅回执无法核对"); };
  if (method === "ReadPersonalTodoReminderAckStatusNative") return nativeTodoReminderAckViewResult(value, request) ?? reject();
  const state = exactNativeObjectState(value, "status");
  if (method === "PreviewPersonalTodoReminderAckNative") {
    if (state !== "reviewable" && state !== "existing") return reject();
    const keys = [...ackBaseKeys, "status", "view"];
    if (state === "reviewable") keys.push("reviewed_at", "valid_until", "review_digest");
    const result = exactNativeHistoryObject(value, keys);
    if (!result || result.mandate_id !== request.mandate_id || result.reminder_id !== request.reminder_id || result.base_digest !== request.base_digest) return reject();
    const view = nativeTodoReminderAckViewResult(result.view, request);
    if (!view || view.base_digest !== result.base_digest || view.status !== (state === "reviewable" ? "open" : "closed")) return reject();
    if (state === "reviewable" && (!validNativeReportDigest(result.review_digest) || result.review_digest === request.base_digest
        || !validNativeChatMemoryWindow(result.reviewed_at, result.valid_until)
        || !validNativeChatMemoryTime(result.reviewed_at) || !validNativeChatMemoryTime(view.created_at)
        || nativeUTCBefore(result.reviewed_at, view.created_at))) return reject();
    return { ...result, view };
  }
  if (state !== "applied" && state !== "unconfirmed") return reject();
  const keys = [...ackBaseKeys, "review_digest", "status"];
  if (state === "applied") keys.push("new_digest", "closed_at");
  const row = exactNativeHistoryObject(value, keys);
  if (!row || row.mandate_id !== request.mandate_id || row.reminder_id !== request.reminder_id
      || row.base_digest !== request.base_digest || row.review_digest !== request.review_digest) return reject();
  if (state === "applied" && (!validNativeReportDigest(row.new_digest) || row.new_digest === request.base_digest || row.new_digest === request.review_digest
      || !validNativeChatMemoryTime(row.closed_at) || !validNativeChatMemoryTime(request.reviewed_at)
      || !validNativeChatMemoryTime(request.valid_until) || nativeUTCBefore(row.closed_at, request.reviewed_at)
      || !nativeUTCBefore(row.closed_at, request.valid_until))) return reject();
  return row;
}

// 原待办只投影固定本机分区。旧原记录可有显式偏移；保持可见性、身份和时间原值。
function nativeTodoItemResult(value: unknown): NativeTodoItem | undefined {
  const state = exactNativeObjectState(value, "state"), displayable = exactNativeObjectState(value, "displayable");
  if ((state !== "open" && state !== "closed") || typeof displayable !== "boolean") return;
  const keys = ["id", "created_at", "state", "displayable", "can_complete"];
  if (displayable) keys.push("text");
  if (state === "closed") keys.push("closed_at");
  // Go omitempty: optional fields are absent, not null or undefined.
  const own = (key: string) => Object.prototype.hasOwnProperty.call(value, key);
  if (own("due_at")) keys.push("due_at");
  if (own("identity_digest")) keys.push("identity_digest");
  const item = exactNativeHistoryObject(value, keys);
  if (!item || !matchesNativePattern(item.id, nativeMemoryID) || typeof item.can_complete !== "boolean"
      || !nativeCalendarInstant(item.created_at) || (displayable && !validNativePersonalText(item.text, 1024))
      || (own("due_at") && !nativeCalendarInstant(item.due_at))
      || (own("identity_digest") && !validNativeReportDigest(item.identity_digest))) return;
  if (state === "closed" && (!nativeCalendarInstant(item.closed_at)
      || nativeCalendarBefore(item.closed_at, item.created_at) || item.can_complete)) return;
  return item as unknown as NativeTodoItem;
}
function nativeTodoAddItemMatches(item: NativeTodoItem, request: Record<string, unknown>): boolean {
  return item.state === "open" && item.can_complete && item.displayable && item.text === request.text
    && (item.due_at === undefined || request.due_at === undefined
      ? item.due_at === request.due_at : nativeCalendarSameTime(item.due_at, request.due_at));
}

// 原号/证明只核对当前这一次调用。跨页面原记录不变性仍由 App CAS 与用户操作 ledger 确认。
function nativeTodoResult(method: string, args: unknown[], value: unknown): unknown {
  const reject = () => { throw new BridgeUnavailableError(method, "本机待办回执无法核对"); };
  if (method === "ListPersonalTodosNative") {
    const result = exactNativeHistoryObject(value, ["base_digest", "status", "items"]);
    if (!result || !validNativeReportDigest(result.base_digest) || (result.status !== "checked" && result.status !== "missing")) return reject();
    const items = exactNativeHistoryArray(result.items, 256);
    if (!items || (result.status === "missing" && items.length !== 0)) return reject();
    const records: NativeTodoItem[] = [], ids = new Set<string>();
    for (const raw of items) {
      const record = nativeTodoItemResult(raw);
      if (!record || ids.has(record.id)) return reject();
      ids.add(record.id);
      records.push(record);
    }
    return { ...result, items: records };
  }
  const status = exactNativeObjectState(value, "status");
  if (method === "ReadPersonalTodoStatusNative") {
    if (status !== "found" && status !== "not_found" && status !== "unconfirmed") return reject();
    const keys = ["record_id", "status"];
    if (status !== "unconfirmed") keys.push("base_digest");
    if (status === "found") keys.push("record");
    const row = exactNativeHistoryObject(value, keys);
    if (!row || row.record_id !== args[0] || (status !== "unconfirmed" && !validNativeReportDigest(row.base_digest))) return reject();
    if (status !== "found") return row;
    const record = nativeTodoItemResult(row.record);
    if (!record || record.id !== row.record_id) return reject();
    return { ...row, record };
  }
  const request = args[0] as Record<string, unknown>;
  const add = method === "PreviewPersonalTodoAddNative" || method === "ConfirmPersonalTodoAddNative";
  if (method === "PreviewPersonalTodoAddNative" || method === "PreviewPersonalTodoCompleteNative") {
    if (status !== "reviewable" && status !== "existing") return reject();
    const keys = ["base_digest", "status"];
    const recordKey = add ? (status === "reviewable" ? "candidate" : "existing") : "record";
    keys.push(recordKey);
    if (add) keys.push("record_id");
    const timeKey = add ? "created_at" : "reviewed_at";
    if (status === "reviewable") keys.push(timeKey, "valid_until", "review_digest");
    const row = exactNativeHistoryObject(value, keys);
    if (!row || row.base_digest !== request.base_digest || (add && !matchesNativePattern(row.record_id, nativeMemoryID))) return reject();
    const record = nativeTodoItemResult(row[recordKey]);
    if (!record || record.id !== (add ? row.record_id : request.record_id)) return reject();
    if (add ? !nativeTodoAddItemMatches(record, request) : (status === "reviewable"
      ? record.state !== "open" || !record.can_complete : record.state !== "closed")) return reject();
    if (status === "reviewable") {
      if (!validNativeReportDigest(row.review_digest) || row.review_digest === row.base_digest
          || !nativeTodoReviewWindow(row[timeKey], row.valid_until)
          || (add ? !nativeCalendarSameTime(record.created_at, row[timeKey]) : nativeCalendarBefore(row[timeKey], record.created_at))) return reject();
    }
    return { ...row, [recordKey]: record };
  }
  if (status !== "applied" && status !== "unconfirmed") return reject();
  const keys = ["action", "record_id", "base_digest", "review_digest", "status"];
  if (status === "applied") keys.push("new_digest", "record");
  const row = exactNativeHistoryObject(value, keys);
  if (!row || row.action !== (add ? "add" : "complete") || row.record_id !== request.record_id
      || row.base_digest !== request.base_digest || row.review_digest !== request.review_digest) return reject();
  if (status === "unconfirmed") return row;
  const record = nativeTodoItemResult(row.record);
  if (!record || record.id !== row.record_id || !validNativeReportDigest(row.new_digest)
      || row.new_digest === request.base_digest || row.new_digest === request.review_digest) return reject();
  if (add) {
    if (!nativeTodoAddItemMatches(record, request) || !nativeCalendarSameTime(record.created_at, request.created_at)) return reject();
  } else if (record.state !== "closed" || nativeCalendarBefore(request.reviewed_at, record.created_at)
      || nativeCalendarBefore(record.closed_at, request.reviewed_at) || !nativeCalendarBefore(record.closed_at, request.valid_until)) return reject();
  return { ...row, record };
}

// 日历只投影当前固定角色分区的本机条目；输出也需校验，不能把畸形回执用于后续确认。
function nativeCalendarItemResult(value: unknown): NativeCalendarItem | undefined {
  const state = exactNativeObjectState(value, "state"), displayable = exactNativeObjectState(value, "displayable");
  if ((state !== "open" && state !== "cancelled") || typeof displayable !== "boolean") return;
  const keys = ["id", "created_at", "start_at", "end_at", "state", "displayable", "can_cancel", "conflicts"];
  if (displayable) keys.push("text");
  if (state === "cancelled") keys.push("cancelled_at");
  const hasIdentity = Object.prototype.hasOwnProperty.call(value, "identity_digest");
  if (hasIdentity) keys.push("identity_digest");
  const item = exactNativeHistoryObject(value, keys);
  if (!item || !matchesNativePattern(item.id, nativeMemoryID) || (displayable && !validNativePersonalText(item.text, 1024))
      || (hasIdentity && !validNativeReportDigest(item.identity_digest))
      || typeof item.can_cancel !== "boolean" || !validNativeChatMemoryTime(item.created_at)
      || !validNativeChatMemoryTime(item.start_at) || !validNativeChatMemoryTime(item.end_at)
      || !nativeUTCBefore(item.start_at, item.end_at)) return;
  if (state === "cancelled" && (!validNativeChatMemoryTime(item.cancelled_at)
      || nativeUTCBefore(item.cancelled_at, item.created_at) || item.can_cancel)) return;
  const conflicts = exactNativeHistoryArray(item.conflicts, 256);
  if (!conflicts || (state === "cancelled" && conflicts.length !== 0)) return;
  let previous = "";
  for (const id of conflicts) {
    if (!matchesNativePattern(id, nativeMemoryID) || id === item.id || id <= previous) return;
    previous = id;
  }
  return { ...item, conflicts } as unknown as NativeCalendarItem;
}
function nativeCalendarAddItemMatches(item: NativeCalendarItem, request: Record<string, unknown>): boolean {
  return item.state === "open" && item.displayable && item.text === request.text
    && nativeCalendarSameTime(item.start_at, request.start_at) && nativeCalendarSameTime(item.end_at, request.end_at);
}
function nativeCalendarResult(method: string, args: unknown[], value: unknown): unknown {
  const reject = () => { throw new BridgeUnavailableError(method, "本机日历回执无法核对"); };
  if (method === "ListPersonalCalendarNative") {
    const result = exactNativeHistoryObject(value, ["base_digest", "status", "items"]);
    if (!result || !validNativeReportDigest(result.base_digest) || (result.status !== "checked" && result.status !== "missing")) return reject();
    const items = exactNativeHistoryArray(result.items, 256);
    if (!items || (result.status === "missing" && items.length !== 0)) return reject();
    const records: NativeCalendarItem[] = [], ids = new Set<string>();
    for (const raw of items) {
      const record = nativeCalendarItemResult(raw);
      if (!record || ids.has(record.id)) return reject();
      ids.add(record.id);
      records.push(record);
    }
    for (const record of records) {
      const expected = record.state === "cancelled" ? [] : records.filter(other => other.id !== record.id
        && other.state === "open" && nativeUTCBefore(record.start_at, other.end_at) && nativeUTCBefore(other.start_at, record.end_at))
        .map(other => other.id).sort();
      if (expected.length !== record.conflicts.length || expected.some((id, index) => id !== record.conflicts[index])) return reject();
    }
    return { ...result, items: records };
  }
  const status = exactNativeObjectState(value, "status");
  if (method === "ReadPersonalCalendarStatusNative") {
    const found = status === "found";
    if (!found && status !== "not_found" && status !== "unconfirmed") return reject();
    const row = exactNativeHistoryObject(value, found ? ["record_id", "status", "base_digest", "record"] : ["record_id", "status"]);
    if (!row || row.record_id !== args[0]) return reject();
    if (!found) return row;
    const record = nativeCalendarItemResult(row.record);
    if (!record || record.id !== row.record_id || !validNativeReportDigest(row.base_digest)) return reject();
    return { ...row, record };
  }
  const request = args[0] as Record<string, unknown>;
  const add = method === "PreviewPersonalCalendarAddNative" || method === "ConfirmPersonalCalendarAddNative";
  if (method === "PreviewPersonalCalendarAddNative" || method === "PreviewPersonalCalendarCancelNative") {
    if (status !== "reviewable" && status !== "existing") return reject();
    const keys = ["base_digest", "record_id", "status"];
    const recordKey = add ? (status === "reviewable" ? "candidate" : "existing") : "record";
    keys.push(recordKey);
    if (status === "reviewable") keys.push(add ? "created_at" : "reviewed_at", "valid_until", "review_digest");
    const row = exactNativeHistoryObject(value, keys);
    if (!row || row.base_digest !== request.base_digest || !matchesNativePattern(row.record_id, nativeMemoryID)
        || (!add && row.record_id !== request.record_id)) return reject();
    const record = nativeCalendarItemResult(row[recordKey]);
    if (!record || record.id !== row.record_id || (add ? !nativeCalendarAddItemMatches(record, request)
        : record.state !== (status === "reviewable" ? "open" : "cancelled"))) return reject();
    if (status === "reviewable") {
      const reviewed = add ? row.created_at : row.reviewed_at;
      if (!validNativeReportDigest(row.review_digest) || row.review_digest === request.base_digest
          || !validNativeChatMemoryTime(reviewed) || !validNativeChatMemoryWindow(reviewed, row.valid_until)
          || (add ? record.created_at !== reviewed : !record.can_cancel || nativeUTCBefore(reviewed, record.created_at))) return reject();
    }
    return { ...row, [recordKey]: record };
  }
  if (status !== "applied" && status !== "unconfirmed") return reject();
  const keys = ["action", "record_id", "base_digest", "review_digest", "status"];
  if (status === "applied") keys.push("new_digest", "record");
  const row = exactNativeHistoryObject(value, keys);
  if (!row || row.action !== (add ? "add" : "cancel") || row.record_id !== request.record_id
      || row.base_digest !== request.base_digest || row.review_digest !== request.review_digest) return reject();
  if (status === "unconfirmed") return row;
  const record = nativeCalendarItemResult(row.record);
  if (!record || record.id !== row.record_id || !validNativeReportDigest(row.new_digest)
      || row.new_digest === request.base_digest || row.new_digest === request.review_digest) return reject();
  if (add) {
    if (!nativeCalendarAddItemMatches(record, request) || record.created_at !== request.created_at) return reject();
  } else if (record.state !== "cancelled" || !validNativeChatMemoryTime(record.cancelled_at)
      || !validNativeChatMemoryTime(request.reviewed_at) || !validNativeChatMemoryTime(request.valid_until)
      || nativeUTCBefore(record.cancelled_at, request.reviewed_at) || !nativeUTCBefore(record.cancelled_at, request.valid_until)) return reject();
  return { ...row, record };
}

// 普通编码本地交付只接受原 Task/Workflow 及显式 Git SHA-1；其余摘要用 SHA-256。
const deliveryRequestKeys = ["workspace", "workspace_hash", "task_id", "task_revision", "workflow_id", "sequence", "head"];
const deliveryResultKeys = [
  "head", "tree", "parent", "workspace_observation", "files", "bytes", "task_id", "task_revision", "workflow_id",
  "sequence", "phase", "workspace_hash", "config_fingerprint", "reviewed_plan_digest", "definition_sha256",
  "worker_run_id", "program_run_id", "review_run_id", "program_evidence_sha256", "review_evidence_sha256", "verification_digest",
];
const ordinaryWorkflowID = /^wf_[0-9]{1,20}_[A-Za-z0-9_-]{22}$/u;
const finiteReviewedWorkflowID = /^wf_reviewed_limit_[0-9a-f]{64}$/u;
const localGitOID = /^[0-9a-f]{40}$/u;

function nativeDeliveryDigest(value: unknown): value is string {
  return validNativeReportDigest(value) && value !== "sha256:" + "0".repeat(64);
}

function nativeDeliveryOID(value: unknown): value is string {
  return matchesNativePattern(value, localGitOID) && value !== "0".repeat(40);
}

function nativeDeliveryWorkflowID(value: unknown): boolean {
  return matchesNativePattern(value, ordinaryWorkflowID) ||
    (matchesNativePattern(value, finiteReviewedWorkflowID) && value !== "wf_reviewed_limit_" + "0".repeat(64));
}

function nativeDeliveryWorkspace(value: unknown): value is string {
  // 仅支持实际原生 Unix 宿主；严格匹配 Go 的绝对清洁路径，不改写用户选择。
  return validNativeOutcomeText(value) && value.startsWith("/") && value.trim() === value
    && new TextEncoder().encode(value).length <= 4096
    && (value === "/" || value.slice(1).split("/").every(part => part !== "" && part !== "." && part !== ".."));
}

function nativeDeliveryRequest(args: unknown[]): NativeTaskDeliveryCheckRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], deliveryRequestKeys);
  if (!row || !nativeDeliveryWorkspace(row.workspace)
      || !nativeDeliveryDigest(row.workspace_hash) || !matchesNativePattern(row.task_id, nativeTaskID)
      || !positiveNativeRevision(row.task_revision) || !nativeDeliveryWorkflowID(row.workflow_id)
      || !positiveNativeRevision(row.sequence) || !nativeDeliveryOID(row.head)) return;
  // 复制精确自有数据字段；能力探测期间调用方也不能换成另一个 Task。
  return row as unknown as NativeTaskDeliveryCheckRequest;
}

function nativeDeliveryResult(value: unknown, request: NativeTaskDeliveryCheckRequest): NativeTaskDeliveryCheck | undefined {
  const hasRework = typeof value === "object" && value !== null && Object.prototype.hasOwnProperty.call(value, "rework_attempts_used");
  const hasProjection = typeof value === "object" && value !== null && Object.prototype.hasOwnProperty.call(value, "projection");
  const keys = [...deliveryResultKeys, ...(hasRework ? ["rework_attempts_used"] : []), ...(hasProjection ? ["projection"] : [])];
  const row = exactNativeHistoryObject(value, keys);
  if (!row || row.head !== request.head || row.task_id !== request.task_id || row.task_revision !== request.task_revision
      || row.workflow_id !== request.workflow_id || row.sequence !== request.sequence || row.workspace_hash !== request.workspace_hash
      || !nativeDeliveryOID(row.tree) || !nativeDeliveryOID(row.parent) || new Set([row.head, row.tree, row.parent]).size !== 3
      || !inNativeRange(row.files, 1, 2049) || !inNativeRange(row.bytes, 0, 16 * 1024 * 1024)
      || !["workspace_observation", "config_fingerprint", "definition_sha256", "program_evidence_sha256",
        "review_evidence_sha256", "verification_digest"].every(key => nativeDeliveryDigest(row[key]))) return;
  const runs = [row.worker_run_id, row.program_run_id, row.review_run_id];
  if (!runs.every(run => matchesNativePattern(run, nativePersonalChatRunID)) || new Set(runs).size !== 3) return;
  // 只接纳权威有限待人验任务的受管技能观察；Go 省略 0 个遗漏跟踪文件，禁止附加该字段。
  if (hasProjection && (row.projection !== "reviewed_manual_skill_v1" || row.phase !== "waiting_human"
      || !matchesNativePattern(row.workflow_id, finiteReviewedWorkflowID) || hasRework)) return;
  if (row.phase === "waiting_human") {
    if (!nativeDeliveryDigest(row.reviewed_plan_digest) || hasRework) return;
  } else if (row.phase === "completed") {
    if (matchesNativePattern(row.workflow_id, finiteReviewedWorkflowID) || row.reviewed_plan_digest !== ""
        || (hasRework && !inNativeRange(row.rework_attempts_used, 1, 3))) return;
  } else return;
  return row as unknown as NativeTaskDeliveryCheck;
}

// 只读历史参考回执严格匹配原 Run 锚，任何正文、当前授权或发送证明均不进入该视图。
const goalMemoryReceiptRequestKeys = ["workspace", "workspace_hash", "run_id", "creation_seq", "creation_event_hash"];
const goalMemoryReceiptKeys = ["status", "workspace_hash", "run_id", "creation_seq", "creation_event_hash"];
const goalMemoryReferenceKeys = [
  "source_task_id", "source_task_revision", "source_review_run_id", "source_criterion_id", "source_evidence_sha256",
  "target_task_id", "target_workflow_id", "target_prepared_revision", "candidate_id", "expires_at", "reference_digest",
  "material_sha256", "material_bytes", "previous_sequence_digest", "current_sequence_digest", "accepted_prefix",
  "statement_sha256", "wire_proof",
];

function nativeGoalMemoryReceiptRequest(args: unknown[]): NativeGoalWorkerMemoryReceiptRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], goalMemoryReceiptRequestKeys);
  if (!row || !nativeDeliveryWorkspace(row.workspace) || !nativeDeliveryDigest(row.workspace_hash)
      || !matchesNativePattern(row.run_id, nativePersonalChatRunID) || row.creation_seq !== 1
      || !matchesNativePattern(row.creation_event_hash, /^[0-9a-f]{64}$/u) || row.creation_event_hash === "0".repeat(64)) return;
  return row as unknown as NativeGoalWorkerMemoryReceiptRequest;
}

function nativeGoalMemoryReceiptResult(value: unknown, q: NativeGoalWorkerMemoryReceiptRequest): GoalWorkerMemoryReceipt | undefined {
  const absent = exactNativeHistoryObject(value, goalMemoryReceiptKeys);
  const row = absent ?? exactNativeHistoryObject(value, [...goalMemoryReceiptKeys, "reference"]);
  if (!row || row.workspace_hash !== q.workspace_hash || row.run_id !== q.run_id
      || row.creation_seq !== q.creation_seq || row.creation_event_hash !== q.creation_event_hash) return;
  if (absent) return row.status === "not_applicable" ? row as unknown as GoalWorkerMemoryReceipt : undefined;
  if (row.status !== "recorded") return;
  const ref = exactNativeHistoryObject(row.reference, goalMemoryReferenceKeys);
  if (!ref || !matchesNativePattern(ref.source_task_id, nativeTaskID) || !matchesNativePattern(ref.target_task_id, nativeTaskID)
      || ref.source_task_id === ref.target_task_id || !positiveNativeRevision(ref.source_task_revision)
      || !matchesNativePattern(ref.source_review_run_id, nativePersonalChatRunID) || ref.source_review_run_id === q.run_id
      || !matchesNativePattern(ref.source_criterion_id, /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/u)
      || !nativeDeliveryWorkflowID(ref.target_workflow_id) || !inNativeRange(ref.target_prepared_revision, 2, Number.MAX_SAFE_INTEGER)
      || !matchesNativePattern(ref.candidate_id, /^mem_[0-9a-f]{64}$/u) || ref.candidate_id === "mem_" + "0".repeat(64)
      || !validNativeChatMemoryTime(ref.expires_at)
      || !["source_evidence_sha256", "reference_digest", "material_sha256", "previous_sequence_digest",
        "current_sequence_digest", "statement_sha256"].every(key => nativeDeliveryDigest(ref[key]))
      || ref.previous_sequence_digest === ref.current_sequence_digest
      || !inNativeRange(ref.material_bytes, 1, 16 * 1024) || !inNativeRange(ref.accepted_prefix, 1, 31)
      || ref.wire_proof !== "not_bound_to_material") return;
  return { ...row, reference: ref as unknown as GoalWorkerMemoryReceiptReference } as unknown as GoalWorkerMemoryReceipt;
}

const goalMemoryStartKeys = ["workspace", "handoff", "predecessor_handoff", "criterion_id"];
const goalMemoryStartProofKeys = ["workspace_hash", "task_id", "prepared_revision", "workflow_id", "definition_revision",
  "sequence_digest", "reference_digest", "material_sha256", "review_digest"];
const goalMemoryStartConfirmKeys = [...goalMemoryStartKeys, ...goalMemoryStartProofKeys, "allow_memory_send", "allow_model_send"];
const goalMemoryCriterion = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/u;
const bareGoalMemoryHash = /^[0-9a-f]{64}$/u;

function goalMemoryString(value: unknown, limit: number): value is string {
  if (typeof value !== "string" || value.length === 0 || new TextEncoder().encode(value).length > limit) return false;
  for (const ch of value) if (ch.length === 1 && ch.charCodeAt(0) >= 0xd800 && ch.charCodeAt(0) <= 0xdfff) return false;
  return true;
}
function goalMemoryHandoff(value: unknown): value is string {
  if (!goalMemoryString(value, 16384)) return false;
  try { const decoded = JSON.parse(value); return !!decoded && typeof decoded === "object" && !Array.isArray(decoded); }
  catch { return false; }
}
function nativeGoalMemoryStartRequest(args:unknown[], confirm:boolean): NativeGoalWorkerMemoryStartRequest | NativeGoalWorkerMemoryStartConfirmRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], confirm ? goalMemoryStartConfirmKeys : goalMemoryStartKeys);
  if (!row || !nativeDeliveryWorkspace(row.workspace) || !goalMemoryHandoff(row.handoff)
      || !goalMemoryHandoff(row.predecessor_handoff) || row.handoff === row.predecessor_handoff
      || !matchesNativePattern(row.criterion_id, goalMemoryCriterion)) return;
  if (confirm && (!matchesNativePattern(row.task_id, nativeTaskID) || !nativeDeliveryWorkflowID(row.workflow_id)
      || !inNativeRange(row.prepared_revision, 2, Number.MAX_SAFE_INTEGER) || !positiveNativeRevision(row.definition_revision)
      || !["workspace_hash","sequence_digest","reference_digest","material_sha256","review_digest"].every(k=>nativeDeliveryDigest(row[k]))
      || row.allow_memory_send !== true || row.allow_model_send !== true)) return;
  return row as unknown as NativeGoalWorkerMemoryStartRequest | NativeGoalWorkerMemoryStartConfirmRequest;
}
function goalMemoryBareHash(value: unknown): boolean {
  return matchesNativePattern(value, bareGoalMemoryHash) && value !== "0".repeat(64);
}
function goalMemoryProviderOrigin(value: unknown): boolean {
  if (!validNativePersonalText(value, 4096) || !/^https?:\/\/[^\s/?#@]+$/u.test(value)) return false;
  try { const u = new URL(value); return !!u.hostname && !u.username && !u.password && u.pathname === "/" && !u.search && !u.hash; } catch { return false; }
}
function nativeGoalMemoryStartPreview(value: unknown, q: NativeGoalWorkerMemoryStartRequest): GoalWorkerMemoryStartReview | undefined {
  const row = exactNativeHistoryObject(value, ["review_digest","review_only","workspace_hash","reference","material_sha256","material_bytes",
    "guidance","max_model_requests","provider_origin","provider_model","provider_protocol","provider_admission",
    "provider_admission_status","max_input_tokens","max_output_tokens","max_wall_time"]);
  if (!row || row.review_only !== true || !["review_digest","workspace_hash","material_sha256"].every(k=>nativeDeliveryDigest(row[k]))
      || !inNativeRange(row.material_bytes,1,16384) || !positiveNativeRevision(row.max_model_requests)
      || !positiveNativeRevision(row.max_input_tokens) || !positiveNativeRevision(row.max_output_tokens)
      || !goalMemoryProviderOrigin(row.provider_origin) || !validNativePersonalText(row.provider_model,256)
      || typeof row.provider_protocol !== "string" || !["openai-chat-completions","openai-responses","anthropic-messages","gemini-generate-content"].includes(row.provider_protocol)
      || typeof row.provider_admission !== "string" || !["required","optional"].includes(row.provider_admission)
      || typeof row.provider_admission_status !== "string" || !["admitted","not_admitted"].includes(row.provider_admission_status)
      || (row.provider_admission === "required" && row.provider_admission_status !== "admitted")
      || !matchesNativePattern(row.max_wall_time,/^(?:(?:\d+(?:\.\d+)?)(?:h|m|s|ms|µs|ns))+$/u)
      || !/[1-9]/u.test(row.max_wall_time)) return;
  const ref = exactNativeHistoryObject(row.reference, ["digest","lineage","source","candidate_id","expires_at","source_reference_digest",
    "criterion_id","statement_sha256","target_task_id","target_prepared_revision","target_workflow_id","target_plan",
    "target_definition_sha256","target_acceptance_digest","target_config_fingerprint"]);
  if (!ref || !["digest","source_reference_digest","statement_sha256","target_definition_sha256","target_acceptance_digest",
    "target_config_fingerprint"].every(k=>nativeDeliveryDigest(ref[k])) || ref.criterion_id !== q.criterion_id
    || !matchesNativePattern(ref.candidate_id,/^mem_[0-9a-f]{64}$/u) || ref.candidate_id==="mem_"+"0".repeat(64)
    || !validNativeChatMemoryTime(ref.expires_at) || !matchesNativePattern(ref.target_task_id,nativeTaskID)
    || !inNativeRange(ref.target_prepared_revision,2,Number.MAX_SAFE_INTEGER) || !nativeDeliveryWorkflowID(ref.target_workflow_id)) return;
  const plan = exactNativeHistoryObject(ref.target_plan,["task_revision","definition_revision","digest"]);
  if (!plan || !positiveNativeRevision(plan.task_revision) || plan.task_revision+1 !== ref.target_prepared_revision
      || !positiveNativeRevision(plan.definition_revision) || !nativeDeliveryDigest(plan.digest)) return;
  const lineage = exactNativeHistoryObject(ref.lineage,["previous_sequence_digest","current_sequence_digest","accepted_prefix","predecessor"]);
  if (!lineage || !nativeDeliveryDigest(lineage.previous_sequence_digest) || !nativeDeliveryDigest(lineage.current_sequence_digest)
      || lineage.previous_sequence_digest === lineage.current_sequence_digest || !inNativeRange(lineage.accepted_prefix,1,31)) return;
  const common = ["task_id","task_revision","review_run_id","review_sequence","review_event_hash","acceptance_digest","evidence_sha256"];
  const source = exactNativeHistoryObject(ref.source,["workspace_hash","criterion_id",...common]);
  const predecessor = exactNativeHistoryObject(lineage.predecessor,["workflow_id",...common]);
  if (!source || !predecessor || source.workspace_hash !== row.workspace_hash || source.criterion_id !== q.criterion_id
      || !common.every(k=>source[k]===predecessor[k]) || !matchesNativePattern(source.task_id,nativeTaskID) || source.task_id === ref.target_task_id
      || !positiveNativeRevision(source.task_revision) || !matchesNativePattern(source.review_run_id,nativePersonalChatRunID)
      || !positiveNativeRevision(source.review_sequence) || !goalMemoryBareHash(source.review_event_hash)
      || !nativeDeliveryDigest(source.acceptance_digest) || !nativeDeliveryDigest(source.evidence_sha256)
      || !nativeDeliveryWorkflowID(predecessor.workflow_id) || predecessor.workflow_id === ref.target_workflow_id) return;
  const guidance = exactNativeHistoryObject(row.guidance,["criterion_id","statement","check_ids","required"]);
  const checks = guidance && exactNativeHistoryArray(guidance.check_ids,32);
  if (!guidance || guidance.criterion_id !== q.criterion_id || typeof guidance.required !== "boolean" ||
      !goalMemoryString(guidance.statement,2048) || guidance.statement.trim() !== guidance.statement ||
      /[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f-\u009f]/u.test(guidance.statement) ||
      !checks || checks.length===0 || new Set(checks).size !== checks.length || !checks.every(k=>matchesNativePattern(k,goalMemoryCriterion))) return;
  return {...row,reference:{...ref,target_plan:plan,source,lineage:{...lineage,predecessor}},guidance:{...guidance,check_ids:checks}} as unknown as GoalWorkerMemoryStartReview;
}
const goalMemoryStartErrorCodes = new Set(["invalid_request","waiting_approval","waiting_reconcile","config_drift","state_corrupt",
  "session_continuation","active_run","policy_denied","cancelled","conflict","workflow_control_required","not_found","unavailable",
  "provider","budget","internal","reconcile_busy","workflow_approval_stale","workflow_approval_busy","legacy_verification_unfinished",
  "goal_worker_memory_first_dispatch_unconfirmed"]);
function nativeGoalMemoryStartResult(value: unknown,q:NativeGoalWorkerMemoryStartConfirmRequest):NativeGoalWorkerMemoryStartAck|undefined {
  const keys=["status",...goalMemoryStartProofKeys];
  const bare=exactNativeHistoryObject(value,keys);
  const row=bare??exactNativeHistoryObject(value,[...keys,"error_code"]);
  if (!row || !goalMemoryStartProofKeys.every(k=>row[k]===(q as unknown as Record<string,unknown>)[k]) ||
      (row.status!=="returned" && row.status!=="unconfirmed") ||
      (!bare && (typeof row.error_code!=="string" || !goalMemoryStartErrorCodes.has(row.error_code))) ||
      (row.status==="unconfirmed" && row.error_code!=="goal_worker_memory_first_dispatch_unconfirmed")) return;
  return row as unknown as NativeGoalWorkerMemoryStartAck;
}

// 明确选定一个原 native 包：冻结原身份和五个独立证明，不允许其它技能或授权字段。
const preparedSkillOwnerKeys = ["workspace_hash", "task_id", "prepared_revision", "workflow_id", "definition_revision", "name"];
const preparedSkillProofKeys = ["package_digest", "skill_sha256", "content_digest", "source_digest", "review_digest"];
const preparedSkillRequestKeys = ["workspace", ...preparedSkillOwnerKeys];
const preparedSkillConfirmKeys = [...preparedSkillRequestKeys, ...preparedSkillProofKeys, "allow_skill_send", "allow_model_send"];
const preparedSkillName = /^[a-z0-9]+(?:-[a-z0-9]+)*$/u;

function nativePreparedSkillRequest(args: unknown[], confirm: boolean): NativePreparedTaskSkillStartRequest | NativePreparedTaskSkillStartConfirmRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], confirm ? preparedSkillConfirmKeys : preparedSkillRequestKeys);
  if (!row || !nativeDeliveryWorkspace(row.workspace) || !nativeDeliveryDigest(row.workspace_hash)
      || !matchesNativePattern(row.task_id, nativeTaskID)
      || !matchesNativePattern(row.workflow_id, finiteReviewedWorkflowID) || row.workflow_id === "wf_reviewed_limit_" + "0".repeat(64)
      || !inNativeRange(row.prepared_revision, 2, Number.MAX_SAFE_INTEGER) || !positiveNativeRevision(row.definition_revision)
      || !matchesNativePattern(row.name, preparedSkillName) || row.name.length > 64 || /^sk-[a-z0-9_-]{12,}$/u.test(row.name)) return;
  if (confirm && (!preparedSkillProofKeys.every(key => nativeDeliveryDigest(row[key]))
      || row.allow_skill_send !== true || row.allow_model_send !== true)) return;
  return row as unknown as NativePreparedTaskSkillStartRequest | NativePreparedTaskSkillStartConfirmRequest;
}

function nativePreparedSkillPreview(value: unknown, request: NativePreparedTaskSkillStartRequest): PreparedTaskSkillStartReview | undefined {
  const row = exactNativeHistoryObject(value, [...preparedSkillOwnerKeys, ...preparedSkillProofKeys,
    "review_only", "reviewed_task_revision", "reviewed_plan_digest", "definition_sha256", "config_fingerprint", "acceptance_digest",
    "package_files", "package_bytes", "max_model_requests", "provider_origin", "provider_model", "provider_protocol",
    "provider_admission", "provider_admission_status", "max_input_tokens", "max_output_tokens", "max_wall_time"]);
  if (!row || !preparedSkillOwnerKeys.every(key => row[key] === (request as unknown as Record<string, unknown>)[key])
      || row.review_only !== true || !positiveNativeRevision(row.reviewed_task_revision) || row.reviewed_task_revision + 1 !== request.prepared_revision
      || ![...preparedSkillProofKeys, "reviewed_plan_digest", "definition_sha256", "config_fingerprint", "acceptance_digest"].every(key => nativeDeliveryDigest(row[key]))
      || row.package_files !== 1 || !inNativeRange(row.package_bytes, 1, 65536) || !positiveNativeRevision(row.max_model_requests)
      || !goalMemoryProviderOrigin(row.provider_origin) || !validNativePersonalText(row.provider_model, 256)
      || typeof row.provider_protocol !== "string" || !["openai-chat-completions", "openai-responses", "anthropic-messages", "gemini-generate-content"].includes(row.provider_protocol)
      || (row.provider_admission !== "required" && row.provider_admission !== "optional")
      || (row.provider_admission_status !== "admitted" && row.provider_admission_status !== "not_admitted")
      || (row.provider_admission === "required" && row.provider_admission_status !== "admitted")
      || !positiveNativeRevision(row.max_input_tokens) || !positiveNativeRevision(row.max_output_tokens)
      || !matchesNativePattern(row.max_wall_time, /^(?:(?:\d+(?:\.\d+)?)(?:h|m|s|ms|µs|ns))+$/u)
      || !/[1-9]/u.test(row.max_wall_time)) return;
  return row as unknown as PreparedTaskSkillStartReview;
}

function nativePreparedSkillAck(value: unknown, request: NativePreparedTaskSkillStartConfirmRequest): NativePreparedTaskSkillStartAck | undefined {
  const proofKeys = [...preparedSkillOwnerKeys, ...preparedSkillProofKeys];
  const keys = ["status", ...proofKeys];
  const bare = exactNativeHistoryObject(value, keys);
  const row = bare ?? exactNativeHistoryObject(value, [...keys, "error_code"]);
  if (!row || !proofKeys.every(key => row[key] === (request as unknown as Record<string, unknown>)[key])) return;
  if (row.status === "unconfirmed") {
    if (row.error_code !== "manual_skill_first_dispatch_unconfirmed") return;
  } else if (row.status === "returned") {
    if (!bare && (typeof row.error_code !== "string" || !goalMemoryStartErrorCodes.has(row.error_code))) return;
  } else return;
  return row as unknown as NativePreparedTaskSkillStartAck;
}

// 只接受明确的 portable name；原生 App 将其绑定到固定候选目录。
function nativeSkillCandidateReviewRequest(args: unknown[]): NativeWorkspaceSkillCandidateReviewRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], ["workspace", "name"]);
  if (!row || !nativeDeliveryWorkspace(row.workspace)
      || !matchesNativePattern(row.name, preparedSkillName) || row.name.length > 64 || /^sk-[a-z0-9_-]{12,}$/u.test(row.name)) return;
  return row as unknown as NativeWorkspaceSkillCandidateReviewRequest;
}

function nativeSkillCandidateReviewResult(value: unknown, request: NativeWorkspaceSkillCandidateReviewRequest): WorkspaceSkillCandidateReview | undefined {
  const row = exactNativeHistoryObject(value, ["workspace_hash", "name", "package_digest", "package_files", "package_bytes", "review_only"]);
  if (!row || row.name !== request.name || row.review_only !== true
      || !nativeDeliveryDigest(row.workspace_hash) || !nativeDeliveryDigest(row.package_digest)
      || !inNativeRange(row.package_files, 1, 512) || !inNativeRange(row.package_bytes, 1, 8 * 1024 * 1024)) return;
  return row as unknown as WorkspaceSkillCandidateReview;
}

const candidateInstallIdentity = ["workspace_hash", "name", "package_digest"];
const candidateInstallCountKeys = ["package_files", "package_bytes"];
const candidateInstallReadKeys = ["workspace", ...candidateInstallIdentity];
const candidateInstallKeys = [...candidateInstallReadKeys, ...candidateInstallCountKeys, "allow_install_disabled"];

function nativeSkillCandidateInstallRequest(args: unknown[], install: boolean): NativeWorkspaceSkillCandidateInstallRequest | NativeWorkspaceSkillCandidateInstallReadRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], install ? candidateInstallKeys : candidateInstallReadKeys);
  if (!row || !nativeSkillCandidateReviewRequest([{ workspace: row.workspace, name: row.name }])
      || !nativeDeliveryDigest(row.workspace_hash) || !nativeDeliveryDigest(row.package_digest)) return;
  if (install && (row.allow_install_disabled !== true || !inNativeRange(row.package_files, 1, 512)
      || !inNativeRange(row.package_bytes, 1, 8 * 1024 * 1024))) return;
  return row as unknown as NativeWorkspaceSkillCandidateInstallRequest | NativeWorkspaceSkillCandidateInstallReadRequest;
}

function nativeSkillCandidateInstallAck(value: unknown, request: NativeWorkspaceSkillCandidateInstallRequest): NativeWorkspaceSkillCandidateInstallAck | undefined {
  const identity = [...candidateInstallIdentity, ...candidateInstallCountKeys];
  const keys = ["status", ...identity];
  const bare = exactNativeHistoryObject(value, keys);
  const row = bare ?? exactNativeHistoryObject(value, [...keys, "error_code"]);
  if (!row || !identity.every(key => row[key] === (request as unknown as Record<string, unknown>)[key])) return;
  if (bare ? row.status !== "installed_disabled" : row.status !== "unconfirmed" || row.error_code !== "workspace_skill_candidate_install_unconfirmed") return;
  return row as unknown as NativeWorkspaceSkillCandidateInstallAck;
}

function nativeSkillCandidateInstallObservation(value: unknown, request: NativeWorkspaceSkillCandidateInstallReadRequest): WorkspaceSkillCandidateInstallObservation | undefined {
  const keys = ["status", ...candidateInstallIdentity];
  const bare = exactNativeHistoryObject(value, keys);
  const row = bare ?? exactNativeHistoryObject(value, [...keys, ...candidateInstallCountKeys, "enabled"]);
  if (!row || !candidateInstallIdentity.every(key => row[key] === (request as unknown as Record<string, unknown>)[key])) return;
  if (bare) {
    if (row.status !== "unconfirmed") return;
  } else if (row.status !== "present" || typeof row.enabled !== "boolean" || !inNativeRange(row.package_files, 1, 512)
      || !inNativeRange(row.package_bytes, 1, 8 * 1024 * 1024)) return;
  return row as unknown as WorkspaceSkillCandidateInstallObservation;
}

// 启用与停用安装是不同的明确操作，仅接受同一原包和本次启用许可。
function nativeSkillCandidateEnableRequest(args: unknown[]): NativeWorkspaceSkillCandidateEnableRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], [...candidateInstallReadKeys, ...candidateInstallCountKeys, "allow_enable"]);
  if (!row || !nativeSkillCandidateInstallRequest([{
    workspace: row.workspace, workspace_hash: row.workspace_hash, name: row.name, package_digest: row.package_digest,
  }], false) || row.allow_enable !== true || !inNativeRange(row.package_files, 1, 512)
      || !inNativeRange(row.package_bytes, 1, 8 * 1024 * 1024)) return;
  return row as unknown as NativeWorkspaceSkillCandidateEnableRequest;
}

function nativeSkillCandidateEnableAck(value: unknown, request: NativeWorkspaceSkillCandidateEnableRequest): NativeWorkspaceSkillCandidateEnableAck | undefined {
  const identity = [...candidateInstallIdentity, ...candidateInstallCountKeys];
  const keys = ["status", ...identity];
  const bare = exactNativeHistoryObject(value, keys);
  const row = bare ?? exactNativeHistoryObject(value, [...keys, "error_code"]);
  if (!row || !identity.every(key => row[key] === (request as unknown as Record<string, unknown>)[key])) return;
  if (bare ? row.status !== "enabled" : row.status !== "unconfirmed" || row.error_code !== "workspace_skill_candidate_enable_unconfirmed") return;
  return row as unknown as NativeWorkspaceSkillCandidateEnableAck;
}

// 内容身份和独立验收来源是分开的只读观察，不替代其它明确许可。
const candidateSourceIdentityKeys = [...candidateInstallIdentity, ...candidateInstallCountKeys];
const candidateSourceRequestKeys = ["workspace", ...candidateSourceIdentityKeys, "source_task_id", "source_task_revision", "source_criterion_id"];
const candidateSourceCriterionKeys = ["workspace_hash", "task_id", "task_revision", "criterion_id", "review_run_id", "review_sequence",
  "review_event_hash", "acceptance_digest", "evidence_sha256"];

function candidateSourceIdentifier(value: unknown): value is string {
  return matchesNativePattern(value, goalMemoryCriterion) && !/\bsk-[A-Za-z0-9_-]{12,}/u.test(value);
}

function nativeSkillCandidateSourceReviewRequest(args: unknown[]): NativeWorkspaceSkillCandidateSourceReviewRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], candidateSourceRequestKeys);
  if (!row || !nativeSkillCandidateInstallRequest([{
    workspace: row.workspace, workspace_hash: row.workspace_hash, name: row.name, package_digest: row.package_digest,
  }], false) || !candidateSourceIdentifier(row.name) || row.package_files !== 1 || !inNativeRange(row.package_bytes, 1, 65536)
      || !matchesNativePattern(row.source_task_id, nativeTaskID) || !positiveNativeRevision(row.source_task_revision)
      || !candidateSourceIdentifier(row.source_criterion_id)) return;
  return row as unknown as NativeWorkspaceSkillCandidateSourceReviewRequest;
}

function nativeSkillCandidateSourceReviewResult(value: unknown, request: NativeWorkspaceSkillCandidateSourceReviewRequest): WorkspaceSkillCandidateSourceReview | undefined {
  const row = exactNativeHistoryObject(value, ["review_only", ...candidateSourceIdentityKeys, "source", "worker_run_id", "program_run_id",
    "program_evidence_sha256", "check_ids", "skill_sha256", "worker_patch_sequence", "worker_patch_event_hash", "review_read_sequence", "review_read_event_hash"]);
  if (!row || row.review_only !== true || !candidateSourceIdentityKeys.every(key => row[key] === (request as unknown as Record<string, unknown>)[key])
      || !nativeDeliveryDigest(row.program_evidence_sha256) || !nativeDeliveryDigest(row.skill_sha256)
      || !positiveNativeRevision(row.worker_patch_sequence) || !goalMemoryBareHash(row.worker_patch_event_hash)
      || !positiveNativeRevision(row.review_read_sequence) || !goalMemoryBareHash(row.review_read_event_hash)) return;
  const source = exactNativeHistoryObject(row.source, candidateSourceCriterionKeys);
  if (!source || source.workspace_hash !== request.workspace_hash || source.task_id !== request.source_task_id
      || source.task_revision !== request.source_task_revision || source.criterion_id !== request.source_criterion_id
      || !positiveNativeRevision(source.review_sequence) || row.review_read_sequence >= source.review_sequence
      || !goalMemoryBareHash(source.review_event_hash) || row.review_read_event_hash === source.review_event_hash
      || !nativeDeliveryDigest(source.acceptance_digest) || !nativeDeliveryDigest(source.evidence_sha256)) return;
  const runs = [row.worker_run_id, row.program_run_id, source.review_run_id];
  if (!runs.every(run => matchesNativePattern(run, nativePersonalChatRunID)) || new Set(runs).size !== 3) return;
  const checks = exactNativeHistoryArray(row.check_ids, 32);
  if (!checks || checks.length === 0 || new Set(checks).size !== checks.length || !checks.every(candidateSourceIdentifier)) return;
  return { ...row, source, check_ids: checks } as unknown as WorkspaceSkillCandidateSourceReview;
}

// 停用只接受明确选择的原包身份和本次独立许可，不授权其它操作。
function nativeSkillCandidateDisableRequest(args: unknown[]): NativeWorkspaceSkillCandidateDisableRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], [...candidateInstallReadKeys, ...candidateInstallCountKeys, "allow_disable"]);
  if (!row || !nativeSkillCandidateInstallRequest([{
    workspace: row.workspace, workspace_hash: row.workspace_hash, name: row.name, package_digest: row.package_digest,
  }], false) || row.allow_disable !== true || !inNativeRange(row.package_files, 1, 512)
      || !inNativeRange(row.package_bytes, 1, 8 * 1024 * 1024)) return;
  return row as unknown as NativeWorkspaceSkillCandidateDisableRequest;
}

function nativeSkillCandidateDisableAck(value: unknown, request: NativeWorkspaceSkillCandidateDisableRequest): NativeWorkspaceSkillCandidateDisableAck | undefined {
  const identity = [...candidateInstallIdentity, ...candidateInstallCountKeys];
  const keys = ["status", ...identity];
  const bare = exactNativeHistoryObject(value, keys);
  const row = bare ?? exactNativeHistoryObject(value, [...keys, "error_code"]);
  if (!row || !identity.every(key => row[key] === (request as unknown as Record<string, unknown>)[key])) return;
  if (bare ? row.status !== "disabled" : row.status !== "unconfirmed" || row.error_code !== "workspace_skill_candidate_disable_unconfirmed") return;
  return row as unknown as NativeWorkspaceSkillCandidateDisableAck;
}

// 此入口只核对原有界待人验任务和用户明确列出的伴随包；不改变既有单包核对入口。
function nativeDeliveryManagedSkillsRequest(args: unknown[]): NativeTaskDeliveryManagedSkillsRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], [...deliveryRequestKeys, "companions"]);
  if (!row) return;
  const base = nativeDeliveryRequest([Object.fromEntries(deliveryRequestKeys.map(key => [key, row[key]]))]);
  if (!base || !matchesNativePattern(base.workflow_id, finiteReviewedWorkflowID)) return;
  const values = exactNativeHistoryArray(row.companions, 7);
  if (!values || values.length === 0) return;
  const companions: TaskDeliveryManagedSkillCompanion[] = [];
  let previous = "";
  for (const value of values) {
    const item = exactNativeHistoryObject(value, ["name", "package_digest", "package_files", "package_bytes", "enabled"]);
    if (!item || !matchesNativePattern(item.name, preparedSkillName) || item.name.length > 64 || !candidateSourceIdentifier(item.name)
        || item.name <= previous || !nativeDeliveryDigest(item.package_digest)
        || item.package_files !== 1 || !inNativeRange(item.package_bytes, 1, 65536) || typeof item.enabled !== "boolean") return;
    companions.push(item as unknown as TaskDeliveryManagedSkillCompanion);
    previous = item.name;
  }
  return { ...base, companions };
}

function nativeDeliveryManagedSkillsResult(value: unknown, request: NativeTaskDeliveryManagedSkillsRequest): NativeTaskDeliveryManagedSkillsCheck | undefined {
  const row = exactNativeHistoryObject(value, [...deliveryResultKeys, "projection", "managed_skill_count", "managed_skill_set_digest"]);
  if (!row || row.projection !== "reviewed_manual_skills_v2" || row.phase !== "waiting_human"
      || row.managed_skill_count !== request.companions.length + 1 || !nativeDeliveryDigest(row.managed_skill_set_digest)) return;
  // 复用原三Run、候选/任务及摘要严格核对。只验证公共字段，不将v2交给旧结果路径。
  const base = Object.fromEntries(deliveryResultKeys.map(key => [key, row[key]]));
  if (!nativeDeliveryResult(base, request)) return;
  return row as unknown as NativeTaskDeliveryManagedSkillsCheck;
}

const discoveryHistoryGaps = new Set<string>(["root_limit", "study_limit", "invalid_receipt", "root_changed", "root_unavailable",
  "verification_failed", "results_limit"]);

function nativeDiscoveryHistoryWorkspace(value: unknown): value is string {
  if (!validNativeAdoptionWorkspace(value) || !validNativePersonalText(value, 4096)) return false;
  // 只核绝对清洁的原串，不替调用方转换平台分隔符或别名。
  if (value.startsWith("/")) return nativeDeliveryWorkspace(value);
  return /^[A-Za-z]:\\/u.test(value) && !value.includes("/") && value.slice(3).split("\\").every(part => part !== "");
}

function nativeDiscoveryHistoryTitle(value: unknown): value is string {
  if (!validNativePersonalText(value, 1024) || /\bbearer\s+[a-z0-9._~+/=-]{8,}/iu.test(value) || /\bsk-[a-zA-Z0-9_-]{12,}/u.test(value)) return false;
  // App 负责原有凭据脱敏判定；桥也拒绝明显的凭据赋值，避免畸形宿主数据进入标题。
  const sensitive = (name: string) => /token|secret|password|passwd|passphrase|api_key|apikey|credential|access_key|private_key|client_key|session_key|signing_key|license_key|_pat$/u
    .test(name.toLowerCase().replace(/-/gu, "_"));
  const assignments = value.matchAll(/\b([A-Za-z_][A-Za-z0-9_-]*)["']?\s*[:=]\s*(?:"[^"]{4,}"|'[^']{4,}'|"[^"]+$|'[^']+$|[A-Za-z0-9+/=_-]{16,})/gu);
  for (const match of assignments) if (sensitive(match[1])) return false;
  const env = /^([A-Za-z_][A-Za-z0-9_-]*)=([^\s"']+)/u.exec(value);
  return !env || !sensitive(env[1]);
}

function nativeDiscoveryHistoryRequest(args: unknown[]): NativeDiscoveryAdoptionHistoryRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], ["workspace"]);
  if (!row || !nativeDiscoveryHistoryWorkspace(row.workspace)) return;
  return row as unknown as NativeDiscoveryAdoptionHistoryRequest;
}

function nativeDiscoveryHistoryResult(value: unknown, request: NativeDiscoveryAdoptionHistoryRequest): DiscoveryAdoptionHistory | undefined {
  const row = exactNativeHistoryObject(value, ["workspace", "workspace_hash", "coverage", "entries", "gaps"]);
  if (!row || row.workspace !== request.workspace || !nativeDeliveryDigest(row.workspace_hash)
      || (row.coverage !== "complete" && row.coverage !== "partial" && row.coverage !== "unavailable")) return;
  const entries = exactNativeHistoryArray(row.entries, 12);
  const gaps = exactNativeHistoryArray(row.gaps, discoveryHistoryGaps.size);
  if (!entries || !gaps || (row.coverage === "complete" ? gaps.length !== 0 : gaps.length === 0)
      || (row.coverage === "unavailable" && entries.length !== 0)) return;
  let priorGap = "";
  for (const gap of gaps) {
    if (typeof gap !== "string" || !discoveryHistoryGaps.has(gap) || gap <= priorGap) return;
    priorGap = gap;
  }
  const result: DiscoveryAdoptionHistoryEntry[] = [];
  let priorStudy = "";
  for (const value of entries) {
    const item = exactNativeHistoryObject(value, ["study_id", "task_id", "pick", "choice_revision", "report_digest", "title", "task_revision", "task_state"]);
    if (!item || !matchesNativePattern(item.study_id, nativeStudyID) || item.study_id === "study_" + "0".repeat(64) || item.study_id <= priorStudy
        || !matchesNativePattern(item.task_id, nativeTaskID) || (item.pick !== 1 && item.pick !== 2)
        || !inNativeRange(item.choice_revision, 0, Number.MAX_SAFE_INTEGER) || (item.choice_revision as number) % 2 !== 0
        || !nativeDeliveryDigest(item.report_digest) || !nativeDiscoveryHistoryTitle(item.title)
        || !positiveNativeRevision(item.task_revision)
        || (item.task_state !== "active" && item.task_state !== "paused" && item.task_state !== "cancelled" && item.task_state !== "completed")) return;
    priorStudy = item.study_id;
    result.push(item as unknown as DiscoveryAdoptionHistoryEntry);
  }
  return { ...row, entries: result, gaps: gaps as DiscoveryAdoptionHistoryGap[] } as unknown as DiscoveryAdoptionHistory;
}

const assistantSetupKeys = ["base_url", "model", "protocol", "api_key_env", "max_input_tokens", "max_output_tokens",
  "max_wall_seconds", "max_cost_usd", "input_usd_per_million", "output_usd_per_million"] as const;
const assistantSetupProofKeys = ["config_digest", "review_digest", "reviewed_at", "valid_until", "allow_local_setup"] as const;
const assistantSetupMethods = ["NativeAssistantUserSetupAvailable", "PreviewAssistantUserSetupNative",
  "ConfirmAssistantUserSetupNative", "ReadAssistantUserSetupStatusNative"] as const;

// 不规范化用户端点，预览只允许回显原 authority（路径不进入回执）。明文仅接受字面回环 IP。
function assistantSetupOrigin(value: unknown): string | undefined {
  if (typeof value !== "string" || value.length > 2048 || /\bsk-[a-zA-Z0-9_-]{12,}/u.test(value)
      || !matchesNativePattern(value, /^https?:\/\/[A-Za-z0-9.:[\]-]+(?:\/[A-Za-z0-9_./~-]*)?$/u)) return;
  const raw = /^(https?):\/\/([^/]+)(.*)$/u.exec(value);
  if (!raw || raw[3].includes("//") || raw[3].split("/").some(part => part === "." || part === "..")) return;
  const authority = /^(\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9.-]+)(?::(\d+))?$/u.exec(raw[2]);
  if (!authority || (authority[2] !== undefined && !(Number(authority[2]) >= 1 && Number(authority[2]) <= 65535))) return;
  const host = authority[1];
  try {
    const parsed = new URL(value);
    if (host.startsWith("[")) {
      if (!parsed.hostname.startsWith("[")) return;
      if (raw[1] === "http" && parsed.hostname !== "[::1]" && !/^\[::ffff:7f[0-9a-f]{2}:[0-9a-f]{1,4}\]$/u.test(parsed.hostname)) return;
    } else {
      const labels = host.split(".");
      if (host.length > 253 || labels.some(label => !/^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$/u.test(label))) return;
      if (raw[1] === "http" && (!/^127\.(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})$/u.test(host)
          || parsed.hostname !== host)) return;
    }
    return raw[1] + "://" + raw[2];
  } catch { return; }
}

function assistantSetupAmount(value: unknown): value is number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 && !Object.is(value, -0);
}

// 与 App 的持久化每 token 费率比较使用十进制，不用二进制舍入扩大金额授权。
function assistantSetupCostFits(input: number, output: number, inputRate: number, outputRate: number, budget: number): boolean {
  const decimal = (value: number): [bigint, number] => {
    const [mantissa, exp = "0"] = value.toString().split("e");
    const [whole, fraction = ""] = mantissa.split(".");
    return [BigInt(whole + fraction), Number(exp) - fraction.length];
  };
  const [a, ae] = decimal(inputRate), [b, be] = decimal(outputRate), [c, ce] = decimal(budget);
  const exponent = Math.min(ae, be, ce);
  const align = (n: bigint, e: number) => n * 10n ** BigInt(e - exponent);
  return align(a, ae) * BigInt(2 * Math.min(4096, Math.floor(input / 2)))
    + align(b, be) * BigInt(2 * Math.min(1024, Math.floor(output / 2))) <= align(c, ce);
}

function nativeAssistantSetupRequest(args: unknown[], confirm: boolean): NativeAssistantUserSetupRequest | NativeAssistantUserSetupConfirmRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], confirm ? [...assistantSetupKeys, ...assistantSetupProofKeys] : assistantSetupKeys);
  if (!row || !assistantSetupOrigin(row.base_url)
      || !matchesNativePattern(row.model, /^[A-Za-z0-9][A-Za-z0-9._:/+@-]{0,255}$/u) || !nativeDiscoveryHistoryTitle(row.model)
      || !matchesNativePattern(row.api_key_env, /^[A-Za-z_][A-Za-z0-9_]{0,127}$/u) || !nativeDiscoveryHistoryTitle(row.api_key_env)
      || (row.protocol !== "openai-chat-completions" && row.protocol !== "openai-responses"
        && row.protocol !== "anthropic-messages" && row.protocol !== "gemini-generate-content")
      || !inNativeRange(row.max_input_tokens, 2, 1_000_000) || !inNativeRange(row.max_output_tokens, 2, 1_000_000)
      || !inNativeRange(row.max_wall_seconds, 1, 1800)
      || !assistantSetupAmount(row.max_cost_usd) || !assistantSetupAmount(row.input_usd_per_million) || !assistantSetupAmount(row.output_usd_per_million)) return;
  const inputRate = row.input_usd_per_million / 1_000_000, outputRate = row.output_usd_per_million / 1_000_000;
  if ((row.input_usd_per_million > 0 && inputRate === 0) || (row.output_usd_per_million > 0 && outputRate === 0)) return;
  if (row.max_cost_usd > 0 && (inputRate <= 0 || outputRate <= 0 || row.max_cost_usd / 2 === 0
      || !assistantSetupCostFits(row.max_input_tokens as number, row.max_output_tokens as number, inputRate, outputRate, row.max_cost_usd))) return;
  if (confirm && (!nativeDeliveryDigest(row.config_digest) || !nativeDeliveryDigest(row.review_digest)
      || row.config_digest === row.review_digest || !validNativeChatMemoryWindow(row.reviewed_at, row.valid_until) || row.allow_local_setup !== true)) return;
  return row as unknown as NativeAssistantUserSetupRequest | NativeAssistantUserSetupConfirmRequest;
}

function nativeAssistantSetupPreview(value: unknown, q: NativeAssistantUserSetupRequest): AssistantUserSetupPreview | undefined {
  const blocked = exactNativeHistoryObject(value, ["status", "reason"]);
  if (blocked?.status === "blocked" && (blocked.reason === "existing" || blocked.reason === "invalid" || blocked.reason === "unsupported"))
    return blocked as unknown as AssistantUserSetupPreview;
  const row = exactNativeHistoryObject(value, ["status", "config_digest", "review_digest", "reviewed_at", "valid_until", "endpoint_origin"]);
  if (!row || row.status !== "reviewable" || !nativeDeliveryDigest(row.config_digest) || !nativeDeliveryDigest(row.review_digest)
      || row.config_digest === row.review_digest || !validNativeChatMemoryWindow(row.reviewed_at, row.valid_until)
      || row.endpoint_origin !== assistantSetupOrigin(q.base_url)) return;
  return row as unknown as AssistantUserSetupPreview;
}

function nativeAssistantSetupReceipt(value: unknown, digest: string, cold: boolean): AssistantUserSetupReceipt | AssistantUserSetupStatus | undefined {
  const row = exactNativeHistoryObject(value, ["status", "config_digest"]);
  if (!row || row.config_digest !== digest) return;
  if (cold ? row.status !== "matching" && row.status !== "other" && row.status !== "absent" && row.status !== "unconfirmed"
    : row.status !== "created" && row.status !== "unconfirmed") return;
  return row as unknown as AssistantUserSetupReceipt | AssistantUserSetupStatus;
}

const calendarRescheduleMethods = ["NativePersonalCalendarRescheduleAvailable", "PreviewPersonalCalendarRescheduleNative",
  "ConfirmPersonalCalendarRescheduleNative", "ReadPersonalCalendarRescheduleStatusNative"] as const;
const calendarRescheduleRequestKeys = ["base_digest", "record_id", "identity_digest", "start_at", "end_at"] as const;
const calendarRescheduleProofKeys = ["replacement_id", "reviewed_at", "valid_until", "review_digest", "allow_local_calendar"] as const;
const calendarReschedulePairKeys = ["record_id", "replacement_id"] as const;

function nativeCalendarRescheduleRequest(args: unknown[], confirm: boolean): NativeCalendarRescheduleRequest | NativeCalendarRescheduleConfirmRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], confirm ? [...calendarRescheduleRequestKeys, ...calendarRescheduleProofKeys] : calendarRescheduleRequestKeys);
  if (!row || !nativeDeliveryDigest(row.base_digest) || !nativeDeliveryDigest(row.identity_digest)
      || row.base_digest === row.identity_digest || !matchesNativePattern(row.record_id, nativeMemoryID)
      || !nativeCalendarBefore(row.start_at, row.end_at)) return;
  if (confirm && (!matchesNativePattern(row.replacement_id, nativeMemoryID) || row.replacement_id === row.record_id
      || !nativeDeliveryDigest(row.review_digest) || new Set([row.review_digest, row.base_digest, row.identity_digest]).size !== 3
      || !validNativeChatMemoryWindow(row.reviewed_at, row.valid_until) || row.allow_local_calendar !== true)) return;
  return row as unknown as NativeCalendarRescheduleRequest | NativeCalendarRescheduleConfirmRequest;
}

function nativeCalendarReschedulePair(args: unknown[]): NativeCalendarRescheduleStatusRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], calendarReschedulePairKeys);
  if (!row || !matchesNativePattern(row.record_id, nativeMemoryID) || !matchesNativePattern(row.replacement_id, nativeMemoryID)
      || row.record_id === row.replacement_id) return;
  return row as unknown as NativeCalendarRescheduleStatusRequest;
}

// 改期形成两个独立记录；不允许替换记录回指被取消旧记录，也不替用户重算身份。
function nativeCalendarRescheduleRows(value: unknown, nextValue: unknown, q: NativeCalendarRescheduleRequest,
    replacementID: unknown, reviewedAt: unknown, applied: boolean, validUntil: unknown): { record: NativeCalendarItem; replacement: NativeCalendarItem } | undefined {
  const record = nativeCalendarItemResult(value), replacement = nativeCalendarItemResult(nextValue);
  if (!record || !replacement || record.id !== q.record_id || replacement.id !== replacementID
      || record.identity_digest !== q.identity_digest || !nativeDeliveryDigest(replacement.identity_digest)
      || replacement.identity_digest === record.identity_digest || !record.displayable || !replacement.displayable || record.text !== replacement.text
      || nativeCalendarBefore(reviewedAt, record.created_at) || replacement.created_at !== reviewedAt
      || replacement.state !== "open" || !replacement.can_cancel || replacement.conflicts.includes(record.id)
      || !nativeCalendarSameTime(replacement.start_at, q.start_at) || !nativeCalendarSameTime(replacement.end_at, q.end_at)
      || nativeCalendarSameTime(record.start_at, replacement.start_at) && nativeCalendarSameTime(record.end_at, replacement.end_at)) return;
  if (applied ? record.state !== "cancelled" || nativeCalendarBefore(record.cancelled_at, reviewedAt)
      || !nativeCalendarBefore(record.cancelled_at, validUntil)
    : record.state !== "open" || !record.can_cancel || record.conflicts.includes(replacement.id)) return;
  return { record, replacement };
}

function nativeCalendarReschedulePreview(value: unknown, q: NativeCalendarRescheduleRequest): NativeCalendarReschedulePreview | undefined {
  const row = exactNativeHistoryObject(value, ["base_digest", ...calendarReschedulePairKeys, "status", "reviewed_at", "valid_until", "review_digest", "record", "candidate"]);
  if (!row || row.status !== "reviewable" || row.base_digest !== q.base_digest || row.record_id !== q.record_id
      || !matchesNativePattern(row.replacement_id, nativeMemoryID) || row.replacement_id === q.record_id
      || !nativeDeliveryDigest(row.review_digest) || new Set([row.review_digest, q.base_digest, q.identity_digest]).size !== 3
      || !validNativeChatMemoryWindow(row.reviewed_at, row.valid_until)) return;
  const pair = nativeCalendarRescheduleRows(row.record, row.candidate, q, row.replacement_id, row.reviewed_at, false, row.valid_until);
  return pair ? { ...row, record: pair.record, candidate: pair.replacement } as unknown as NativeCalendarReschedulePreview : undefined;
}

function nativeCalendarRescheduleReceipt(value: unknown, q: NativeCalendarRescheduleConfirmRequest): NativeCalendarRescheduleReceipt | undefined {
  const keys = ["action", ...calendarReschedulePairKeys, "base_digest", "review_digest", "status"];
  const unknown = exactNativeHistoryObject(value, keys);
  const applied = unknown ? undefined : exactNativeHistoryObject(value, [...keys, "new_digest", "record", "replacement"]);
  const row = unknown ?? applied;
  if (!row || row.action !== "reschedule" || row.record_id !== q.record_id || row.replacement_id !== q.replacement_id
      || row.base_digest !== q.base_digest || row.review_digest !== q.review_digest) return;
  if (unknown) return row.status === "unconfirmed" ? row as unknown as NativeCalendarRescheduleReceipt : undefined;
  if (row.status !== "applied" || !nativeDeliveryDigest(row.new_digest)
      || new Set([row.new_digest, q.base_digest, q.review_digest, q.identity_digest]).size !== 4) return;
  const pair = nativeCalendarRescheduleRows(row.record, row.replacement, q, q.replacement_id, q.reviewed_at, true, q.valid_until);
  return pair ? { ...row, ...pair } as unknown as NativeCalendarRescheduleReceipt : undefined;
}

function nativeCalendarRescheduleStatus(value: unknown, q: NativeCalendarRescheduleStatusRequest): NativeCalendarRescheduleStatusView | undefined {
  const keys = [...calendarReschedulePairKeys, "status"];
  const unknown = exactNativeHistoryObject(value, keys);
  if (unknown) return unknown.status === "unconfirmed" && unknown.record_id === q.record_id && unknown.replacement_id === q.replacement_id
    ? unknown as unknown as NativeCalendarRescheduleStatusView : undefined;
  if (typeof value !== "object" || value === null) return;
  const hasRecord = Object.prototype.hasOwnProperty.call(value, "record");
  const hasReplacement = Object.prototype.hasOwnProperty.call(value, "replacement");
  const row = exactNativeHistoryObject(value, [...keys, "base_digest", ...(hasRecord ? ["record"] : []), ...(hasReplacement ? ["replacement"] : [])]);
  if (!row || row.status !== "checked" || row.record_id !== q.record_id || row.replacement_id !== q.replacement_id
      || !nativeDeliveryDigest(row.base_digest)) return;
  const record = hasRecord ? nativeCalendarItemResult(row.record) : undefined;
  const replacement = hasReplacement ? nativeCalendarItemResult(row.replacement) : undefined;
  if ((hasRecord && (!record || record.id !== q.record_id || !nativeDeliveryDigest(record.identity_digest)))
      || (hasReplacement && (!replacement || replacement.id !== q.replacement_id || !nativeDeliveryDigest(replacement.identity_digest)))) return;
  // 两项只是同一快照的一般记录；若两项恰好冲突，双方记录也必须与当前半开区间一致。
  const overlap = !!record && !!replacement && record.state === "open" && replacement.state === "open"
    && nativeCalendarBefore(record.start_at, replacement.end_at) && nativeCalendarBefore(replacement.start_at, record.end_at);
  if ((record && record.conflicts.includes(q.replacement_id) !== overlap)
      || (replacement && replacement.conflicts.includes(q.record_id) !== overlap)) return;
  return { ...row, ...(record ? { record } : {}), ...(replacement ? { replacement } : {}) } as unknown as NativeCalendarRescheduleStatusView;
}

const backgroundSignalWatchMethods = ["NativeSignalBackgroundWatchAvailable", "PreviewSignalBackgroundWatchNative", "StartSignalBackgroundWatchNative",
  "ReadSignalBackgroundWatchStatusNative", "ListSignalBackgroundWatchHistoryNative"] as const;
const backgroundSignalWatchCoordinates = ["mandate_id", "revision", "watch_id"] as const;
const backgroundSignalWatchRequestKeys = ["mandate_id", "revision", "duration_minutes", "max_checks"] as const;
const backgroundSignalWatchStartKeys = [...backgroundSignalWatchRequestKeys, "watch_id", "created_at", "until", "valid_until", "review_digest",
  "mode", "allow_background_public_read"] as const;
const backgroundSignalWatchGrantKeys = [...backgroundSignalWatchCoordinates, "status", "mode", "review_digest", "launched_at", "until", "max_checks"] as const;
const backgroundSignalWatchClaimKeys = [...backgroundSignalWatchGrantKeys, "started_at", "last_revision", "checks_attempted", "checks_confirmed", "reason"] as const;
const backgroundSignalWatchReasons = new Set(["elapsed", "budget", "changed", "source_lost", "unavailable", "control_changed", "pending", "cancelled", "unknown"]);
const backgroundSignalWatchResults = new Set(["same", "changed", "source_lost", "unavailable"]);

function nativeBackgroundSignalWatchRequest(args: unknown[], start: boolean): NativeSignalBackgroundWatchRequest | NativeSignalBackgroundWatchStartRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], start ? backgroundSignalWatchStartKeys : backgroundSignalWatchRequestKeys);
  if (!row || !matchesNativePattern(row.mandate_id, nativeMandateID) || !inNativeRange(row.revision, 1, Number.MAX_SAFE_INTEGER - 1)
      || !inNativeRange(row.duration_minutes, 1, 1440) || row.max_checks !== 1) return;
  if (start && (!matchesNativePattern(row.watch_id, nativeSignalWatchID) || !nativeDeliveryDigest(row.review_digest)
      || row.mode !== "background" || row.allow_background_public_read !== true
      || !validNativeTodoReminderWaitWindow(row.created_at, row.until, row.valid_until, row.duration_minutes as number))) return;
  return row as unknown as NativeSignalBackgroundWatchRequest | NativeSignalBackgroundWatchStartRequest;
}

function nativeBackgroundSignalWatchStatusRequest(args: unknown[]): NativeSignalBackgroundWatchStatusRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], backgroundSignalWatchCoordinates);
  if (!row || !matchesNativePattern(row.mandate_id, nativeMandateID) || !inNativeRange(row.revision, 1, Number.MAX_SAFE_INTEGER - 1)
      || !matchesNativePattern(row.watch_id, nativeSignalWatchID)) return;
  return row as unknown as NativeSignalBackgroundWatchStatusRequest;
}

function backgroundSignalWatchOwner(row: Record<string, unknown>, q: NativeSignalBackgroundWatchStatusRequest): boolean {
  return row.mandate_id === q.mandate_id && row.revision === q.revision && row.watch_id === q.watch_id;
}

function nativeBackgroundSignalWatchPreview(value: unknown, q: NativeSignalBackgroundWatchRequest): NativeSignalBackgroundWatchPreview | undefined {
  const row = exactNativeHistoryObject(value, [...backgroundSignalWatchRequestKeys, "mode", "status", "watch_id", "record_id", "source_url", "match",
    "created_at", "until", "valid_until", "review_digest", "checks", "checks_performed", "next_at", "interval_ns", "mandate_until"]);
  if (!row || row.mode !== "background" || row.status !== "reviewable" || row.mandate_id !== q.mandate_id
      || row.revision !== q.revision || row.duration_minutes !== q.duration_minutes || row.max_checks !== 1
      || !matchesNativePattern(row.watch_id, nativeSignalWatchID) || !matchesNativePattern(row.record_id, nativeMemoryID)
      || !validNativePublicURL(row.source_url) || !validNativePersonalText(row.match, 512) || !nativeDeliveryDigest(row.review_digest)
      || !validNativeTodoReminderWaitWindow(row.created_at, row.until, row.valid_until, q.duration_minutes)
      || !validNativeChatMemoryTime(row.next_at) || !validNativeChatMemoryTime(row.mandate_until) || !validNativeChatMemoryTime(row.until)
      || !nativeUTCBefore(row.next_at, row.until) || nativeUTCBefore(row.mandate_until, row.until)
      || !inNativeRange(row.checks, 1, 512) || !inNativeRange(row.checks_performed, 0, (row.checks as number) - 1)
      || !inNativeRange(row.interval_ns, 15 * 60 * 1e9, 30 * 24 * 60 * 60 * 1e9)) return;
  // 有效公开信号记录可能先于原委托绝对截止到期；其上限由 App 核对。
  return row as unknown as NativeSignalBackgroundWatchPreview;
}

function nativeBackgroundSignalWatchReceipt(value: unknown, q: NativeSignalBackgroundWatchStartRequest): NativeSignalBackgroundWatchReceipt | undefined {
  const row = exactNativeHistoryObject(value, [...backgroundSignalWatchCoordinates, "status", "mode", "review_digest"]);
  if (!row || !backgroundSignalWatchOwner(row, q) || row.mode !== "background" || row.review_digest !== q.review_digest
      || (row.status !== "launch_requested" && row.status !== "unconfirmed")) return;
  return row as unknown as NativeSignalBackgroundWatchReceipt;
}

function nativeBackgroundSignalWatchView(value: unknown, q: NativeSignalBackgroundWatchStatusRequest): NativeSignalBackgroundWatchView | undefined {
  const bare = exactNativeHistoryObject(value, [...backgroundSignalWatchCoordinates, "status"]);
  if (bare) return backgroundSignalWatchOwner(bare, q) && (bare.status === "not_found" || bare.status === "unconfirmed")
    ? bare as unknown as NativeSignalBackgroundWatchView : undefined;
  const grant = exactNativeHistoryObject(value, backgroundSignalWatchGrantKeys);
  const claim = exactNativeHistoryObject(value, backgroundSignalWatchClaimKeys);
  const withResult = exactNativeHistoryObject(value, [...backgroundSignalWatchClaimKeys, "last_result"]);
  const row = grant ?? claim ?? withResult;
  if (!row || !backgroundSignalWatchOwner(row, q) || row.mode !== "background" || row.max_checks !== 1 || !nativeDeliveryDigest(row.review_digest)
      || !validNativeChatMemoryTime(row.launched_at) || !validNativeChatMemoryTime(row.until) || !nativeUTCBefore(row.launched_at, row.until)
      || !nativeUTCAtMostDuration(row.launched_at, row.until, 1440 * 60000)) return;
  if (grant) return row.status === "launch_reserved" || row.status === "child_claimed" ? row as unknown as NativeSignalBackgroundWatchView : undefined;
  if ((row.status !== "watch_claimed" && row.status !== "ended") || !validNativeChatMemoryTime(row.started_at)
      || nativeUTCBefore(row.started_at, row.launched_at) || !nativeUTCBefore(row.started_at, row.until)
      || !inNativeRange(row.checks_attempted, 0, 1) || !inNativeRange(row.checks_confirmed, 0, row.checks_attempted as number)
      || row.last_revision !== q.revision + (row.checks_confirmed as number)
      || typeof row.reason !== "string" || !backgroundSignalWatchReasons.has(row.reason)
      || (row.checks_confirmed === 0 ? !!withResult : !withResult || typeof row.last_result !== "string" || !backgroundSignalWatchResults.has(row.last_result))) return;
  if (row.status === "ended" && (row.checks_attempted !== row.checks_confirmed || row.reason === "pending" || row.reason === "unknown"
      || row.reason === "budget" && row.checks_confirmed !== 1 || row.reason === "changed" && row.last_result !== "changed"
      || row.reason === "unavailable" && row.last_result !== "unavailable")) return;
  return row as unknown as NativeSignalBackgroundWatchView;
}

function nativeBackgroundSignalWatchHistory(value: unknown): NativeSignalBackgroundWatchHistory | undefined {
  const row = exactNativeHistoryObject(value, ["coverage", "items", "gaps"]);
  if (!row) return;
  const items = exactNativeHistoryArray(row.items, 24), gaps = exactNativeHistoryArray(row.gaps, 6);
  if (!items || !gaps || !gaps.every(gap => typeof gap === "string" && reminderHistoryGaps.has(gap)) || new Set(gaps).size !== gaps.length) return;
  if (row.coverage === "complete" ? gaps.length !== 0
    : row.coverage === "partial" ? gaps.length === 0
      : row.coverage === "unavailable" ? gaps.length === 0 || items.length !== 0 : true) return;
  const ids = new Set<string>(), slots = new Set<string>(), projected: Record<string, unknown>[] = [];
  let previous: { launched: string; id: string } | undefined;
  for (const value of items) {
    const item = exactNativeHistoryObject(value, [...backgroundSignalWatchCoordinates, "launched_at", "until", "status"]);
    if (!item || !matchesNativePattern(item.mandate_id, nativeMandateID) || !inNativeRange(item.revision, 1, Number.MAX_SAFE_INTEGER - 1)
        || !matchesNativePattern(item.watch_id, nativeSignalWatchID) || ids.has(item.watch_id) || slots.has(item.mandate_id + ":" + item.revision)
        || item.status !== "launch_reserved" || !validNativeChatMemoryTime(item.launched_at) || !validNativeChatMemoryTime(item.until)
        || !nativeUTCBefore(item.launched_at, item.until) || !nativeUTCAtMostDuration(item.launched_at, item.until, 1440 * 60000)
        || (previous && (nativeUTCBefore(previous.launched, item.launched_at)
          || (previous.launched === item.launched_at && previous.id >= item.watch_id)))) return;
    ids.add(item.watch_id); slots.add(item.mandate_id + ":" + item.revision);
    previous = { launched: item.launched_at, id: item.watch_id };
    projected.push(item);
  }
  return { ...row, items: projected, gaps } as unknown as NativeSignalBackgroundWatchHistory;
}

const backgroundWaitMethods = ["NativePersonalTodoReminderBackgroundWaitAvailable", "PreviewPersonalTodoReminderBackgroundWaitNative",
  "StartPersonalTodoReminderBackgroundWaitNative", "ReadPersonalTodoReminderBackgroundWaitStatusNative", "ListPersonalTodoReminderBackgroundWaitHistoryNative"] as const;
const backgroundWaitCoordinates = ["mandate_id", "revision", "wait_id"] as const;
const backgroundWaitRequestKeys = ["mandate_id", "revision", "duration_minutes"] as const;
const backgroundWaitStartKeys = [...backgroundWaitRequestKeys, "wait_id", "created_at", "until", "valid_until", "review_digest",
  "mode", "allow_background_local_reminder"] as const;

function backgroundWaitRevision(value: unknown): boolean {
  return inNativeRange(value, 1, Number.MAX_SAFE_INTEGER - 2);
}

function nativeBackgroundWaitRequest(args: unknown[], start: boolean): NativeTodoReminderBackgroundWaitRequest | NativeTodoReminderBackgroundWaitStartRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], start ? backgroundWaitStartKeys : backgroundWaitRequestKeys);
  if (!row || !matchesNativePattern(row.mandate_id, nativeMandateID) || !backgroundWaitRevision(row.revision)
      || !inNativeRange(row.duration_minutes, 1, 1440)) return;
  if (start && (!matchesNativePattern(row.wait_id, nativeTodoReminderWaitID) || !nativeDeliveryDigest(row.review_digest)
      || row.mode !== "background" || row.allow_background_local_reminder !== true
      || !validNativeTodoReminderWaitWindow(row.created_at, row.until, row.valid_until, row.duration_minutes as number))) return;
  return row as unknown as NativeTodoReminderBackgroundWaitRequest | NativeTodoReminderBackgroundWaitStartRequest;
}

function nativeBackgroundWaitStatusRequest(args: unknown[]): NativeTodoReminderBackgroundWaitStatusRequest | undefined {
  if (args.length !== 1) return;
  const row = exactNativeHistoryObject(args[0], backgroundWaitCoordinates);
  if (!row || !matchesNativePattern(row.mandate_id, nativeMandateID) || !backgroundWaitRevision(row.revision)
      || !matchesNativePattern(row.wait_id, nativeTodoReminderWaitID)) return;
  return row as unknown as NativeTodoReminderBackgroundWaitStatusRequest;
}

function backgroundWaitOwner(row: Record<string, unknown>, q: NativeTodoReminderBackgroundWaitStatusRequest): boolean {
  return row.mandate_id === q.mandate_id && row.revision === q.revision && row.wait_id === q.wait_id;
}

function backgroundWaitRecordIDs(row: Record<string, unknown>): boolean {
  return matchesNativePattern(row.mandate_id, nativeMandateID) && matchesNativePattern(row.record_id, nativeMemoryID)
    && row.mandate_id === "mandate_" + row.record_id.slice(5)
    && matchesNativePattern(row.reminder_id, nativeMemoryID) && row.reminder_id !== row.record_id;
}

// 原检查最早是截止后1ns；若窗口恰在该纳秒结束则无可执行时隙。
function backgroundWaitDueFits(due: unknown, until: unknown): boolean {
  if (!validNativeChatMemoryTime(due) || !validNativeChatMemoryTime(until)) return false;
  const a = nativeCalendarInstant(due), b = nativeCalendarInstant(until);
  return !!a && !!b && (BigInt(b.second - a.second) * 1_000_000n + BigInt(b.nano) - BigInt(a.nano)) > 1n;
}

function nativeBackgroundWaitPreview(value: unknown, q: NativeTodoReminderBackgroundWaitRequest): NativeTodoReminderBackgroundWaitPreview | undefined {
  const row = exactNativeHistoryObject(value, [...backgroundWaitRequestKeys, "mode", "status", "wait_id", "record_id",
    "reminder_id", "review_digest", "due_at", "mandate_until", "created_at", "until", "valid_until"]);
  if (!row || row.mode !== "background" || row.status !== "reviewable" || row.mandate_id !== q.mandate_id
      || row.revision !== q.revision || row.duration_minutes !== q.duration_minutes
      || !matchesNativePattern(row.wait_id, nativeTodoReminderWaitID) || !backgroundWaitRecordIDs(row)
      || !nativeDeliveryDigest(row.review_digest) || !validNativeChatMemoryTime(row.mandate_until)
      || !validNativeChatMemoryTime(row.created_at) || !validNativeChatMemoryTime(row.until)
      || !validNativeTodoReminderWaitWindow(row.created_at, row.until, row.valid_until, q.duration_minutes)
      || !backgroundWaitDueFits(row.due_at, row.until) || nativeUTCBefore(row.mandate_until, row.until)) return;
  const fullWindow = row.created_at.slice(19) === row.until.slice(19)
    && Date.parse(row.until) - Date.parse(row.created_at) === q.duration_minutes * 60000;
  if (!fullWindow && row.until !== row.mandate_until) return;
  return row as unknown as NativeTodoReminderBackgroundWaitPreview;
}

function nativeBackgroundWaitReceipt(value: unknown, q: NativeTodoReminderBackgroundWaitStartRequest): NativeTodoReminderBackgroundWaitReceipt | undefined {
  const row = exactNativeHistoryObject(value, [...backgroundWaitCoordinates, "mode", "review_digest", "status"]);
  if (!row || !backgroundWaitOwner(row, q) || row.mode !== "background" || row.review_digest !== q.review_digest
      || (row.status !== "launch_requested" && row.status !== "unconfirmed")) return;
  return row as unknown as NativeTodoReminderBackgroundWaitReceipt;
}

// 嵌套只接收原已核终态检查回执，不能把未核记录、原授权控制或另一提醒误认成完成。
function nativeBackgroundWaitCheckResult(value: unknown, outer: Record<string, unknown>): Record<string, unknown> | undefined {
  const created = outer.reason === "created";
  const row = exactNativeHistoryObject(value, ["mandate_id", "status", "record_id", "reminder_id", "revision", "state", "phase",
    "created_at", "due_at", "until", "updated_at", ...(created ? ["reminder_created_at", "reminder_observation"] : [])]);
  if (!row || row.status !== "checked" || row.mandate_id !== outer.mandate_id || row.record_id !== outer.record_id || row.reminder_id !== outer.reminder_id
      || row.revision !== (outer.revision as number) + (created ? 2 : 1)
      || row.state !== outer.reason || row.phase !== outer.reason || !validNativeChatMemoryTime(row.created_at)
      || !validNativeChatMemoryTime(row.due_at) || row.due_at !== outer.due_at || !validNativeChatMemoryTime(row.until)
      || !validNativeChatMemoryTime(row.updated_at) || nativeUTCBefore(row.updated_at, row.created_at)
      || nativeUTCBefore(row.until, outer.until as string) || nativeUTCBefore(outer.ended_at as string, row.updated_at)) return;
  if (created && (!validNativeChatMemoryTime(row.reminder_created_at)
      || !nativeUTCBefore(row.due_at, row.reminder_created_at) || nativeUTCBefore(row.reminder_created_at, outer.started_at as string)
      || !nativeUTCBefore(row.reminder_created_at, outer.until as string) || nativeUTCBefore(row.updated_at, row.reminder_created_at)
      || (row.reminder_observation !== "found" && row.reminder_observation !== "not_found" && row.reminder_observation !== "unconfirmed"))) return;
  return row;
}

function nativeBackgroundWaitView(value: unknown, q: NativeTodoReminderBackgroundWaitStatusRequest): NativeTodoReminderBackgroundWaitView | undefined {
  const bareKeys = [...backgroundWaitCoordinates, "status"];
  const bare = exactNativeHistoryObject(value, bareKeys);
  if (bare) return backgroundWaitOwner(bare, q) && (bare.status === "not_found" || bare.status === "unconfirmed")
    ? bare as unknown as NativeTodoReminderBackgroundWaitView : undefined;
  const status = exactNativeObjectState(value, "status");
  if (status !== "launch_reserved" && status !== "child_claimed" && status !== "wait_claimed" && status !== "ended") return;
  const keys = [...bareKeys, "mode", "review_digest", "record_id", "reminder_id", "due_at", "until", "launched_at"];
  if (status === "wait_claimed" || status === "ended") keys.push("started_at");
  const reason = status === "ended" ? exactNativeObjectState(value, "reason") : undefined;
  const checked = reason === "created" || reason === "invalidated";
  if (status === "ended") keys.push("ended_at", "reason", "check_attempted", ...(checked ? ["result"] : []));
  const row = exactNativeHistoryObject(value, keys);
  if (!row || !backgroundWaitOwner(row, q) || row.mode !== "background" || !nativeDeliveryDigest(row.review_digest)
      || !backgroundWaitRecordIDs(row) || !validNativeChatMemoryTime(row.due_at) || !validNativeChatMemoryTime(row.until)
      || !validNativeChatMemoryTime(row.launched_at) || !backgroundWaitDueFits(row.due_at, row.until)
      || !nativeUTCBefore(row.launched_at, row.until) || !nativeUTCAtMostDuration(row.launched_at, row.until, 1440 * 60000)) return;
  if (status === "wait_claimed" || status === "ended") {
    if (!validNativeChatMemoryTime(row.started_at) || nativeUTCBefore(row.started_at, row.launched_at)
        || !nativeUTCBefore(row.started_at, row.until)) return;
  }
  if (status === "ended") {
    if (!validNativeChatMemoryTime(row.ended_at) || (reason !== "clock_regressed" && nativeUTCBefore(row.ended_at, row.started_at as string))
        || row.check_attempted !== checked) return;
    if (checked) {
      const result = nativeBackgroundWaitCheckResult(row.result, row);
      return result ? { ...row, result } as unknown as NativeTodoReminderBackgroundWaitView : undefined;
    }
    if (reason !== "stopped" && reason !== "elapsed" && reason !== "mandate_changed" && reason !== "todo_changed" && reason !== "clock_regressed") return;
    if (reason === "elapsed" && nativeUTCBefore(row.ended_at, row.until)) return;
  }
  return row as unknown as NativeTodoReminderBackgroundWaitView;
}

function nativeBackgroundWaitHistory(value: unknown, mandateID: string): NativeTodoReminderBackgroundWaitHistory | undefined {
  const row = exactNativeHistoryObject(value, ["mandate_id", "coverage", "items", "gaps"]);
  if (!row || row.mandate_id !== mandateID) return;
  const items = exactNativeHistoryArray(row.items, 24), gaps = exactNativeHistoryArray(row.gaps, 6);
  if (!items || !gaps || !gaps.every(gap => typeof gap === "string" && reminderHistoryGaps.has(gap)) || new Set(gaps).size !== gaps.length) return;
  if (row.coverage === "complete" ? gaps.length !== 0
    : row.coverage === "partial" ? gaps.length === 0
      : row.coverage === "unavailable" ? gaps.length === 0 || items.length !== 0 : true) return;
  const ids = new Set<string>(), revisions = new Set<number>(), projected: Record<string, unknown>[] = [];
  let previous: { launched: string; id: string } | undefined;
  for (const value of items) {
    const item = exactNativeHistoryObject(value, ["revision", "wait_id", "launched_at", "until", "status"]);
    if (!item || !backgroundWaitRevision(item.revision) || !matchesNativePattern(item.wait_id, nativeTodoReminderWaitID)
        || ids.has(item.wait_id) || revisions.has(item.revision as number) || item.status !== "launch_reserved"
        || !validNativeChatMemoryTime(item.launched_at) || !validNativeChatMemoryTime(item.until)
        || !nativeUTCBefore(item.launched_at, item.until) || !nativeUTCAtMostDuration(item.launched_at, item.until, 1440 * 60000)
        || (previous && (nativeUTCBefore(previous.launched, item.launched_at)
          || (previous.launched === item.launched_at && previous.id >= item.wait_id)))) return;
    ids.add(item.wait_id); revisions.add(item.revision as number);
    previous = { launched: item.launched_at, id: item.wait_id };
    projected.push(item);
  }
  return { ...row, items: projected, gaps } as unknown as NativeTodoReminderBackgroundWaitHistory;
}

// 本机控制等待上限耗尽可返回确定未写入的窄回执；它不是通用状态。
const reminderControlResultMethods = new Set(["ControlPersonalTodoReminderNative", "ReadPersonalTodoReminderStatusNative",
  "CheckPersonalTodoReminderNative", "ConfirmPersonalTodoReminderNative", "PreviewPersonalTodoReminderNative",
  "StartPersonalTodoReminderWaitNative", "ReadPersonalTodoReminderWaitStatusNative", "RequestPersonalTodoReminderWaitStopNative"]);

function nativeReminderControlResult(method: string, args: unknown[], value: unknown): unknown {
  const reject = (): never => { throw new BridgeUnavailableError(method, "本机提醒控制回执无法核对"); };
  const guard = (v: unknown, canBusy: boolean): unknown => {
    // 保留旧普通回执行为；新特定回执必须来自规范自有字段，不能通过原型或 getter 伪装。
    if (typeof v !== "object" || v === null) return v;
    const proto = Object.getPrototypeOf(v);
    if (proto !== Object.prototype && proto !== null) return reject();
    const status = Object.getOwnPropertyDescriptor(v, "status");
    if (status && (!status.enumerable || !("value" in status))) return reject();
    if (status?.value === "control_busy" || Object.prototype.hasOwnProperty.call(v, "control_action")) {
      if (!canBusy) return reject();
      const q = args[0] as NativeTodoReminderControlRequest;
      const row = exactNativeHistoryObject(v, ["mandate_id", "revision", "status", "control_action"]);
      if (!row || row.status !== "control_busy" || row.mandate_id !== q.mandate_id || row.revision !== q.revision
          || row.control_action !== q.action) return reject();
      return row;
    }
    return v;
  };
  const result = guard(value, method === "ControlPersonalTodoReminderNative");
  // 旧已登记预览、前台等待的嵌套提醒View仍保持旧形状，但不得携带这个专属控制回执。
  const nestedKey = method === "PreviewPersonalTodoReminderNative" ? "existing"
    : method === "StartPersonalTodoReminderWaitNative" || method === "ReadPersonalTodoReminderWaitStatusNative"
      || method === "RequestPersonalTodoReminderWaitStopNative" ? "result" : undefined;
  if (nestedKey && typeof result === "object" && result !== null) {
    const nested = Object.getOwnPropertyDescriptor(result, nestedKey);
    if (nested) {
      if (!nested.enumerable || !("value" in nested)) return reject();
      guard(nested.value, false);
    }
  }
  return result;
}

const impl: DesktopBindings = new Proxy({} as DesktopBindings, {
  get(_target, prop: string) {
    if (prop === "ListACPAgentsNative" || prop === "StartACPNative" || prop === "ReadACPNative" || prop === "StopACPNative") {
      return async (...args: unknown[]) => {
        if (!nativeBindingsAvailable("ListACPAgentsNative", "StartACPNative", "ReadACPNative", "StopACPNative")) {
          return failClosed(prop);
        }
        const fn = (RawAPI as unknown as Record<string, (...argv:unknown[]) => Promise<unknown>>)[prop];
        return fn(...args);
      };
    }
    if ((assistantSetupMethods as readonly string[]).includes(prop)) {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable(...assistantSetupMethods);
        if (!available()) return reject("仅真实原生桌面支持初次用户级本机配置");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeAssistantUserSetupAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeAssistantUserSetupAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生本机配置能力无法确认");
          return capability;
        }
        if (prop === "ReadAssistantUserSetupStatusNative") {
          const row = args.length === 1 ? exactNativeHistoryObject(args[0], ["config_digest"]) : undefined;
          if (!row || !nativeDeliveryDigest(row.config_digest)) return reject("原配置摘要不合法");
          const digest = row.config_digest;
          if (await raw.NativeAssistantUserSetupAvailable() !== true || !available()) return reject("当前宿主不支持本机配置核对");
          const result = nativeAssistantSetupReceipt(await raw.ReadAssistantUserSetupStatusNative({ config_digest: digest }), digest, true);
          if (!available() || !result) return reject("原配置观察无法核对");
          return result;
        }
        const confirm = prop === "ConfirmAssistantUserSetupNative";
        const request = nativeAssistantSetupRequest(args, confirm);
        if (!request) return reject("本机配置或原预览授权不合法");
        if (await raw.NativeAssistantUserSetupAvailable() !== true || !available()) return reject("当前宿主不支持初次用户级本机配置");
        if (confirm) {
          const q = request as NativeAssistantUserSetupConfirmRequest;
          const result = nativeAssistantSetupReceipt(await raw.ConfirmAssistantUserSetupNative(q), q.config_digest, false);
          if (!available() || !result) return reject("原配置创建回执无法核对");
          return result;
        }
        const result = nativeAssistantSetupPreview(await raw.PreviewAssistantUserSetupNative(request), request);
        if (!available() || !result) return reject("本机配置预览无法核对");
        return result;
      };
    }
    if ((calendarRescheduleMethods as readonly string[]).includes(prop)) {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable(...calendarRescheduleMethods, "ListPersonalCalendarNative");
        if (!available()) return reject("仅真实原生桌面可核对明确原日程改期");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativePersonalCalendarRescheduleAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativePersonalCalendarRescheduleAvailable();
          if (!available() || typeof capability !== "boolean") return reject("本机日程改期能力无法确认");
          return capability;
        }
        if (prop === "ReadPersonalCalendarRescheduleStatusNative") {
          const q = nativeCalendarReschedulePair(args);
          if (!q) return reject("原日程及替换编号不合法");
          if (await raw.NativePersonalCalendarRescheduleAvailable() !== true || !available()) return reject("当前宿主不支持日程改期核对");
          const result = nativeCalendarRescheduleStatus(await raw.ReadPersonalCalendarRescheduleStatusNative(q), q);
          if (!available() || !result) return reject("同一快照中的原日程和替换记录无法核对");
          return result;
        }
        const confirm = prop === "ConfirmPersonalCalendarRescheduleNative";
        const request = nativeCalendarRescheduleRequest(args, confirm);
        if (!request) return reject("原日程、时间或改期授权不合法");
        if (await raw.NativePersonalCalendarRescheduleAvailable() !== true || !available()) return reject("当前宿主不支持本机日程改期");
        if (confirm) {
          const q = request as NativeCalendarRescheduleConfirmRequest;
          const result = nativeCalendarRescheduleReceipt(await raw.ConfirmPersonalCalendarRescheduleNative(q), q);
          if (!available() || !result) return reject("原日程改期回执无法核对");
          return result;
        }
        const result = nativeCalendarReschedulePreview(await raw.PreviewPersonalCalendarRescheduleNative(request), request);
        if (!available() || !result) return reject("原日程改期预览无法核对");
        return result;
      };
    }
    if ((backgroundSignalWatchMethods as readonly string[]).includes(prop)) {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable(...backgroundSignalWatchMethods, "ReadSignalMandateStatusNative");
        if (!available()) return reject("仅受支持的真实原生桌面可处理有限后台公开信号值守");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeSignalBackgroundWatchAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeSignalBackgroundWatchAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生后台公开信号能力无法确认");
          return capability;
        }
        if (prop === "ListSignalBackgroundWatchHistoryNative") {
          if (args.length !== 0) return reject("后台公开信号历史不接收参数");
          if (await raw.NativeSignalBackgroundWatchAvailable() !== true || !available()) return reject("当前宿主不支持后台公开信号值守");
          const result = nativeBackgroundSignalWatchHistory(await raw.ListSignalBackgroundWatchHistoryNative());
          if (!available() || !result) return reject("后台公开信号领取索引无法核对");
          return result;
        }
        if (prop === "ReadSignalBackgroundWatchStatusNative") {
          const q = nativeBackgroundSignalWatchStatusRequest(args);
          if (!q) return reject("原委托、修订和值守编号不合法");
          if (await raw.NativeSignalBackgroundWatchAvailable() !== true || !available()) return reject("当前宿主不支持后台公开信号值守");
          const result = nativeBackgroundSignalWatchView(await raw.ReadSignalBackgroundWatchStatusNative(q), q);
          if (!available() || !result) return reject("原后台公开信号回执无法核对");
          return result;
        }
        const start = prop === "StartSignalBackgroundWatchNative";
        const request = nativeBackgroundSignalWatchRequest(args, start);
        if (!request) return reject("原后台公开读取窗口或独立明确同意不合法");
        if (await raw.NativeSignalBackgroundWatchAvailable() !== true || !available()) return reject("当前宿主不支持后台公开信号值守");
        if (start) {
          const q = request as NativeSignalBackgroundWatchStartRequest;
          const result = nativeBackgroundSignalWatchReceipt(await raw.StartSignalBackgroundWatchNative(q), q);
          if (!available() || !result) return reject("原后台启动请求回执无法核对");
          return result;
        }
        const result = nativeBackgroundSignalWatchPreview(await raw.PreviewSignalBackgroundWatchNative(request), request);
        if (!available() || !result) return reject("原后台公开信号预览无法核对");
        return result;
      };
    }
    if ((backgroundWaitMethods as readonly string[]).includes(prop)) {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable(...backgroundWaitMethods, "ReadPersonalTodoReminderStatusNative");
        if (!available()) return reject("仅受支持的真实原生桌面可处理明确本机后台提醒");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativePersonalTodoReminderBackgroundWaitAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativePersonalTodoReminderBackgroundWaitAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生后台提醒能力无法确认");
          return capability;
        }
        if (prop === "ListPersonalTodoReminderBackgroundWaitHistoryNative") {
          if (args.length !== 1 || !matchesNativePattern(args[0], nativeMandateID)) return reject("原提醒授权编号不合法");
          const mandateID = args[0];
          if (await raw.NativePersonalTodoReminderBackgroundWaitAvailable() !== true || !available()) return reject("当前宿主不支持本机后台提醒");
          const result = nativeBackgroundWaitHistory(await raw.ListPersonalTodoReminderBackgroundWaitHistoryNative(mandateID), mandateID);
          if (!available() || !result) return reject("原提醒后台启动目录无法核对");
          return result;
        }
        if (prop === "ReadPersonalTodoReminderBackgroundWaitStatusNative") {
          const q = nativeBackgroundWaitStatusRequest(args);
          if (!q) return reject("原授权、修订及后台等待编号不合法");
          if (await raw.NativePersonalTodoReminderBackgroundWaitAvailable() !== true || !available()) return reject("当前宿主不支持本机后台提醒");
          const result = nativeBackgroundWaitView(await raw.ReadPersonalTodoReminderBackgroundWaitStatusNative(q), q);
          if (!available() || !result) return reject("原后台提醒回执无法核对");
          return result;
        }
        const start = prop === "StartPersonalTodoReminderBackgroundWaitNative";
        const request = nativeBackgroundWaitRequest(args, start);
        if (!request) return reject("原后台提醒窗口或明确独立同意不合法");
        if (await raw.NativePersonalTodoReminderBackgroundWaitAvailable() !== true || !available()) return reject("当前宿主不支持本机后台提醒");
        if (start) {
          const q = request as NativeTodoReminderBackgroundWaitStartRequest;
          const result = nativeBackgroundWaitReceipt(await raw.StartPersonalTodoReminderBackgroundWaitNative(q), q);
          if (!available() || !result) return reject("原后台启动请求回执无法核对");
          return result;
        }
        const result = nativeBackgroundWaitPreview(await raw.PreviewPersonalTodoReminderBackgroundWaitNative(request), request);
        if (!available() || !result) return reject("原后台提醒预览无法核对");
        return result;
      };
    }
    if (prop === "NativeDiscoveryAdoptionHistoryAvailable" || prop === "ListDiscoveryAdoptionHistoryNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeDiscoveryAdoptionHistoryAvailable", "ListDiscoveryAdoptionHistoryNative");
        if (!available()) return reject("仅真实原生桌面可核对明确工作区的已采用实验历史");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeDiscoveryAdoptionHistoryAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeDiscoveryAdoptionHistoryAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生已采用实验历史能力无法确认");
          return capability;
        }
        const request = nativeDiscoveryHistoryRequest(args);
        if (!request) return reject("原工作区不合法");
        if (await raw.NativeDiscoveryAdoptionHistoryAvailable() !== true || !available()) return reject("当前宿主不支持已采用实验历史核对");
        const result = nativeDiscoveryHistoryResult(await raw.ListDiscoveryAdoptionHistoryNative(request), request);
        if (!available() || !result) return reject("原工作区已采用实验历史回执无法核对");
        return result;
      };
    }
    if (prop === "NativeWorkspaceSkillCandidateDisableAvailable" || prop === "DisableWorkspaceSkillCandidateNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateDisableAvailable", "DisableWorkspaceSkillCandidateNative", "ReadWorkspaceSkillCandidateInstallNative");
        if (!available()) return reject("仅真实原生桌面支持明确停用原受审候选");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeWorkspaceSkillCandidateDisableAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeWorkspaceSkillCandidateDisableAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生候选停用能力无法确认");
          return capability;
        }
        const request = nativeSkillCandidateDisableRequest(args);
        if (!request) return reject("原已审候选身份或另行明确停用许可不合法");
        if (await raw.NativeWorkspaceSkillCandidateDisableAvailable() !== true || !available()) return reject("当前宿主不支持明确停用原受审候选");
        const result = nativeSkillCandidateDisableAck(await raw.DisableWorkspaceSkillCandidateNative(request), request);
        if (!available() || !result) return reject("原候选停用回执无法确认");
        return result;
      };
    }
    if (prop === "NativeWorkspaceSkillCandidateSourceReviewAvailable" || prop === "ReviewWorkspaceSkillCandidateSourceNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateSourceReviewAvailable", "ReviewWorkspaceSkillCandidateSourceNative");
        if (!available()) return reject("仅真实原生桌面可核对明确候选的原验收来源");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeWorkspaceSkillCandidateSourceReviewAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeWorkspaceSkillCandidateSourceReviewAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生候选来源核对能力无法确认");
          return capability;
        }
        const request = nativeSkillCandidateSourceReviewRequest(args);
        if (!request) return reject("原候选内容身份或明确原任务验收标准不合法");
        if (await raw.NativeWorkspaceSkillCandidateSourceReviewAvailable() !== true || !available()) return reject("当前宿主不支持原验收来源只读核对");
        const result = nativeSkillCandidateSourceReviewResult(await raw.ReviewWorkspaceSkillCandidateSourceNative(request), request);
        if (!available() || !result) return reject("原候选验收来源回执无法核对");
        return result;
      };
    }
    if (prop === "NativeWorkspaceSkillCandidateEnableAvailable" || prop === "EnableWorkspaceSkillCandidateNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateEnableAvailable", "EnableWorkspaceSkillCandidateNative", "ReadWorkspaceSkillCandidateInstallNative");
        if (!available()) return reject("仅真实原生桌面支持明确启用原受审候选");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeWorkspaceSkillCandidateEnableAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeWorkspaceSkillCandidateEnableAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生候选启用能力无法确认");
          return capability;
        }
        const request = nativeSkillCandidateEnableRequest(args);
        if (!request) return reject("原已审候选身份或另行明确启用许可不合法");
        if (await raw.NativeWorkspaceSkillCandidateEnableAvailable() !== true || !available()) return reject("当前宿主不支持明确启用原受审候选");
        const result = nativeSkillCandidateEnableAck(await raw.EnableWorkspaceSkillCandidateNative(request), request);
        if (!available() || !result) return reject("原候选启用回执无法确认");
        return result;
      };
    }
    if (prop === "NativeWorkspaceSkillCandidateInstallAvailable" || prop === "InstallWorkspaceSkillCandidateDisabledNative" || prop === "ReadWorkspaceSkillCandidateInstallNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateInstallAvailable", "InstallWorkspaceSkillCandidateDisabledNative", "ReadWorkspaceSkillCandidateInstallNative");
        if (!available()) return reject("仅真实原生桌面支持明确停用安装及原目标核对");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeWorkspaceSkillCandidateInstallAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeWorkspaceSkillCandidateInstallAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生候选停用安装能力无法确认");
          return capability;
        }
        const install = prop === "InstallWorkspaceSkillCandidateDisabledNative";
        const request = nativeSkillCandidateInstallRequest(args, install);
        if (!request) return reject("原候选身份、明确停用许可或核对字段不合法");
        // 冻结用户明确选择，绝不自动重装、启用或冷读。
        if (await raw.NativeWorkspaceSkillCandidateInstallAvailable() !== true || !available()) return reject("当前宿主不支持候选停用安装及原目标核对");
        const result = install
          ? nativeSkillCandidateInstallAck(await raw.InstallWorkspaceSkillCandidateDisabledNative(request as NativeWorkspaceSkillCandidateInstallRequest), request as NativeWorkspaceSkillCandidateInstallRequest)
          : nativeSkillCandidateInstallObservation(await raw.ReadWorkspaceSkillCandidateInstallNative(request), request);
        if (!available() || !result) return reject("原候选安装或目标核对回执无法确认");
        return result;
      };
    }
    if (prop === "NativeWorkspaceSkillCandidateReviewAvailable" || prop === "ReviewWorkspaceSkillCandidateNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeWorkspaceSkillCandidateReviewAvailable", "ReviewWorkspaceSkillCandidateNative");
        if (!available()) return reject("仅真实原生桌面可核对本机候选技能");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeWorkspaceSkillCandidateReviewAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeWorkspaceSkillCandidateReviewAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生候选核对能力无法确认");
          return capability;
        }
        const request = nativeSkillCandidateReviewRequest(args);
        if (!request) return reject("原工作区或明确候选名称不合法");
        if (await raw.NativeWorkspaceSkillCandidateReviewAvailable() !== true || !available()) return reject("当前宿主不支持候选技能只读核对");
        const result = nativeSkillCandidateReviewResult(await raw.ReviewWorkspaceSkillCandidateNative(request), request);
        if (!available() || !result) return reject("原候选技能只读回执无法核对");
        return result;
      };
    }
    if (prop === "NativePreparedTaskSkillStartAvailable" || prop === "PreviewPreparedTaskSkillStartNative" || prop === "ConfirmPreparedTaskSkillStartNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("ListSkills", "NativePreparedTaskSkillStartAvailable", "PreviewPreparedTaskSkillStartNative", "ConfirmPreparedTaskSkillStartNative");
        if (!available()) return reject("仅真实原生桌面可审阅明确受审技能首启");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativePreparedTaskSkillStartAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativePreparedTaskSkillStartAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生技能首启能力无法核对");
          return capability;
        }
        const confirm = prop === "ConfirmPreparedTaskSkillStartNative";
        const request = nativePreparedSkillRequest(args, confirm);
        if (!request) return reject("原准备身份、受审技能或明确双重许可无法核对");
        // 能力探测前复制原冻结选择；不自动列表、普通首启、回退或重试。
        if (await raw.NativePreparedTaskSkillStartAvailable() !== true || !available()) return reject("当前宿主不支持原生受审技能首启");
        const result = confirm
          ? nativePreparedSkillAck(await raw.ConfirmPreparedTaskSkillStartNative(request as NativePreparedTaskSkillStartConfirmRequest), request as NativePreparedTaskSkillStartConfirmRequest)
          : nativePreparedSkillPreview(await raw.PreviewPreparedTaskSkillStartNative(request), request);
        if (!available() || !result) return reject("原受审技能首启回执无法核对");
        return result;
      };
    }
    if (prop === "NativeGoalWorkerMemoryStartAvailable" || prop === "PreviewGoalWorkerMemoryStartNative" || prop === "ConfirmGoalWorkerMemoryStartNative") {
      return async (...args:unknown[]) => {
        const reject=(detail:string):never=>{throw new BridgeUnavailableError(prop,detail);};
        const available=()=>nativeBindingsAvailable("NativeGoalWorkerMemoryStartAvailable","PreviewGoalWorkerMemoryStartNative","ConfirmGoalWorkerMemoryStartNative");
        if(!available()) return reject("仅真实原生桌面可审阅明确历史参考首启");
        const raw=RawAPI as unknown as DesktopBindings;
        if(prop==="NativeGoalWorkerMemoryStartAvailable"){
          if(args.length!==0) return reject("可用性探测不接收参数");
          const availableResult=await raw.NativeGoalWorkerMemoryStartAvailable();
          if(!available()||typeof availableResult!=="boolean") return reject("原生历史参考首启能力无法核对");
          return availableResult;
        }
        const confirm=prop==="ConfirmGoalWorkerMemoryStartNative";
        const q=nativeGoalMemoryStartRequest(args,confirm);
        if(!q) return reject("原交接、准备身份或发送许可无法核对");
        if(await raw.NativeGoalWorkerMemoryStartAvailable()!==true||!available()) return reject("当前宿主不支持历史参考首启");
        const value=confirm?nativeGoalMemoryStartResult(await raw.ConfirmGoalWorkerMemoryStartNative(q as NativeGoalWorkerMemoryStartConfirmRequest),q as NativeGoalWorkerMemoryStartConfirmRequest)
          :nativeGoalMemoryStartPreview(await raw.PreviewGoalWorkerMemoryStartNative(q),q);
        if(!available()||!value) return reject("原历史参考首启回执无法核对");
        return value;
      };
    }
    if (prop === "NativeGoalWorkerMemoryReceiptAvailable" || prop === "ReadGoalWorkerMemoryReceiptNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeGoalWorkerMemoryReceiptAvailable", "ReadGoalWorkerMemoryReceiptNative");
        if (!available()) return reject("仅真实原生桌面可核对历史参考回执");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeGoalWorkerMemoryReceiptAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeGoalWorkerMemoryReceiptAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生历史参考回执能力无法核对");
          return capability;
        }
        // 能力探测前冻结精确自有字段，切换原编号或宿主都不会转交给其他请求。
        const request = nativeGoalMemoryReceiptRequest(args);
        if (!request) return reject("原工作区及 Run 创建锚无法核对");
        if (await raw.NativeGoalWorkerMemoryReceiptAvailable() !== true || !available()) return reject("当前宿主不支持原生历史参考回执");
        const result = nativeGoalMemoryReceiptResult(await raw.ReadGoalWorkerMemoryReceiptNative(request), request);
        if (!available() || !result) return reject("历史参考回执无法核对原创建事件");
        return result;
      };
    }
    if (prop === "NativeTaskDeliveryManagedSkillsAvailable" || prop === "CheckTaskDeliveryManagedSkillsNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeTaskDeliveryManagedSkillsAvailable", "CheckTaskDeliveryManagedSkillsNative");
        if (!available()) return reject("仅真实原生桌面可核对明确受管技能集合的本地候选");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeTaskDeliveryManagedSkillsAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeTaskDeliveryManagedSkillsAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生受管技能集合核对能力无法确认");
          return capability;
        }
        const request = nativeDeliveryManagedSkillsRequest(args);
        if (!request) return reject("原任务、本地候选或明确伴随技能集合不合法");
        if (await raw.NativeTaskDeliveryManagedSkillsAvailable() !== true || !available()) return reject("当前宿主不支持本地受管技能集合核对");
        const result = nativeDeliveryManagedSkillsResult(await raw.CheckTaskDeliveryManagedSkillsNative(request), request);
        if (!available() || !result) return reject("原本地候选与受管技能集合回执无法核对");
        return result;
      };
    }
    if (prop === "NativeTaskDeliveryCheckAvailable" || prop === "CheckTaskDeliveryNative") {
      return async (...args: unknown[]) => {
        const reject = (detail: string): never => { throw new BridgeUnavailableError(prop, detail); };
        const available = () => nativeBindingsAvailable("NativeTaskDeliveryCheckAvailable", "CheckTaskDeliveryNative");
        if (!available()) return reject("仅真实原生桌面可核对本地交付候选");
        const raw = RawAPI as unknown as DesktopBindings;
        if (prop === "NativeTaskDeliveryCheckAvailable") {
          if (args.length !== 0) return reject("可用性探测不接收参数");
          const capability = await raw.NativeTaskDeliveryCheckAvailable();
          if (!available() || typeof capability !== "boolean") return reject("原生交付能力无法核对");
          return capability;
        }
        const request = nativeDeliveryRequest(args);
        if (!request) return reject("原 Task、Workflow、Git 候选字段或编号不合法");
        // 先向实际宿主核对平台支持；等待期间若宿主变化绝不降级到 HTTP/demo。
        if (await raw.NativeTaskDeliveryCheckAvailable() !== true || !available()) return reject("当前宿主不支持原生本地交付核对");
        const result = nativeDeliveryResult(await raw.CheckTaskDeliveryNative(request), request);
        if (!available() || !result) return reject("本地候选回执无法核对原任务与证据");
        return result;
      };
    }
    if (nativeSignalReviewMethods.has(prop)) {
      return async (...args: unknown[]) => {
        if (bridgeMode() !== "wails" || !hasRawBindings()) {
          const detail = prop === "ReadAttention" ? "仅原生桌面可读取个人关注清单"
            : nativePersonalMethods.has(prop) ? "仅原生桌面可管理个人资料"
            : nativeAdmissionMethods.has(prop) ? "仅原生桌面可核对助手人工准入"
            : nativeProbeMethods.has(prop) ? "仅原生桌面可核对助手准入探测"
            : nativeAdoptionMethods.has(prop) || nativeOutcomeMethods.has(prop) || nativeSelectionMethods.has(prop) || prop === "ReadDiscoveryReportNative" || prop === "ChooseDiscoveryNative"
              ? "仅原生桌面可核对个人探索报告" : "仅原生桌面可核对个人信号和决定";
          throw new BridgeUnavailableError(prop, detail);
        }
        const raw = RawAPI as unknown as Record<string, unknown>;
        const method = raw[prop];
        if (typeof method !== "function") return failClosed(prop);
        const history = prop === "ListPersonalTodoReminderHistoryNative" || prop === "ListPersonalTodoReminderWaitHistoryNative";
        if (history && !nativeTodoReminderHistoryBindingsAvailable(prop === "ListPersonalTodoReminderWaitHistoryNative")) return failClosed(prop);
        const ack = prop === "ReadPersonalTodoReminderAckStatusNative" || prop === "PreviewPersonalTodoReminderAckNative" || prop === "ConfirmPersonalTodoReminderAckNative";
        if (ack && !nativeBindingsAvailable("ReadPersonalTodoReminderAckStatusNative", "PreviewPersonalTodoReminderAckNative", "ConfirmPersonalTodoReminderAckNative", "ReadPersonalTodoReminderStatusNative")) return failClosed(prop);
        const calendar = calendarMethods.has(prop);
        if (calendar && !nativeCalendarBindingsAvailable()) return failClosed(prop);
        const checked = nativePrivateArgs(prop, args);
        const result = await method.apply(raw, checked);
        return history ? nativeTodoReminderHistoryResult(prop, checked, result)
          : ack ? nativeTodoReminderAckResult(prop, checked, result)
            : calendar ? nativeCalendarResult(prop, checked, result)
            : todoRecordMethods.has(prop) ? nativeTodoResult(prop, checked, result)
              : reminderControlResultMethods.has(prop) ? nativeReminderControlResult(prop, checked, result) : result;
      };
    }
    const bindings = resolveBindings() as unknown as Record<string, unknown>;
    const fn = bindings[prop];
    if (typeof fn === "function") {
      return fn.bind(bindings);
    }
    return () => failClosed(String(prop));
  },
});

export const Bindings = impl;

/** demoBridgeActive 供 UI 显示演示身份条。 */
export function demoBridgeActive(): boolean {
  return bridgeMode() === "demo" || isDemoBridgeActive();
}
