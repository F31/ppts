package api

import (
	"errors"
	"net/http"
	"net/url"
	"sort"

	"github.com/F31/ppts/internal/gateway"
)

type effectiveDefaultInfo struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

func findEnabledDefault(rows []*gateway.Gateway) *gateway.Gateway {
	for _, g := range rows {
		if g != nil && g.Enabled && g.IsDefault {
			return g
		}
	}
	return nil
}

func effectiveDefaultFor(own, shared []*gateway.Gateway, ownSource string) *effectiveDefaultInfo {
	if g := findEnabledDefault(own); g != nil {
		return &effectiveDefaultInfo{Name: g.Name, Source: ownSource}
	}
	if ownSource != gatewaySourcePlatform {
		if g := findEnabledDefault(shared); g != nil {
			return &effectiveDefaultInfo{Name: g.Name, Source: gatewaySourcePlatform}
		}
	}
	return nil
}

func pickGatewayReplacement(rows []*gateway.Gateway, excludeName, explicit string) (string, error) {
	if explicit != "" {
		for _, g := range rows {
			if g != nil && g.Name == explicit && g.Enabled && g.Name != excludeName {
				return g.Name, nil
			}
		}
		return "", errors.New("replacement gateway does not exist or is disabled")
	}
	candidates := make([]string, 0, len(rows))
	for _, g := range rows {
		if g != nil && g.Name != excludeName && g.Enabled {
			candidates = append(candidates, g.Name)
		}
	}
	if len(candidates) == 0 {
		return "", nil
	}
	sort.Strings(candidates)
	return candidates[0], nil
}

func setGatewayDeleteHeaders(w http.ResponseWriter, replacement string, fallbackToPlatform bool) {
	if replacement != "" {
		w.Header().Set("X-PPTS-Replacement-Default", url.QueryEscape(replacement))
	}
	if fallbackToPlatform {
		w.Header().Set("X-PPTS-Fallback-To-Platform", "true")
	}
}

func writeDefaultGatewayError(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"code": "default_gateway_disabled", "message": message})
}
