package main

import (
	"bytes"
	"runtime/debug"
	"testing"
)

// yass: cli@VenomCli::INPUT[3]#c20ae668	MUST	accept a link-time version string in the main.version package variable, set by -ldflags -X main.version, that may be empty
// yass: cli@VenomCli::INPUT[4]#fee2caf0	MUST	accept Go module build information whose main module version may be empty
// yass: cli@VenomCli::INVARIANT[1]#1fe49833	MUST-NOT	resolve the version to an empty string
func TestResolveVersion(t *testing.T) {
	withMain := func(v string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "github.com/shakefu/venom", Version: v}}
	}

	tests := []struct {
		name    string
		stamped string
		info    *debug.BuildInfo
		ok      bool
		want    string
	}{
		{"stamped_wins_over_build_info", "v1.2.3", withMain("v9.9.9"), true, "v1.2.3"},
		{"stamped_without_build_info", "v1.2.3", nil, false, "v1.2.3"},
		{"stamped_unprefixed", "0.12.0", withMain("v9.9.9"), true, "0.12.0"},
		{"module_version", "", withMain("v0.12.0"), true, "v0.12.0"},
		{"pseudo_version", "", withMain("v0.0.0-20261216000000-abcdef123456"), true, "v0.0.0-20261216000000-abcdef123456"},
		{"devel_falls_back", "", withMain("(devel)"), true, "dev"},
		{"empty_module_version_falls_back", "", withMain(""), true, "dev"},
		{"no_build_info_falls_back", "", nil, false, "dev"},
		{"build_info_ignored_when_not_ok", "", withMain("v9.9.9"), false, "dev"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveVersion(tt.stamped, tt.info, tt.ok)
			if got != tt.want {
				t.Errorf("resolveVersion(%q, ...) = %q, want %q", tt.stamped, got, tt.want)
			}
			if got == "" {
				t.Error("resolved version is empty")
			}
		})
	}
}

// yass: cli@VenomCli::RETURN[2]#e915f735	MUST	set the root command's Version to the version resolved by CliVersionResolution
func TestNewRootCmdSetsVersion(t *testing.T) {
	if got := newRootCmd("v1.2.3").Version; got != "v1.2.3" {
		t.Errorf("root.Version = %q, want %q", got, "v1.2.3")
	}
}

// setStampedVersion stands in for -ldflags "-X main.version=<v>" and restores
// the package variable when the test ends.
func setStampedVersion(t *testing.T, v string) {
	t.Helper()
	old := version
	version = v
	t.Cleanup(func() { version = old })
}

// yass: cli@VenomCli::SIDE-EFFECT[1]#8b26c08a	MUST	write "venom version " followed by the resolved version and a newline to standard output
// yass: cli@VenomCli::SIDE-EFFECT[2]#cb3c17e0	MUST-NOT	write to standard error
// yass: cli@VenomCli::RETURN[1]#a9dfaf0e	MUST	return normally when the root command succeeds
func TestRunVersionFlag(t *testing.T) {
	info, ok := debug.ReadBuildInfo()

	tests := []struct {
		name    string
		stamped string
		want    string
	}{
		{"stamped", "v1.2.3", "v1.2.3"},
		{"stamped_unprefixed", "0.12.0", "0.12.0"},
		{"unstamped", "", resolveVersion("", info, ok)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setStampedVersion(t, tt.stamped)

			var stdout, stderr bytes.Buffer
			if code := run([]string{"--version"}, &stdout, &stderr); code != 0 {
				t.Errorf("exit code = %d, want 0; stderr: %s", code, stderr.String())
			}
			if want := "venom version " + tt.want + "\n"; stdout.String() != want {
				t.Errorf("stdout = %q, want %q", stdout.String(), want)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}
