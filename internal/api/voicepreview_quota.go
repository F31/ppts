package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/F31/ppts/internal/observability"
	"github.com/F31/ppts/internal/usage"
)

// voicePreviewUsage 是音色试听计量所需的配额预占/结算/释放窄接口（由 usage.Store 满足）。
type voicePreviewUsage interface {
	Reserve(ctx context.Context, tenantID, logicalOperationID string, kind usage.Kind, units float64) (*usage.Reservation, error)
	Settle(ctx context.Context, tenantID, logicalOperationID string, kind usage.Kind, actualUnits float64, priceVersion string) error
	Release(ctx context.Context, tenantID, logicalOperationID string, kind usage.Kind) error
}

func estimateVoicePreviewSeconds(text string) float64 {
	sec := math.Ceil(float64(len([]rune(text))) / 4.0)
	if sec < 1 {
		sec = 1
	}
	return sec
}

// beginVoicePreviewCost 在调用真实 TTS 前做用户限流与配额预占。失败时已写好响应并返回 ok=false。
// 返回的 finish 必须在合成结束后调用一次：成功传真实时长并 ok=true，失败传 ok=false 释放预占。
func beginVoicePreviewCost(w http.ResponseWriter, r *http.Request, deps voicePreviewDeps, text string) (finish func(actualMS int64, ok bool), ok bool) {
	noop := func(int64, bool) {}
	principal, perr := PrincipalFromContext(r.Context())
	if !perr {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"code": "unauthenticated", "message": "missing principal"})
		return noop, false
	}
	if deps.limiter != nil && !deps.limiter.allow(r.Context(), principal.TenantID+":"+principal.UserID) {
		observability.VoicePreview("rate_limited")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"code": "rate_limited", "message": "voice preview rate limit exceeded; please retry later"})
		return noop, false
	}
	if deps.usage == nil {
		return noop, true
	}
	opID := "voice-preview:" + principal.TenantID + ":" + uuid.NewString()
	estSec := estimateVoicePreviewSeconds(text)
	if _, err := deps.usage.Reserve(r.Context(), principal.TenantID, opID, usage.KindGenSeconds, estSec); err != nil {
		if errors.Is(err, usage.ErrInsufficientQuota) {
			observability.VoicePreview("quota_exceeded")
			writeJSON(w, http.StatusForbidden, map[string]any{"code": "quota_exceeded", "message": "generation quota exhausted; cannot run billed voice preview"})
			return noop, false
		}
		observability.VoicePreview("quota_error")
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"code": "unavailable", "message": "quota reservation failed; preview not run"})
		return noop, false
	}
	return func(actualMS int64, success bool) {
		// 结算/释放与请求取消解耦：客户端断开时也必须把预占结清或释放，不能泄漏额度。
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if !success {
			_ = deps.usage.Release(ctx, principal.TenantID, opID, usage.KindGenSeconds)
			return
		}
		actualSec := math.Ceil(float64(actualMS) / 1000.0)
		if actualSec < 1 {
			actualSec = 1
		}
		if err := deps.usage.Settle(ctx, principal.TenantID, opID, usage.KindGenSeconds, actualSec, deps.priceVersion); err != nil {
			_ = deps.usage.Release(ctx, principal.TenantID, opID, usage.KindGenSeconds)
		}
	}, true
}
