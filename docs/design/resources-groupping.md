# Resource Groups

The main menu groups the 70 resource types into 12 categories. The source of truth is the `Category` field of each type in `core/aws/catalog_*.go`.

```text
 ┌───────────────┬─────────────────────────────────────────────────────────────────────┐
 │ COMPUTE       │ EC2, ECS Services, ECS Clusters, ECS Tasks, Lambda, ASG, EBS        │
 │               │ Volumes, EBS Snapshots, AMIs, Launch Templates                      │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ CONTAINERS    │ EKS Clusters, EKS Node Groups                                       │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ NETWORKING    │ Load Balancers, Target Groups, Security Groups, VPCs, Subnets,      │
 │               │ Route Tables, NAT Gateways, Internet Gateways, Elastic IPs, VPC     │
 │               │ Endpoints, Transit Gateways, Network Interfaces, Transfer Family,   │
 │               │ VPC Peering                                                         │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ DATABASES &   │ DB Instances, S3 Buckets, ElastiCache Redis, DB Clusters, DynamoDB, │
 │ STORAGE       │ OpenSearch, Redshift, EFS, DB Instance Snapshots, DB Cluster        │
 │               │ Snapshots                                                           │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ MONITORING    │ CloudWatch Alarms, CloudWatch Log Groups, CloudTrail Trails,        │
 │               │ CloudTrail Events                                                   │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ MESSAGING     │ SQS Queues, SNS Topics, SNS Subscriptions, Elastic Beanstalk,       │
 │               │ EventBridge Rules, Kinesis Streams, MSK Clusters, Step Functions,   │
 │               │ SES Identities                                                      │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ SECRETS &     │ Secrets Manager, SSM Parameters, KMS Keys                           │
 │ CONFIG        │                                                                     │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ DNS & CDN     │ Route 53, CloudFront, ACM Certificates, API Gateways                │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ SECURITY &    │ IAM Roles, IAM Policies, IAM Users, IAM Groups, WAF Web ACLs        │
 │ IAM           │                                                                     │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ CI/CD         │ CloudFormation Stacks, CodePipelines, CodeBuild, ECR Repositories,  │
 │               │ CodeArtifact                                                        │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ DATA &        │ Glue Jobs, Athena Workgroups, Managed Airflow                       │
 │ ANALYTICS     │                                                                     │
 ├───────────────┼─────────────────────────────────────────────────────────────────────┤
 │ BACKUP        │ Backup Plans                                                        │
 └───────────────┴─────────────────────────────────────────────────────────────────────┘
```
