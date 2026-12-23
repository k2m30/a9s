//go:build integration

// A profile or region switch rebuilds the session's AWS clients for the new
// pair (core/aws.NewAWSSessionContext loads the named profile's credentials
// and Region), so data a screen read under the old pair is not the new
// pair's, and the operator must not see it on any screen after the switch.
// Cost Explorer has one endpoint for the whole account
// (https://ce.us-east-1.amazonaws.com, AWS Billing and Cost Management API
// reference, "Welcome"): a Region switch may serve the same profile's cost
// data again, a profile switch may not.
//
// These scenarios drive the real tui.Model through the scripted harness. The
// demo refuses profile and region switches, so the app runs on two
// read-only profiles in a temporary AWS config whose every endpoint is
// AWS_ENDPOINT_URL: a local server that answers as two accounts and two
// Regions, telling them apart by the SigV4 credential scope
// (Credential=<key>/<date>/<region>/<service>/aws4_request) the real SDK
// signs each request with. Calls it does not model are refused with
// AccessDenied.
package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

const (
	rotProfileA = "example-readonly"
	rotProfileB = "example-readonly-b"
	rotKeyA     = "AKIAIOSFODNN7EXAMPLE"
	rotKeyB     = "AKIAI44QH8DHBEXAMPLE"
	rotRegion1  = "us-east-1"
	rotRegion2  = "eu-west-1"

	// The grid strips the "Amazon " vendor prefix from a SERVICE value.
	rotServiceA = "Amazon Lightsail"
	rotServiceB = "Amazon Kendra"
	rotLabelA   = "Lightsail"
	rotLabelB   = "Kendra"

	rotNameAUse1 = "rot-a-use1"
	rotNameAEuw1 = "rot-a-euw1"
	rotNameB     = "rot-b-use1"
	rotIDAUse1   = "i-0a0a0a0a0a0a0a0a1"
)

var rotCredScope = regexp.MustCompile(`Credential=([^/]+)/[^/]+/([^/]+)/`)

type rotInstance struct{ id, name string }

// rotEC2 is each (account key, Region)'s one instance.
var rotEC2 = map[[2]string]rotInstance{
	{rotKeyA, rotRegion1}: {rotIDAUse1, rotNameAUse1},
	{rotKeyA, rotRegion2}: {"i-0c0c0c0c0c0c0c0c1", rotNameAEuw1},
	{rotKeyB, rotRegion1}: {"i-0b0b0b0b0b0b0b0b1", rotNameB},
	{rotKeyB, rotRegion2}: {"i-0b0b0b0b0b0b0b0b2", rotNameB},
}

var rotCEService = map[string]string{rotKeyA: rotServiceA, rotKeyB: rotServiceB}

type rotCEInput struct {
	TimePeriod  struct{ Start, End string }
	Granularity string
	GroupBy     []struct{ Type, Key string }
	Metrics     []string
}

// rotCostAndUsage answers GetCostAndUsage[WithResources] for one account:
// a ResultsByTime entry per period of TimePeriod at Granularity, one Group
// keyed by each GroupBy dimension, every requested metric filled.
func rotCostAndUsage(service string, in rotCEInput) map[string]any {
	start, err1 := time.Parse("2006-01-02", in.TimePeriod.Start)
	end, err2 := time.Parse("2006-01-02", in.TimePeriod.End)
	if err1 != nil || err2 != nil {
		return map[string]any{"ResultsByTime": []any{}}
	}
	keys := []string{}
	for _, g := range in.GroupBy {
		switch g.Key {
		case "SERVICE":
			keys = append(keys, service)
		case "REGION":
			keys = append(keys, rotRegion1)
		default:
			keys = append(keys, service+"-"+g.Key)
		}
	}
	metrics := map[string]any{}
	for _, m := range in.Metrics {
		metrics[m] = map[string]string{"Amount": "321.5", "Unit": "USD"}
	}
	var results []any
	for p := start; p.Before(end); {
		next := p.AddDate(0, 0, 1)
		if in.Granularity == "MONTHLY" {
			next = p.AddDate(0, 1, 0)
		}
		results = append(results, map[string]any{
			"TimePeriod": map[string]string{"Start": p.Format("2006-01-02"), "End": next.Format("2006-01-02")},
			"Total":      map[string]any{},
			"Groups":     []any{map[string]any{"Keys": keys, "Metrics": metrics}},
			"Estimated":  false,
		})
		p = next
	}
	return map[string]any{"ResultsByTime": results}
}

