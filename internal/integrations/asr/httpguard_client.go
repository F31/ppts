package asr

import (
	"net/http"
	"time"

	"github.com/F31/ppts/internal/integrations/httpguard"
)

func newGuardedASRClient(timeout time.Duration) *http.Client {
	tr := httpguard.NewTransport(httpguard.OptionsFromEnv())
	tr.DisableKeepAlives = true
	return &http.Client{Timeout: timeout, Transport: tr}
}
