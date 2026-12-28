package api

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/F31/ppts/internal/artifact"
)

type artifactPageLister interface {
	ListPage(ctx context.Context, tenantID string, cursorTime *time.Time, cursorID string, limit int) ([]*artifact.Artifact, bool, error)
}

func encodeArtifactCursor(t time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(t.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func parseArtifactLimit(raw string) int {
	n := 0
	for _, r := range raw {
		if r < '0' || r > '9' {
			n = 0
			break
		}
		n = n*10 + int(r-'0')
		if n > 200 {
			return 200
		}
	}
	if n <= 0 {
		return 100
	}
	return n
}

func decodeArtifactCursor(raw string) (*time.Time, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, "", errors.New("invalid cursor")
	}
	parts := strings.SplitN(string(b), "|", 2)
	if len(parts) != 2 {
		return nil, "", errors.New("invalid cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil || parts[1] == "" {
		return nil, "", errors.New("invalid cursor")
	}
	return &t, parts[1], nil
}
