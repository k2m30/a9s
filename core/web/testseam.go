// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package web

import (
	"testing"

	"github.com/k2m30/a9s/v3/core/app"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/runtime"
)

// SessionCoreForTest builds a session the way the server does and returns its
// runtime core. The session's controller is closed when the test ends.
func SessionCoreForTest(t *testing.T, profile, region, command string, demoMode, noCache bool) *runtime.Core {
	t.Helper()
	ctrl, core := newSession(profile, region, command, demoMode, noCache, nil, "")
	t.Cleanup(ctrl.Close)
	return core
}

// ActionHostForTest is one demo session of a server: apply runs an action
// the way POST /action does, background drain included; drain hands tasks to
// the host's background drain the way an action's background tasks reach
// it; wait returns once every drain started so far has finished.
func ActionHostForTest(t *testing.T) (apply func(app.Action), drain func([]runtime.TaskRequest), wait func()) {
	t.Helper()
	s := NewServer(demo.DemoProfile, demo.DemoRegion, "", "127.0.0.1:0", "", true, true, false, nil, "")
	entry := s.getOrCreateSession("test")
	t.Cleanup(func() {
		s.stop()
		s.background.Wait()
		entry.ctrl.Close()
	})
	apply = func(a app.Action) { s.applyAction(entry, a) }
	drain = func(tasks []runtime.TaskRequest) { s.drainBackgroundTasks(entry, tasks) }
	return apply, drain, s.background.Wait
}
