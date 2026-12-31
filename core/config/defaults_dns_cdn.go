// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package config

func dnsCdnDefaultViews() map[string]ViewDef {
	return map[string]ViewDef{
		"r53": {
			Detail: []DetailField{
				{Path: "Id"}, {Path: "Name"}, {Path: "CallerReference"}, {Path: "ResourceRecordSetCount"},
				{Path: "DelegationSet"}, {Path: "VPCs"}, {Path: "Config"}, {Path: "LinkedService"},
			},
		},
		"cf": {
			Detail: []DetailField{
				{Path: "Id"}, {Path: "DomainName"}, {Path: "Status"}, {Path: "Enabled"}, {Path: "Comment"},
				{Path: "ARN"}, {Path: "Aliases.Items", Label: "Aliases"}, {Path: "Origins"}, {Path: "OriginGroups"}, {Path: "CustomErrorResponses"},
				{Path: "DefaultRootObject"}, {Path: "Logging"}, {Path: "PriceClass"}, {Path: "HttpVersion"},
				{Path: "LastModifiedTime"}, {Path: "DefaultCacheBehavior"},
			},
		},
		"acm": {
			Detail: []DetailField{
				{Path: "DomainName"}, {Path: "CertificateArn"}, {Path: "SubjectAlternativeNameSummaries"},
				{Path: "Status"}, {Path: "FailureReason"}, {Path: "DomainValidationOptions"}, {Path: "RenewalSummary"},
				{Path: "Type"}, {Path: "NotBefore"}, {Path: "NotAfter"},
				{Path: "IssuedAt"}, {Path: "ImportedAt"}, {Path: "InUse"}, {Path: "CreatedAt"},
				{Path: "RenewalEligibility"}, {Key: "key_algorithm", Label: "KeyAlgorithm"},
			},
		},
		"apigw": {
			Detail: []DetailField{
				{Key: "api_id", Label: "ApiId"}, {Path: "Name"},
				{Key: "protocol", Label: "Protocol"}, {Key: "endpoint", Label: "Endpoint"},
				{Path: "Description"}, {Path: "CreatedDate"}, {Path: "ApiKeySelectionExpression"},
				{Path: "RouteSelectionExpression"}, {Path: "CorsConfiguration"}, {Path: "Stages"}, {Path: "Tags"},
			},
		},
		"r53_records": {
			Detail: []DetailField{
				{Path: "Name"}, {Path: "Type"}, {Path: "TTL"}, {Path: "ResourceRecords"}, {Path: "AliasTarget"},
				{Path: "SetIdentifier"}, {Path: "Weight"}, {Path: "Region"}, {Path: "Failover"},
				{Path: "GeoLocation"}, {Path: "HealthCheckId"}, {Path: "MultiValueAnswer"},
			},
		},
	}
}
