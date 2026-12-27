/**
 * API barrel — re-exports everything so existing `$lib/api` imports work unchanged.
 */

// Client — auth, base fetch wrappers
export {
  storeToken,
  getToken,
  clearToken,
  getTokenForUrl,
  appendAuthToken,
  isAuthenticated,
  isLocalBypass,
  login,
  logout,
  healthCheck,
  getSystemStats,
  getSystemResources,
  getSystemHealthPanel,
  batchCameras,
  getSetupGuide,
  createClip,
  createClipRange,
  getClip,
  shareClip,
  completeSetup,
  getCameraBatchJob,
  getTLSStatus,
  generateSelfSignedTLS,
  downloadTLSCert,
  getAuthHeader,
  forceRelogin,
  tryGatewaySession,
  TOKEN_REFRESH_EVENT,
  API_BASE,
  apiRequest,
  apiRequestBlob,
  readJson,
  ApiRequestError,
  setupApi,
} from './client';

export type {
  AuthCredentials,
  LoginResponse,
  ApiError,
  HealthCheck,
  HealthResponse,
  SystemStats,
  SetupResponse,
} from './client';

// Cameras — CRUD, ONVIF, PTZ, protocols
export {
  listCameras,
  listCamerasSummary,
  createCamera,
  getCamera,
  updateCamera,
  listCameraGroups,
  createCameraGroup,
  renameCameraGroup,
  deleteCameraGroup,
  setCameraGroupsOrder,
  deleteCamera,
  getPushStatus,
  getCameraRecordingStats,
  getCameraTime,
  syncCameraTime,
  pointCameraAtNVR,
  startCamera,
  stopCamera,
  rediscoverCamera,
  activateCamera,
  getDashboardCameras,
  getSnapshotUrl,
  testConnection,
  getMergeConfig,
  updateMergeConfig,
  deleteCameraMergeConfig,
  ptzMove,
  ptzStop,
  discoverONVIFDevices,
  probeONVIFDevice,
  listProtocols,
  getCameraProtocols,
  normalizeProtocol,
  buildProtocolsMap,
  getProtocolCapabilities,
  checkVendor,
  DEFAULT_PROTOCOLS,
  // Imaging
  getImagingSettings,
  setImagingSettings,
  getImagingOptions,
  // PTZ Presets
  getPTZPresets,
  createPTZPreset,
  goToPTZPreset,
  deletePTZPreset,
  // Snapshot URI
  getSnapshotUri,
  // Device Capabilities
  getDeviceCapabilities,
  // Device Management
  rebootDevice,
  getNetworkInterfaces,
  setNetworkInterfaces,
  getDeviceUsers,
  createDeviceUsers,
  deleteDeviceUsers,
  // Timelapse
  getTimelapseConfig,
  updateTimelapseConfig,
  getRelayCapabilities,
  // Xiaomi PTZ
  xiaomiPtzMove,
  xiaomiPtzStop,
  // Two-way audio
  startTwoWayAudio,
  stopTwoWayAudio,
  getAudioUpstreamWS,
  // Xiaomi device info
  getXiaomiDeviceInfo,
  // ONVIF media profiles (main-profile picker)
  getCameraProfiles,
  cloneChannel,
  // Manual unused-camera cleanup
  getUnusedCameraCleanupCandidates,
  cleanupUnusedCameras,
} from './cameras';
export type {
  CameraTranscodingConfig,
  Camera,
  CreateCameraRequest,
  CameraPixgateConfig,
  UpdateCameraRequest,
  DeviceProfileOption,
  DiscoveredDevice,
  DiscoveryError,
  DiscoveryResult,
  DeviceInfo,
  DeviceProfile,
  ONVIFDeviceDetail,
  PTZMoveRequest,
  ProtocolCapabilities,
  ProtocolInfo,
  CameraProtocolDetail,
  CameraProtocolsResponse,
  MergeConfig,
  TestConnectionRequest,
  TestConnectionResult,
  VendorCheckResult,
  PushTargetConfig,
  VideoPresetOverrides,
  PushTargetStatus,
  PushStatusResponse,
  // Imaging
  ImagingSettings,
  ImagingOptionRange,
  ImagingOptions,
  // PTZ Presets
  PTZPreset,
  // Snapshot URI
  SnapshotUriResponse,
  // Device Capabilities
  DeviceCapabilitiesInfo,
  // Device Management
  NetworkIPv4,
  NetworkIPv6,
  NetworkNTP,
  NetworkInterface as ONVIFNetworkInterface,
  ONVIFDeviceUser,
  // Timelapse
  TimelapseConfig,
  ScheduleConfig,
  TimeRange,
  CameraRecordingStats,
  CameraTimeStatus,
  RelayCapabilities,
  AdaptiveRecordingConfig,
  CameraAudioTriggerConfig,
  // Xiaomi PTZ
  XiaomiPtzMoveRequest,
  XiaomiDeviceInfo,
  UnusedCameraCandidate,
  UnusedCameraCleanupPreview,
  UnusedCameraCleanupResult,
} from './cameras';
// Recordings — list, download, frames, stats, archives
export {
  listRecordings,
  getRecording,
  deleteRecording,
  batchDeleteRecordings,
  getRecordingDownloadUrl,
  getRecordingVideoUrl,
  getMergedRecordingUrl,
  getCameraPlaybackPlaylistURL,
  probeMergedRecordingCodec,
  clearMergedCodecCache,
  downloadRecording,
  listFrames,
  loadFrameBlob,
  getStats,
  getStatsTrends,
  getStatsCameras,
  listArchives,
  listArchiveRecordings,
  deleteArchiveGroup,
  deleteArchiveRecording,
  setArchiveRetention,
  getArchiveCleanupStatus,
  getTimelapseFrames,
  fetchRecordingFrameBatch,
  loadTimelapseFrameBlob,
  triggerTimelapseMerge,
  batchMergeTimelapse,
  subscribeTimelapseMergeProgress,
  cancelMerge,
  retryRecordingMerge,
  fetchTimelapsePreview,
  recordTimelineSeek,
  getRecordingDailySummary,
  getRecordingsTimeline,
  repairRecording,
} from './recordings';

