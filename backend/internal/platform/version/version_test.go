package version_test

import (
	"testing"

	"keel/internal/platform/version"
)

func TestInfo_ReportsBuildValues(t *testing.T) {
	version.Commit, version.BuiltAt = "7b1ef63", "2026-11-28"
	t.Cleanup(func() { version.Commit, version.BuiltAt = "", "" })
	got := version.Info()
	if got["commit"] != "7b1ef63" || got["built_at"] != "2026-11-28" {
		t.Errorf("Info() = %v", got)
	}
}

func TestInfo_EmptyWithoutBuildArgs(t *testing.T) {
	got := version.Info()
	for _, k := range []string{"commit", "built_at"} {
		if v, ok := got[k]; !ok || v != "" {
			t.Errorf("%s = %q, ok=%v", k, v, ok)
		}
	}
}
