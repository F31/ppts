// api/index.ts —— 前端 API 的统一出口（P2-C2）。
//
// src/api.ts 已近 1900 行，新同事定位一个接口要在里面翻很久；本轮按域拆到同级文件，
// 但**只动了文件边界**：对外暴露的符号一个没少、一个没改名，这里全部原样转出，
// 因此 `import { listProjects } from './api'` 这类既有写法不受影响（目录解析自动命中本文件）。
// 新增接口请直接落到对应域文件并在下方补一行转出。

export type { ClientIdentity } from './identity';
export { getAuthSession, getAuthConfig, registerEmail, loginEmail, logoutSession, verifyEmail, forgotPassword, resetPassword, changePassword } from './auth';
export type { AuthSessionInfo } from './auth';
export type { EmailAuthResult, AuthConfig } from './auth';
export { getEditorBootstrap, getWebPlayback, type EditorBootstrapPayload } from './editorBootstrap';
export { listProjects, listArchivedProjects, restoreProject, listProjectsPage, getProject, createProject, archiveProject, getProjectSlides, getSourceRevisions, deleteSourceRevision, updatePptDisplayName, downloadSourceRevision, getSlideNotes, setSlideNotes, getSlideRenderURLs, getProjectParseStatus } from './projects';
export type { ArchivedProject, ProjectPage, SourceRevisionSummary, SlideRenderURL, ProjectParseStatus } from './projects';
export { setSlideScriptSource, getSlideScriptSources, getScript, listProjectScripts, updateScript, rewriteScriptText, regenerateScriptDraft, getScriptCompare, getFocusTargets, getFocusSuggestions } from './scripts';
export type { SlideScriptSource, UpdateScriptResult, RewriteAction, ScriptCompareData, FocusTargets } from './scripts';
export { createGeneration, estimateNarration, getNarrationDraftCount, getProjectArtifacts, getLibraryArtifacts, getArtifactManifest, deleteArtifact, getRevisionVoiceStatus, getNarrationStale, getNarration, getRevisionNarration } from './narration';
export type { NarrationEstimate, ProjectArtifact, LibraryArtifact, NarrationSlideStale, RevisionVoiceStatus, SynthesisStats, NarrationStatus } from './narration';
export { createUpload, uploadToURL, completeUpload, abortUpload } from './upload';
export type { UploadSession, CompletedUpload } from './upload';
export { listAuditEvents, listAuditArchives, sha256Hex } from './audit';
export { listGateways, listGatewaysDetailed, listGatewayCatalog, createGateway, updateGateway, deleteGateway, setDefaultGateway, testGateway } from './gateway';
export type { ModelGateway, GatewayProtocol, GatewayKind, GatewayOptions, GatewayTestResult, GatewayScope, EffectiveGatewayDefault, GatewayDeleteResult } from './gateway';
export { getImportReport } from './report';
export type { ImportReport, ImportReportPage, ImportReportRevision, ImportReportResponse, ImportFinding, ImportFeatures } from './report';
export { getVoiceSettings, saveVoiceSettings, listVoiceModels, previewVoice } from './voice';
export type { ProjectVoiceSettings, VoiceModel, VoicePreviewResult } from './voice';
export { listVoiceClones, createVoiceClone, renameVoiceClone, deleteVoiceClone, previewVoiceClone, transcribeVoiceSample } from './voiceClone';
export type { VoiceClone, VoiceCloneList, VoiceCloneCapability, VoiceCloneGateway, VoiceCloneStatus, CreateVoiceCloneInput, VoiceClonePreviewResult } from './voiceClone';
export { listJobs, listJobsPage, getJob, getJobDetail, getJobsSummary, getJobsPage, cancelJob, retryFailedJob, watchJobEvents } from './jobs';
export type { JobPage, JobStepState, JobStep, JobScope, JobExtras, JobDetail, JobListSort, JobListRow, JobsPageResult, JobEventMessage } from './jobs';
export { listMembers, updateMemberProfile, getMyProfile, saveMyProfile, listTags, createTag, renameTag, deleteTag, listFolders, createFolder, renameFolder, deleteFolder, listProjectOrganization, attachTag, detachTag, moveProject, setMemberRole, removeMember, getQuota, getUsage, getStorageUsage, getPolicy } from './tenant';
export type { MyProfile } from './tenant';
export { createExport, createDownload, createArtifactExport, getAnimationExportOptions, animationSpecsOf } from './export';
export type { AnimationExportOptions, AnimationExportPage, AnimationExportSpec, ExportJobResult } from './export';
export { getAnimationAnchors, getStaleAnimationAnchors, getAnimationSpec, getDefaultAnimationSpec, saveAnimationSpec, previewAnimation, getAnimationPreviewCapability, startAnimationPrefill, getAnimationPrefillResult, applyAnimationToAll, applyAnimationBatch, restoreAnimationBatch, AnimationConflictError } from './animation';
export type { AnimationScope, AnimationPreview, AnimationPreviewCapability, AnimationPrefillResponse, AnimationPrefillStatus, AnimationApplyAllScope, AnimationApplyAllSlide, AnimationApplyAllResponse, AnimationBatchSnapshot, AnimationBatchResponse, AnimationBatchRestoreResponse } from './animation';
export { listDictionaries, createDictionary, updateDictionary, deleteDictionary } from './pronunciation';
export { listContextRules, createContextRule, updateContextRule, deleteContextRule } from './contextrules';
export { listPublicWorks, getShowcaseWork, getShowcaseManifest, reviewWork, deleteWork, recallWork, listMyPublications, listReviewQueue } from './public';
export type { PublicationKind, PublicationStatus, PublicWork, PublicWorkPage } from './public';
export { getSharedMeta, getSharedManifest, shareUrl } from './share';
export { listArtifactShareLinks, createArtifactShareLink, revokeArtifactShareLink, getArtifactShareStats } from './artifactShare';
export { listAdminTenants, suspendTenant, resumeTenant } from './admin';
export type { AdminTenantQuota, AdminTenant, AdminTenantsPage } from './admin';
export { getMessageChannels, saveEmailChannel, testEmailChannel, saveSmsChannel } from './messages';
export type { MessageEmailConfig, MessageSMSConfig, MessageChannels, EmailChannelInput, SMSChannelInput } from './messages';

// ConnectError 由 core.ts 定义（P2-C1 把错误处理从业务 API 层降到 HTTP 核心层），
// 仍从这里转出以保持既有 import 路径不变；新代码建议直接从 ./core 引入。
export { ConnectError } from '../core';
export { createTenantInvite, listTenantInvites, revokeTenantInvite, getPublicInvitation, registerByInvitation } from './invite';
export type { TenantInvitation, CreateInvitationResult, PublicInvitation, InvitationAuthResult } from './invite';
export { listProjectCollaborators, addProjectCollaborator, updateProjectCollaboratorRole, removeProjectCollaborator, listProjectShareLinks, createProjectShareLink, revokeProjectShareLink, collaboratorRoles } from './collaboration';
export type { ProjectCollaborator, ProjectShareLink } from './collaboration';