export type {
  Recording,
  FrameInfo,
  FramesResponse,
  RecordingListResponse,
  RecordingDaySummaryResponse,
  RecordingDaySummary,
  StorageStats,
  DailyStats,
  CameraStorageStats,
  ArchiveGroup,
  ArchiveListResponse,
  ArchiveCleanupTask,
  ArchiveCleanupStatus,
  TimelapseFrame,
  TimelapsePreviewFrame,
  RecordingTimelineSegment,
  RecordingTimelineResponse,
  RecordingRepairResult,
} from './recordings';

// Timelapse merges — periodic-merge outputs (8h / 12h / 24h / natural-day / 7d / 30d)
export {
  listTimelapseMerges,
  getTimelapseMerge,
  getTimelapseMergeDownloadUrl,
  fetchTimelapseMergeFrameBatch,
  probeTimelapseMergeCodec,
  deleteTimelapseMerge,
} from './timelapse-merges';

export type { TimelapseMerge, TimelapseMergeListResponse, ListTimelapseMergesParams } from './timelapse-merges';

// Settings — cleanup, webdav, merge, features
export {
  getSettings,
  updateSettings,
  getDoorbellStatus,
  getNotificationsStatus,
  sendTestNotification,
  getStorageCandidates,
  addStorageCandidate,
  removeStorageCandidate,
  startStorageMigrate,
  getStorageMigrateStatus,
  getCameraStorageRoot,
  setCameraStorageRoot,
  getMergeSettings,
  updateMergeSettings,
  getMergeStatus,
  getMergePending,
  getFeatures,
  updateFeatures,
  getStreamingSettings,
  updateStreamingSettings,
  HLS_MAX_STREAMS_FALLBACK,
  getRtspOutputSettings,
  updateRtspOutputSettings,
  generateAPIKey,
  revokeAPIKey,
  cleanupAPIKeys,
  getVisionStatus,
  updateVisionSettings,
} from './settings';

// Shared UI documents — surveillance-wall layout (#1207)
export { getSurveillanceLayout, saveSurveillanceLayout } from './ui-state';
export { getPatrol, savePatrol, patrolAction } from './camera-patrol';
export type { PatrolConfig, PatrolStatus, PatrolInfo, PatrolStep, PatrolAction } from './camera-patrol';
export type { SurveillanceLayoutResponse } from './ui-state';

export type {
  CleanupConfig,
  WebDAVConfig,
  SettingsConfig,
  MiBeeVisionConfig,
  GB28181Config,
  DoorbellSettingsConfig,
  DoorbellUserSettings,
  DoorbellOutboundSettings,
  DoorbellStatus,
  DlnaSettingsConfig,
  MergeStatus,
  MergePending,
  FeatureFlags,
  StreamingConfig,
  WebRTCConfig,
  FLVStreamingConfig,
  RTMPConfig,
  SRTStreamConfig,
  SRTConfig,
  RtspOutputSettings,
  RtspOutputUpdate,
  VisionStatus,
  VisionInstanceConfig,
  VisionSettingsConfig,
  VisionInstanceStatus,
  NotificationsSettingsConfig,
  NotificationSinkSettings,
  NotificationsStatus,
  NotificationSinkStats,
} from './settings';

// Xiaomi — cloud auth, devices, sync
export { xiaomiAuth, xiaomiDevices, xiaomiCaptcha, xiaomiVerify, xiaomiSync, xiaomiQRStart, xiaomiQRPoll, xiaomiQRImageUrl } from './xiaomi';

export type { XiaomiDevice, XiaomiDevicesResponse, XiaomiAuthResponse, XiaomiQRStartResponse, XiaomiQRPollResponse } from './xiaomi';

