package unit_test

// One reader decides which settings a Beanstalk environment runs with. The
// detail, the posture checks and the three pivots read the same answer:
// DescribeConfigurationSettings returns the set with DeploymentStatus
// "deployed" and, during or after a failed change, a draft beside it; "If the
// user doesn't have access to any of the resources an empty result is
// returned."

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"
	secretstypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	unit "github.com/k2m30/a9s/v3/tests/unit"
)

const (
	r261aLaunch  = "aws:autoscaling:launchconfiguration"
	r261aSecret  = "arn:aws:secretsmanager:us-east-1:123456789012:secret:acme/orders-AbCdEf"
	r261aSecret2 = "arn:aws:secretsmanager:us-east-1:123456789012:secret:acme/draft-AbCdEf"
	r261aCfgOp   = "DescribeConfigurationSettings"
)

type r261aEB struct {
	awsclient.ElasticBeanstalkAPI
	sets map[string][]ebtypes.ConfigurationSettingsDescription // by environment
}

func (f *r261aEB) DescribeConfigurationSettings(_ context.Context, in *elasticbeanstalk.DescribeConfigurationSettingsInput, _ ...func(*elasticbeanstalk.Options)) (*elasticbeanstalk.DescribeConfigurationSettingsOutput, error) {
	return &elasticbeanstalk.DescribeConfigurationSettingsOutput{ConfigurationSettings: f.sets[aws.ToString(in.EnvironmentName)]}, nil
}

func (f *r261aEB) DescribeEnvironmentHealth(context.Context, *elasticbeanstalk.DescribeEnvironmentHealthInput, ...func(*elasticbeanstalk.Options)) (*elasticbeanstalk.DescribeEnvironmentHealthOutput, error) {
	return &elasticbeanstalk.DescribeEnvironmentHealthOutput{}, nil
}

func r261aOption(ns, name, value string) ebtypes.ConfigurationOptionSetting {
	return ebtypes.ConfigurationOptionSetting{Namespace: &ns, OptionName: &name, Value: &value}
}

// r261aSet is one configuration set; flag is what it sets every posture option
// to: "true" is healthy.
func r261aSet(status ebtypes.ConfigurationDeploymentStatus, sg, role, secret, managed string) ebtypes.ConfigurationSettingsDescription {
	health := "enhanced"
	if managed != "true" {
		health = "basic"
	}
	return ebtypes.ConfigurationSettingsDescription{
		ApplicationName: aws.String("acme"), DeploymentStatus: status,
		OptionSettings: []ebtypes.ConfigurationOptionSetting{
			r261aOption(r261aLaunch, "SecurityGroups", sg),
			r261aOption("aws:elasticbeanstalk:environment", "ServiceRole", role),
			r261aOption("aws:elasticbeanstalk:application:environment", "DB", "{{resolve:secretsmanager:"+secret+"}}"),
			r261aOption("aws:elasticbeanstalk:managedactions", "ManagedActionsEnabled", managed),
			r261aOption("aws:elasticbeanstalk:healthreporting:system", "SystemType", health),
			r261aOption("aws:elasticbeanstalk:cloudwatch:logs", "StreamLogs", managed),
		},
	}
}

func r261aEnv(name string) resource.Resource {
	return resource.Resource{
		ID: name, Name: name, Type: "eb",
		Fields: map[string]string{"environment_name": name, "application_name": "acme", "status": "Ready", "health": "Green"},
		RawStruct: ebtypes.EnvironmentDescription{
			EnvironmentName: aws.String(name), EnvironmentId: aws.String("e-" + name), ApplicationName: aws.String("acme"),
			Status: ebtypes.EnvironmentStatusReady, Health: ebtypes.EnvironmentHealthGreen,
		},
	}
}

func r261aEBClients(sets map[string][]ebtypes.ConfigurationSettingsDescription) *awsclient.ServiceClients {
	c := demo.NewServiceClients()
	c.ElasticBeanstalk = &r261aEB{c.ElasticBeanstalk, sets}
	return c
}

func r261aPivot(t *testing.T, clients *awsclient.ServiceClients, source, target string, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	t.Helper()
	for _, def := range resource.GetRelated(source) {
		if def.TargetType == target {
			return def.Checker(t.Context(), clients, res, cache)
		}
	}
	t.Fatalf("%s has no %s pivot", source, target)
	return resource.RelatedCheckResult{}
}

// r261aAnswers is what each reader of the settings of acme-orders says.
type r261aAnswers struct {
	detail  string // the OptionSettings row
	reads   r261aPosture
	pivots  map[string]resource.RelatedCheckResult
	history string
}

type r261aPosture struct {
	codes    []string
	uncheck  string
	attended bool
}

