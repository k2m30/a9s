package unit_test

import (
	"testing"
)

// ListCertificates returns neither the validation record nor why a request or
// its renewal failed.
func TestT261_ACM_ShowsWhatItWaitsForAndWhyItFailed(t *testing.T) {
	pending, _ := t261b1Open(t, "acm", "arn:aws:acm:us-east-1:123456789012:certificate/c3d4e5f6-7890-12ab-cdef-333333333333")
	for _, want := range []string{"staging.acme-corp.com", "PENDING_VALIDATION", "acm-validations.aws."} {
		pending.wantShown(t, "DomainValidationOptions", want)
	}
	failed, _ := t261b1Open(t, "acm", "arn:aws:acm:us-east-1:123456789012:certificate/f6a7b8c9-0123-45ab-cdef-666666666666")
	failed.wantShown(t, "FailureReason", "caa error")
	renewal, _ := t261b1Open(t, "acm", "arn:aws:acm:us-east-1:123456789012:certificate/d0e1f2a3-4567-89ab-cdef-aaaaaaaaaaaa")
	renewal.wantShown(t, "RenewalSummary", "FAILED")
	renewal.wantShown(t, "RenewalSummary", "DOMAIN_VALIDATION_DENIED")
}

// ListWebACLs returns neither the rules nor the default action.
func TestT261_WAF_ShowsWhichRuleBlocks(t *testing.T) {
	page, _ := t261b1Open(t, "waf", "a1b2c3d4-5678-90ab-cdef-111111111111")
	page.wantShown(t, "DefaultAction", "Allow")
	for _, want := range []string{"block-admin-paths", "Block", "/admin", "rate-limit-per-ip", "RateBasedStatement", "AWSManagedRulesCommonRuleSet"} {
		page.wantShown(t, "Rules", want)
	}
}

// ListEmailIdentities returns neither the DKIM tokens, the MAIL FROM domain
// nor why verification failed.
func TestT261_SES_ShowsWhichDNSRecordIsMissing(t *testing.T) {
	page, _ := t261b1Open(t, "ses", "nodkim.acme-corp.com")
	for _, want := range []string{"NOT_STARTED", "k3v9nodkimtoken1"} {
		page.wantShown(t, "DkimAttributes", want)
	}
	page.wantShown(t, "MailFromAttributes", "mail.nodkim.acme-corp.com")
	failed, _ := t261b1Open(t, "ses", "ses-failed.acme-corp.com")
	failed.wantShown(t, "VerificationInfo", "HOST_NOT_FOUND")
}

// DescribeAutoScalingGroups returns neither the hooks an instance waits in nor
// the refresh that is replacing them.
func TestT261_ASG_ShowsWhyInstancesWaitAndWhereTheRefreshIs(t *testing.T) {
	page, _ := t261b1Open(t, "asg", "acme-web-prod-asg")
	for _, want := range []string{"acme-web-prod-drain-hook", "EC2_INSTANCE_TERMINATING", "HeartbeatTimeout: 300"} {
		page.wantShown(t, "LifecycleHooks", want)
	}
	for _, want := range []string{"InProgress", "warming up", "PercentageComplete: 40"} {
		page.wantShown(t, "InstanceRefresh", want)
	}
}

// DescribeTargetGroups returns neither the drain delay, the slow start nor the
// stickiness.
func TestT261_TargetGroup_ShowsHowLongItDrains(t *testing.T) {
	page, _ := t261b1Open(t, "tg", "acme-web-tg")
	for _, want := range []string{"deregistration_delay.timeout_seconds: \"300\"", "slow_start.duration_seconds: \"30\"", "stickiness.enabled: \"true\""} {
		page.wantShown(t, "Attributes", want)
	}
}

// DescribeLoadBalancers returns neither the idle timeout nor the access log
// setting.
func TestT261_ELB_ShowsItsTimeoutAndAccessLogs(t *testing.T) {
	page, _ := t261b1Open(t, "elb", "acme-prod-web")
	for _, want := range []string{"idle_timeout.timeout_seconds: \"60\"", "access_logs.s3.enabled: \"true\"", "a9s-demo-logs"} {
		page.wantShown(t, "Attributes", want)
	}
}

// DescribeFileSystems counts the mount targets and says nothing about the zone,
// state or policy a mount depends on.
func TestT261_EFS_ShowsWhichZoneCannotMount(t *testing.T) {
	prod, _ := t261b1Open(t, "efs", "fs-0prod1234abcd5678")
	for _, want := range []string{"us-east-1a", "us-east-1b", "us-east-1c", "10.20.3.10"} {
		prod.wantShown(t, "MountTargets", want)
	}
	prod.wantShown(t, "Policy", "AccessedViaMountTarget")
	creating, _ := t261b1Open(t, "efs", "fs-0warncreating0001")
	creating.wantShown(t, "MountTargets", "LifeCycleState: creating")
	if got := creating.value(t, "Policy"); got != "-" {
		t.Errorf("Policy row = %q, want %q for a file system with no policy", got, "-")
	}
}

// ListHostedZones returns neither the name servers to give the registrar nor
// the VPCs that see a private zone.
func TestT261_R53_ShowsItsNameServersAndVPCs(t *testing.T) {
	public, _ := t261b1Open(t, "r53", "/hostedzone/Z0123456789ABCDEFGHIJ")
	public.wantShown(t, "DelegationSet", "awsdns")
	private, _ := t261b1Open(t, "r53", "/hostedzone/Z5678901234ABCDEFGHIJ")
	private.wantShown(t, "VPCs", "vpc-0abc123def456789a")
}

// DescribeEnvironments returns none of the settings an environment runs with.
func TestT261_EB_ShowsTheSettingsItRunsWith(t *testing.T) {
	page, _ := t261b1Open(t, "eb", "e-acmeprodapi")
	for _, want := range []string{"aws:elasticbeanstalk:application:environment:", "DATABASE_URL: '{{resolve:secretsmanager:", "ManagedActionsEnabled: \"false\""} {
		page.wantShown(t, "OptionSettings", want)
	}
}

// ListBackupPlans returns none of the plan's rules.
func TestT261_Backup_ShowsWhenWhereAndHowLong(t *testing.T) {
	page, _ := t261b1Open(t, "backup", "33333333-3333-3333-3333-333333333333")
	for _, want := range []string{"ProdDaily", "cron(0 3 ? * * *)", "acme-prod-vault", "DeleteAfterDays: 35", "DestinationBackupVaultArn"} {
		page.wantShown(t, "Rules", want)
	}
}
