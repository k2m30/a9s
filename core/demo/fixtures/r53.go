// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fixtures

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
)

// R53Fixtures holds typed fixture data for Route53.
// R53NameServers is the delegation set GetHostedZone answers for a public zone.
var R53NameServers = []string{"ns-2048.awsdns-64.com", "ns-2049.awsdns-65.net", "ns-2050.awsdns-66.org", "ns-2051.awsdns-67.co.uk"}

type R53Fixtures struct {
	HostedZones []r53types.HostedZone
	// RecordSets maps hosted zone ID to its resource record sets.
	RecordSets map[string][]r53types.ResourceRecordSet
	// QueryLoggingConfigs maps hosted zone ID (canonical "/hostedzone/..."
	// form — the same form the r53 fetcher stores as Resource.ID) to its
	// query-logging configuration — required for the r53:logs related-panel
	// pivot (checkR53Logs).
	QueryLoggingConfigs map[string]r53types.QueryLoggingConfig
}

// PublicZoneQueryLogGroupARN is the CloudWatch Logs log group ARN receiving
// query-log traffic for the acme-corp.com public zone — matches the
// /app/custom/no-retention log group fixture (cwlogs.go), required for the
// r53:logs related-panel pivot (checkR53Logs).
const PublicZoneQueryLogGroupARN = "arn:aws:logs:us-east-1:123456789012:log-group:/app/custom/no-retention:*"

// PublicZoneID is the hosted zone the CloudTrail fixture records a record-set
// change for, in the spelling the zone list carries as its row id.
const PublicZoneID = "/hostedzone/Z0123456789ABCDEFGHIJ"