func r261aListed(ids ...string) resource.ResourceCacheEntry {
	var e resource.ResourceCacheEntry
	for _, id := range ids {
		e.Resources = append(e.Resources, resource.Resource{ID: id, Name: id, Fields: map[string]string{"group_id": id, "role_name": id}})
	}
	return e
}

func r261aSecretRow(arn string) resource.Resource {
	return resource.Resource{ID: "acme/orders", Name: "acme/orders", Type: "secrets", Fields: map[string]string{"arn": arn},
		RawStruct: secretstypes.SecretListEntry{ARN: &arn, Name: aws.String("acme/orders")}}
}

func r261aAsk(t *testing.T, sets ...ebtypes.ConfigurationSettingsDescription) r261aAnswers {
	t.Helper()
	clients := r261aEBClients(map[string][]ebtypes.ConfigurationSettingsDescription{"acme-orders": sets})
	env := r261aEnv("acme-orders")
	d := r261aOpen(t, "eb", env, clients)
	d.answer(t, d.open())

	probe := unit.ProbeWave2(t, "eb", clients, []resource.Resource{env})
	var w r261aPosture
	for _, f := range probe.Findings[env.ID] {
		w.codes = append(w.codes, string(f.Code))
	}
	slices.Sort(w.codes)
	w.uncheck, w.attended = probe.TruncatedIDs[env.ID]

	cache := resource.ResourceCache{
		"sg":   r261aListed("sg-0aaa000000000run", "sg-0bbb00000000draft"),
		"role": r261aListed("acme-running", "acme-draft"),
		"eb":   {Resources: []resource.Resource{env}},
	}
	return r261aAnswers{
		detail: d.value(t, "OptionSettings"), reads: w,
		history: strings.Join(d.ctrl.ErrorHistoryLines(), "\n"),
		pivots: map[string]resource.RelatedCheckResult{
			"sg":             r261aPivot(t, clients, "eb", "sg", env, cache),
			"role":           r261aPivot(t, clients, "eb", "role", env, cache),
			"secret":         r261aPivot(t, clients, "secrets", "eb", r261aSecretRow(r261aSecret), cache),
			"draft's secret": r261aPivot(t, clients, "secrets", "eb", r261aSecretRow(r261aSecret2), cache),
		},
	}
}

func r261aRunning(managed string) ebtypes.ConfigurationSettingsDescription {
	return r261aSet(ebtypes.ConfigurationDeploymentStatusDeployed, "sg-0aaa000000000run", "acme-running", r261aSecret, managed)
}

func r261aDraft(status ebtypes.ConfigurationDeploymentStatus, managed string) ebtypes.ConfigurationSettingsDescription {
	return r261aSet(status, "sg-0bbb00000000draft", "acme-draft", r261aSecret2, managed)
}

var r261aPostureOff = []string{"eb.cloudwatch-logs-off", "eb.enhanced-health-off", "eb.managed-updates-off"}

func TestR261a_Beanstalk_EveryReaderUsesTheDeployedSet(t *testing.T) {
	pending, failed := ebtypes.ConfigurationDeploymentStatusPending, ebtypes.ConfigurationDeploymentStatusFailed
	for _, tc := range []struct {
		name  string
		sets  []ebtypes.ConfigurationSettingsDescription
		codes []string
	}{
		{"deployed alone, healthy", []ebtypes.ConfigurationSettingsDescription{r261aRunning("true")}, nil},
		{"deployed alone, off", []ebtypes.ConfigurationSettingsDescription{r261aRunning("false")}, r261aPostureOff},
		{"a pending draft first turns all off", []ebtypes.ConfigurationSettingsDescription{r261aDraft(pending, "false"), r261aRunning("true")}, nil},
		{"a pending draft first turns all on", []ebtypes.ConfigurationSettingsDescription{r261aDraft(pending, "true"), r261aRunning("false")}, r261aPostureOff},
		{"a failed draft first", []ebtypes.ConfigurationSettingsDescription{r261aDraft(failed, "true"), r261aRunning("false")}, r261aPostureOff},
		{"a failed draft last", []ebtypes.ConfigurationSettingsDescription{r261aRunning("false"), r261aDraft(failed, "true")}, r261aPostureOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := r261aAsk(t, tc.sets...)
			if !strings.Contains(got.detail, "sg-0aaa000000000run") || strings.Contains(got.detail, "draft") {
				t.Errorf("OptionSettings = %q, want the deployed set and none of the draft", got.detail)
			}
			if !slices.Equal(got.reads.codes, tc.codes) || got.reads.attended {
				t.Errorf("posture findings = %v, not inspected %q; want %v of a row that was inspected", got.reads.codes, got.reads.uncheck, tc.codes)
			}
			for pivot, want := range map[string][]string{
				"sg": {"sg-0aaa000000000run"}, "role": {"acme-running"}, "secret": {"acme-orders"}, "draft's secret": nil,
			} {
				r := got.pivots[pivot]
				if !slices.Equal(r.ResourceIDs(), want) || r.State() != domain.RelatedResolved || r.Truncated() {
					t.Errorf("%s pivot = %v (%s, truncated %v), want exactly %v", pivot, r.ResourceIDs(), r.State(), r.Truncated(), want)
				}
			}
		})
	}
}

