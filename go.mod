module github.com/k2m30/a9s/v3

go 1.26.12

require (
	charm.land/bubbles/v2 v2.2.2
	charm.land/bubbletea/v2 v2.4.1
	charm.land/lipgloss/v2 v2.1.1
	github.com/atotto/clipboard v0.1.4
	github.com/aws/aws-sdk-go-v2 v1.51.2
	github.com/aws/aws-sdk-go-v2/config v1.34.3
	github.com/aws/aws-sdk-go-v2/credentials v1.22.3
	github.com/aws/aws-sdk-go-v2/service/acm v1.56.2
	github.com/aws/aws-sdk-go-v2/service/apigateway v1.55.3
	github.com/aws/aws-sdk-go-v2/service/apigatewayv2 v1.48.3
	github.com/aws/aws-sdk-go-v2/service/athena v1.72.3
	github.com/aws/aws-sdk-go-v2/service/autoscaling v1.84.3
	github.com/aws/aws-sdk-go-v2/service/backup v1.74.3
	github.com/aws/aws-sdk-go-v2/service/cloudformation v1.90.1
	github.com/aws/aws-sdk-go-v2/service/cloudfront v1.81.1
	github.com/aws/aws-sdk-go-v2/service/cloudtrail v1.67.3
	github.com/aws/aws-sdk-go-v2/service/cloudwatch v1.79.3
	github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs v1.96.1
	github.com/aws/aws-sdk-go-v2/service/codeartifact v1.50.3
	github.com/aws/aws-sdk-go-v2/service/codebuild v1.82.2
	github.com/aws/aws-sdk-go-v2/service/codepipeline v1.59.3
	github.com/aws/aws-sdk-go-v2/service/costexplorer v1.78.3
	github.com/aws/aws-sdk-go-v2/service/docdb v1.61.3
	github.com/aws/aws-sdk-go-v2/service/dynamodb v1.76.3
	github.com/aws/aws-sdk-go-v2/service/ec2 v1.358.0
	github.com/aws/aws-sdk-go-v2/service/ecr v1.72.3
	github.com/aws/aws-sdk-go-v2/service/ecs v1.109.2
	github.com/aws/aws-sdk-go-v2/service/efs v1.55.3
	github.com/aws/aws-sdk-go-v2/service/eks v1.108.3
	github.com/aws/aws-sdk-go-v2/service/elasticache v1.68.3
	github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk v1.47.3
	github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2 v1.68.3
	github.com/aws/aws-sdk-go-v2/service/eventbridge v1.57.3
	github.com/aws/aws-sdk-go-v2/service/glue v1.181.2
	github.com/aws/aws-sdk-go-v2/service/iam v1.72.3
	github.com/aws/aws-sdk-go-v2/service/kafka v1.68.3
	github.com/aws/aws-sdk-go-v2/service/kinesis v1.60.3
	github.com/aws/aws-sdk-go-v2/service/kms v1.66.0
	github.com/aws/aws-sdk-go-v2/service/lambda v1.122.2
	github.com/aws/aws-sdk-go-v2/service/mwaa v1.52.3
	github.com/aws/aws-sdk-go-v2/service/opensearch v1.92.3
	github.com/aws/aws-sdk-go-v2/service/rds v1.139.2
	github.com/aws/aws-sdk-go-v2/service/redshift v1.75.3
	github.com/aws/aws-sdk-go-v2/service/route53 v1.76.2
	github.com/aws/aws-sdk-go-v2/service/s3 v1.119.3
	github.com/aws/aws-sdk-go-v2/service/s3control v1.84.3
	github.com/aws/aws-sdk-go-v2/service/secretsmanager v1.53.3
	github.com/aws/aws-sdk-go-v2/service/ses v1.45.3
	github.com/aws/aws-sdk-go-v2/service/sesv2 v1.83.2
	github.com/aws/aws-sdk-go-v2/service/sfn v1.55.3
	github.com/aws/aws-sdk-go-v2/service/sns v1.50.3
	github.com/aws/aws-sdk-go-v2/service/sqs v1.55.3
	github.com/aws/aws-sdk-go-v2/service/ssm v1.86.3
	github.com/aws/aws-sdk-go-v2/service/sts v1.57.3
	github.com/aws/aws-sdk-go-v2/service/transfer v1.88.3
	github.com/aws/aws-sdk-go-v2/service/wafv2 v1.91.3
	github.com/aws/smithy-go v1.32.1
	github.com/charmbracelet/x/ansi v0.12.2
	golang.org/x/sync v0.25.0
	golang.org/x/tools v0.54.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.8.2 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.17 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.20 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.20 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.32 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.11.21 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/endpoint-discovery v1.13.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.20 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.21.2 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.16.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.41.3 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.46.3 // indirect
	github.com/bits-and-blooms/bitset v1.30.2 // indirect
	github.com/charmbracelet/colorprofile v0.4.3 // indirect
	github.com/charmbracelet/ultraviolet v0.0.0-20261216112014-4a8c41abade1 // indirect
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
