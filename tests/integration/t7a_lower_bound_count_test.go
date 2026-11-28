//go:build integration

package integration

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/internal/tui"
)

// The demo refuses ListNodegroups for one cluster, so the node groups a9s
// lists are some of the account's and their number is a lower bound. The
// menu entry and the list title both say so with the mark the issue badge
// uses for a lower bound: "(11+)", never a bare "(11)".
func TestT7a_RefusedParentListMarksTheRowCountALowerBound(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	clients := demo.NewServiceClients()
	m := tui.New(demo.DemoProfile, demo.DemoRegion, tui.WithClients(clients), tui.WithIsDemo(true), tui.WithNoCache(true))
	t.Cleanup(m.CloseController)
	m, _ = fullIntegrationApplyMsg(m, tea.WindowSizeMsg{Width: 240, Height: 220})
	m, _ = fullIntegrationApplyMsg(m, messages.ClientsReady{Clients: clients, Region: demo.DemoRegion, Gen: m.Core().ConnectGen()})
	initMsg := fullIntegrationRequireCmdMsg(t, m.Init(), "probe Init")
	var cmd tea.Cmd
	m, cmd = fullIntegrationApplyMsg(m, initMsg)
	availMsg := fullIntegrationExtractMsg(t, cmd, func(msg tea.Msg) bool {
		_, ok := msg.(messages.AvailabilityPrefetched)
		return ok
	})
	var wave2Cmd tea.Cmd
	m, wave2Cmd = fullIntegrationApplyMsg(m, availMsg)
	m = drainWave2Enrichment(t, m, wave2Cmd)
	s := &fullIntegrationScenario{t: t, model: m, clients: clients, profile: demo.DemoProfile, region: demo.DemoRegion,
		lastRelatedByName: make(map[string]messages.RelatedCheckResult)}

	ng := resource.FindResourceType("ng")
	if ng == nil {
		t.Fatal("ng not registered")
	}
	count := regexp.MustCompile(regexp.QuoteMeta(ng.Name) + ` \((\d+)(\+?)\)`)
	menuLine := ""
	for _, line := range strings.Split(s.currentView(), "\n") {
		if count.MatchString(line) {
			menuLine = strings.TrimSpace(line)
		}
	}
	if menuLine == "" {
		t.Fatalf("the menu shows no %q entry with a count:\n%s", ng.Name, s.currentView())
	}
	if got := count.FindStringSubmatch(menuLine); got[2] != "+" {
		t.Errorf("menu: %s shows %s node groups with no lower-bound mark: %s", ng.Name, got[1], menuLine)
	}

	s.OpenList("ng")
	title := regexp.MustCompile(`ng\((\d+)(\+?)\)`)
	got := title.FindStringSubmatch(s.currentView())
	if got == nil {
		t.Fatalf("the ng list title carries no count:\n%s", s.currentView())
	}
	if got[2] != "+" {
		t.Errorf("list title: ng(%s) with no lower-bound mark, though one cluster's ListNodegroups was refused", got[1])
	}
}