// DeploymentStatus null, pending and failed each say that the set is not the
// one the environment runs with.
func TestR261a_Beanstalk_ASetNotDeployedIsNotTheRunningSettings(t *testing.T) {
	for _, status := range []ebtypes.ConfigurationDeploymentStatus{"", ebtypes.ConfigurationDeploymentStatusPending, ebtypes.ConfigurationDeploymentStatusFailed} {
		t.Run("status "+string(status), func(t *testing.T) {
			got := r261aAsk(t, r261aDraft(status, "false"))
			if strings.Contains(got.detail, "draft") {
				t.Errorf("OptionSettings = %q, want none of a set that is not deployed", got.detail)
			}
			if len(got.reads.codes) > 0 {
				t.Errorf("posture findings = %v from a set that is not deployed", got.reads.codes)
			}
			for pivot, r := range got.pivots {
				if r.Count() > 0 {
					t.Errorf("%s pivot = %v from a set that is not deployed", pivot, r.ResourceIDs())
				}
			}
		})
	}
}

func TestR261a_Beanstalk_AnEmptyAnswerIsNotAnEnvironmentWithoutSettings(t *testing.T) {
	got := r261aAsk(t)
	if !strings.HasPrefix(got.detail, t261NotRead) || !strings.Contains(got.detail, r261aCfgOp) {
		t.Errorf("OptionSettings = %q, want %q naming %s", got.detail, t261NotRead, r261aCfgOp)
	}
	if !strings.Contains(got.history, r261aCfgOp) {
		t.Errorf("error log = %q, want %s", got.history, r261aCfgOp)
	}
	if len(got.reads.codes) > 0 || !strings.Contains(got.reads.uncheck, r261aCfgOp) {
		t.Errorf("posture: findings %v, not inspected %q; want none and a mark naming %s", got.reads.codes, got.reads.uncheck, r261aCfgOp)
	}
	for _, pivot := range []string{"sg", "role", "secret"} {
		r := got.pivots[pivot]
		said := ""
		for _, err := range []error{r.Err(), r.Failure()} {
			if err != nil {
				said += err.Error()
			}
		}
		if r.State() == domain.RelatedResolved && !r.Truncated() || !strings.Contains(said, r261aCfgOp) {
			t.Errorf("%s pivot = %s count %d truncated %v, failure %q; want an unread answer naming %s", pivot, r.State(), r.Count(), r.Truncated(), said, r261aCfgOp)
		}
	}
}

// One environment the role may not read does not hide the one that uses the
// secret, and the count says that it may be short.
func TestR261a_Beanstalk_ASecretsCountIsALowerBoundPastAnEmptyAnswer(t *testing.T) {
	clients := r261aEBClients(map[string][]ebtypes.ConfigurationSettingsDescription{"acme-orders": {r261aRunning("true")}})
	cache := resource.ResourceCache{"eb": {Resources: []resource.Resource{r261aEnv("acme-orders"), r261aEnv("acme-hidden")}}}
	r := r261aPivot(t, clients, "secrets", "eb", r261aSecretRow(r261aSecret), cache)
	if !slices.Equal(r.ResourceIDs(), []string{"acme-orders"}) || !r.Truncated() || r.Failure() == nil {
		t.Errorf("pivot = %v truncated %v failure %v, want acme-orders as a lower bound with the unread environment reported", r.ResourceIDs(), r.Truncated(), r.Failure())
	}
}

// AWS: ResourceName is "A unique resource name for the option setting. Use it
// for a time-based scaling configuration option."
func TestR261a_Beanstalk_TwoScheduledActionsBothShow(t *testing.T) {
	const ns = "aws:autoscaling:scheduledaction"
	scheduled := func(name, option, value string) ebtypes.ConfigurationOptionSetting {
		o := r261aOption(ns, option, value)
		o.ResourceName = &name
		return o
	}
	set := r261aRunning("true")
	set.OptionSettings = append(set.OptionSettings,
		scheduled("acme-morning", "MinSize", "11"), scheduled("acme-morning", "Recurrence", "0 6 * * *"),
		scheduled("acme-evening", "MinSize", "23"), scheduled("acme-evening", "Recurrence", "0 21 * * *"))
	got := r261aAsk(t, set)
	for _, want := range []string{"acme-morning", "acme-evening", "11", "23", "0 6 * * *", "0 21 * * *", "ManagedActionsEnabled"} {
		if !strings.Contains(got.detail, want) {
			t.Errorf("OptionSettings lacks %q:\n%s", want, got.detail)
		}
	}
}
