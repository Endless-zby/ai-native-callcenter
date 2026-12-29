// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"sort"
)

const (
	SeverityInfo     = "INFO"
	SeverityWarn     = "WARN"
	SeverityError    = "ERROR"
	SeverityCritical = "CRITICAL"

	ImpactNone       = "NONE"
	ImpactBackoffice = "BACKOFFICE"
	ImpactExperience = "EXPERIENCE"
	ImpactDegraded   = "DEGRADED"
	ImpactOutage     = "OUTAGE"

	DomainCallerOrTrunk = "CALLER_OR_TRUNK"
	DomainMediaPath     = "MEDIA_PATH"
	DomainAIModel       = "AI_MODEL"
	DomainFlowTool      = "FLOW_TOOL"
	DomainQueue         = "QUEUE"
	DomainAgent         = "AGENT"
	DomainPostCall      = "POST_CALL"
	DomainSystem        = "SYSTEM"
	DomainUnknown       = "UNKNOWN"

	VerdictNormal         = "NORMAL"
	VerdictDegraded       = "DEGRADED"
	VerdictNoService      = "NO_SERVICE"
	VerdictBackofficeOnly = "BACKOFFICE_ONLY"
	VerdictDataIncomplete = "DATA_INCOMPLETE"
	VerdictInProgress     = "IN_PROGRESS"
	VerdictUnknown        = "UNKNOWN"

	OutcomeAIHandled      = "AI_HANDLED"
	OutcomeHumanAnswered  = "HUMAN_ANSWERED"
	OutcomeTransferMissed = "TRANSFER_UNANSWERED"
	OutcomeNoAnswer       = "NO_ANSWER"
	OutcomeFailed         = "FAILED"
	OutcomeInProgress     = "IN_PROGRESS"
	OutcomeOther          = "OTHER"

	HangupCaller   = "CALLER"
	HangupUpstream = "UPSTREAM"
	HangupAI       = "AI"
	HangupAgent    = "AGENT"
	HangupQueue    = "QUEUE"
	HangupSystem   = "SYSTEM"
	HangupUnknown  = "UNKNOWN"

	DataQualityFull      = "FULL"
	DataQualityCDROnly   = "CDR_ONLY"
	DataQualityEventOnly = "EVENT_ONLY"
	DataQualityNone      = "NONE"

	SlowestFirstMedia = "FIRST_MEDIA"
	SlowestFirstModel = "FIRST_MODEL"
	SlowestQueueWait  = "QUEUE_WAIT"

	RuleVersion = "18"
)

// Anomaly codes. These are stable API values; do not rename one after it has
// appeared in a stored anomaly or a dashboard link.
const (
	CodeMediaNoInboundBeforeOpening   = "MEDIA_NO_INBOUND_BEFORE_OPENING"
	CodeMediaNeverStarted             = "MEDIA_NEVER_STARTED"
	CodeMediaFirstMediaDelay          = "MEDIA_FIRST_MEDIA_DELAY"
	CodeMediaRTPLoss                  = "MEDIA_RTP_LOSS"
	CodeCallerAudioTooQuiet           = "CALLER_AUDIO_TOO_QUIET"
	CodeCallerNoiseFloorHigh          = "CALLER_NOISE_FLOOR_HIGH"
	CodeModelAudioDropped             = "MODEL_AUDIO_DROPPED"
	CodeAIProviderNoResponse          = "AI_PROVIDER_NO_RESPONSE"
	CodeAIProviderRecoverableError    = "AI_PROVIDER_RECOVERABLE_ERROR"
	CodeAIResponseInterrupted         = "AI_RESPONSE_INTERRUPTED"
	CodeAITurnLatencyHigh             = "AI_TURN_LATENCY_HIGH"
	CodeAIModelTPMLimit               = "AI_MODEL_TPM_LIMIT"
	CodeAIToolFailed                  = "AI_TOOL_FAILED"
	CodeAIToolGuardRefusal            = "AI_TOOL_GUARD_REFUSAL"
	CodeAIUnbackedClaim               = "AI_UNBACKED_CLAIM"
	CodeSIPUpstreamFailure            = "SIP_UPSTREAM_FAILURE"
	CodeSIPUpstreamRelease            = "SIP_UPSTREAM_RELEASE"
	CodeQueueNoOffer                  = "QUEUE_NO_OFFER"
	CodeQueueWaitLong                 = "QUEUE_WAIT_LONG"
	CodeTransferFailed                = "TRANSFER_FAILED"
	CodeRClawSyncFailed               = "RCLAW_SYNC_FAILED"
	CodeCallbackReconcileFailed       = "CALLBACK_RECONCILE_FAILED"
	CodeWorkOrderGenerationFailed     = "WORK_ORDER_GENERATION_FAILED"
	CodeRecordingNotIngested          = "RECORDING_NOT_INGESTED"
	CodeCallMaxDuration               = "CALL_MAX_DURATION"
	CodeServiceRestartCallInterrupted = "SERVICE_RESTART_CALL_INTERRUPTED"
	CodeUnclassifiedWarning           = "UNCLASSIFIED_WARNING"
	CodeUnclassifiedError             = "UNCLASSIFIED_ERROR"
	CodePostCallWarning               = "POST_CALL_WARNING"
	CodePostCallError                 = "POST_CALL_ERROR"
)