// Health — camera health status and events
export { getHealthStatus, getHealthEvents, getCameraHealth, getHealthCameras, getStability } from './health';
export type {
  HealthStatus,
  HealthEventType,
  HealthEvent,
  CameraHealth,
  HealthStatusResponse,
  HealthEventsResponse,
  HealthEventsParams,
  CameraHealthDetail,
  HealthCamerasResponse,
  CameraStability,
  StabilityResponse,
} from './health';

// Flow — video pipeline flow-path observability (#469)
export { getFlowStreams } from './flow';
export type { FlowStream, FlowConsumer, FlowStreamsResponse } from './flow';

// Transcoding — hardware check, FFmpeg, task management
export {
  getTranscodingCheck,
  getFFmpegStatus,
  downloadFFmpeg,
  retryDownload,
  getTranscodingStatus,
  getTranscodingTasks,
  enqueueTranscodeTask,
  cancelTranscodeTask,
  retryTranscodeTask,
  startBackfill,
  getUntranscodedRecordingCount,
  getTranscodingSettings,
  updateTranscodingSettings,
} from './transcoding';

export type {
  HardwareCapabilities,
  SelfCheckResult,
  DownloadStatus,
  TranscodeTask,
  ManagerStatus,
  TranscodingSettings,
} from './transcoding';

// AI Detection — localStorage-backed settings + zone management
export {
  getAiSettings,
  saveAiSettings,
  detectAiBackend,
  getPerCameraAiSettings,
  savePerCameraAiSettings,
  getAIZones,
  createAIZone,
  deleteAIZone,
  getAiStatus,
  getAiRuntime,
  downloadAiRuntime,
  updateAiConfig,
  listAiModels,
} from './ai';

export type {
  AiDetectionSettings,
  AiStatus,
  AiConfigUpdate,
  AiModelInfo,
  Zone,
  ZoneList,
  CreateZoneRequest,
  PerCameraAiState,
} from './ai';

// Update / version check (sensing layer only — never executes an upgrade)
export {
  getVersion,
  getUpdateStatus,
  refreshUpdateStatus,
  applyUpdate,
  getApplyStatus,
  getUpdateHistory,
} from './update';
export type { UpdateApplyStatus, UpdateHistoryEntry } from './update';
export type { UpdateStatus } from './update';

export {
  queryGB28181Records,
  startGB28181Playback,
  startGB28181Download,
  gb28181PlaybackStatus,
  stopGB28181Playback,
  controlGB28181Playback,
  sendGB28181DeviceControl,
  sendGB28181LensControl,
  sendGB28181AuxSwitch,
  getGB28181CascadeStatus,
  getGB28181Alarms,
  getGB28181Positions,
} from './gb28181';
export type {
  GB28181DeviceRecord,
  GB28181RecordListResponse,
  GB28181PlaybackStatus,
  GB28181CascadeStatus,
  GB28181Alarm,
  GB28181Position,
} from './gb28181';

// Offload — remote object-storage archive (issue #874)
export * from './offload';

// Multi-user account management (#1323)
export { getMe, listUsers, createUser, updateUser, deleteUser } from './users';
export type { ManagedUser, MeResponse, UserRole } from './users';

// Credential-probe weak-password findings (#63)
export { getCredProbeStatus } from './credprobe';
export type { WeakCredential } from './credprobe';

// Zero-touch camera onboarding (#1120, #63)
export {
  getOnboardingStatus,
  getOnboardingJob,
  startOnboardingScan,
  startOnboardingAdopt,
} from './onboarding';
export type {
  OnboardingStatus,
  OnboardingJob,
  OnboardingCandidate,
  OnboardingAdoptRequest,
  OnboardingAdoptResult,
} from './onboarding';

// Consistency backup/restore (#1325) + scheduled backups (#63)
export { downloadBackup, getBackupSchedule, restoreBackup } from './backup';
export type { BackupRestoreResult, BackupScheduleStatus } from './backup';

// Audit log read surface (#1324)
export { listAudit, auditCsvUrl } from './audit';
export type { AuditEntry, AuditQuery } from './audit';

// P2P external access + license
export {
  getP2pSettings,
  updateP2pSettings,
  getP2pStatus,
  getLicense,
  installLicense,
  getP2pAssociation,
  confirmP2pAssociation,
  cancelP2pAssociation,
  getP2pBinding,
  getP2pBindingStatus,
  refreshP2pBindingQr,
  unbindP2pBinding,
  getP2pBindings,
  getP2pMetrics,
} from './p2p';

export type {
  P2pSettings,
  P2pSettingsUpdate,
  P2pStatus,
  P2pRejection,
  P2pGateStatus,
  LicenseStatus,
  LicenseInstall,
  LicenseDocumentInfo,
  P2pAssociationEntry,
  P2pAssociationState,
  P2pBindingEntry,
  P2pBindingState,
  P2pBindingUnbindResult,
  P2pBindingMirror,
  P2pHeartbeatSample,
  P2pAccountMetrics,
  P2pMetricsResponse,
} from './p2p';

export * from './diagnostics'