func rotWorld(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		m := rotCredScope.FindStringSubmatch(r.Header.Get("Authorization"))
		key, region := "", ""
		if m != nil {
			key, region = m[1], m[2]
		}
		target := r.Header.Get("X-Amz-Target")
		if op, ok := strings.CutPrefix(target, "AWSInsightsIndexService."); ok {
			w.Header().Set("Content-Type", "application/x-amz-json-1.1")
			switch op {
			case "GetCostAndUsage", "GetCostAndUsageWithResources":
				var in rotCEInput
				if err := json.Unmarshal(body, &in); err != nil {
					t.Errorf("rotWorld: decoding %s: %v", op, err)
				}
				_ = json.NewEncoder(w).Encode(rotCostAndUsage(rotCEService[key], in))
			case "GetAnomalies":
				_, _ = io.WriteString(w, `{"Anomalies":[]}`)
			default:
				_, _ = io.WriteString(w, `{}`)
			}
			return
		}
		if target != "" {
			w.Header().Set("Content-Type", "application/x-amz-json-1.1")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"__type":"AccessDeniedException","message":"not modelled by the rotation world"}`)
			return
		}
		form, _ := url.ParseQuery(string(body))
		if form.Get("Action") == "DescribeInstances" {
			inst, ok := rotEC2[[2]string{key, region}]
			w.Header().Set("Content-Type", "text/xml")
			if !ok {
				_, _ = io.WriteString(w, `<DescribeInstancesResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>r</requestId><reservationSet/></DescribeInstancesResponse>`)
				return
			}
			fmt.Fprintf(w, `<DescribeInstancesResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>r</requestId><reservationSet><item><reservationId>r-0a0a0a0a0a0a0a0a1</reservationId><ownerId>123456789012</ownerId><instancesSet><item><instanceId>%s</instanceId><instanceType>t3.micro</instanceType><instanceState><code>16</code><name>running</name></instanceState><tagSet><item><key>Name</key><value>%s</value></item></tagSet></item></instancesSet></item></reservationSet></DescribeInstancesResponse>`, inst.id, inst.name)
			return
		}
		w.Header().Set("Content-Type", "text/xml")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<ErrorResponse><Error><Type>Sender</Type><Code>AccessDenied</Code><Message>not modelled by the rotation world</Message></Error><RequestId>r</RequestId></ErrorResponse>`)
	})
}

