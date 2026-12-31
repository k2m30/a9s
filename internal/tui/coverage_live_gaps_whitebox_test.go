// SPDX-License-Identifier: GPL-3.0-or-later

// coverage_live_gaps_whitebox_test.go — white-box tests for
// saveThemeConfigCmd, which is unexported.
package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

// ---------------------------------------------------------------------------
// saveThemeConfigCmd (screens.go)
// ---------------------------------------------------------------------------

func TestLiveGap_SaveThemeConfigCmd_WritesThemeToConfigYAML(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("A9S_CONFIG_FOLDER", dir)

	cmd := saveThemeConfigCmd(runtime.SaveThemeConfigPayload{Theme: "dracula.yaml"})
	if cmd == nil {
		t.Fatal("saveThemeConfigCmd(...) returned a nil tea.Cmd")
	}
	if msg := cmd(); msg != nil {
		t.Fatalf("saveThemeConfigCmd(...)() on success = %#v, want nil (success is silent)", msg)
	}

	data, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatalf("reading config.yaml after saveThemeConfigCmd: %v", err)
	}
	if !strings.Contains(string(data), "dracula.yaml") {
		t.Errorf("config.yaml after saveThemeConfigCmd(Theme=%q) = %q, want it to contain the theme name", "dracula.yaml", data)
	}
}

func TestLiveGap_SaveThemeConfigCmd_ErrorWhenConfigDirEmpty_EmitsErrorFlash(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", "")
	t.Setenv("A9S_CONFIG_FOLDER", "")

	cmd := saveThemeConfigCmd(runtime.SaveThemeConfigPayload{Theme: "dracula.yaml"})
	if cmd == nil {
		t.Fatal("saveThemeConfigCmd(...) returned a nil tea.Cmd")
	}
	msg := cmd()
	fl, ok := msg.(messages.Flash)
	if !ok {
		t.Fatalf("saveThemeConfigCmd(...)() on error = %T (%#v), want messages.Flash", msg, msg)
	}
	if !fl.IsError {
		t.Error("saveThemeConfigCmd(...)() on error: Flash.IsError = false, want true")
	}
	if fl.Text == "" {
		t.Error("saveThemeConfigCmd(...)() on error: Flash.Text is empty, want an error description")
	}
}