// NewR53Fixtures constructs R53Fixtures from the canonical demo data.
var sharedR53Fixtures = shared(func() *R53Fixtures {
	return &R53Fixtures{
		HostedZones: []r53types.HostedZone{
			{
				Id:                     aws.String("/hostedzone/Z0123456789ABCDEFGHIJ"),
				Name:                   aws.String("acme-corp.com."),
				CallerReference:        aws.String("2025-01-01T00:00:00Z"),
				ResourceRecordSetCount: aws.Int64(42),
				Config: &r53types.HostedZoneConfig{
					Comment:     aws.String("Primary public domain for Acme Corp"),
					PrivateZone: false,
				},
			},
			{
				Id:                     aws.String("/hostedzone/Z1234567890ABCDEFGHIJ"),
				Name:                   aws.String("internal.acme-corp.com."),
				CallerReference:        aws.String("2025-02-15T00:00:00Z"),
				ResourceRecordSetCount: aws.Int64(18),
				Config: &r53types.HostedZoneConfig{
					Comment:     aws.String("Private zone for internal service discovery"),
					PrivateZone: true,
				},
			},
			{
				Id:                     aws.String("/hostedzone/Z2345678901ABCDEFGHIJ"),
				Name:                   aws.String("staging.acme-corp.com."),
				CallerReference:        aws.String("2025-06-01T00:00:00Z"),
				ResourceRecordSetCount: aws.Int64(8),
				Config: &r53types.HostedZoneConfig{
					Comment:     aws.String("Staging environment DNS"),
					PrivateZone: false,
				},
			},
			// Issue: ResourceRecordSetCount=2 → Warning (only NS+SOA, no real records — likely unused zone)
			{
				Id:                     aws.String("/hostedzone/Z3456789012ABCDEFGHIJ"),
				Name:                   aws.String("unused-zone.example.com."),
				CallerReference:        aws.String("2025-09-15T00:00:00Z"),
				ResourceRecordSetCount: aws.Int64(2),
				Config: &r53types.HostedZoneConfig{
					Comment:     aws.String("Abandoned zone — only default NS and SOA records remain"),
					PrivateZone: false,
				},
			},
			// S3 healthy-bucket alias zone (checkS3R53 pivot).
			// alias_targets is emitted by the r53 fetcher.
			// The record's AliasTarget.DNSName contains the S3 website endpoint.
			{
				Id:                     aws.String("/hostedzone/Z4567890123ABCDEFGHIJ"),
				Name:                   aws.String("demo.acme-corp.com."),
				CallerReference:        aws.String("2025-10-01T00:00:00Z"),
				ResourceRecordSetCount: aws.Int64(3),
				Config: &r53types.HostedZoneConfig{
					Comment:     aws.String("Demo zone with S3-website alias for a9s-demo-healthy"),
					PrivateZone: false,
				},
			},
			// Private zone with an active VPC association — required for the
			// r53:vpc related-panel pivot (checkR53VPC).
			{
				Id:                     aws.String("/hostedzone/Z5678901234ABCDEFGHIJ"),
				Name:                   aws.String("vpc-private.acme-corp.com."),
				CallerReference:        aws.String("2025-11-01T00:00:00Z"),
				ResourceRecordSetCount: aws.Int64(1),
				LinkedService: &r53types.LinkedService{
					ServicePrincipal: aws.String("servicediscovery.amazonaws.com"),
					Description:      aws.String("arn:aws:servicediscovery:us-east-1:123456789012:namespace/ns-4b2c6d8e0f1a3b5c"),
				},
				Config: &r53types.HostedZoneConfig{
					Comment:     aws.String("Private zone associated with the production VPC"),
					PrivateZone: true,
				},
			},
		},
		RecordSets: map[string][]r53types.ResourceRecordSet{
			"/hostedzone/Z0123456789ABCDEFGHIJ": {
				{
					// R53DanglingA: the one record pointing at an elastic IP
					// the account holds with nothing behind it. Every other A
					// record here points at an attached address, at something
					// outside the account, or is an alias, so nothing else
					// trips r53.dangling-record.
					Name: aws.String(R53DanglingA),
					Type: r53types.RRTypeA,
					TTL:  aws.Int64(300),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String(R53DanglingATarget)},
					},
				},
				{
					// R53ForeignA: its address belongs to no
					// inventory this account can read, which is the ordinary
					// case for a name served by a CDN. It must stay clean.
					Name: aws.String(R53ForeignA),
					Type: r53types.RRTypeA,
					TTL:  aws.Int64(300),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String(R53ForeignATarget)},
					},
				},
				{
					Name: aws.String("acme-corp.com."),
					Type: r53types.RRTypeA,
					AliasTarget: &r53types.AliasTarget{
						DNSName:              aws.String("d111111abcdef8.cloudfront.net."),
						HostedZoneId:         aws.String("Z2FDTNDATAQYW2"),
						EvaluateTargetHealth: false,
					},
				},
				{
					Name: aws.String("acme-corp.com."),
					Type: r53types.RRTypeNs,
					TTL:  aws.Int64(172800),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("ns-111.awsdns-11.com.")},
						{Value: aws.String("ns-222.awsdns-22.net.")},
						{Value: aws.String("ns-333.awsdns-33.org.")},
						{Value: aws.String("ns-444.awsdns-44.co.uk.")},
					},
				},
				{
					Name: aws.String("acme-corp.com."),
					Type: r53types.RRTypeSoa,
					TTL:  aws.Int64(900),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("ns-111.awsdns-11.com. awsdns-hostmaster.amazon.com. 1 7200 900 1209600 86400")},
					},
				},
				{
					Name: aws.String("api.acme-corp.com."),
					Type: r53types.RRTypeA,
					AliasTarget: &r53types.AliasTarget{
						DNSName:              aws.String("prod-api-alb-1234567890.us-east-1.elb.amazonaws.com."),
						HostedZoneId:         aws.String("Z35SXDOTRQ7X7K"),
						EvaluateTargetHealth: true,
					},
				},
				{
					Name: aws.String("mail.acme-corp.com."),
					Type: r53types.RRTypeMx,
					TTL:  aws.Int64(300),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("10 inbound-smtp.us-east-1.amazonaws.com.")},
					},
				},
				// One record per routing policy, each told apart from the
				// other records of its name by its SetIdentifier.
				{
					Name:            aws.String("www.acme-corp.com."),
					Type:            r53types.RRTypeCname,
					TTL:             aws.Int64(60),
					SetIdentifier:   aws.String("blue"),
					Weight:          aws.Int64(90),
					HealthCheckId:   aws.String("8f1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"),
					ResourceRecords: []r53types.ResourceRecord{{Value: aws.String("blue.acme-corp.com.")}},
				},
				{
					Name:            aws.String("status.acme-corp.com."),
					Type:            r53types.RRTypeCname,
					TTL:             aws.Int64(60),
					SetIdentifier:   aws.String("status-primary"),
					Failover:        r53types.ResourceRecordSetFailoverPrimary,
					HealthCheckId:   aws.String("2a3b4c5d-6e7f-4809-a1b2-c3d4e5f6a7b8"),
					ResourceRecords: []r53types.ResourceRecord{{Value: aws.String("status-primary.acme-corp.com.")}},
				},
				{
					Name:            aws.String("eu.acme-corp.com."),
					Type:            r53types.RRTypeCname,
					TTL:             aws.Int64(300),
					SetIdentifier:   aws.String("europe"),
					GeoLocation:     &r53types.GeoLocation{ContinentCode: aws.String("EU")},
					ResourceRecords: []r53types.ResourceRecord{{Value: aws.String("eu-west-1.acme-corp.com.")}},
				},
				{
					Name:            aws.String("api-latency.acme-corp.com."),
					Type:            r53types.RRTypeCname,
					TTL:             aws.Int64(60),
					SetIdentifier:   aws.String("us-east-1"),
					Region:          r53types.ResourceRecordSetRegionUsEast1,
					ResourceRecords: []r53types.ResourceRecord{{Value: aws.String("api-use1.acme-corp.com.")}},
				},
				{
					Name:             aws.String("pool.acme-corp.com."),
					Type:             r53types.RRTypeA,
					TTL:              aws.Int64(60),
					SetIdentifier:    aws.String("pool-1"),
					MultiValueAnswer: aws.Bool(true),
					ResourceRecords:  []r53types.ResourceRecord{{Value: aws.String("198.51.100.20")}},
				},
				// ACM DNS-validation CNAME — required for the r53:acm
				// related-panel pivot (checkR53ACM). Validation record name
				// starts with "_" and value ends with ".acm-validations.aws".
				{
					Name: aws.String("_a1b2c3d4e5f6.acme-corp.com."),
					Type: r53types.RRTypeCname,
					TTL:  aws.Int64(300),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("_x1y2z3.acm-validations.aws.")},
					},
				},
				// API Gateway custom-domain alias — required for the
				// r53:apigw related-panel pivot (checkR53APIGW). Matches
				// PublicAPIGWID (apigw.go).
				{
					Name: aws.String("api-v2.acme-corp.com."),
					Type: r53types.RRTypeA,
					AliasTarget: &r53types.AliasTarget{
						DNSName:              aws.String("abc123def4.execute-api.us-east-1.amazonaws.com."),
						HostedZoneId:         aws.String("Z1UJRXOUMOOFQ8"),
						EvaluateTargetHealth: false,
					},
				},
			},
			"/hostedzone/Z1234567890ABCDEFGHIJ": {
				{
					Name: aws.String("internal.acme.local."),
					Type: r53types.RRTypeA,
					TTL:  aws.Int64(300),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("10.0.1.100")},
					},
				},
				{
					Name: aws.String("db.internal.acme.local."),
					Type: r53types.RRTypeCname,
					TTL:  aws.Int64(60),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("prod-api-primary.cluster-c9xyz123.us-east-1.rds.amazonaws.com.")},
					},
				},
				{
					Name: aws.String("redis.internal.acme.local."),
					Type: r53types.RRTypeCname,
					TTL:  aws.Int64(60),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("acme-prod-redis.abc123.0001.use1.cache.amazonaws.com.")},
					},
				},
			},
			"/hostedzone/Z2345678901ABCDEFGHIJ": {
				{
					Name: aws.String("staging.acme-corp.com."),
					Type: r53types.RRTypeA,
					AliasTarget: &r53types.AliasTarget{
						DNSName:              aws.String("staging-web-alb-5555555555.us-east-1.elb.amazonaws.com."),
						HostedZoneId:         aws.String("Z35SXDOTRQ7X7K"),
						EvaluateTargetHealth: true,
					},
				},
				{
					Name: aws.String("staging.acme-corp.com."),
					Type: r53types.RRTypeNs,
					TTL:  aws.Int64(172800),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("ns-777.awsdns-33.net.")},
						{Value: aws.String("ns-888.awsdns-44.org.")},
					},
				},
			},
			"/hostedzone/Z3456789012ABCDEFGHIJ": {
				{
					Name: aws.String("unused-zone.example.com."),
					Type: r53types.RRTypeNs,
					TTL:  aws.Int64(172800),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("ns-999.awsdns-99.com.")},
						{Value: aws.String("ns-111.awsdns-11.net.")},
					},
				},
				{
					Name: aws.String("unused-zone.example.com."),
					Type: r53types.RRTypeSoa,
					TTL:  aws.Int64(900),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("ns-999.awsdns-99.com. awsdns-hostmaster.amazon.com. 1 7200 900 1209600 86400")},
					},
				},
			},
			// S3 healthy-bucket alias record. AWS-realistic shape: record
			// NAME (FQDN) is exactly the bucket name (S3 website aliases
			// require bucket-name==FQDN), and AliasTarget.DNSName is the
			// regional s3-website endpoint WITHOUT any bucket segment.
			// Both r53↔s3 directions join on the record name, so this one
			// record backs the pivot each way.
			"/hostedzone/Z4567890123ABCDEFGHIJ": {
				{
					Name: aws.String("demo.acme-corp.com."),
					Type: r53types.RRTypeNs,
					TTL:  aws.Int64(172800),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("ns-555.awsdns-55.com.")},
						{Value: aws.String("ns-666.awsdns-66.net.")},
					},
				},
				{
					Name: aws.String("demo.acme-corp.com."),
					Type: r53types.RRTypeSoa,
					TTL:  aws.Int64(900),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("ns-555.awsdns-55.com. awsdns-hostmaster.amazon.com. 1 7200 900 1209600 86400")},
					},
				},
				{
					Name: aws.String(HealthyBucketName + "."),
					Type: r53types.RRTypeA,
					AliasTarget: &r53types.AliasTarget{
						DNSName:              aws.String("s3-website-us-east-1.amazonaws.com."),
						HostedZoneId:         aws.String("Z3AQBSTGFYJSTF"),
						EvaluateTargetHealth: false,
					},
				},
			},
			// Private zone with an active VPC association — required for the
			// r53:vpc related-panel pivot (checkR53VPC). Kept distinct from
			// the intentionally-orphaned Z1234567890ABCDEFGHIJ private zone
			// (which demonstrates the Wave-2 "no VPC associations" finding).
			"/hostedzone/Z5678901234ABCDEFGHIJ": {
				{
					Name: aws.String("db.vpc-private.acme-corp.com."),
					Type: r53types.RRTypeCname,
					TTL:  aws.Int64(60),
					ResourceRecords: []r53types.ResourceRecord{
						{Value: aws.String("prod-api-primary.cluster-c9xyz123.us-east-1.rds.amazonaws.com.")},
					},
				},
			},
		},
		QueryLoggingConfigs: map[string]r53types.QueryLoggingConfig{
			"/hostedzone/Z0123456789ABCDEFGHIJ": {
				Id:                        aws.String("qlc-acme-corp-001"),
				HostedZoneId:              aws.String("Z0123456789ABCDEFGHIJ"),
				CloudWatchLogsLogGroupArn: aws.String(PublicZoneQueryLogGroupARN),
			},
			// Every public zone but R53QueryLoggingOff carries a config, so
			// that zone is the only one raising r53.query-logging-off.
			"/hostedzone/Z2345678901ABCDEFGHIJ": {
				Id:                        aws.String("qlc-acme-corp-002"),
				HostedZoneId:              aws.String("Z2345678901ABCDEFGHIJ"),
				CloudWatchLogsLogGroupArn: aws.String(PublicZoneQueryLogGroupARN),
			},
			"/hostedzone/Z4567890123ABCDEFGHIJ": {
				Id:                        aws.String("qlc-acme-corp-003"),
				HostedZoneId:              aws.String("Z4567890123ABCDEFGHIJ"),
				CloudWatchLogsLogGroupArn: aws.String(PublicZoneQueryLogGroupARN),
			},
		},
	}
})

