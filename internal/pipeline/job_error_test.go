package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

type codedTestError struct{ code string }

func (e *codedTestError) Error() string     { return "coded failure" }
func (e *codedTestError) ErrorCode() string { return e.code }

// TestTryMarshalJobErrorUsesErrorCode 锁定：错误链上带 ErrorCode() 时，
// JobError.Code 写原因码（经 fmt.Errorf("%w") 包装仍可识别），否则沿用 internal。
func TestTryMarshalJobErrorUsesErrorCode(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"direct", &codedTestError{code: "not_zip"}, "not_zip"},
		{"wrapped", fmt.Errorf("parse: %w", &codedTestError{code: "too_many_pages"}), "too_many_pages"},
		{"empty code falls back", &codedTestError{code: ""}, "internal"},
		{"plain error", errors.New("boom"), "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var je JobError
			if err := json.Unmarshal(TryMarshalJobError(tc.err), &je); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if je.Code != tc.want {
				t.Fatalf("code = %q, want %q", je.Code, tc.want)
			}
			if je.Message != tc.err.Error() {
				t.Fatalf("message = %q, want %q", je.Message, tc.err.Error())
			}
		})
	}
}
