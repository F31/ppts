// Package tts 定义语音合成供应商端口（V4.0 §8.1）与适配实现。
//
// 业务只依赖 TTSProvider 接口；供应商能力显式声明，不统一假定支持
// （如流式、时间戳类型、SSML 子集、地区与模型）。异步供应商在适配器内部
// 实现提交/查询/取消，并持久化远端任务 ID。
package tts

import (
	"context"
	"errors"
	"strings"
	"time"
)

// DefaultSiliconFlowVoice 返回给定模型对应的系统预置音色。
// SiliconFlow 的系统预置音色需带模型前缀（如 FunAudioLLM/CosyVoice2-0.5B:alex）。
func DefaultSiliconFlowVoice(model string) string {
	model = strings.TrimSpace(model)
	if model == "" {
		model = "FunAudioLLM/CosyVoice2-0.5B"
	}
	return model + ":alex"
}

// TTSProvider 语音合成供应商端口（V4.0 §8.1）。
type TTSProvider interface {
	// Capabilities 返回指定音色的能力清单；生成前校验，能力不支持时提示而非静默丢弃参数。
	Capabilities(ctx context.Context, voiceID string) (VoiceCapabilities, error)
	// Synthesize 合成指定分段，返回真实时长与对齐；错误含可重试信息。
	Synthesize(ctx context.Context, req SynthesisRequest) (SynthesisResult, error)
}

// ReferenceCapableProvider 是可选能力：供应商能用调用方提供的参考音频做零样本克隆。
//
// 用可选接口而非给 TTSProvider 加方法，是为了不破坏既有适配器与测试替身——
// 绝大多数供应商（在线预置音色）根本不具备克隆能力，强行实现只会得到一片 false。
// 声音克隆路径用类型断言探测该能力，不支持时明确报错，绝不静默回落到预置音色。
type ReferenceCapableProvider interface {
	SupportsReference() bool
}

// SupportsReferenceOf 探测 provider 是否支持参考音频克隆；nil 或未实现均返回 false。
func SupportsReferenceOf(p TTSProvider) bool {
	rc, ok := p.(ReferenceCapableProvider)
	return ok && rc.SupportsReference()
}

// VoiceCloneRequest 是把参考音频注册为供应商侧自定义音色的请求。
// 注册成功后返回可用于后续合成的 voice ID（如 SiliconFlow 的 speech:... uri）。
type VoiceCloneRequest struct {
	Name        string
	Model       string
	Text        string // 参考音频对应的文字（部分供应商要求必填）
	Audio       []byte
	Filename    string
	ContentType string
}

// VoiceCloneCapableProvider 是可选能力：供应商支持上传参考音频注册远端克隆音色。
// 不支持该能力的供应商仍可做零样本参考音频（ReferenceCapableProvider）或仅预置音色。
type VoiceCloneCapableProvider interface {
	SupportsVoiceClone() bool
	CloneVoice(ctx context.Context, req VoiceCloneRequest) (voiceID string, err error)
}

// SupportsRemoteVoiceCloneOf 探测 provider 是否支持远端克隆音色注册。
func SupportsRemoteVoiceCloneOf(p TTSProvider) bool {
	vc, ok := p.(VoiceCloneCapableProvider)
	return ok && vc.SupportsVoiceClone()
}

// CloneVoiceWith 调供应商的克隆音色注册能力；不支持时明确报错，不静默降级。
func CloneVoiceWith(ctx context.Context, p TTSProvider, req VoiceCloneRequest) (string, error) {
	if !SupportsRemoteVoiceCloneOf(p) {
		return "", errors.New("tts: provider does not support remote voice cloning")
	}
	return p.(VoiceCloneCapableProvider).CloneVoice(ctx, req)
}

// VoiceReference 是零样本克隆的参考音频（用户上传的样本）。

type VoiceReference struct {
	WAV  []byte // PCM16 WAV 字节
	Text string // 参考音频对应的文本（zero-shot 对齐用）
}

// VoiceCapabilities 是音色能力（V4.0 §8.1）。
type VoiceCapabilities struct {
	VoiceID          string
	Languages        []string // BCP47，如 zh-CN
	MaxInputChars    int
	SSMLSubset       []string // 支持的 SSML 标签
	Pronunciation    bool     // 支持读音控制
	SupportsPauses   bool     // 支持结构化停顿（SpeechControl.Pauses 会在音频中留真实静音）
	TimestampType    TimestampType
	Streaming        bool
	Region           string
	ModelID          string
	MaxBatchSegments int // 供应商同请求可合成的分段上限
	// MaxConcurrentSegments 是配音端并发合成的能力声明。
	// 0（默认）＝不支持并发，只能串行——绝不在供应商未声明时假定它能承受并行调用；
	// >0＝供应商明确可承受该数量的并发 Synthesize，配音端据此做有界并发。
	MaxConcurrentSegments int
}

