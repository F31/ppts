package gateway

import (
	"net/http"
	"time"

	"github.com/F31/ppts/internal/integrations/httpguard"
)

func newGuardedGatewayClient(timeout time.Duration) *http.Client {
	return httpguard.NewClient(httpguard.OptionsFromEnv(), timeout)
}