func NewR53Fixtures() *R53Fixtures {
	return sharedR53Fixtures()
}

// Zones and records carrying the r53 posture findings.
const (
	// R53QueryLoggingOff is the public zone with no query-logging config.
	R53QueryLoggingOff = "unused-zone.example.com."

	// R53DanglingA is the A record pointing at an elastic IP the demo account
	// holds with nothing attached to it — the one target the inventory proves
	// unreachable.
	R53DanglingA = "dangling.acme-corp.com."

	// R53DanglingATarget is that record's address. It must stay an
	// UNATTACHED elastic IP in the ec2 fixture for the finding to hold.
	R53DanglingATarget = "203.0.113.10"

	// R53ForeignA is the A record pointing outside the account entirely, the
	// way a name delegated to a CDN or a partner does. Nothing in the
	// account's inventory carries the address, and absence of evidence is
	// not evidence of a dangling record, so this row carries no finding.
	R53ForeignA = "cdn.acme-corp.com."

	// R53ForeignATarget is that record's address (RFC 5737 TEST-NET-2). It
	// must stay absent from every inventory fixture.
	R53ForeignATarget = "198.51.100.50"
)

func init() {
	Register(Pin{ShortName: "r53", Rows: 6, Issues: 2, CoverageGaps: []string{"dim"}})
}