// TimestampType 对齐时间戳类型（V4.0 §8.4 适配器统一到内部时间基准）。
type TimestampType string

const (
	TimestampBoundary TimestampType = "boundary_events" // Azure 字/句边界事件
	TimestampPerChar  TimestampType = "per_character"   // 字符级窗口（ElevenLabs）
)

// SynthesisRequest 单次合成请求（V4.0 §8.1）。
type SynthesisRequest struct {
	LogicalOpID string // 逻辑操作 ID（幂等追踪与账本）
	VoiceID     string
	Text        string // 供应商输入（provider_payload）
	Language    string // BCP47
	// SpeechControl 结构化语音控制（语速百分比/停顿/强调）；供应商不支持的子集须显式拒绝。
	SpeechControl SpeechControl
	// Reference 非空表示零样本克隆：用这段参考音频的声纹合成。仅支持克隆的供应商
	// （CosyVoice zero-shot）会消费它；不支持者必须在能力校验阶段显式拒绝。
	Reference  *VoiceReference
	ExecReq    int // 预留：强制资源集
	SampleRate int // 输出采样率（0=供应商默认）
}

// SpeechControl 结构化语音控制（禁止把任意 SSML 直接交给用户拼接，V4.0 §6.3）。
type SpeechControl struct {
	RatePercent int        `json:"ratePercent"`      // 100=标准
	Pauses      []Pause    `json:"pauses,omitempty"` // 停顿节点（毫秒）
	Emphasis    []Emphasis `json:"emphasis,omitempty"`
}

// Pause 结构化停顿。
type Pause struct {
	AfterChars int `json:"afterChars"`
	DurationMS int `json:"durationMs"`
}

// Emphasis 强调标注。
type Emphasis struct {
	StartChar int `json:"startChar"`
	EndChar   int `json:"endChar"`
}

// Alignment 是对齐映射（V4.0 §7.1 Alignment）。
type Alignment struct {
	Text   string          `json:"text"`
	Tokens []TokenOffset   `json:"tokens"`
	Method AlignmentMethod `json:"method"`
}

// TokenOffset 单字符/词的偏移（内部时间基准：微秒）。
type TokenOffset struct {
	StartUS int64  `json:"startUs"`
	EndUS   int64  `json:"endUs"`
	Char    string `json:"char"`
}

// AlignmentMethod 对齐来源可信度（V4.0 §8.4）。
type AlignmentMethod string

const (
	AlignProvider AlignmentMethod = "provider_timestamps" // 供应商原生时间戳
	AlignForced   AlignmentMethod = "forced_alignment"    // 经验证的强制对齐
	AlignEstimate AlignmentMethod = "estimated"           // 明确标记为估算
	// AlignEstimateVAD 是"静音锚点 + 分段匀速"估算（阶段一）：在真实音频里检测停顿点，
	// 把停顿锚到文本标点上，再在锚点分割的小区间内做匀速字符分布。无新依赖的本地信号处理，
	// 精度介于纯估算与强制对齐之间；VAD 无效（无静音/无标点/无语音）时降级为 AlignEstimate。
	AlignEstimateVAD AlignmentMethod = "estimated_vad"
)

// SynthesisResult 合成结果（V4.0 §8.1）。
type SynthesisResult struct {
	Audio             []byte
	Format            string // audio/wav | audio/mpeg
	RealDurationMS    int64  // 解码后真实时长
	Alignment         *Alignment
	ProviderRequestID string
	BillingUnit       string // 供应商计费单位（字符/token/秒）
	BillingQuantity   int64
	Warnings          []string
}

// HTTPError 是供应商返回非 200 时的错误，保留状态码。
//
// 只把状态码塞进字符串（"http 401: ..."）会让上层只能靠正则猜类别：网关的
// 探活分类要把 401/403/429/5xx 分成"凭据错/限流/上游故障"，猜错的代价是把
// 用户引向错误的修复动作。这里显式带出 Status，上层用 errors.As 取。
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

// RetryableError 供应商可重试错误（超时/429/临时5xx），携带退避提示。
type RetryableError struct {
	Err        error
	RetryAfter time.Duration
}

func (e *RetryableError) Error() string { return e.Err.Error() }

func (e *RetryableError) Unwrap() error { return e.Err }
