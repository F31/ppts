package storefactory

import (
	"strings"
	"testing"
)

func TestResolveLocalSecretGeneratesPersistentStrongSecretAndRejectsWeak(t *testing.T) {
	root := t.TempDir()
	s1, err := resolveLocalSecret(root, "")
	if err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	if len(s1) < 32 {
		t.Fatalf("generated secret too short: %d", len(s1))
	}
	s2, err := resolveLocalSecret(root, "")
	if err != nil || s2 != s1 {
		t.Fatalf("persisted secret not reused: s2=%q err=%v", s2, err)
	}
	for _, weak := range []string{"CHANGE_ME", "short"} {
		if _, err := resolveLocalSecret(root, weak); err == nil {
			t.Fatalf("weak secret %q accepted", weak)
		}
	}
	if _, err := resolveLocalSecret(root, strings.Repeat("x", 20)); err != nil {
		t.Fatalf("strong explicit secret rejected: %v", err)
	}
}
