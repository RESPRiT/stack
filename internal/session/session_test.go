package session

import (
	"path/filepath"
	"testing"
)

func TestAgentSessionSelection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TEST_SESSION_ID", "testing")
	for _, tc := range []struct {
		flag, claude, codex, want string
	}{
		{"", "", "", "testing"},
		{"", "cc", "", "cc"},
		{"", "", "thr_001-abc", "thr_001-abc"},
		{"", "same", "same", "same"},
		{"explicit", "cc", "cx", "explicit"},
		{"", "cc", "cx", ""},
		{"", "", "../escape", ""},
	} {
		t.Setenv("CLAUDE_CODE_SESSION_ID", tc.claude)
		t.Setenv("CODEX_THREAD_ID", tc.codex)
		id, dir, err := ResolveOrCreate(tc.flag)
		if tc.want == "" {
			if err == nil || id != "" || dir != "" {
				t.Errorf("%+v: expected error without fallback, got %q %q %v", tc, id, dir, err)
			}
		} else if err != nil || id != tc.want || filepath.Base(dir) != tc.want {
			t.Errorf("%+v: got %q %q %v", tc, id, dir, err)
		}
	}
}