// rotNewScenario starts the app on profile A in us-east-1 against the
// rotation world.
func rotNewScenario(t *testing.T) *fullIntegrationScenario {
	t.Helper()
	srv := httptest.NewServer(rotWorld(t))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	creds := filepath.Join(dir, "credentials")
	if err := os.WriteFile(cfg, []byte(fmt.Sprintf("[profile %s]\nregion = %s\n\n[profile %s]\nregion = %s\n", rotProfileA, rotRegion1, rotProfileB, rotRegion1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(creds, []byte(fmt.Sprintf(
		"[%s]\naws_access_key_id = %s\naws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\n\n[%s]\naws_access_key_id = %s\naws_secret_access_key = je7MtGbClwBF/2Zp9Utk/h3yCo8nvbEXAMPLEKEY\n",
		rotProfileA, rotKeyA, rotProfileB, rotKeyB)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE"} {
		t.Setenv(k, "")
	}
	t.Setenv("AWS_CONFIG_FILE", cfg)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", creds)
	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("A9S_CONFIG_FOLDER", filepath.Join(dir, "a9s"))

	return fullIntegrationNewLiveScenario(t, rotProfileA, rotRegion1)
}

func (s *fullIntegrationScenario) rotOpenCostsAndDrill() {
	s.t.Helper()
	s.beginAction("command :costs")
	s.applyAndDrain(messages.Navigate{Target: messages.TargetCosts})
	s.ExpectFrameContains("Costs: by service")
	s.ExpectFrameContains(rotLabelA)
	s.Press("enter")
	s.ExpectFrameContains("USAGE_TYPE")
}

func (s *fullIntegrationScenario) rotSwitchProfile(profile string) {
	s.t.Helper()
	s.Command("profile")
	s.ChooseProfile(profile)
}

func (s *fullIntegrationScenario) rotSwitchRegion(region string) {
	s.t.Helper()
	s.Command("region")
	s.ChooseRegion(region)
}

// rotExpectCostsOnB: the costs screen shows profile B's numbers at its root
// frame and nothing of profile A's.
func (s *fullIntegrationScenario) rotExpectCostsOnB() {
	s.t.Helper()
	s.ExpectFrameContains("Costs: by service")
	s.ExpectViewNotContains("USAGE_TYPE")
	s.ExpectViewNotContains(rotLabelA)
	s.ExpectViewContains(rotLabelB)
}

// Row 1, TUI lane: the owner's reported bug.
func TestRotationScenario_Row1_CostsShowsNewProfileAtRoot(t *testing.T) {
	s := rotNewScenario(t)
	s.rotOpenCostsAndDrill()

	s.rotSwitchProfile(rotProfileB)

	s.rotExpectCostsOnB()
	// The renderer stack is the controller's: one Esc from the costs root is
	// the main menu.
	s.Back()
	s.ExpectViewNotContains("Costs: by service")
	s.ExpectFrameContains("Cost Explorer")
}

// Row 2, TUI lane: the costs screen sits beneath the help overlay at the
// switch.
func TestRotationScenario_Row2_CostsBeneathHelp(t *testing.T) {
	s := rotNewScenario(t)
	s.rotOpenCostsAndDrill()
	s.Command("help")

	s.rotSwitchProfile(rotProfileB)

	s.Back()
	s.rotExpectCostsOnB()
}

// Row 3, TUI lane: a resource list beneath another screen at the switch is
// re-read under the new pair by the time the operator is back on it.
func TestRotationScenario_Row3_ListBeneathHelpRereads(t *testing.T) {
	s := rotNewScenario(t)
	s.OpenList("ec2")
	s.ExpectViewContains(rotNameAUse1)
	s.Command("help")

	s.rotSwitchProfile(rotProfileB)

	s.Back()
	s.ExpectFrameContains("ec2(")
	s.ExpectViewNotContains(rotNameAUse1)
	s.ExpectViewContains(rotNameB)
}

// Row 4, TUI lane: a detail or YAML screen of a resource read under the old
// pair is dropped; the operator lands on the list, re-read.
func TestRotationScenario_Row4_ResourceScreensDropped(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(s *fullIntegrationScenario)
	}{
		{"detail", func(s *fullIntegrationScenario) { s.OpenDetailFromCurrentListByID(rotIDAUse1) }},
		{"yaml", func(s *fullIntegrationScenario) {
			s.OpenDetailFromCurrentListByID(rotIDAUse1)
			s.OpenYAML()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := rotNewScenario(t)
			s.OpenList("ec2")
			tc.open(s)
			s.ExpectViewContains(rotIDAUse1)

			s.rotSwitchProfile(rotProfileB)

			s.ExpectViewNotContains(rotIDAUse1)
			s.ExpectViewNotContains(rotNameAUse1)
			s.ExpectFrameContains("ec2(")
			s.ExpectViewContains(rotNameB)
			s.Back()
			s.ExpectFrameContains("Cost Explorer")
			s.ExpectViewNotContains("ec2(")
		})
	}
}

// Row 5, TUI lane: rows 1-4 for a Region switch.
func TestRotationScenario_Row5_RegionSwitch(t *testing.T) {
	t.Run("costs", func(t *testing.T) {
		s := rotNewScenario(t)
		s.rotOpenCostsAndDrill()

		s.rotSwitchRegion(rotRegion2)

		s.ExpectFrameContains("Costs: by service")
		s.ExpectViewNotContains("USAGE_TYPE")
		// Cost Explorer is account-wide: the same profile's numbers.
		s.ExpectViewContains(rotLabelA)
	})

	t.Run("list beneath help", func(t *testing.T) {
		s := rotNewScenario(t)
		s.OpenList("ec2")
		s.ExpectViewContains(rotNameAUse1)
		s.Command("help")

		s.rotSwitchRegion(rotRegion2)

		s.Back()
		s.ExpectFrameContains("ec2(")
		s.ExpectViewNotContains(rotNameAUse1)
		s.ExpectViewContains(rotNameAEuw1)
	})

	t.Run("detail", func(t *testing.T) {
		s := rotNewScenario(t)
		s.OpenList("ec2")
		s.OpenDetailFromCurrentListByID(rotIDAUse1)

		s.rotSwitchRegion(rotRegion2)

		s.ExpectViewNotContains(rotIDAUse1)
		s.ExpectFrameContains("ec2(")
		s.ExpectViewContains(rotNameAEuw1)
	})
}
