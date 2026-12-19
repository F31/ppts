package app

// 克隆音色参考音频解析器：把 clone: 前缀的 voice ID 解析成 CosyVoice zero-shot
// 需要的 (参考 WAV, 参考文本)。供 worker 的配音链路复用，与 API 试听共用同一份逻辑。

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/integrations/tts"
)

const voiceCloneMaxRefBytes = 10 << 20

// VoiceCloneRefResolver 从音色资产存储 + 对象存储解析克隆样本。
type VoiceCloneRefResolver struct {
	Store   VoiceCloneStore
	Objects objectstore.ObjectStore
}

// Resolve 实现 narration 的 cloneResolver 签名。
// 非 clone: 前缀返回 (nil, nil)，表示普通音色；clone: 前缀但找不到/读不到则报错。
func (r *VoiceCloneRefResolver) Resolve(ctx context.Context, tenantID, voiceID string) (*tts.VoiceReference, error) {
	if !strings.HasPrefix(voiceID, "clone:") {
		return nil, nil
	}
	if r == nil || r.Store == nil || r.Objects == nil {
		return nil, errors.New("voice clone: resolver not configured")
	}
	clone, err := r.Store.Get(ctx, tenantID, voiceID)
	if err != nil {
		return nil, err
	}
	if clone.Status != VoiceCloneReady {
		return nil, errors.New("voice clone: voice is not ready")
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
	return &tts.VoiceReference{WAV: wav, Text: clone.RefText}, nil
}
