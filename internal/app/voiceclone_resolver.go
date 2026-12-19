package app

// 克隆音色合成目标解析器：把 clone: 前缀的 voice ID 解析成合成所需的目标：
//   - 远端已注册的克隆音色 ID（custom_http 克隆上传返回，如 speech:...）：直接作为 SynthesisRequest.VoiceID；
//   - 本地零样本参考音频（CosyVoice zero-shot）：注入 SynthesisRequest.Reference。
// 供 worker 的配音链路与 API 试听共用同一份逻辑。

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/integrations/tts"
)

const voiceCloneMaxRefBytes = 10 << 20

// VoiceCloneTarget 是克隆音色在合成时的目标：二者互斥。
type VoiceCloneTarget struct {
	// RemoteVoiceID 非空：供应商侧已注册音色 ID，合成时替换请求 VoiceID。
	RemoteVoiceID string
	// Reference 非空：本地 CosyVoice 零样本参考音频。
	Reference *tts.VoiceReference
	// GatewayName 是音色绑定的 TTS 网关名（历史数据为空）；供需要校验绑定网关的调用方使用。
	GatewayName string
}

// VoiceCloneRefResolver 从音色资产存储 + 对象存储解析克隆样本。
type VoiceCloneRefResolver struct {
	Store   VoiceCloneStore
	Objects objectstore.ObjectStore
}

// Resolve 实现 narration / 试听的 cloneResolver 签名。
// 非 clone: 前缀返回 (nil, nil)，表示普通音色；clone: 前缀但找不到/读不到则报错。
func (r *VoiceCloneRefResolver) Resolve(ctx context.Context, tenantID, voiceID string) (*VoiceCloneTarget, error) {
	if !strings.HasPrefix(voiceID, "clone:") {
		return nil, nil
	}
	if r == nil || r.Store == nil {
		return nil, errors.New("voice clone: resolver not configured")
	}
	clone, err := r.Store.Get(ctx, tenantID, voiceID)
	if err != nil {
		return nil, err
	}
	if clone.Status != VoiceCloneReady {
		return nil, errors.New("voice clone: voice is not ready")
	}
	// 远端克隆音色：创建时已上传参考音频并保存 speech:... uri，合成不再需要样本字节。
	if remote := strings.TrimSpace(clone.RemoteVoiceID); remote != "" {
		return &VoiceCloneTarget{RemoteVoiceID: remote, GatewayName: clone.GatewayName}, nil
	}
	if r.Objects == nil {
		return nil, errors.New("voice clone: object store not configured")
	}
	key, err := objectstore.Parse(clone.SampleKey)
	if err != nil {
		return nil, err
	}
	rc, _, err := r.Objects.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	wav, err := io.ReadAll(io.LimitReader(rc, voiceCloneMaxRefBytes))
	if err != nil {
		return nil, err
	}
	if len(wav) == 0 {
		return nil, errors.New("voice clone: empty sample audio")
	}
	return &VoiceCloneTarget{Reference: &tts.VoiceReference{WAV: wav, Text: clone.RefText}, GatewayName: clone.GatewayName}, nil
}
