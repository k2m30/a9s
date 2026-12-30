module github.com/k2m30/a9s/v3

go 1.26.12

require (
	charm.land/bubbles/v2 v2.2.2
	charm.land/bubbletea/v2 v2.4.2
	charm.land/lipgloss/v2 v2.1.2
	github.com/atotto/clipboard v0.1.4
	github.com/aws/aws-sdk-go-v2 v1.51.3
	github.com/aws/aws-sdk-go-v2/config v1.34.4
	github.com/aws/aws-sdk-go-v2/credentials v1.22.4
	github.com/aws/aws-sdk-go-v2/service/acm v1.56.3
	github.com/aws/aws-sdk-go-v2/service/apigateway v1.55.4
	github.com/aws/aws-sdk-go-v2/service/apigatewayv2 v1.48.4
	github.com/aws/aws-sdk-go-v2/service/athena v1.72.4
	github.com/aws/aws-sdk-go-v2/service/autoscaling v1.84.4
	github.com/aws/aws-sdk-go-v2/service/backup v1.74.4
	github.com/aws/aws-sdk-go-v2/service/cloudformation v1.90.2
	github.com/aws/aws-sdk-go-v2/service/cloudfront v1.81.2
	github.com/aws/aws-sdk-go-v2/service/cloudtrail v1.67.4
	github.com/aws/aws-sdk-go-v2/service/cloudwatch v1.79.4
	github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs v1.96.2
	github.com/aws/aws-sdk-go-v2/service/codeartifact v1.50.4
	github.com/aws/aws-sdk-go-v2/service/codebuild v1.82.3
	github.com/aws/aws-sdk-go-v2/service/codepipeline v1.59.4
	github.com/aws/aws-sdk-go-v2/service/costexplorer v1.78.4
	github.com/aws/aws-sdk-go-v2/service/docdb v1.61.4
	github.com/aws/aws-sdk-go-v2/service/dynamodb v1.76.4
	github.com/aws/aws-sdk-go-v2/service/ec2 v1.358.1
	github.com/aws/aws-sdk-go-v2/service/ecr v1.72.4
	github.com/aws/aws-sdk-go-v2/service/ecs v1.109.3
	github.com/aws/aws-sdk-go-v2/service/efs v1.55.4
	github.com/aws/aws-sdk-go-v2/service/eks v1.108.4
	github.com/aws/aws-sdk-go-v2/service/elasticache v1.68.4
	github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk v1.47.4
	github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2 v1.68.4
	github.com/aws/aws-sdk-go-v2/service/eventbridge v1.57.4
	github.com/aws/aws-sdk-go-v2/service/glue v1.181.3
	github.com/aws/aws-sdk-go-v2/service/iam v1.72.4
	github.com/aws/aws-sdk-go-v2/service/kafka v1.68.4
	github.com/aws/aws-sdk-go-v2/service/kinesis v1.60.4
	github.com/aws/aws-sdk-go-v2/service/kms v1.66.1
	github.com/aws/aws-sdk-go-v2/service/lambda v1.122.3
	github.com/aws/aws-sdk-go-v2/service/mwaa v1.52.4
	github.com/aws/aws-sdk-go-v2/service/opensearch v1.92.4
	github.com/aws/aws-sdk-go-v2/service/rds v1.139.3
	github.com/aws/aws-sdk-go-v2/service/redshift v1.75.4
	github.com/aws/aws-sdk-go-v2/service/route53 v1.76.3
	github.com/aws/aws-sdk-go-v2/service/s3 v1.119.4
	github.com/aws/aws-sdk-go-v2/service/s3control v1.84.4
	github.com/aws/aws-sdk-go-v2/service/secretsmanager v1.53.4
	github.com/aws/aws-sdk-go-v2/service/ses v1.45.4
	github.com/aws/aws-sdk-go-v2/service/sesv2 v1.83.3
	github.com/aws/aws-sdk-go-v2/service/sfn v1.55.4
	github.com/aws/aws-sdk-go-v2/service/sns v1.50.4
	github.com/aws/aws-sdk-go-v2/service/sqs v1.55.4
	github.com/aws/aws-sdk-go-v2/service/ssm v1.86.4
	github.com/aws/aws-sdk-go-v2/service/sts v1.57.4
	github.com/aws/aws-sdk-go-v2/service/transfer v1.88.4
	github.com/aws/aws-sdk-go-v2/service/wafv2 v1.91.4
	github.com/aws/smithy-go v1.33.1
	github.com/charmbracelet/x/ansi v0.12.4
	golang.org/x/sync v0.25.0
	golang.org/x/time v0.16.0
	golang.org/x/tools v0.54.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.8.3 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.18 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.21 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.21 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.21 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.33 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.11.22 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/endpoint-discovery v1.13.21 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.21 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.21.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.16.4 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.41.4 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.46.4 // indirect
	github.com/bits-and-blooms/bitset v1.30.2 // indirect
	github.com/charmbracelet/colorprofile v0.4.3 // indirect
	github.com/charmbracelet/ultraviolet v0.0.0-20261229025949-248a43a2084f // indirect
	github.com/charmbracelet/x/term v0.2.2 // indirect
	github.com/charmbracelet/x/termios v0.1.1 // indirect
	github.com/charmbracelet/x/windows v0.2.2 // indirect
	github.com/clipperhouse/displaywidth v0.11.0 // indirect
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.5.0 // indirect
	github.com/mattn/go-runewidth v0.0.34 // indirect
	github.com/muesli/cancelreader v0.2.2 // indirect
	github.com/rivo/uniseg v0.4.8-0.20261110175422-3a370411ca06 // indirect
	github.com/xo/terminfo v1.3.1 // indirect
	golang.org/x/mod v0.44.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)