// Definition is one row of the anomaly catalog. The importer and the UI both
// use it, so an anomaly code has a single meaning across stored data and the
// explanation shown to an operator.
type Definition struct {
	Code          string
	Title         string
	Category      string
	Stage         string
	Source        string
	Severity      string
	UserImpact    string
	ProblemDomain string
	Confidence    string
	RuleVersion   string
}

var catalog = map[string]Definition{
	CodeMediaNoInboundBeforeOpening: {
		Code: CodeMediaNoInboundBeforeOpening, Title: "ai开场白说完了，用户没听到",
		Category: "MEDIA", Stage: StageMedia, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactDegraded, ProblemDomain: DomainMediaPath, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeMediaNeverStarted: {
		Code: CodeMediaNeverStarted, Title: "AI 30秒听不到话机声音",
		Category: "MEDIA", Stage: StageMedia, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactOutage, ProblemDomain: DomainMediaPath, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeMediaFirstMediaDelay: {
		Code: CodeMediaFirstMediaDelay, Title: "首媒体到达延迟",
		Category: "MEDIA", Stage: StageMedia, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainMediaPath, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeMediaRTPLoss: {
		Code: CodeMediaRTPLoss, Title: "AI 媒体存在丢帧",
		Category: "MEDIA", Stage: StageMedia, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainMediaPath, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeModelAudioDropped: {
		Code: CodeModelAudioDropped, Title: "客户听到缺字、断句",
		Category: "MEDIA", Stage: StageMedia, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactDegraded, ProblemDomain: DomainMediaPath, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeCallerAudioTooQuiet: {
		Code: CodeCallerAudioTooQuiet, Title: "话机声音太小，ai听不到",
		Category: "MEDIA", Stage: StageMedia, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainMediaPath, Confidence: "MEDIUM", RuleVersion: RuleVersion,
	},
	CodeCallerNoiseFloorHigh: {
		Code: CodeCallerNoiseFloorHigh, Title: "客户上行持续存在底噪",
		Category: "MEDIA", Stage: StageMedia, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainMediaPath, Confidence: "MEDIUM", RuleVersion: RuleVersion,
	},
	CodeAIProviderNoResponse: {
		Code: CodeAIProviderNoResponse, Title: "provider 未在 3 秒内响应",
		Category: "AI", Stage: StageAI, Source: "PROVIDER", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainAIModel, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeAIProviderRecoverableError: {
		Code: CodeAIProviderRecoverableError, Title: "provider 返回可恢复错误",
		Category: "AI", Stage: StageAI, Source: "PROVIDER", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainAIModel, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeAIResponseInterrupted: {
		Code: CodeAIResponseInterrupted, Title: "模型响应被中断",
		Category: "AI", Stage: StageAI, Source: "PROVIDER", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainAIModel, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeAITurnLatencyHigh: {
		Code: CodeAITurnLatencyHigh, Title: "模型首音延迟偏高",
		Category: "AI", Stage: StageAI, Source: "PROVIDER", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainAIModel, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeAIModelTPMLimit: {
		Code: CodeAIModelTPMLimit, Title: "模型TPM超过阈值",
		Category: "AI", Stage: StageAI, Source: "PROVIDER", Severity: SeverityError,
		UserImpact: ImpactOutage, ProblemDomain: DomainAIModel, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeAIToolFailed: {
		Code: CodeAIToolFailed, Title: "工具执行失败",
		Category: "TOOL", Stage: StageTool, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainFlowTool, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeAIToolGuardRefusal: {
		Code: CodeAIToolGuardRefusal, Title: "工具调用被流程保护拒绝",
		Category: "TOOL", Stage: StageTool, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactExperience, ProblemDomain: DomainFlowTool, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeAIUnbackedClaim: {
		Code: CodeAIUnbackedClaim, Title: "机器人声称办理但未调用工具(不一定准确，请人工核实)",
		Category: "AI", Stage: StageAI, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactExperience, ProblemDomain: DomainFlowTool, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeSIPUpstreamFailure: {
		Code: CodeSIPUpstreamFailure, Title: "上游 SIP/FS 以异常原因结束",
		Category: "SIP", Stage: StageHangup, Source: "FS", Severity: SeverityError,
		UserImpact: ImpactOutage, ProblemDomain: DomainCallerOrTrunk, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeSIPUpstreamRelease: {
		Code: CodeSIPUpstreamRelease, Title: "上游 SIP/FS 结束原因",
		Category: "SIP", Stage: StageHangup, Source: "FS", Severity: SeverityError,
		UserImpact: ImpactNone, ProblemDomain: DomainCallerOrTrunk, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeQueueNoOffer: {
		Code: CodeQueueNoOffer, Title: "转人工后无人接听，主叫放弃",
		Category: "QUEUE", Stage: StageQueue, Source: "DB", Severity: SeverityError,
		UserImpact: ImpactOutage, ProblemDomain: DomainQueue, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeTransferFailed: {
		Code: CodeTransferFailed, Title: "转人工失败",
		Category: "QUEUE", Stage: StageQueue, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactDegraded, ProblemDomain: DomainQueue, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeQueueWaitLong: {
		Code: CodeQueueWaitLong, Title: "排队等待较长",
		Category: "QUEUE", Stage: StageQueue, Source: "DB", Severity: SeverityWarn,
		UserImpact: ImpactDegraded, ProblemDomain: DomainQueue, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeRClawSyncFailed: {
		Code: CodeRClawSyncFailed, Title: "酒店任务平台同步失败",
		Category: "POST_CALL", Stage: StagePostCall, Source: "RCLAW", Severity: SeverityError,
		UserImpact: ImpactBackoffice, ProblemDomain: DomainPostCall, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeCallbackReconcileFailed: {
		Code: CodeCallbackReconcileFailed, Title: "大模型调用失败",
		Category: "POST_CALL", Stage: StagePostCall, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactBackoffice, ProblemDomain: DomainPostCall, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeWorkOrderGenerationFailed: {
		Code: CodeWorkOrderGenerationFailed, Title: "工单生成失败",
		Category: "POST_CALL", Stage: StagePostCall, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactBackoffice, ProblemDomain: DomainPostCall, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeRecordingNotIngested: {
		Code: CodeRecordingNotIngested, Title: "录音未入库",
		Category: "POST_CALL", Stage: StagePostCall, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactBackoffice, ProblemDomain: DomainPostCall, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeCallMaxDuration: {
		Code: CodeCallMaxDuration, Title: "通话达到最长时长",
		Category: "CALL", Stage: StageHangup, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactExperience, ProblemDomain: DomainSystem, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeServiceRestartCallInterrupted: {
		Code: CodeServiceRestartCallInterrupted, Title: "重启服务导致通话中断",
		Category: "SYSTEM", Stage: StageCall, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactOutage, ProblemDomain: DomainSystem, Confidence: "HIGH", RuleVersion: RuleVersion,
	},
	CodeUnclassifiedWarning: {
		Code: CodeUnclassifiedWarning, Title: "未分类 AICC 警告",
		Category: "SYSTEM", Stage: StageCall, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactBackoffice, ProblemDomain: DomainSystem, Confidence: "LOW", RuleVersion: RuleVersion,
	},
	CodeUnclassifiedError: {
		Code: CodeUnclassifiedError, Title: "未分类 AICC 错误",
		Category: "SYSTEM", Stage: StageCall, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactBackoffice, ProblemDomain: DomainSystem, Confidence: "LOW", RuleVersion: RuleVersion,
	},
	CodePostCallWarning: {
		Code: CodePostCallWarning, Title: "通话后警告",
		Category: "POST_CALL", Stage: StagePostCall, Source: "AICC", Severity: SeverityWarn,
		UserImpact: ImpactBackoffice, ProblemDomain: DomainPostCall, Confidence: "LOW", RuleVersion: RuleVersion,
	},
	CodePostCallError: {
		Code: CodePostCallError, Title: "通话后错误",
		Category: "POST_CALL", Stage: StagePostCall, Source: "AICC", Severity: SeverityError,
		UserImpact: ImpactBackoffice, ProblemDomain: DomainPostCall, Confidence: "LOW", RuleVersion: RuleVersion,
	},
}

// Definitions returns the catalog in a deterministic order for clients that
// want to explain or filter by anomaly code.
func Definitions() []Definition {
	out := make([]Definition, 0, len(catalog))
	for _, def := range catalog {
		out = append(out, def)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

func definition(code string) Definition {
	return catalog[code]
}

func impactRank(impact string) int {
	switch impact {
	case ImpactOutage:
		return 4
	case ImpactDegraded:
		return 3
	case ImpactExperience:
		return 2
	case ImpactBackoffice:
		return 1
	default:
		return 0
	}
}

func severityRank(severity string) int {
	switch severity {
	case SeverityCritical:
		return 4
	case SeverityError:
		return 3
	case SeverityWarn:
		return 2
	case SeverityInfo:
		return 1
	default:
		return 0
	}
}

// SelectPrimary chooses the most consequential anomaly. Ties go to the earlier
// observation, then to code order, so a recomputation is deterministic.
func SelectPrimary(anomalies []Anomaly) (Anomaly, bool) {
	if len(anomalies) == 0 {
		return Anomaly{}, false
	}
	ordered := append([]Anomaly(nil), anomalies...)
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if ra, rb := impactRank(a.UserImpact), impactRank(b.UserImpact); ra != rb {
			return ra > rb
		}
		if sa, sb := severityRank(a.Severity), severityRank(b.Severity); sa != sb {
			return sa > sb
		}
		if !a.OccurredAt.Equal(b.OccurredAt) {
			return a.OccurredAt.Before(b.OccurredAt)
		}
		return a.Code < b.Code
	})
	if ordered[0].UserImpact == ImpactNone {
		return Anomaly{}, false
	}
	return ordered[0], true
}

// VerdictFromPrimary turns the selected anomaly into the one-line call verdict.
func VerdictFromPrimary(primary Anomaly) string {
	switch primary.UserImpact {
	case ImpactOutage:
		return VerdictNoService
	case ImpactDegraded, ImpactExperience:
		return VerdictDegraded
	case ImpactBackoffice:
		return VerdictBackofficeOnly
	default:
		return VerdictNormal
	}
}
