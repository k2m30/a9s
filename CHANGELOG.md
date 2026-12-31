# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [3.63.1] - 2026-12-31

### Fixed

- The ECS tasks of a secret no longer read `(0)` when AWS answers
  `ClientException` for the task definition of a task, which it also does for a
  role without permission. The row reads as not known, or keeps a `+`, and the
  error log names the failed read.

## [3.63.0] - 2026-12-31

### Added

- The detail of a Glue job shows its arguments, connections, timeout and
  security configuration.
- The detail of an Airflow environment shows its network and Airflow options.
- The detail of an Athena workgroup shows its configuration.
- The detail of a Redshift cluster shows its pending changes, parameter groups
  and security groups.
- The detail of a VPC endpoint shows its DNS names and last error.
- The detail of a DB instance shows its pending changes and parameter groups.
- The detail of a CloudWatch alarm shows its extended statistic and the queries
  of a metric-math alarm.
- The detail of an OpenSearch domain shows its access policy, the change in
  progress and its software update state.
- The detail of a CloudFormation stack shows its template.
- The detail of a Step Functions state machine shows its definition.
- The detail of an S3 bucket shows its CORS and lifecycle rules.
- The detail of an EC2 instance says why it stopped.
- The detail of a Lambda function says why it is not active.
- The detail of a KMS key shows its key policy and, for a key that can rotate,
  whether rotation is on, its period and the next rotation date.
- The detail of a pipeline shows its stages and actions with their
  configuration, its role, artifact store, triggers and variables.
- The detail of a cluster snapshot, DocumentDB or RDS, shows which accounts can
  restore it.
- The detail of an RDS DB snapshot shows which accounts can restore it.
- The detail of a CodeArtifact repository shows its upstreams, external
  connections and permissions policy.
- The detail of a Kinesis stream shows its open shards, retention, consumers
  and encryption.
- The detail of an ECR repository shows its lifecycle policy and its
  repository policy.
- The detail of a VPC shows whether DNS resolution and DNS host names are on.
  This needs one more read permission, `ec2:DescribeVpcAttribute`, in
  `docs/iam-policy.json`.
- The detail of a CloudTrail trail shows its event selectors and last delivery
  time. This needs one more read permission, `cloudtrail:GetEventSelectors`, in
  `docs/iam-policy.json`.
- A detail page shows a text value of several lines, such as user data, on one
  row for each line as written, and copy gives the whole text.
- The detail of an API Gateway shows its stages with deployment, throttle,
  access log and variables.
- The detail of a Redis replication group shows the engine version, parameter
  group, maintenance window, subnet group and security groups of its first
  member cluster.
- The detail of an MSK cluster shows the broker addresses a client connects to.
  This needs one more read permission, `kafka:GetBootstrapBrokers`, in
  `docs/iam-policy.json`.
- The detail of a DynamoDB table shows the window it can be restored to and its
  resource policy.
- The detail of a Secrets Manager secret shows its resource policy, never its
  value.
- The detail of a CloudFront distribution shows its default root object, access
  logging, custom error pages and origin groups.
- The detail of a launch template shows the user data its default version runs
  at boot, decoded.
- The detail of an ECR image names the 50 worst vulnerabilities of its scan,
  with package and, under enhanced scanning, whether a fix exists, and how many
  more there are.
- The detail of an ECS service shows what its deployment runs: the containers
  of its task definition with image, command, health check, ports and log
  configuration, the task and execution roles, CPU, memory and volumes.
- The detail of an ECS task shows what it was told to run, from its task
  definition revision: containers, task and execution roles and volumes. A
  stopped task shows it too.
- The same for a task opened from its ECS service.
- The detail of a Step Functions execution shows its error, cause, input,
  output and redrive status. This needs one more read permission,
  `states:DescribeExecution`, in `docs/iam-policy.json`.
- The detail of an SNS subscription shows its filter policy and scope, raw
  message delivery and redrive policy.
- The same for a subscription opened from its SNS topic.
- The detail of an ACM certificate shows the validation record and status of
  each domain, why issuance failed and the state of its renewal.
- The detail of a WAF web ACL shows its default action and its rules in
  priority order, each with action and statement.
- The detail of an SES identity shows its DKIM status and tokens, its MAIL FROM
  domain and why verification failed.
- The detail of an Auto Scaling group shows its lifecycle hooks and its newest
  instance refresh. This needs one more read permission,
  `autoscaling:DescribeInstanceRefreshes`, in `docs/iam-policy.json`.
- The detail of a load balancer shows its attributes, among them the idle
  timeout and the access log setting.
- The detail of an EFS file system shows its mount targets by zone with their
  state and address, and its file system policy.
- The detail of a Route 53 hosted zone shows its name servers and, for a
  private zone, the VPCs that see it.
- The detail of an Elastic Beanstalk environment shows the settings and
  environment variables it runs with, by namespace.
- The detail of a backup plan shows its rules: schedule, vault, lifecycle and
  copy actions.
- The detail of a target group shows its drain delay, slow start and
  stickiness. This needs one more read permission,
  `elasticloadbalancing:DescribeTargetGroupAttributes`, in
  `docs/iam-policy.json`.

### Changed

- Opening a detail asks AWS once for one thing: the detail, its row check and
  its related rows share every equal read, for every service. A pipeline is
  read once for its nine related rows, not nine times. Ctrl+R reads again.
- A choice AWS states only by which member is present, such as a WAF action
  `Block` or `Allow`, reads as that name in the detail and YAML views. It was
  left out. A binary value that is text reads as the text.
- The detail view shows every value the role can read. It no longer shortens a
  value that looks like a credential, on any resource type; the finding that a
  credential sits in plain text stays.
- A detail row whose value AWS refused to return, throttled or did not return
  in time reads `not read:` with the cause. It showed `-`, the same as a value
  that is not configured. The other values of the detail stay on the page, and
  the error log names every read that failed, not only the first.
- The S3 bucket detail reads the policy, CORS and lifecycle configuration at
  the same time.
- The detail of an IAM policy shows the document of the listed default version
  when `GetPolicy` is refused. It showed no document.
- The related panel counts a target that a resource names only when the target
  exists. A Lambda function whose role was deleted, or a snapshot whose volume
  was deleted, reads a dimmed `(0)`; it read `(1)` and Enter opened an empty
  list. A target that could not be read keeps the `+` and its error.
- When a resource names a target whose list is not loaded yet, the related panel
  reads the target by its ID to see whether it exists. For a type with no read
  by ID, it reads the first page of the list.

### Fixed

- Ctrl+R on a detail keeps the findings and columns a background check found
  after the detail opened, and does not bring back what a check cleared.
- A Transfer agreement shows a certificate warning once, and drops it on Ctrl+R
  after the certificate is renewed. It also says when a profile or certificate
  was not read.
- A detail value that a refresh could not read says so instead of showing the
  value of the earlier read.
- The settings, posture checks and related rows of a Beanstalk environment use
  the deployed configuration only, never a pending or failed change, and an
  answer AWS leaves empty for a role without access is reported.
- A Beanstalk environment with several scheduled actions shows the settings of
  each.
- API stages and EFS mount targets read only in part are marked as such.
- The detail of a group's inline policy shows its document.
- The detail of an ECS service with an external deployment controller shows the
  containers of its primary task set.
- The detail of a web ACL shows the Firewall Manager rule groups.
- A standard Step Functions execution of a state machine named `express` shows
  its input and output.
- The detail of an ECR image shows the status, counts and findings of the same
  scan.
- A slow related check no longer replaces the count of a newer one, and a
  related list read in part reports its error.
- A switch of profile or Region stops the reads of the open detail.
- The web detail prints each Attention heading once.
- Copy of a value of several lines keeps its last line breaks.
- a9s no longer calls `kms:DescribeKey` for a predefined alias
  (`alias/aws/sqs`). On an alias that has no key yet, that call makes AWS KMS
  associate one, and a9s only reads.
- A related row that reads `(0+)` because its target is on a page not loaded yet
  shows the target when Load More brings that page. The list stayed empty when
  the target's name is not on the source's own row, as for the CodeBuild project
  of a pipeline.
- A related row counts only what Enter opens, also when AWS itself answered with
  the target. The VPCs and subnets of a transit gateway, the VPCs of a private
  hosted zone, the zones of a VPC endpoint, the security groups of an Auto
  Scaling group, the buckets and rules of a stack, the certificates of a load
  balancer and the sources and consumers of an event source mapping counted IDs
  that have no row. The answer no longer depends on which lists are loaded.
- A related row shows the error when AWS refuses `GetTopicAttributes`,
  `GetWorkGroup`, `GetBackupPlan`, `ListScramSecrets` or the launch template of a
  node group. It was blank, and the error log had no entry. A refused
  `DescribeTaskDefinition` or tag read is in the error log too.
- A refused call that lists nothing, such as `kms:ListAliases` or
  `ec2:DescribeInstanceStatus`, no longer changes a related count, and it is in
  the error log.
- The roles, users and groups of an IAM policy stay on the row when a later page
  fails, with a `+` and the error.
- A related row no longer reads `(0)` from a network interface list that lacks
  the interfaces AWS manages.
- A Lambda function's secrets are found by a partial ARN and in the Region the
  ARN names.
- An ECS task on an ECS Anywhere instance reads `(0)` EC2 instances, not `(0+)`.
- The list a related row opens no longer shows a resource of this account that
  has the same name as the target in another account.
- The KMS key of a pipeline's artifact store in another Region is looked up in
  that Region when the store gives a key ID alone.
- The volume of a snapshot stays a link when the volume list is loaded in part.
- A related row with a `+` reports every refused read behind it, as for the node
  groups of an EKS cluster, the domains of an API, the logging configuration of
  a CloudFront distribution, the listeners of a load balancer, or a list whose
  first page came back in part. Many rows showed a `+` and no reason.

## [3.62.0] - 2026-12-30

### Changed

- Lists, related panels and row checks that need one AWS call per item make up
  to 8 of those calls at a time, on every type, in the order AWS listed the
  items. EKS clusters and node groups, IAM policies, DynamoDB tables, SQS
  queues, Transfer servers and the other lists that read each row separately
  open faster in an account with many of them.

### Added

- A web ACL that protects only a tenant of a multi-tenant CloudFront
  distribution is no longer reported as not associated with any resource, and
  the web ACL and the distribution show each other in the related panel. This
  needs two more read permissions, in `docs/iam-policy.json`:
  `cloudfront:ListDistributionTenants` and
  `cloudfront:ListDistributionTenantsByCustomization`.

### Fixed

- The EC2 list says when AWS refused `DescribeInstanceStatus`, the ECR image
  list when it refused the scan findings, and the Backup plan list when it
  refused a plan's selections. The lists showed no error.
- A check whose list of items stopped at the page limit or failed on a later
  page gives the verdict the pages it read decide, and says what stopped it
  for the rest. An IAM user whose access key or MFA device was read, a load
  balancer listener, a VPC flow log and the like no longer lose their verdict,
  and an item on a page that was not read is no longer taken as absent.
- Inline IAM policies on a group page that was read stay in the list when a
  later page fails.
- A web ACL with no logging configuration found names each log scope that could
  not be read, as in `wafv2:GetLoggingConfiguration for SECURITY_LAKE denied`.
  It named the first failed call only, and no scope.
- An image whose scan findings were read in part shows them as a lower bound
  (`3+C`) with its critical or high finding. It showed `?` and no finding.
- "Open routes" and "Open methods" of an API show `N+` when some routes or
  deployments were not read, and an open method of a REST API stays reported
  when another of its deployments cannot be read.
- A related row found before a later page of its list failed stays in the
  related panel, as a lower bound: the EventBridge rules of an SQS queue, the
  secrets of an MSK cluster and the nodes of an EKS cluster.
- A lookup of more than 1,000 EC2 instances, images, snapshots or network
  interfaces keeps the ones it got when one of its calls fails, and the
  EventBridge rule list keeps the rules it read when a later page fails.
- In the demo, node groups keep the same order on every load.
- Rows no longer stay unchecked because a9s itself sent AWS more requests than
  the account's quota allows. Every call, retries included, now waits for its
  place in the request quota AWS documents for it, per account and Region. A
  background check of 50 Lambda functions sent up to 48 requests in a second to
  operations that allow 15.
- A read you wait for goes before the queued calls of a background check.
- A background check has 60 s instead of 10 s, the time 50 rows take at the
  slowest quota, 1 request a second.
- The web ACL check stops at the first resource type that has an association,
  so an ACL on a load balancer takes one call instead of eight.
- A web ACL that protects only an Amplify application or an Elastic Load
  Balancing proxy is no longer reported as not associated with any resource.
  The check needs three more read permissions, in `docs/iam-policy.json`:
  `amplify:ListResourcesForWebACL`, `amplifygen3:ListResourcesForWebACL` and
  `elasticloadbalancing:ListProxyWafAssociations`.
- A CloudFront web ACL is no longer reported as not associated with any
  resource when its list of distributions was not read to the end.
- A service log or invocation log that takes longer to search than a read has
  time for shows the lines it read, with Load More, instead of an error. Load
  More no longer skips lines when several log groups are busy in the same
  millisecond.
- Ctrl+R on a list stops the background check it replaces, so the new check
  gets the whole request quota.
- A row check that ran out of time when you opened the row runs again the next
  time you open it, also when AWS denied another of its calls.
- A check that is slow or gets no answer no longer keeps the other checks of
  its type from running: with 50 web ACLs, the logging and rules checks answer
  on every row while the association check waits, and S3 buckets whose endpoint
  does not answer leave the other buckets checked.
- A row check you opened ends after 10 s even when it needs a setting that a
  background check is still reading.
- Load More on the invocations of a Lambda function in a shared log group no
  longer skips or repeats invocations when new log streams start.
- In the web UI, a type whose background check takes a minute no longer holds
  up the badges of the types after it.
- In the web UI, a detail read that gets no answer ends after 10 s, as in the
  terminal. It held the row check and the related panel behind it.

## [3.61.0] - 2026-12-28

### Fixed

- After a profile switch the Cost Explorer screen shows the new profile's
  numbers, at its root frame. It kept the old profile's numbers and drill
  frame, also when it was under the help or identity screen at the switch.
  After a Region switch it returns to its root frame.
- After a profile or Region switch, a resource list on the stack shows the
  new pair's rows when the operator returns to it. A detail, YAML, JSON,
  child list or revealed secret of a resource read before the switch, and a
  list opened from such a resource, are closed; the operator lands on the
  nearest list, read again.
- In the web UI, Enter or a click on a profile or Region selector item
  switches to it. It did nothing.
- In the web UI, the header and the page title name the new profile and Region
  after a switch. They kept the old ones until the page was reloaded.
- A read started while a profile or Region switch connects no longer shows
  the old pair's rows, caller or spend under the new pair's name, nor saves
  them in the new pair's cache. The screen is read when the pair connects.
- When a switch fails, the message says so for its full time. The next
  completed read or scan cleared it. If no pair ever connected, the open
  screen shows the connect error; it stayed on `Loading...`.
- When a switch fails, rows of the pair that did not connect are no longer
  shown or saved as the restored pair's.
- In the web UI, the message of a profile or Region switch ends by itself, as
  in the terminal. It stayed until the next action.
- A Cost Explorer refresh that fails while the anomaly read is running shows
  its error. The old numbers looked current.
- A lookup started before a switch no longer opens the old pair's resource
  after it.
- With two Cost Explorer screens open, both show the new profile's numbers
  after a switch. The lower one stayed on `Loading...`.
- In the web UI, a list or Cost Explorer screen switched or refreshed while
  its earlier read is still running no longer stays on `Loading...`.
- In the web UI, a profile or Region switch and Ctrl+R on the menu answer at
  once and the menu fills in as the types answer. The page was frozen until
  every type was read.
- An identity read that fails while help covers the identity screen shows its
  error on return, not a spinner.
- In the terminal, a list whose read failed and that holds no rows shows the
  error. It said `No resources found`.

## [3.60.1] - 2026-11-30

### Fixed

- A row that could not be inspected names each cause once. An IAM user whose
  login-profile and MFA reads both failed read `not inspected:
  GetLoginProfile, ListMFADevices, GetLoginProfile`; it reads `not inspected:
  GetLoginProfile, ListMFADevices` now, and its sentence names each call once.
- A read AWS refused the browsing role names the missing permission and the
  fix. A refused login-profile read reads `not inspected: iam:GetLoginProfile
  denied`, and its sentence says to grant `iam:GetLoginProfile` to the role
  a9s browses with, then press Ctrl+R on the list. It no longer says a9s got
  no usable answer.
- A KMS key whose key policy keeps the browsing role out reads `details
  denied` in yellow, like a denied describe on every other type, and the
  denial is counted as a failed call. It read `access denied
  (kms:DescribeKey)` in red and counted as a broken key.
- The Status cell of a row with nothing wrong is blank on every type. An
  associated Elastic IP read `attached`, a target group `3/3 healthy` or `no
  targets`, a Lambda invocation `ok` and an SNS subscription `confirmed`. The
  value stays in the detail, and the list filter still finds it
  (`/attached`, `/healthy`).
- A CodeBuild project, a Glue job and a Step Functions state machine take
  their newest build, run or execution's own words and colour when it is
  not done yet or was stopped: `in progress` or `running` in yellow,
  `stopped (cancelled)` or `aborted` in grey, `<status> (unrecognised)` in
  yellow. They kept their colour and only a CodeBuild project showed the
  word. A newest item that succeeded leaves the row blank, as before.
- An AWS error or failure code reads as AWS wrote it: a failed CloudTrail call
  reads `failed: PolicyNotFoundException` (it read `failed: policy not found
  exception`), its OUTCOME column the same code, an Airflow environment's last
  update Error Code row, an ECS task's `stopped: TaskFailedToStart`, the
  EKS cluster and node group health issue codes, a target's health reason
  in its Reason column (`Target.FailedHealthChecks`, it read `failed health
  checks`) and a Lambda function's state reason codes in the detail. A
  target's Health cell reads its state (`unhealthy`, `draining`) and no longer
  repeats the reason.
- A row the time limit stopped reads `not inspected: stopped at the time
  limit`; it read `stopped at the Wave 2 deadline`.
- The network interface list loads in a Region that does not know
  `IncludeManagedResources` (it answered `UnknownParameter` and the list
  failed); it is read again without the parameter, and its count reads as a
  lower bound since AWS-managed interfaces may be missing. The Network
  Interfaces panel of a DB instance, an Elastic IP and a NAT gateway loads
  there too.
- An IAM user's MFA reads `Yes` or `No`, and `-` for a user with no console
  password; it read `true`, `false` and `n/a`. An SNS subscription's
  Confirmed reads `Yes` or `No`; it read `yes`, or the state word (`pending`)
  the Status cell already gives. An EKS cluster's private endpoint is stored
  as `private`, no longer as a lowercase `no`.
- An Attention row that states yes or no reads `Yes` or `No` like the list
  column of the same fact: a DB instance's `Multi-AZ: No`, a public AMI's or
  EBS snapshot's `Public: Yes`.
- A value the background check read and found absent reads `-`, where it
  read blank like a value not yet read: the Last Used of a role never used,
  the Last Event of a log group with no streams. A value it has not read is
  blank in the list and in the detail alike, and the row's not-inspected
  mark says why: a role whose GetRole was refused read blank in the list and
  `-` in the detail's RoleLastUsed row.
- A failed background check or related-panel read names the work in plain
  words: `background check of ec2 i-0123456789abcdef0: …` and `related panel
  sg: …`, where it read `enrich ec2 …`, `related-fetch: …` and `related sg:
  …`. The menu's progress reads `[background check k/N]`; it read
  `[enriching k/N]`. A fault in a9s itself (a detail view opened with no
  session, a check that declares nothing to read) reads `a9s fault: …;
  report it with this line` instead of an internal message.
- KMS keys reached by ID (a related-panel drill): a key ID AWS reports not
  found is dropped without an error, and a key whose DescribeKey answered
  without metadata or failed for any reason but a denial reads `details
  unavailable` instead of being left out.

## [3.60.0] - 2026-11-30

### Changed

- Every column of a time, an age, a size, a duration, a count or a yes/no
  value reads one way on every screen, and sorts by its value:
  - A time reads `2026-04-07 14:02` (UTC) everywhere, in the list and the
    detail. Secrets' Last Accessed and Last Changed, which read the day
    alone, and CloudTrail's TIME column, which read `Apr 07 14:02:11`, read
    the same way now.
  - A size reads on one 1024 scale up to TB: an S3 object of 1 KiB reads
    `1 KB` like a log group of the same size, and 1 TiB reads `1 TB`, not
    `1024.0 GB`. A Lambda invocation's Memory column is the memory used
    (`137 MB`).
  - A duration reads `250ms`, `9s`, `2m 5s`, `1h 4m` or `3d 2h`. A Step
    Functions execution or a CodeBuild build still running shows `-` until it
    ends. A Lambda invocation's billed, init and restore durations read as
    durations, and a Lambda function's code size as a size.
  - A yes/no value reads `Yes` or `No` on every type: a Lambda invocation's
    Cold Start, an SQS queue's DLQ, a VPC's Flow Logs, a subnet's Auto Public
    IP, a transit gateway's Auto Accept and the CloudFormation flags.
  - A log group's Last Event is worked out from the event's time when the
    list is drawn, so a list replayed from the cache an hour later reads an
    hour older.
  - Sorting a duration, size, count, time or age column orders the rows by
    the value: a 10-minute execution sorts after a 2-minute one, and a 10 GB
    Athena cost cap before a 2 TB one. Every numeric column (ports, sizes,
    capacities, counts of members, targets or versions) sorts by number, and
    a lower bound such as `150+` sorts just above `150`. A text column sorts
    as text.
  - A time, size, duration, count or yes/no value that a row does not have
    reads `-`: an S3 prefix's size, a workgroup with no cost cap, a stack
    never updated, a user who never signed in with a password.
- Text is shown as AWS wrote it: an S3 object key or an SSM parameter named
  `true`, `false` or like a timestamp is no longer rewritten. An AMI's
  creation and deprecation times and a Lambda's last modified time read as
  times.
- A NAT gateway's failure code reads as AWS wrote it
  (`InsufficientFreeAddressesInSubnet`), in the list and the detail, and so
  does an ECS task's stop code (`TaskFailedToStart`), a CodeBuild compute
  type, and an encryption, protocol or log-format name (`KMS`, `TLS`,
  `JSON`). An ECS task's Health
  reads in words (`healthy`), and every AWS enum in the detail reads in the
  same words as its list cell.
- A column an operator adds to a view file with a `path:` reads that value by
  its SDK type: a time as a time and sorted by time, an AWS enum in words.
- `sort_key` is no longer a view-file column setting; a column sorts by its
  own value.
- An IAM user's Password Last Used shows its time in the detail; it was
  masked as if it were a password.
- The disk cache is fetched again once after the upgrade: files of the
  earlier format are not read.

- An ECS task definition revision is read once for the task list and its
  background check, and the Region's instance metadata defaults once for
  launch templates and Auto Scaling groups; image metadata is read only for
  launches those defaults leave undecided.

- IAM roles, users and groups are judged "administrator" from the policy
  documents they hold, not from the name of one AWS-managed policy:
  - A role, user or group holding a customer-managed or inline policy that
    allows every action on every resource now reports "has an administrator
    policy", as the policy list already did for that policy. A user also
    reports it when one of its groups holds such a policy, and the detail
    names the group. `PowerUserAccess` still does not count.
  - A user or group whose policies grant a privilege-escalation combination
    now reports "policy allows privilege escalation", and a role reports
    "attached policy allows privilege escalation" for an attached managed
    policy (an inline one is still "inline policy allows privilege
    escalation"). `PowerUserAccess` grants `lambda:UpdateFunctionCode`, one
    of those combinations, so its holders now show it.
  - The policies of a role, user or group are read together, as IAM reads
    them: a combination split across a user's own policy and one of its
    groups' is reported, and `AdministratorAccess` beside a policy that
    denies `iam:*` is no longer "administrator".
  - A permissions boundary caps the verdict: "administrator" needs the
    boundary to allow everything too, and a privilege-escalation combination
    counts only when the boundary allows each of its actions.
  - A role shows one privilege-escalation finding: "inline policy allows
    privilege escalation" when the combination needs an inline policy,
    "attached policy allows privilege escalation" otherwise, and neither
    beside "has an administrator policy".
  - The role's policy list judges each policy from its document, whoever
    owns it: a customer-managed `Allow * on *` reads "administrator
    access", and a policy granting an escalation combination reads "broad
    power access".
  - A policy document, a policy list or a permissions boundary that cannot be
    read marks the role, user or group not inspected and names the refused
    call, instead of reading as clean.
  - Each policy document is read once per session, however many principals
    hold it, and the policy list reads the same copy. A group's policy lists
    are read once per session for the group and all its members.
- A web ACL with no rules reports "web ACL has no rules" only when its
  default action is Allow; with Block it stops every request and reports
  nothing.
- A VPC shared into the account from another account (AWS RAM) no longer
  reports "no active VPC flow logs": only its owner can create one.
- A policy used only as a permissions boundary no longer reports
  "unattached, no roles/users/groups use it".
- A default security group whose only rule is the egress AWS creates in a
  dual-stack VPC (all traffic to `0.0.0.0/0` and `::/0`) no longer reports
  "default group allows traffic".
- Drill-down lists read their status the same way top-level lists do: Glue
  job runs, Step Functions executions and execution history, CodeBuild
  builds, pipeline actions, CloudFormation events and resources, Auto
  Scaling activities, target health, ECS service tasks, Transfer agreements
  and RDS and DocumentDB snapshots. A healthy row's Status cell is blank, a
  status a9s does not know reads "`<status>` (unrecognised)" instead of
  passing as healthy, and every in-flight or cancelled item reads alike:
  - A running Step Functions execution, a pending redrive, a scaling
    activity still in progress, a pipeline action in progress and a target
    still on its first health checks now show as in progress, in yellow.
  - A cancelled item is grey on every kind: an aborted Step Functions
    execution (was red) and a cancelled scaling activity (was yellow). An
    abandoned pipeline action and an unused target read the same way.
  - A stack resource or event in a rollback status (`ROLLBACK_COMPLETE`,
    `UPDATE_ROLLBACK_COMPLETE`, ...) is red like the stack in that status,
    and one being deleted reads "delete in progress".
  - An execution-history event reads the event type's own words; the
    invented "active", "pending" and "succeeded" are gone. An aborted event
    is grey instead of red.
  - A target in `unhealthy.draining` is red like an unhealthy target and
    counts as unhealthy in its target group. A target whose health checks
    are disabled (`unavailable`) is grey.
  - A snapshot being deleted reads "deleting", one already deleted is grey,
    and `modifying`, `rebooting` and `resetting-master-credentials` read as
    in progress.
  - A Step Functions execution, history event, stack resource or scaling
    activity that AWS reports with no status reads "no status
    (unrecognised)".
- The Last Run cell of a Glue job and a state machine, and the Status cell
  of a CodeBuild project, show the same words the newest run's own row shows
  ("running", "in progress"), blank when it succeeded; "OK" and "FAILED 3h
  ago" are gone. The parent turns red only when that run failed, and its
  Status cell then reads "latest run failed" and its siblings; a run still
  going, stopped or aborted leaves the parent's colour as it was.
- A list refresh keeps the cells a background check wrote (a CodeBuild
  project's newest build, a target group's health count) until the next
  check answers, also when the refresh could not read every resource.
- A pipeline's failed-stage finding names the action that failed, when one
  did; a stage failed by a stage condition is still reported.
- A finding now shows only on the kinds of resource that can have its defect,
  and each resource page lists the kinds a finding applies to:
  - Glue: a Ray job no longer reports "no security configuration" (AWS Glue
    security configurations are not supported in Ray jobs). Python shell and
    Ray jobs no longer report "continuous logging off", which is a Spark
    setting. "Job bookmarks: not encrypted" shows only for Spark ETL jobs,
    the only kind with job bookmarks, and a Ray job's security
    configuration is not read.
  - SSM: "not modified in over 365 days" shows only for `SecureString`
    parameters.
  - RDS: an instance in a DB cluster (Aurora, DocumentDB, Neptune, or a
    Multi-AZ DB cluster of `mysql` or `postgres`) no longer reports
    deletion protection off, no automated backups or single-AZ, because the
    cluster owns those settings.
  - CloudWatch Logs: a log group whose class is not Standard (Infrequent
    Access, which AWS starts to report as `ESSENTIALS` in December 2026, or
    Delivery) is not checked for metric filters, and its log events view is
    not offered, because AWS does not support either for that class. A
    Delivery log group no longer reports "retention: never expire", because
    AWS fixes its retention.
  - KMS: a multi-Region replica key no longer reports "key rotation
    disabled"; AWS sets rotation on the primary key only.
  - ELB: "Access Logs: disabled" shows for a load balancer with a listener
    AWS logs (HTTP or HTTPS on an Application Load Balancer, TLS on a
    Network Load Balancer).
- CloudWatch Logs: the Retention cell and the detail of a Delivery-class log
  group read "fixed by AWS" instead of "never expire". The detail shows the
  Retention value the list shows.
- KMS: the detail of a multi-Region key shows its key type (primary or
  replica). In `--demo` the replica key that is being created is a replica.
- `--demo` shows a stopped ECS task whose last health check failed, an
  Application Load Balancer with access logs off, a Spark Glue job without a
  security configuration, and a Python shell Glue job whose security
  configuration leaves encryption off.
- A secret with several posture defects shows each of them. Before, a secret
  nobody reads, with rotation off and a year-old value, showed only
  "dormant".

- A view file in `~/.a9s/views/` now follows the version of a9s you run, and your edits to it are merged with the new defaults instead of freezing the file. Each generated file records a hash of every column and detail field it was generated with. A column or field you did not touch takes the new version's value or disappears with it, a new one appears, and a column or field you changed, added or removed stays the way you left it, in your order if you reordered. When a new version changes something the file takes, the first start rewrites it with the merged result and drops its comments; other starts leave it as it is. An empty section (`list: {}`) removes every generated item from the file; a list with no columns is shown with the built-in columns. On the first start, a file an earlier version generated (it has a `generated:` line and no hashes) is replaced by the file this version generates, including any edits you made to it; make them again in the new file. A file without a `generated:` line is yours and is never rewritten.
- Each resource status now has one meaning on every type. A status AWS
  reports that a9s does not know shows as `<status> (unrecognised)` and is a
  warning; before, such a row looked healthy.
- A healthy row has an empty Status cell on every type with a lifecycle
  status, and the detail view's Status row shows the value AWS reported, not
  the finding text.
- A resource that is failed but still exists keeps its posture findings next
  to its status: a CloudFormation stack in `UPDATE_FAILED` or
  `UPDATE_ROLLBACK_FAILED`, a failed MSK cluster, an RDS instance or cluster
  that is backing up, modifying or stopped, a Redshift cluster with full
  storage, and so on. A resource that is being deleted, deleted, or waiting
  for its deletion shows only its status and gets no extra reads.
- A CloudFormation stack's "recent resource failure" counts only failures of
  its latest operation. A failure that an earlier operation recovered from is
  no longer reported.
- New status findings: CloudFormation `DELETE_IN_PROGRESS` and
  `DELETE_FAILED`, RDS instance and cluster `deleting`, DynamoDB
  `REPLICATION_NOT_AUTHORIZED`, EFS `deleted`, EBS `deleted`, VPC `deleting`,
  KMS `Creating` and `Updating` (a warning, not broken), and the Lambda states
  `Deactivating`, `Deactivated`, `ActiveNonInvocable` and `Deleting`. Redshift
  `paused`, `final-snapshot`, `rotating-keys`, `updating-hsm`,
  `cancelling-resize` and the resize statuses no longer show an empty cell.
  An OpenSearch domain that is `Creating` shows `creating`, and one that is
  `Modifying`, upgrading its engine or updating its service software shows
  that a change is in flight. An ECS task that is `DELETED` shows `deleted`.
  An EBS snapshot state a9s does not know shows as unrecognised, and a
  snapshot in the Recycle Bin is no longer checked for public sharing or a
  deleted source volume.
- An ECS task that stopped with a failing stop code shows that stop code
  next to `stopped`, and an ECS service that is draining or inactive no
  longer also reports its running-task count.
- The EC2 Status cell no longer puts `!` or `~` in front of `running`; the
  Health column shows the status checks.
- The security group detail view no longer has a Risk Summary row; the same
  text is in its Attention section.
- A CloudFormation stack in `DELETE_FAILED` is a failed stack that still
  exists: it keeps its "credential in stack outputs" finding and its recent
  resource failure, which names the resource that blocked the delete. Neither
  it nor a stack in `REVIEW_IN_PROGRESS` reports termination protection off.
- A VPC peering connection that is `rejected` or `failed` gets no route
  checks, like an `expired` or `deleted` one.
- A Redshift cluster that is paused, creating or otherwise not available
  shows its status only, without an extra `unavailable` or `failed` from its
  availability; a paused cluster reads dim.
- An Elastic Beanstalk environment shows `health: grey` only when it is
  `Ready`, and red or yellow health only when it is ready or an operation is
  running.
- An Auto Scaling group in `Delete in progress` shows its failed scaling
  activity, which says why the delete is stuck.
- The list filter matches the status AWS reports, so `/running` finds the
  running EC2 instances even though their Status cell is empty.
- A row whose details could not be read keeps its status field empty; its
  Status cell shows `details denied` or `details unavailable` from its
  finding.

- The menu issue count for ECR, launch templates and Transfer Family no longer includes the scan-on-push, IMDSv1, volume-encryption and security-policy warnings. These checks now need an extra read, and warnings from those reads colour the row without raising the menu count, as for every other type.
- A KMS key, SQS queue, SNS topic, Lambda function, ECR repository, EFS file
  system or CodeArtifact repository whose policy names a principal in another
  AWS account now shows a `~` "… policy grants another account" warning with
  an `Accounts` row, as secrets and DynamoDB tables already did. When the
  session cannot tell which account is yours and the ARN names none, the row
  reads "not inspected: own account unknown".
- A grant to `"*"` or to a service principal that a condition scopes to one
  account (`aws:PrincipalAccount`, `aws:SourceAccount`, `aws:SourceOwner`,
  or the account in `aws:SourceArn` / `aws:PrincipalArn`) is a share with
  that account: when it is not yours, the row shows "… policy grants another
  account" with that account in `Accounts`. A queue that a topic in another
  account delivers to is an example.
- Every policy finding reads the same way on every type: "<document> policy
  open to anyone" and "<document> policy grants another account". A Lambda
  function now reads `resource policy open to anyone` (was `invokable by
  anyone`), a role `trust policy open to anyone` (was `anyone can assume this
  role`) and a CodeArtifact repository `repository policy open to anyone` (was
  `public access policy`).
- Every "open to anyone" finding shows the same rows: `Principal`, `Actions`,
  `Condition` and `Deny when`, in the colour of the finding. A role's
  `trust policy open to anyone` finding now shows `Principal` and `Actions`
  too. A grant written with `NotAction` has no `Actions` row instead of an
  empty one.
- The detail sentence of each policy finding says what the policy grants
  ("depending on the actions allowed") instead of naming a consequence a9s
  did not check, such as decrypting, reading the credential or pulling
  images.
- The OpenSearch `access_policy_public`, VPC endpoint `policy_exposure` and
  role `trust_wildcard` fields are removed; the policy verdict is the row's
  finding. A view column you added on one of these keys reads empty.
- A KMS key, ECR repository, EFS file system, Lambda function, DynamoDB table or CodeArtifact
  repository whose policy read succeeds but carries no document reads "not
  inspected: no policy document returned". These services answer a missing
  policy with an error, or always have one, so an empty answer is not a
  verdict.
- A finding that joins two resources reads the relation the related panel
  shows, and a list it scans that is cut short or not loaded leaves the row
  not inspected instead of clean or flagged:
  - An EBS snapshot a registered AMI is created from is no longer reported
    "orphan: source volume deleted" or "automated, <N>d old"; the AMI row of
    its related panel already shows why AWS refuses to delete it.
  - "automated, <N>d old" is raised on a snapshot a Data Lifecycle Manager
    policy took (its `aws:dlm:lifecycle-policy-id` tag), not on a description
    that mentions "automated", and an unencrypted aged snapshot shows both
    findings. The finding moves to Wave 2, after the AMI list is read, and
    like every Wave 2 warning no longer adds to the menu issue count.
  - An SQS queue that another queue's redrive policy, a Lambda function's
    dead-letter setting, an SNS subscription's redrive policy or an
    EventBridge target's dead-letter queue names, or whose redrive-allow
    policy names its source queues, no longer reports "no dead-letter queue
    configured".
  - "audit log group missing metric filters" is raised on the log groups a
    CloudTrail trail delivers to (`CloudWatchLogsLogGroupArn`), whatever they
    are called, not on groups named `/aws/cloudtrail/...`.
  - An EBS volume attached to an instance a backup plan selects, by ARN or by
    tags, is covered and no longer reports "not covered by a backup plan".
  - A security group a launch template version or another group's rule
    names is no longer reported "not attached to anything"; every version of
    a template with more than one is read, since a launch can use any of
    them.
  - A list that holds a row whose details could not be read (a queue whose
    attributes, or a template whose versions, were refused) decides none of
    these findings: the rows it would decide are not inspected.
- A Lambda function with an on-failure destination on the function itself
  and no dead-letter queue no longer reports "no dead-letter queue
  configured"; a destination set on an alias or a version covers only that
  qualifier. The finding is now a
  Wave 2 finding, read with `ListFunctionEventInvokeConfigs`, and like every
  Wave 2 warning no longer adds to the menu issue count.
- "broker software outdated" on an MSK cluster reads the version status
  `ListKafkaVersions` reports instead of a fixed 2.8 cutoff. An RDS instance
  on an engine version AWS does not list, and an MSK cluster whose version
  AWS does not list or whose `ListKafkaVersions` read is refused, is not
  inspected instead of being reported deprecated or current. An EKS cluster
  on a version `DescribeClusterVersions` does not list, or whose read is
  refused, is marked not inspected too.
- Valkey replication groups are listed in ElastiCache (Redis) with the same
  encryption, authentication and backup findings as Redis OSS groups, and
  the detail view shows the engine.
- `make check-deps` compares the Lambda runtime deprecation dates a9s keeps
  with the AWS runtimes pages, and exits 2 when a page, or a date on it,
  cannot be read.

### Fixed

- An EC2 scheduled event shows its window: "system-reboot, earliest start
  <date>, deadline <date>". It no longer shows only the deadline under "at"
  when AWS can start the event sooner.
- A stopped task on a service's task list whose termination verdict needs a
  task definition AWS did not return reads "not inspected:
  DescribeTaskDefinition" in its detail, as the same task does on the ECS
  task list. Before, it read as a routine stop. On every list, a row whose
  check did not answer reads "not inspected" over a routine phrase such as
  "stopped (task exited)"; a Warning or Broken phrase still wins.
- The not-inspected entry in a detail says what was not read and the next
  step for its cause. It does not repeat the cause. A call that did not
  answer names the call and says Ctrl+R on the list reads it again, and
  does not say that the call was refused. An ECR repository whose newest
  image was never scanned, or whose newest scan did not finish, says that
  AWS answered and that the next step is to scan the image.
- A Lambda function left at the inspection cap, with no dead-letter queue,
  reads "no dead-letter queue configured" after its detail opens. Before, it
  read "not inspected: function state unknown" until the next sweep, which
  capped it again.
- A list reopened while its first Wave 2 sweep runs does not ask AWS about
  the same rows again, in the terminal and in the web UI; a reload that
  changed a row is swept again. A list whose fetch partly failed is swept for the
  rows it delivered. Before, those rows read as clean.
- An API Gateway stage with a throttling rate or burst limit of 0 reads
  "throttling limit of 0: every request rejected (HTTP 429)", not "no
  throttling configured (DoS risk)".
- A backup plan with partial jobs counts jobs: "partial: 1 of 24 jobs".
- An unattached EBS volume reads "orphan: unattached, created 400d ago": the
  age is the volume's own, as EC2 reports no detach time.
- The ECS cluster issue names what was read (pending tasks, container
  instances with no running task), and a VPC peering connection that is
  expired, rejected or failed no longer says to delete it; one still being
  initiated no longer says to accept it.
- An ECS task's Cluster column shows the cluster name.
- "Open in console" on an SNS subscription pending confirmation or deleted
  opens nothing, from the subscription list and from a topic alike. IAM
  users, ECS tasks and log events open the same console page whichever list
  they were opened from.
- An ECR repository's images read newest first across the whole repository,
  not only within the first 100 images.
- A Step Functions execution history keeps the state name on the Task and
  Lambda events after "load more".
- An EventBridge rule on a custom bus has its targets read from that bus
  when AWS leaves the rule's bus name out.
- A node group whose launch template is named by name has its template AMI
  read.
- A detail enrichment failure in the error log names the resource, and a
  refused read of a Transfer agreement's profile or certificate names that
  profile or certificate.
- Going back to a detail, toggling its related panel, resolving a blank
  related row or opening the YAML or JSON view of the open detail re-checks
  the related panel only, reading AWS again: the detail's own checks do not
  run again, so their failure is logged once. A check that another detail
  opened on top cut short still runs. Ctrl+R still re-runs them all.
- A launch template deleted since a node group or an Auto Scaling group
  named it reads as no image, not as a failure.
- A page loaded with "load more" is checked for issues like the first page,
  and a check that was running when it arrived no longer clears the
  findings of its rows.
- A list read in another Region (a pipeline's Lambda in its own Region)
  no longer shows the session Region's findings, "not inspected" marks or
  issue badge for resources with the same name.
- An ECS service or task list that could not list one cluster keeps its
  "+" after the last page is loaded.
- A refused check that can only raise a warning (an S3 bucket's logging
  read) no longer makes the issue badge "0+" or lists the type in the
  issues-only menu, in this session and after a restart.
- A user list column with its own key shows its value in the detail after
  a restart, nested paths included.
- An on-demand row check that was refused shows the AWS error, also when
  the row comes back marked "not inspected".
- The security-group "unused" check keeps the launch templates it could
  read when one template's versions are refused, so a group a readable
  template uses is no longer marked "not inspected", and the refusal is
  shown.
- The web UI no longer reads a list's findings while a row check writes
  them.
- An IAM user's MFA, console use, access keys and policy posture are checked
  as separate reads: a refused policy read no longer keeps a resolved "console
  user without MFA" or old-key finding. IAM groups split the member read from
  the policy reads the same way.
- EKS version support is decided by the background check alone: a cluster
  whose first catalogue read failed gets its real verdict once the catalogue
  answers, a catalogue cut at its page limit no longer reads "version not
  listed by AWS", and a refused catalogue read is reported. A cluster whose
  version was not decided shows no support word.
- A launch template on a shared or Marketplace image is judged on that image:
  a deprecated one raises "deprecated AMI", one EC2 does not return is marked
  not inspected.
- An SNS topic whose subscription walk stops at its page limit with no
  confirmed subscriber is marked not inspected instead of passing, and keeps
  the lower-bound count.
- A backup plan the session holds that selects a resource clears "not covered
  by a backup plan" even while the plan list is incomplete, a plan that
  selects it by its tags included.
- An ECS task's failure is stated once, as "task failed": a one-shot task
  whose essential containers exit 0 no longer shows two red findings, and a
  task that failed to start is no longer counted twice.
- An ECS task stopped by a deployment, scale-in, Spot reclaim or a user is no
  longer reported failed for the exit code ECS's own SIGTERM or SIGKILL gave
  it, and a non-essential sidecar that exited non-zero no longer fails the
  service task list's row. A task whose definition could not be read is not
  inspected only when the definition is what decides it, and "task failed"
  shows the stop code for every stop code that fails a task.
- A task definition or account setting read that was throttled or failed in
  transit is read again by the next list load instead of being kept for the
  session; a refused read is still kept.
- An IAM user's Risk column names the first finding whose reads answered,
  instead of going blank when any one of the user's reads was refused, and is
  read again when the detail of a user past the inspection cap opens, like a
  log group's last event.
- A CodeArtifact repository whose packages could not be listed shows a blank
  Packages count without a "not inspected" mark; the count decides no finding.
- A backup plan whose job walk stops at the page limit says so ("stopped at
  the page limit"), and opening its detail no longer repeats a walk that stops
  at the same place.
- Rows past the inspection cap that share an answered read (RDS engine
  versions, Glue security configurations, Transfer security policies,
  Redshift parameter groups) get the answer instead of a cap mark.
- AWS Backup job counts from a walk cut short read as lower bounds ("2+ jobs
  failed in last 24h").
- A security group usage scan or an SQS dead-letter source scan stopped at its
  fan-out limit says so ("stopped at the fan-out limit"), and opening the
  detail no longer repeats a scan that stops at the same place.
- A service-linked role whose GetRole is refused is no longer marked not
  inspected for a column no finding reads; its last-used column reads blank.
- An IAM policy's detail shows the document of the default version
  `GetPolicy` names when the detail opens, and labels it with that version,
  even when the version changed after the list was read. Every role, user
  and group holding the policy is then judged from that same version, and a
  read that started before the version changed no longer brings the old
  document back.
  A managed policy opened from a role's policy list shows the same version.
- A permissions boundary and a Deny are read on the resources they name:
  a grant on one user under a boundary that allows the action only on
  another user is no longer "privilege escalation", and a Deny on one user
  no longer hides an escalation the grant still gives on every other user.
  Denies are taken together, so two Denies that between them cover every
  resource remove the action.
  A verdict that depends on a policy variable such as `${aws:username}`
  reads "not inspected".
- A Lambda function URL is reported "function endpoint open without
  authentication" only when its policy grants everyone what that URL
  requires: both `lambda:InvokeFunctionUrl` and `lambda:InvokeFunction` for
  a URL created from November 2025, the URL action for one created before
  October 2025; one created in October with only one of the two reads "not
  inspected". An
  alias URL is judged on its alias's policy even when the function's own
  policy read is refused.
- An API Gateway REST API is judged on what its deployed stages serve,
  canary deployments included, not on the editable definition, and its
  resource policy is read for the stage, verb and path of each open method:
  a grant on another method or stage no longer makes it "internet-facing
  with no authorizer", and a grant on one request an `ANY` or `{proxy+}`
  method serves does. An HTTP API stage that does not auto-deploy is judged
  on its deployed routes; such a WebSocket stage reads "not inspected". With the
  stage list refused, the exposure reads "not inspected". The Stages column
  of a REST API shows its stage count, zero included.
- A CloudTrail trail whose log bucket another account owns reads "not
  inspected" instead of "log bucket is publicly accessible" when only that
  account's public access block, which a9s cannot read, could close the
  bucket. Trails delivering to one bucket read it once.
- An API Gateway call cancelled while it waits for the account's quota no
  longer delays the related panel's next read.

- A read that answers now clears its own finding even when another read of
  the same resource is refused. Every Wave 2 check reads, answers and marks
  each of its reads on its own:
  - An S3 bucket's versioning finding clears while its logging read is
    refused; a KMS key's rotation finding while its policy read is refused;
    an SNS topic's no-subscribers finding while its attributes read is
    refused; a load balancer's desync finding while its listeners are
    refused; a trail's not-logging finding while its log bucket read is
    refused.
  - A refused metadata-defaults or AMI read leaves an Auto Scaling group's
    public-address and user-data findings answered; a refused policy read
    leaves a role's dormant finding answered.
  - A load balancer's security policies, a Transfer server's security
    policy, a CloudFront account's log deliveries and the SQS dead-letter
    sources are read once per sweep; when such a read is refused it is one
    failure, and every resource that needed it names the call.
  - A log group whose last-event read is refused shows an empty Last Event
    cell and is not marked "not inspected": the column decides no finding.
  - The flash for a refused check names the refused call, for example
    "GetDistributionConfig failed for 9 of 9", where it named the whole
    check before.
  - A Lambda function that was `Pending` and is now `Active` no longer keeps
    "pending" when `ListFunctionUrlConfigs` is refused; the function reads
    "not inspected: ListFunctionUrlConfigs" for its exposure only.
  - A Glue job whose run history no longer holds a failed run loses its
    "latest run failed" finding and its Last run cell, also when its security
    configuration read is refused.
  - EC2 instances past the inspection cap name the refused
    `DescribeInstanceStatus` beside the cap, and opening such an instance's
    detail reads its user data alone instead of walking the account's
    instance status again.
  - RDS instances on one engine version make one `DescribeDBEngineVersions`
    call per sweep; when it is refused it is one refused call, and every
    instance on that version names it.
  - A Lambda function whose `GetFunction` read is refused no longer gets a
    dead-letter verdict from the state the list read earlier; it reads "not
    inspected: GetFunction, function state unknown".
  - A sweep that finishes after an instance's detail check keeps that check's
    answer instead of marking the instance at the cap again, and an open
    detail keeps the findings the sweep did not re-read.
  - A check that cannot answer a resource keeps that resource's columns at
    their last value next to the "?" mark, for every type: an EventBridge
    rule's target count and an SNS topic's subscription count are no longer
    blanked when their read is refused.
  - A resource whose own page walk stopped at the page limit reads "stopped
    at the page limit" for every type that walks pages per
    resource (Transit Gateway attachments, Auto Scaling launch configurations,
    ECR images, IAM group members and policies, Route 53 record sets), where
    some read "stopped at the inspection cap". Opening its detail does not
    walk the same pages again.
  - A load balancer whose listener read is refused keeps its "deletion
    protection disabled" finding; only the access-log half is marked.
  - Log groups no trail is known to deliver to, while the trail list is
    incomplete, no longer use up the inspection cap, so the audit log groups
    a read trail does deliver to are inspected.
  - DynamoDB tables without an ARN and resources whose backup coverage needs
    no tag read no longer use up the inspection cap.
  - An ECS task's container posture is judged on the definition DescribeTasks
    names and only while DescribeTasks reports the task live, so a task
    listed running that has since stopped no longer shows posture findings.
  - A Redshift parameter group shared by several clusters is read once per
    sweep, and an S3 bucket's Region is looked up once per bucket.
  - A resource one read finds deleted gets no further reads in that sweep,
    and its "?" names that one read: S3 buckets (also one in another
    Region), KMS keys, SNS topics, ECR repositories, DynamoDB tables, load
    balancers and Lambda functions.
  - A Kinesis stream whose summary came back empty reads "not inspected: no
    stream summary in response" again.
  - Findings of equal severity keep the order their checks are declared in
    after a partial refresh, so the Status cell names the same finding a full
    sweep would.
  - Opening the detail of an EBS volume, an EBS snapshot or a DocumentDB
    cluster at the cap asks about that resource alone instead of walking the
    account again.
- A DocumentDB cluster's "maintenance overdue" detail lists only the actions
  past their date, not an upgrade still scheduled ahead.
- A backup plan's partial-jobs finding shows its job total as a lower bound
  ("1+") when the job walk was cut short.
- A failed CodePipeline stage's Error row shows the first failed action that
  has a message, where an action with an empty message hid the next one's.
- A Route 53 dangling-record finding names the address that dangles, where it
  named the record's first address.
- For code that imports `core/aws`: `MarkSkipped`, `MarkUnusable`,
  `ForEachRow`, `EnrichCFNStackEvents`, `EnrichCFNDrift` and
  `EnrichTrailLogBucket` are removed (`EnrichCFNCombined` and `EnrichTrail`
  run every check of their type), and `Signal.Applies` takes the pass:
  `func(p SignalPass, r resource.Resource) bool`. An `IssueEnricher` with an
  `Fn` and no signals is run through its `Fn`.
- A list whose fetch could not read some rows ("(11+)") keeps that lower
  bound in the menu after a background refresh, and no longer reads as an
  exact population.
- A row marked "not inspected" is no longer painted healthy: it takes the
  colour of a policy that could not be read, in the terminal and the web
  lane, and its detail sentence names the check that did not answer instead
  of "a cap or an API error".
- The menu count and the list title show a lower bound, "(11+)", when a
  parent's list call was refused (EKS node groups with one cluster's
  `ListNodegroups` denied; ECS services and tasks the same way), through the
  formatter the issue badge uses.
- An exposure finding now combines every layer AWS combines, so a resource a
  second layer already closes is no longer reported open:
  - S3: the account-level public access block is read (S3 Control, once per
    account, only when a bucket's own block leaves a setting off) and
    combined with the bucket's setting by setting. A bucket whose access
    control list grants the public is not "publicly accessible" when the
    account ignores public ACLs, nor one with a public policy when the
    account restricts public buckets, and "public access block incomplete"
    and the Status cell no longer show for a bucket the account's block
    completes. The detail row names what the account sets instead of "may
    still apply". A trail's log bucket is judged the same way, and a log
    bucket in another account by its own block only. A refused
    account read leaves the buckets it decides "not inspected".
  - Lambda: a function URL with no authentication is one finding, raised
    only when the resource policy lets everyone call it, and a leftover URL
    grant on a function with no URL raises nothing. An open URL no longer
    counts twice in the issue badge, including with the two-statement
    policy AWS writes for new URLs. A URL on an alias is judged by the
    alias's own policy.
  - API Gateway: "no authorizer" is read from each method's or route's
    authorization type. An API that defines an authorizer no method uses is
    reported; one whose every method requires signed requests is not. A
    WebSocket API is judged by its `$connect` route, and the detail counts
    the open methods or routes. "No deployed stages" reads whether any stage
    has a deployment, for REST APIs too, and an undeployed API is not also
    reported open. Method reads stay inside the account's `GetResources`
    quota.
  - OpenSearch: a public domain with fine-grained access control on (and
    anonymous access off) is no longer "reachable outside a VPC".
  - EBS snapshots: a snapshot shared with all accounts is not reported
    public while the Region blocks all public sharing of snapshots.
  - EC2: an instance is not "reachable from the internet" while the
    Region's VPC block public access blocks ingress to its subnet; an
    exclusion that allows inbound traffic keeps the finding.
  Each Region setting is read once per Region and session, only when a row
  needs it; a refused read leaves those rows "not inspected".
- An IAM role's "Last Used" column shows when the role was last used. The
  list call never returns that date, so the column was always blank; it is
  now read with the role's other checks, for service-linked roles too.
- The detail of an IAM role, user or policy shows its permissions boundary,
  tags and description. The list calls leave these out, so the detail now
  reads the item again, once per session (Ctrl+R reads it again).
- A view file column whose path names no value of the row is reported when
  the views load, with the type and the path, instead of staying blank.
  `views_reference.yaml` lists the paths each type's row holds, for every
  type, child views included.
- The ECS task list includes stopped tasks ECS still keeps, an Elastic
  Beanstalk list includes recently terminated environments, and the ECS
  cluster detail shows the cluster settings.
- Default detail fields that AWS never returns for the calls a9s makes are
  removed (backup plan deletion date, S3 object owner, Step Functions map run
  fields, target health anomaly detection).

- An EventBridge rule's Targets list loads every page of targets, and a
  Lambda function's EventBridge Rules pivot finds a rule that targets it on a
  later page. Before, both read the first page only and reported it as the
  whole answer.
- A KMS key opened from a related pivot shows its multi-Region key type, as
  the same key opened from the KMS list does.
- A Transfer Family agreement's Status shows the state AWS reports (Active)
  when nothing is wrong with it, and the same Status after a restart as
  before it.
- A cached finding whose code this version no longer declares is dropped
  when the cache loads; the next fetch states the row's findings.
- `ctrl+z` on a list shows exactly the rows its issue count counts. Before, a
  row whose only finding was a Wave 2 warning (an SQS queue with no
  dead-letter queue) was listed although the
  title and the menu badge did not count it.
- A type whose issue count is zero but a lower bound now shows `issues:0+` in
  the menu and `!0+` in its list title. Rows on it were not inspected, and the
  type can raise a `!` finding. Before, the menu under `ctrl+z` listed such a
  type with no badge, so nothing said why it was there.
- A menu refresh keeps the issue badge the Wave 2 checks left. Before, it reset
  the badge to the Wave 1 count and dropped its "+" until the next Wave 2
  answer.
- A list title shows the same "+" as the menu badge. A badge loaded from the
  previous session showed `issues:0+` in the menu and nothing in the list
  title of the headless and web views. Under `ctrl+z` the `(5+ of 50)` count
  carries the "+" too.
- An EFS file system whose mount-target list stopped at the page cap reads
  "not inspected" for that check, and the issue count and scan status show
  that the check did not finish. Before, the file system read as checked.
- A log group past the inspection cap of the last-event pass keeps its "Last
  Event" value instead of losing it on every scan.
- The scan status is "partial" only while a row is still marked not
  inspected or the check returned an error. Answering the last marked row on
  demand clears it.
- An IAM user's "has console password" is unknown until the Wave 2 check
  answers, instead of reading "false" before the check runs.
- A Wave 2 column value is cleared when the next Wave 2 answer has none. A
  backup plan no longer shows "N jobs failed in last 24h" after the failures
  age out of the window, and an S3 bucket no longer shows "public access
  block incomplete" after the block is completed. A row the answer could not
  inspect keeps its value.
- A CloudTrail trail keeps its logging state, last delivery error and last
  delivery time over a menu refresh until the next Wave 2 answer, like every
  other Wave 2 column.
- A type whose Wave 2 check left rows not inspected reports partial coverage
  in the scan status, whatever the check emits. An SES account with
  identities past the inspection cap, and an Athena account with workgroups
  past it, reported full coverage before.
- A policy that does not parse is never shown as private. A queue, topic,
  key, secret, table, file system, function, repository or REST API row reads "not inspected: policy does not parse" and the type
  returns no error; before, the type logged a failed call. An OpenSearch
  domain, IAM role or VPC endpoint whose policy does not parse shows a yellow
  `access policy not inspected`, `trust policy not inspected` or `endpoint
  policy not inspected` row instead of a healthy one, and the role's Trust
  column reads `unknown`.

- A resource, trust or VPC endpoint policy that grants to every principal is no longer read as
  scoped by a condition value that still matches anyone. A value with `*` or `?` anywhere (for
  example `arn:aws:s3:::acme-*` or `o-acme*`), a policy variable, an `aws:SourceIp` range broader
  than /8 for IPv4 or /32 for IPv6, or a /0 range written with any base address (`10.0.0.0/0`) now
  leaves the grant public, by the rule the S3 "meaning of public" page states. An organization path
  ending in a `*` below a fixed organization ID (`o-…/*`, `…/ou-*`) and `aws:userid` naming every
  session of one role (`AROA…:*`) still scope the grant.
- A role whose trust policy lets any AWS principal (`"*"`) assume it is now flagged "trust policy open
  to anyone" even with an `sts:ExternalId` condition: any caller that presents the value
  passes it. Name the partner's account as the principal and keep the external ID beside it.
- A resource policy that grants every principal under `aws:PrincipalIsAWSService = true` is now
  flagged open: it admits every AWS service acting for any account. A Deny that spares AWS service
  principals no longer clears the finding either, for the same reason; the finding shows that
  Deny in its "Deny when" row. A perimeter that pairs it with a Deny keeping AWS services to
  requests made for the organization's resources (AWS's two-statement perimeter) clears it.
- A Deny now takes a public grant away only for the resources it names: a policy that grants every
  principal `arn:aws:s3:::acme-bucket/*` and denies `acme-bucket/private/*` is flagged open, since
  everything outside `private/` is still public. Before, such a policy read as not public.
- A resource policy that grants every principal under an `aws:username` condition is now flagged
  open: any account can create a user with that name.
- The Attention block of a public-policy or wildcard-trust finding now shows a Condition row with
  the conditions the grant carries, and a "Deny when" row with the condition of each Deny that
  overlaps the grant without closing it (for example `Bool aws:SecureTransport false`), so the
  operator sees what the grant is still open to. In both rows the conditions of one statement are
  joined by "and" and statements are separated by ";".
- A role that trusts an AWS service is no longer read as protected against the confused deputy by an
  `aws:SourceAccount`, `aws:SourceOrgID` or `aws:SourceArn` value that matches every customer
  (`????????????`, `o-*`, `arn:aws:s3:::*`, an ARN whose account has a wildcard).
  `aws:SourceOrgPaths` now counts as source scoping.
  `lambda:FunctionUrlAuthType = AWS_IAM` no longer scopes a `Principal: "*"` grant, since any AWS
  account can sign the request. `elasticfilesystem:AccessedViaMountTarget = true` and
  `aws:SourceOrgPaths` now scope a grant; `elasticfilesystem:AccessPointArn` no longer does.
- The detail view shows what AWS returned for each field. The `Status` row of
  ElastiCache, DB cluster, DB snapshot, DB cluster snapshot, MWAA, VPC peering
  and Transfer agreement rows shows the AWS status, not the finding phrase and
  its `(+N)` count (the findings stay in the Attention section). VPC peering
  shows the status code in `Status` and its message in `StatusMessage`. A DB
  instance's `Endpoint` and a Redshift cluster's `Endpoint` show the address
  and the port. EC2 `State` shows the
  state name. A CloudFront distribution's `Aliases` row lists the aliases. A
  nested yes/no value reads `Yes`/`No` without quotes, as a top-level one
  does; a nested `0` or `No` that AWS returned is shown, and an empty AWS list
  (for example a CloudFront cache behavior with no Lambda associations) no
  longer shows `Quantity: 0`. A log stream's first and last event times read
  as a date and time, not as epoch milliseconds. A container-image Lambda
  function's `CodeSize` reads `0 B`.
- The YAML view shows `false` and `0` values (for example `Enabled: false` on a
  disabled KMS key, `DesiredCount: 0` on an ECS service scaled to zero), and a
  yes/no value reads `true`/`false` as in the JSON view. A number reads as a
  number (`HttpPutResponseHopLimit: 2`, not `"2"`; a large alarm `Threshold`
  reads `10000000000`, not `1e+10`) and a time keeps its full
  RFC 3339 precision (`2025-11-15T08:30:00Z`). The terminal and the web page
  show the same YAML and JSON text. A resource with no data shows
  `No YAML data available` and copying it copies nothing.
- `o` on a DocumentDB or Neptune DB instance, a DocumentDB cluster snapshot or
  an event of such an instance opens the DocumentDB or Neptune console, not the
  RDS console. A DocumentDB instance or snapshot and any Neptune row open the
  service's console home for the region, because no per-resource console link
  is documented for them.
- Every AWS read retries when throttled, with one retry policy for all
  services: up to 5 attempts, a bare HTTP 429 counts as a throttle, and a
  burst of throttles during a wide sweep no longer stops retries early. A
  read that used to be retried twice over (up to 9 attempts) now makes at
  most 5; a denied or invalid request is still answered on the first
  attempt. Credential refreshes (assumed roles, SSO) retry the same way.
- A read still throttled when its time runs out shows `throttled`, not
  `timeout`, and every throttle AWS reports (including Cost Explorer's,
  Kinesis's and SQS's own codes, and a bare HTTP 429) shows `throttled`
  instead of the raw error code.
- Logging, scanning, encryption and TLS findings read every setting that
  satisfies them:
  - An Athena workgroup that lets queries override its settings but sets
    minimum encryption no longer reads `settings can be overridden per
    query`.
  - A CloudFront distribution whose access logs go through standard logging
    (v2) no longer reads `access logging off`. If the v2 delivery read fails,
    the row reads `not inspected`.
  - A WAF web ACL logged by Security Lake or a CloudWatch telemetry rule no
    longer reads `no logging configuration`.
  - An ECR repository that a registry scan-on-push or continuous scanning
    rule covers is no longer flagged. Once the registry has scanning rules,
    a repository that no rule covers is flagged even with its own scan on
    push on, because ECR then sets it to manual (basic) or off (enhanced). The finding now reads
    `pushed images not scanned`.
  - An ECR repository set to `MUTABLE_WITH_EXCLUSION` reads `tags are
    mutable`.
  - A load balancer listener reads `weak TLS policy` when the protocols AWS
    states for its security policy include TLS 1.0 or 1.1, instead of when
    the policy name falls outside a list of families. Listeners on the
    `TLS13-1-0` and `TLS13-1-1` policies are now flagged.
  - A launch template or an Auto Scaling launch configuration that leaves
    the metadata options unset takes the Region's account-level IMDS default,
    then its AMI's `ImdsSupport`, in the order EC2 applies them. It no longer
    reads `IMDSv1 allowed` when the account requires IMDSv2, enforces it, or
    disables the endpoint, or when the AMI is registered with `ImdsSupport`
    v2.0. If either read fails, the row reads `not inspected`.
  - A launch template block device set to `Encrypted=false` no longer reads
    `EBS encryption disabled` in a Region that encrypts new EBS volumes by
    default, because that setting overrides it.
  - An ECR registry scanning filter without `*` matches every repository
    whose name contains it, as ECR applies it. The ECR `Scan` column shows
    the scanning a repository gets (`continuous`, `on push` or `off`)
    instead of the repository's own scan-on-push flag.
  - A Transfer Family server's security policy is judged by the algorithms
    AWS states for it. Servers on `TransferSecurityPolicy-2020-06` no longer
    read `legacy security policy`; servers on
    `TransferSecurityPolicy-Restricted-2018-11` now do.
  - A Redis replication group in transit encryption mode `preferred` reads
    `encryption in transit not enforced`, because it accepts cleartext
    clients. An MSK cluster with broker-to-broker encryption off reads the
    same, and the detail names the plaintext hop.
  - A VPC reads `no active VPC flow logs` unless a flow log on the VPC, or
    one on every subnet, delivers. A flow log with a failing delivery no
    longer counts, and the detail names the error.
  - A Network Load Balancer without a TLS listener is no longer flagged for
    access logs being off, because it writes access logs only for TLS
    listeners.
  - A Glue job whose security configuration turns S3, CloudWatch Logs or
    job bookmark encryption off reads `security configuration leaves
    encryption off`.
  - An Athena workgroup without result encryption reads `result encryption
    not set`. Its results are still encrypted by the bucket's default
    encryption.
  - The OpenSearch encryption-at-rest and node-to-node findings say that
    OpenSearch and Elasticsearch 6.7 or later turn them on in place. The ECS
    task log-driver finding says where output goes on Fargate and on EC2.
  - The CloudFront standard logging, load balancer security policy, IMDS
    account default and EBS encryption default reads are made only when a
    row needs them, so a role without those permissions gets no failure
    when nothing depends on them.
- A list check whose AWS read fails marks the row `not inspected` and
  reports the failure, instead of leaving a blank cell or a row that reads
  clean: CodeArtifact package counts, log group last-event times, and
  CloudTrail logging health. CloudTrail status reads and the SES account,
  CloudFront config and IAM login-profile reads now retry when throttled.
- A failed read no longer hides the checks that do not depend on it: an
  IAM group keeps its member count and administrator finding, an SNS topic
  its public-policy and encryption findings, every SES identity its DKIM
  finding, and API Gateway, CloudFront, ECR, IAM user, Route 53 and WAF rows
  keep the findings their other reads answered.
- A CloudFront distribution whose origin bucket check fails with an error
  other than 404 or 403 (an expired token, a server fault) is marked
  `not inspected` instead of reading as an origin bucket that exists.
- Athena, CodeBuild, CodeArtifact policy, DynamoDB backup, ECS cluster and
  IAM role reads retry when throttled, like the other reads of their checks.
- A list check that stops at a9s's own page limit reads `not inspected:
  stopped at the page limit` and is no longer reported as a
  failed AWS call; opening its detail does not start a check that would walk
  the same pages. A Route 53 record page that comes back truncated with no next record
  names the missing field instead of the page limit.
- A Lambda function whose reads are refused for two different actions
  reports both, so granting one does not leave the row failing again.
- An SQS queue or DynamoDB table deleted while the list was loading is no
  longer reported as a failed read.
- A public Route 53 zone is no longer asked for `GetHostedZone`, which only
  private zones need, so a role without that action keeps every public
  zone inspected. An IAM group whose member list stops at the page limit
  after members were read is not marked `not inspected`.
- A CloudTrail trail delivering to a deleted bucket is not marked `not
  inspected` for the bucket's posture; its delivery error is the finding.
- An HTTP API whose stages could not be read shows no stage count instead
  of `0+`. A VPC whose subnets were not listed is still checked for a flow
  log on the VPC itself.
- An EBS volume, or any resource whose ARN is unknown, is reported as not
  covered by a backup plan when the backup plan list was read in full and is
  empty.
- A Transfer Family agreement whose details are denied stays in the
  Agreements list with its status, profiles and `details denied`, instead of
  disappearing. An agreement detail where one certificate lookup fails still
  shows the resolved profiles and the other certificate's expiry, and
  reports the failed lookup.
- An SQS queue, CodeBuild project or build, ECS cluster, service or task
  whose details could not be read stays in its list with `details denied`
  or `details unavailable`, instead of disappearing; a refused ECS
  `DescribeServices` or `DescribeTasks` no longer empties the whole page.
  The issue check does not ask again for an ECS cluster, service or task
  whose details could not be read, so the row shows no `not inspected` line
  for the same failed call; a row marked `not inspected` that is already
  counted as an issue no longer turns the menu badge into `issues:N+` (ECS,
  DynamoDB).
- The related panel of a row whose details could not be read shows `?`
  instead of `0` for every relation it found nothing for (for example an SQS
  queue's KMS key, or an ECS task's IAM role, secrets and parameters), in
  every resource type; relations it did find are still listed. Transfer
  Family servers, agreements, MWAA environments and launch templates whose
  details could not be read now get this treatment too, and the demo lists
  the agreements of a server whose details are denied.
- A DynamoDB table whose `DescribeTable` failed is no longer asked for its
  resource policy with an empty ARN; it is marked `not inspected` on
  `DescribeTable`.
- A node group list whose `ListNodegroups` or launch template read fails
  names that call and counts it against what was asked, instead of
  `DescribeNodegroup failed for 1 of 0`.
- An IAM policy, role or inline-policy read that comes back without the
  version, policy or document it needs marks the row `not inspected`, naming
  the call and the missing field.
- An EFS access-point list, the customer-managed IAM policy list and the
  global database member list that stop at a9s's own page limit keep what
  they read and are no longer reported as a failed AWS call.
- An EKS cluster, node group, DynamoDB table, MWAA environment, Transfer
  Family server, launch template or OpenSearch domain deleted while the list
  was loading is dropped, instead of showing as `details unavailable` and a
  failed read. OpenSearch domains whose details could not be read keep their
  place in the list order instead of moving to the end.
- A KMS key whose `DescribeKey` fails for any reason but a denial stays in
  the list as `details unavailable` and is reported as `kms: DescribeKey`,
  instead of disappearing.
- An Athena workgroup whose configuration could not be read shows `details
  denied` or `details unavailable` and the failed `GetWorkGroup`, instead of
  empty result location and cost cap cells that read as not configured.
- One ECS cluster whose services or tasks could not be listed, one service
  whose running or stopped tasks could not be listed, or one EventBridge bus
  whose rules could not be listed costs only its own rows; the rest of the
  list still loads and the failure is reported.
- An ECS task whose task definition could not be read (`ClientException`, an
  empty answer) is marked as not joined, so its EFS, secrets, roles and log
  pivots read unknown instead of a proven zero.
- An S3 bucket detail where one of the policy, CORS and lifecycle reads is
  refused still shows the other two and reports the refused one.
- An AWS-managed IAM policy opened from a related panel resolves when the
  inline group policy walk fails.
- A PITR, MSK, IAM role, Athena, Route 53, CodeArtifact, ECR, Lambda or KMS
  policy read that answers without the field the check needs marks the row
  `not inspected` instead of reading clean. An empty CloudFormation template
  answer is reported instead of showing an empty template.
- In the terminal UI, a YAML screen under a JSON screen of the same resource
  shows the enriched content when you go back to it.

## [3.59.0] - 2026-09-24

### Changed

- An Elastic IP no longer has a CloudWatch Alarms row: no CloudWatch metric
  is keyed by an address or its network interface, and an alarm on the
  instance behind the address is on the instance's own row.
- A DynamoDB table no longer has a Log Groups row: DynamoDB writes no log
  group.
- A security group's related row "Referenced SGs" lists the groups this
  group's own rules name. The secrets → CodeArtifact row is labelled
  "CodeArtifact Repositories".
- Related lookups that must make one AWS call per row of another resource
  type make at most 50 calls and show the count as a lower bound (`N+`) past
  that. Opening a Lambda function no longer makes a call for every API
  Gateway API in the account. A secret's or log group's ECS tasks are read
  from the task list with no call per task, and an ECR repository reads only
  the Lambda functions packaged as container images.

### Fixed

- Related counts say what was read. A count is exact only when every place
  the link lives was read in full; a place that was read in part, or could
  not be read beside rows found elsewhere, makes it a lower bound; nothing
  read makes it unknown; `(0)` means everything was read and held nothing.
  Rows that used to read `(0)` where nothing was read — an MSK serverless
  cluster's networking, a node group's launch-template security groups, an
  S3 bucket on the default `aws/s3` key, a resource without the ARN or tag a
  lookup needs — now count or read unknown. A list restored from disk is read
  again before a related row counts over it, so rows such as Secrets Manager
  → Elastic Beanstalk no longer read `(0)` after a restart.
- A related row counts every place AWS records the link: a Lambda function's
  dead-letter queue or topic and its `LoggingConfig` log group, a log group's
  export buckets and subscription consumers, an Athena workgroup's three
  keys, a CodeBuild project's secondary sources and build-log bucket, an ECS
  service's task and execution roles, a Glue job's continuous-logging group
  and connection secrets, an EKS Auto Mode cluster's node role, a state
  machine's logging group, a Kinesis stream's enhanced fan-out readers, an
  instance's target groups and its AMI's snapshots, a REST API's Lambda,
  KMS, role and load-balancer rows, and the role a CloudTrail event ran
  under. Backup plans that select by tag count on the tables, buckets and
  snapshots they cover.
- A related row reads the field AWS records the link in rather than guessing
  from names: an API's load balancers from its private integration, an ECS
  cluster's Auto Scaling groups from its capacity providers and its instances
  from its container instances, a log group's ECS tasks from their
  `awslogs-group` option, EC2 ↔ IAM Role through the instance profile's
  roles, a web ACL's alarms by its metric name.
- Names match on their whole name or boundary: a state machine running
  task-definition family `api-worker` is no longer counted on the `api`
  service, a queue's subscriptions match on its ARN rather than a name
  another Region's queue shares, and log groups, stacks and Beanstalk
  references match on whole names.
- EventBridge rules are counted on an ECR repository, S3 bucket or ECS
  service when their event pattern can match an event about it, read the way
  EventBridge reads a pattern, every documented content filter included. A
  rule matching on the source alone, or with a filter EventBridge does not
  document, makes the count a lower bound. A scheduled rule running an ECS
  service's task family on its cluster counts on that service.
- Rows that no longer carry the link are no longer counted: a pending SNS
  subscription, a terminated instance or one leaving its Auto Scaling group,
  a failed NAT gateway, a failed or cancelled log export, a deregistered ECS
  container instance, a deleted or failed Transit Gateway attachment, and
  disabled SES rules, DynamoDB streaming destinations and OpenSearch log
  publishing. A load balancer's access-log bucket and the log groups of
  logging options that are off no longer count.
- Values no row can hold are no longer counted or shown as links: a
  launch template's `resolve:ssm:` image, an API Gateway stage variable, a
  Step Functions alias or expression, an S3 access point or an SSM managed
  node ID. A detail field naming another resource by ARN opens that row for
  every resource type, and a KMS alias opens the key it names.
- A detail opened on a row listed in another Region reads that Region, and
  so does everything opened from it: its YAML and JSON views, a revealed
  secret, child views, a list refresh, navigable fields, the console link and
  its CloudTrail events. A certificate opened from a CloudFront distribution
  reads us-east-1; a CodePipeline action's resources, a private zone's VPCs,
  Lambda@Edge functions, an ECS task's `awslogs-region` log groups and a
  multi-Region trail's topic and key resolve in the Region AWS puts them in.
  Two resources with the same name in two Regions keep their own related rows
  and findings. A bucket in the legacy `EU` location is read in eu-west-1.
- A CloudTrail event's related panel counts only this account's resources in
  this Region, and each TARGET row opens the row it names; one in another
  Region shows the whole ARN and opens it there.
- Paged AWS reads follow every page. IAM groups and inline policies past the
  first page are listed; Kinesis finds a stack tag on a later tag page;
  Route 53 reads every record page. A read that fails part-way keeps what it
  found as a lower bound instead of an error, and a throttled page is retried
  instead of ending the walk. API Gateway, WAF web ACL and DB cluster lists
  keep the rows one source returned when the other fails and resume the
  failed one on load more; a denied DocumentDB still lets the DB cluster list
  walk every Aurora page. A background refresh no longer shrinks a list back
  to its first page when a page reports a failure on one of its own rows.
- Opening EC2 instances, AMIs, EBS snapshots or network interfaces by ID sends
  at most 1,000 IDs per call, and one deregistered AMI or deleted snapshot no
  longer fails the whole drill.
- ECR vulnerability counts are the newest image's, found by push time over
  every image page, and counted from the scan's findings on every page. A
  repository too large to read in full is marked not inspected, and so is
  one whose newest image was never scanned or whose scan failed, is still
  running or has any status other than complete (basic scanning) or active
  (enhanced scanning); it used to read 0 critical and 0 high.
- A VPC whose subnets could not be listed is marked not inspected for flow
  logs instead of reported as having none. A VPC endpoint's log groups
  include the flow logs on the endpoint's own network interfaces.
- A related row is `?` when the session has no client for the service it
  reads, never an error; the Auto Scaling group, Elastic Beanstalk, IAM and
  secrets panels used to show an error saying the check panicked. Before the
  session connects, every related row reads unknown with no error flash.
- The ENI detail shows every private address the interface holds, and an
  Elastic IP on a secondary address links to its address row.
- Refreshing an IAM policy, role, user or group reads its attachments again,
  and a profile switch never shows another account's answer.

## [3.58.1] - 2026-09-23

### Fixed

- Checks that read AWS in parallel start no further reads once they are
  cancelled. A read could still start after the cancel when a worker slot
  came free at the same moment.
- An EC2 instance whose subnet sends its default route to a VPC endpoint (a
  Gateway Load Balancer or Network Firewall endpoint) reads not inspected: the
  appliance behind it decides what reaches the instance, and its rules are not
  read. It used to read clean.
- A Lambda function on the JSON log format lists its invocations, read from
  its `platform.report` records with the same columns as a text REPORT line,
  and a timed-out one is flagged. It used to list none. A function that
  switched format lists the invocations it logged in either.
- An invocation's log shows every line of its stream from START to REPORT,
  including output its runtime writes without the request ID, such as a
  Python `print` or an uncaught stack trace. It used to show only the lines
  carrying the request ID.
- A function logging to a custom log group shared with other functions lists
  only its own invocations. It used to list theirs as well.
- A Lambda invocation that failed, with `Status: error` on its REPORT line or
  `failure` or `error` in its `platform.report` record, reads `ERROR`, shows
  its error type and is flagged broken. It used to read `OK`.
- A SnapStart invocation in a newly restored execution environment reads as a
  cold start and shows its restore duration. It used to read as warm.
- Load More on the Lambda invocation list reaches every invocation of the 24
  hours before the list opened, however late it is pressed. The oldest
  invocations used to drop off as time passed.
- A Lambda function whose streams in a shared log group run past the stream
  listing's page cap gets a list that ends, with a partial-failure notice.
  Load More used to stay on offer forever, rereading the newest page.
- In an invocation's log, a JSON-format function's `platform.start` and
  `platform.report` lines are colored as the text START and REPORT lines are.
- An EKS cluster's EC2 Instances, AMIs and Auto Scaling Groups rows count its
  self-managed, Karpenter and Auto Mode nodes, found by the cluster tags AWS
  puts on them, alongside the managed node groups' own. A cluster whose only
  nodes are outside managed node groups used to read a proven 0; a node source
  that cannot be read, in whole or in part, now makes the count a lower bound
  that keeps every node that was read.
- An Athena workgroup's Log Groups row links the log group its CloudWatch
  logging configuration names, and shows none when logging is off. It used to
  link `/aws/athena/<workgroup>` whenever metrics publishing was on.
- The ECS service log view and the Lambda invocation list open on the newest
  events, newest first, and Load More continues with older ones, even over a
  group too busy to read in one go. They used to show the oldest events of
  their window turned around. The ECS view reads only the service's own
  streams, from every awslogs container, in the Region its `awslogs-region`
  names; it used to show every stream in a shared log group, and to look for
  the group in the session's Region. The console link of such a line opens
  its own Region's console.
- The log-stream event view and the CodeBuild build log view open on the
  newest page of a long stream and offer Load More back to its start. They
  used to show the newest page alone and present it as the whole log.
  Identical lines on either side of a page boundary stay two rows.
- DB clusters and DB instances in a failed state AWS documents now read broken
  with their own phrase: an encryption key that is recoverable, a failed clone,
  migration or engine upgrade, and on instances `incompatible-create` and
  `insufficient capacity`. They used to read as in progress or as healthy. A
  stopped cluster reads `stopped (storage still billed)`, as a stopped instance
  does, and `delete-precheck`, `storage-config-upgrade` and
  `storage-initialization` instances read as transitional. A status in neither
  AWS table shows as the status word itself, at warning, on clusters and
  instances alike.
- DB Clusters no longer lists Neptune clusters, and an Aurora or Multi-AZ DB
  cluster is listed from the RDS call, so its auto minor version upgrade and
  IAM database authentication checks run and its subnets are read from RDS.
  DB Cluster Snapshots follows the same split. The snapshot collector records
  the same set.
- A secondary DB cluster, a replica of another cluster or a global database
  member AWS does not list as the writer, no longer reads `no writer: reads
  only`: it is read-only by design. A global primary without a writer still
  does. When the global database member list cannot be read, such a cluster
  gets no verdict and DB Clusters reports the list as partial. A Neptune DB
  instance's DB Clusters pivot now shows 0 instead of a cluster DB Clusters
  does not list.
- VPC endpoints in a pending-acceptance, pending, deleting, deleted, rejected,
  failed, expired or partial state now show that state and its colour. AWS
  sends the state in lower case and the check compared it with capitalised
  names, so every endpoint read as available.
- A Lambda function's state and last update status now come from `GetFunction`,
  since the list call does not return them. Failed, pending and inactive
  functions and failed updates are reported again, and the Status column
  shows the state. A function the check did not reach (past the inspection
  cap, or whose read failed) shows no state instead of reading as active.
- The end-of-life runtime check uses AWS's current runtime deprecation dates,
  both past and scheduled, and reports a function once its runtime's date has
  passed. Functions on runtimes such as `nodejs18.x`, `nodejs20.x`,
  `python3.8`, `python3.9` and `dotnet6` are now reported, and `python3.10`
  and `dotnet8` will be from their scheduled dates in October and November 2026.
- ECR vulnerability counts are read through `DescribeImageScanFindings`, for
  repositories and for the image list, since current Basic Scanning no longer
  puts them on `DescribeImages`. Critical and high counts and the
  vulnerability finding appear again. A repository whose scan results could
  not be read shows no count instead of 0.
- In the ECR image list, an image whose scan results could not be read shows
  `?` in Scan Status and Findings and is greyed, instead of looking clean.
- A Lambda function on an end-of-life runtime without a dead-letter queue now
  shows both problems; one used to hide the other.
- A Lambda function's state and last update status no longer go blank when
  the list is refreshed or saved to the cache before the next state read.
- The snapshot collector reads Lambda lifecycle fields through `GetFunction`,
  and for ECR records each image the app inspects (the first ten), its
  severity counts from `DescribeImageScanFindings` with any read error kept,
  and the critical and high totals.
- The snapshot collector reads every S3 setting the bucket checks read (policy status, access
  control list, versioning, logging, lifecycle rules, object lock), each from the bucket's own
  region, and the s3 checklist judges every S3 finding from them: a publicly accessible bucket
  carries `!` and counts in the issue badge, the other findings carry `~`, and the Status reads
  the most severe finding with `(+N)` for the others. A refused read that adds to a listed
  resource no longer fails the whole type, and a setting AWS states does not exist is recorded
  as `none`.
- The snapshot collector no longer writes secret values to `snapshot.json`. Glue job arguments,
  and CodeBuild environment variables are recorded by name,
  Parameter Store and Secrets Manager variables by reference, CloudTrail events without their
  request and response payload, a source repository URL without its credentials and a webhook
  subscription by its origin. A `snapshot.json` written by an earlier version still holds the
  old values: delete it or collect again.
- An EC2 instance is reported reachable from the internet only over an address
  family it holds a public address in. A security group rule open to `::/0` no
  longer flags an IPv4-only instance, and an instance with only an IPv6 address
  is now flagged when its subnet routes `::/0` to an internet gateway. Behind an
  egress-only gateway it is not flagged.
- An EC2 instance attached to a security group that is not on the loaded group
  list, whether the list is partial or stale, now reads as not inspected. It
  used to read as clean. The same applies when its subnet's route table is not
  on the loaded list.
- A CloudFront distribution that serves any path over plain HTTP is now
  reported, and the detail names that path. Only the default cache behaviour
  was checked before.
- A trail whose log bucket is public through an ACL grant is now reported. The
  trail and the bucket list now use the same check to decide whether a bucket
  is public.
- Lambda function posture findings and CloudFront missing-origin-bucket
  findings now appear on live sessions. The live clients did not expose the
  calls those checks make, so the checks never ran.
- EC2 internet exposure is now judged per network interface, against that
  interface's own security groups and subnet, so an Elastic IP or an IPv6
  address on a secondary interface is checked. A public IPv4 address counts
  only when its subnet routes `0.0.0.0/0` to an internet gateway; an instance
  behind a NAT gateway is no longer reported exposed. An exposure found while a
  group or route table went unread also reads as not inspected.
- A bucket whose policy is public but whose own `RestrictPublicBuckets` setting
  is on no longer reads as publicly accessible, and neither does the trail
  writing to it. A bucket whose public access block could not be read reads as
  not inspected instead of public.
- A security group's status names the range its rule is actually open to:
  `::/0`, `0.0.0.0/0`, or both. An IPv6-only rule used to read `0.0.0.0/0`.
- A launch template whose AMI is not on a partially loaded AMI list now reads
  as not inspected instead of clean.
- A throttled or timed-out read of an ECS task definition is asked again by the
  next row of the same detail screen instead of repeating the first error.
  A detail row no longer fails with a timeout that belonged to another row
  reading the same resource.
- ACM lists certificates issued over ACME. The snapshot collector asks for the same certificates
  as the app, including every key type.
- A regional web ACL protecting only an API Gateway stage, an AppSync API, a Cognito user pool,
  an App Runner service, a Verified Access instance or an AgentCore gateway no longer reads
  "not associated with any resource".
- OpenSearch lists every domain in a region with more than five, instead of showing each one
  without its engine, instance type and endpoint.
- A CloudFront-scope web ACL's related CloudFront row counts every distribution it protects, not
  only the first 100, and past the page limit reads as a lower bound.

## [3.58.0] - 2026-09-21

### Fixed

- A snapshot deleted into the Recycle Bin now says so, instead of reading as a
  failed snapshot and carrying a failed one's advice: take a fresh copy and
  delete this. It still holds the volume's data, and a retention rule deletes
  it for good when the period ends.
- A DynamoDB table's Billing column now reads `provisioned` on a table that has
  never switched billing mode. DynamoDB reports no billing summary for those,
  and the column was blank.
- A table now lists the PrivateLink interface endpoint reaching DynamoDB
  privately, alongside the gateway endpoint. Only gateway endpoints counted.
- A DocumentDB cluster snapshot list no longer comes back empty when the first
  call is throttled; the call is retried like every sibling list call.
- A cache with encryption at rest on now reads as encrypted. ElastiCache
  reports the at-rest flag false on some encrypted groups and names the
  effective state separately, so those were told to turn encryption on.
- A cache using RBAC user groups is no longer reported as having no
  authentication. ElastiCache refuses an AUTH token alongside a user group, so
  the most secure setup was the one flagged.
- A transit gateway attachment the owning account rejected now shows red and
  says so; it showed no colour and no finding at all.
- A cross-account attachment waiting for acceptance now turns yellow only after
  a day. Every freshly requested attachment turned yellow immediately.
- An API's Related panel no longer counts another API's log group: API `orders`
  counted `orders-v2`'s.
- Opening the targets of a rule on the default event bus now works. EventBridge
  rejects an explicitly empty bus name, so those rules showed a validation
  error.
- A rule enabled for all CloudTrail management events is now flagged when it
  has no targets, like any other enabled rule.
- A Glue 5.0 job no longer carries a "continuous logging off" warning. Glue 5.0
  streams executor output without the argument the warning asks for.
- A Glue job whose latest run expired now reads broken, matching what the job
  runs list already says about that run.
- A pipeline's S3 related count now includes the bucket a source action polls,
  not only a deploy action's target bucket.
- A pipeline with no failed stage now leaves its Status column blank instead of
  claiming `OK`, which read as health for pipelines that had never run.
- An Athena workgroup storing results in Athena owned storage is no longer
  reported as writing them unencrypted; that storage is always encrypted.
- An alarm's threshold now reads as the number CloudWatch reports it at. A
  fixed two decimals hid the thresholds that matter most: an error-rate alarm
  at 0.005 showed `0.00`, which reads as firing on anything above nothing.
- An alarm whose actions are switched off now says how much is wired behind
  the switch on every transition. It counted only the actions on the alarm
  transition, so one paging on recovery or on insufficient data read as wired
  to nothing.
- The certificate list now includes RSA-3072, RSA-4096 and every EC
  certificate. Unasked, ACM answers with RSA-1024 and RSA-2048 alone, so the
  rest were missing from the list and from every pivot resolving one.
- A group is called an orphan only once it has been empty for a month. One
  created this week, which has no members yet by construction, read as one.
- A role IAM has recorded no use for is called dormant only once it is more
  than ninety days old. A role created today read as `dormant role (>90d)`,
  with advice to delete it.
- The MFA column reads `n/a` for a user with no console password. It read
  `true`, though MFA is never looked up for such a user — coverage nobody had
  checked.
- A KMS key scheduled for deletion is no longer asked for its key policy, and
  an AWS-managed key is skipped as intended. Both guards read the key's state
  in a way that never matched, so a key on its way out still carried a
  "policy open to anyone" row nobody could act on.
- A failure to read the KMS alias list is counted on its own. It was counted
  against the keys that were read, so a single key could report
  `failed for 2 of 1 IDs`.
- Secrets inside their recovery window appear in the list, so a secret
  scheduled for deletion can be seen — and restored — while there is still
  time.
- Revealing a secret held as binary says so and gives its size, instead of
  rendering as an empty value that reads like a blank secret.
- A state machine whose latest execution is still running shows that, instead
  of `OK`.
- A CodeBuild project's latest build reads `OK` only when it succeeded. A
  build still running, and one that was cancelled, both claimed success.
- Latest-build status works again for a project with more than a hundred
  builds. CodeBuild refuses the request a9s was sending for exactly those, so
  the busiest projects showed no build status at all.
- The latest-build panel names the phase that ended a build that timed out or
  faulted, not only one that failed, and gives the completion date once
  instead of twice.
- A GitLab or self-managed-GitLab project now gets the warning that its build
  commands come from a file a contributor controls.
- Build log timestamps carry seconds, so lines logged inside the same minute
  no longer share one timestamp.
- Build logs open only once the build has a log stream. Opening them earlier
  asked CloudWatch for an empty stream name and returned an error.
- A distribution served on its own cloudfront.net name no longer warns that
  its minimum TLS is below 1.2. AWS pins that setting to TLSv1 on the default
  certificate whatever the config says, so there was nothing to change.
- The CloudTrail pivot on an access key works for a root call — the
  key-compromise case the pivot exists for.
- A call made from the console is labelled Console wherever CloudTrail
  recorded that fact, which is at the top of the record.
- The ORIGIN column is blank when the record names nothing to derive an origin
  from, rather than showing a `?` that reads like an origin of its own.
- An event acting on several subjects names the first and counts the rest.
  They were joined into one string the column cut mid-identifier.
- An assumed-role event no longer shows a blank `Federation:` line. CloudTrail
  puts an empty federation object on most of them.
- An EventBridge rule scoped to one repository no longer counts for another
  whose ARN is a prefix of it — a rule for `app-worker` was matching `app`.
- A cluster snapshot's source cluster opens from its detail view, when that
  cluster still exists.

- A copied RDS snapshot now says what it was copied from. Its detail view
  showed a parent identifier beside "DB Instances (0)" and nothing that named
  it a copy.
- An MWAA environment's detail view now shows its logging configuration —
  whether task, scheduler, worker and webserver logging is on, and at what
  level. It was visible nowhere.
- In demo mode, an Auto Scaling group's network interfaces, and a database's,
  are the ones that belong to it. Drilling into either listed every interface
  in the account.
- In demo mode, a DocumentDB cluster member's backup coverage now shows in the
  DB instance list. It sat past the point where the second pass stops, so the
  verdict appeared only when that one row was opened.
- In demo mode, three ECS services now show a log count instead of one, and
  the demo pipeline no longer declares two actions AWS would reject.
- In demo mode, an IAM policy's attachment count is the number of principals
  that attach it. 27 policies advertised attachments — up to 12 — that the
  drill into them could not show.
- A load balancer now names every certificate its listeners serve. A listener
  carries one default certificate and serves the rest by SNI, so a
  multi-domain ALB listed one of them while each of the others listed the load
  balancer back.
- A function now shows the triggers wired to an alias or a published version of
  it — an EventBridge rule, an SNS subscription, an S3 notification, an ALB
  target group or a Lambda@Edge association that names a qualified ARN. It
  showed none of them, and showed instead any of them that named another
  account's function of the same name.
- An instance and a node group now agree about membership. An instance
  carrying one of the two EKS tags listed every node group of that name in
  every cluster, while each of those node groups listed no instance.
- A bucket no longer states that no Athena workgroup writes to it when a
  workgroup's configuration could not be read; the count says it is a lower
  bound.
- A task whose task definition could not be read no longer reports that it
  uses no secrets, no SSM parameters and no IAM role. Those live on the
  definition, and the rows now read as unknown.
- A table now names the functions consuming it through a stream it has since
  replaced. Disabling and re-enabling streams mints a new stream, and a
  consumer built against the old one kept listing the table while the table
  listed nothing.

- A volume attached to several instances at once now names all of them. EBS
  Multi-Attach puts one io1/io2 volume on up to 16 instances, and the volume
  listed only the first, while each instance listed the volume. The volume's
  related row is labelled "EC2 Instances" and the list's Attached To column
  is wide enough to show more than one.
- A VPC's main route table now lists the subnets that route through it. A
  subnet with no route table of its own follows the main table, and AWS
  returns no subnet id for that association, so the table showed no subnets
  while every one of those subnets showed the table.
- A network interface now lists the Elastic IPs bound to its secondary private
  addresses, not just the one on its primary address. The Elastic IP listed
  the interface either way.
- Data that lives in another region is now read where it lives, instead of
  being reported missing. A CloudFront distribution shows its us-east-1
  certificate and its CloudFront alarms from any session region; a CloudFront
  web ACL shows its distributions, its logging and its rule summary instead of
  a blank row; a bucket in another region shows its posture, policy, CORS,
  lifecycle, encryption key, access-log target and objects rather than errors
  or zeroes; a trail shows the log group and the log bucket in its own home
  region. A call to another region that fails now renders as unknown rather
  than as a proven zero, so an empty answer and an answer nobody could ask are
  no longer the same row.
- Enter on a related count found in another region opens that region's list.
  The panel would say "Log Groups (1)", "Certificates (1)" and then the screen
  would come up empty, because the list behind it was still read in the
  session's own region — an empty screen the operator could not tell from a
  real zero. A trail's log group, a hosted zone's query-log group, a
  distribution's certificate and a CloudFront web ACL's log group now list,
  page and open where they live, with the region named above the rows, and a
  region that refuses the read says so instead of showing an empty list.
- A CloudFront web ACL's CloudTrail events and CloudWatch alarms are looked up
  in us-east-1, where AWS serves and records everything about it. From any
  other session region it used to report no events and no alarms for an ACL
  that had both.
- A bucket whose region could not be read once is asked again. A single
  timeout or throttle used to leave that bucket's tags, encryption, logging,
  policy and public-access unreadable for the rest of the session.
- `a9s-snapshot` records CloudFront-scope web ACLs whatever region the profile
  names, instead of writing an empty list outside us-east-1.
- A CloudFront web ACL is no longer reported as attached to nothing. Its
  associations are read from CloudFront, which is the only service that
  reports them, and its "Load Balancers" and "API Gateways" pivots now show a
  definite 0, which is what a CloudFront-scope ACL can ever have.

- Two resources that share a name no longer show as one row. AWS scopes an ECS
  service name to its cluster, a CodeArtifact repository name to its domain, an
  EventBridge rule name to its event bus and a group's inline policy name to
  the group, so two of them with one name used to collapse into a single row
  and the second resource simply was not on the screen. Each row now carries
  its parent with it, the columns still show the bare name, and every related
  pivot into those types opens the row it means.
- The EventBridge rule list holds every bus's rules, not only the default
  bus's. An account that routes its own events through a bus of its own saw
  none of those rules at all, and a pivot from one of their targets back to
  the rule opened nothing.
- An event view shows every event, not one row per minute. Alarm history, RDS
  events and the CloudWatch and CodeBuild log views keyed their rows by a
  minute-precision timestamp or by a position in the response, so several
  events of one minute replaced each other and a line's findings jumped to
  another line as soon as a newer line arrived.
- A page that carries one ID twice now says so in the status bar and names the
  ID, instead of dropping the second row without a word.
- The demo account no longer lists a subnet twice, and the prod-lake bucket's
  folders no longer appear both in their parent's listing and as folders of
  their own.
- A target group's health view shows one row per registration. An instance or
  IP registered on two ports — the normal shape of an ECS service with dynamic
  port mapping — showed a single row whose health was whichever registration
  answered first, so an unhealthy port hid behind a healthy one.
- A log view keeps a line that is repeated inside the same millisecond. The
  CloudWatch Logs and CodeBuild log views keyed a row by its timestamp and its
  text, so the second of two identical lines was dropped.
- The CloudTrail Events pivot of a node group, an ECS service, an EventBridge
  rule and a CodeArtifact repository shows only the events of that parent's
  resource. CloudTrail is searched by the bare name, so a namesake in another
  cluster, on another bus or in another domain contributed its events to the
  list unlabelled.
- The IAM Policies pivot of a role, user or group opens the policy that is
  attached. An account may own a policy whose name AWS also uses, and the
  account's own one used to answer for both, so an AWS-managed attachment
  opened a local policy's document and verdicts.
- An ECS service's Tasks and EventBridge Rules rows count only its own
  cluster's. A service name is unique within a cluster, and both pivots
  matched the bare name, so a namesake service's tasks and rules were counted
  and opened as this one's.
- The detail header of an alarm-history, RDS-event or build-log row reads the
  event, not its synthetic key.

- A CloudTrail event that names another account's principal or resource no
  longer opens this account's role, secret or key of the same name. The
  detail's Principal, Role, Secret and Key rows carry the reference the event
  recorded and are opened through the same account-aware resolution the list
  and the related panel already used, so a foreign-account reference is shown
  with its account and offers nothing to open.
- An IAM role's CloudTrail row now answers with the events recorded for the
  role — who created it, who attached its policies, who changed its trust —
  looked up by its ARN in us-east-1. It previously sent no filter at all and
  paged the account's whole 90-day history fifty events at a time, which read
  as "no activity".
- An IAM user's CloudTrail events are read in the Region the operator is
  browsing. The lookup selects the caller, and a user's calls are recorded
  where they were made, so pinning it to us-east-1 hid everything else.
- A CloudTrail list read from another Region says so on the screen, and a
  "CT events by …" pivot taken off an event searches the Region that event was
  recorded in rather than the session's.
- The TARGET column and the detail's TARGET section are one extraction: the
  column used a second copy whose fallback returned a random request
  parameter, so the same event's cell changed between refreshes and disagreed
  with its own detail.
- A "CT events by Username" pivot now works on the assumed-role, service and
  federated events that are most of an account's history; it read a field that
  is deliberately empty for all of them. A self-pivot row that carries a lookup
  is no longer hidden as if it had resolved to nothing.

- A resource's CloudTrail events are now the same set wherever they are
  reached. The `t` hotkey, the detail's CloudTrail Events row and the drilled
  event list all send one lookup, built from the resource type's CloudTrail
  key — a repository ARN for ECR, the resource's name everywhere else — and it
  matches what CloudTrail recorded exactly. CloudTrail records a resource by
  its name or by its ARN depending on the call, so a lookup that comes back
  empty is retried once under the other spelling and then paged under whichever
  answered. An ECS cluster
  `prod` no longer counts the events of `prod-batch`, an ECR repository or ECS
  service no longer counts every event whose name merely contains its own, and
  a CloudWatch alarm no longer shows every alarm-configuration event in the
  account. A DocumentDB cluster's `t` key and its CloudTrail row now name the
  same events.
- CloudTrail events of a global service are now looked up where AWS records
  them. A Route 53 hosted zone, a CloudFront distribution and an IAM user,
  role, group or policy read their events from us-east-1, and a trail from its
  home Region, so their CloudTrail row is no longer empty for an operator
  browsing any other Region.
- Ctrl+R on a filtered list — the `t` event list, a related drill — re-runs
  that list's own lookup instead of fetching the whole type.

- Columns and detail rows that could never carry a value now do. Athena's Cost
  Cap reads the per-query scan limit the workgroup configures, and a CodeBuild
  or CloudWatch log line's Event ID row shows the event's id. A Launch Template,
  MWAA environment, Transfer server, Transfer agreement, VPC peering
  connection, Redis replication group and CodePipeline stage can now be
  addressed by field path in a `~/.a9s/views/` file: the views reference lists
  every field of the object a9s actually holds for them.
- Detail rows an operator could jump from but never see are now shown: an EC2
  instance's network interfaces, an ECS cluster's execute-command
  configuration, a Lambda function's KMS key, an OpenSearch domain's VPC
  options, a Redshift cluster's VPC, an EFS file system's KMS key, a
  CloudTrail trail's SNS topic and CloudWatch Logs role, a CloudFormation
  stack's notification topics, and a CodeBuild project's encryption key and
  VPC configuration.
- Demo mode now shows CodeBuild build logs and ECS service logs, which drilled
  into an empty list.
- A log group and the alarms watching it now find each other through the
  metric filter that links them. A filter turns a log pattern into a metric in
  a namespace the operator chose, and the alarm is over that metric, so
  nothing on either side names the other: a log group's CW Alarms row reads
  its filters once and matches the alarms over what they emit, and an alarm's
  Log Groups row looks up the filters that emit the metric it watches. The
  CloudTrail or audit group whose alarm the panel used to report as a proven
  zero now shows it.
- An MWAA environment's alarms are found where Airflow publishes its metrics —
  the `AmazonMWAA` namespace with an `Environment` dimension — as well as
  under `AWS/MWAA`. An ECS task shows the alarms over the cluster it runs in,
  and of those, a service's alarms only when it is a task of that service. A
  Beanstalk worker environment shows the alarms on its daemon's health metric.
  A VPC endpoint matches alarms written against either spelling of the
  endpoint dimension. An Elastic IP no longer counts the alarms on the
  instance behind it: what an address is metered on is its network interface.
- A resource's CloudWatch Alarms row and an alarm's own rows of what it
  watches now read one table of which metric namespaces and dimensions name
  each kind of resource, so the two ends always agree. An alarm counts for a
  resource only in the namespace that resource's service publishes under — an
  EKS alarm on a cluster called `prod` is no longer an alarm on the ECS
  cluster of that name, and an alarm merely named after an Elastic Beanstalk
  environment is not an alarm on it. A metric-math or anomaly-detection alarm,
  which names what it watches inside its metric queries rather than in
  top-level dimensions, now appears on that resource: a 5xx-ratio alarm shows
  on its load balancer. An alarm that runs an Auto Scaling policy shows on
  that group, and one that notifies a topic shows on that topic, without
  either having to be a dimension.
- An ECS service's and task's Log Groups row now names the groups their
  containers actually write to — the `awslogs-group` of the task definition,
  read once per family — instead of every group whose name happened to carry
  the family's. An ECS cluster's row names the one log group a cluster has of
  its own, where its `ecs exec` session transcripts are written, and reads
  `(0)` for a cluster that sends them nowhere.
- A related row whose resource names its own neighbours now counts them
  exactly, instead of adding a `+` because the account holds more resources of
  that type than one page. A service's or task's log groups, a task's roles, a
  secret's rotation function, a build project's artifact buckets, a
  distribution's origin buckets, a cluster's cache alarm topic, a bucket's
  policy roles, a zone's APIs and query-log groups: the resource names them, so
  an unread page can hold more rows of that type but none of this resource's.
  The `+` stays where a named neighbour produced no row — it is on an unread
  page, or in an account the session cannot see — and a build project's
  artifact buckets now say so instead of always reading as exact.
- Opening an ECS service or task reads its task definition once, however many
  rows of that screen are answered from it. On a throttled account the rows no
  longer each spend their own retry budget on the same call, and every row
  reading that definition — the images, the log groups, the secrets — answers
  from the same read, so they cannot disagree about what the workload runs.
- A related row no longer counts what it only guessed. An EC2 instance's log
  groups and the API Gateways of a function are matched on a name an operator
  chose, so they are offered as candidates — the row lists them and navigates,
  without a number that says they were found to belong to the resource. What
  binds them is written where no list response reaches: a CloudWatch agent's
  configuration, an API's integrations. An ECS service or task whose
  definition cannot be read falls back to the same candidate row.
- A queue and its dead-letter queue no longer share each other's SNS
  subscriptions and topics: a subscription delivers to the queue whose ARN is
  its endpoint, whole, and `…:orders` is the prefix of `…:orders-dlq`.
- A certificate's hosted-zone row names the zone that actually holds its
  validation record: the innermost public zone whose name is the record's
  parent at a label boundary. `app.notexample.com` no longer pivots to
  `example.com`, and a private zone of the same name no longer wins over the
  public parent that validates it.
- A CloudFront distribution's hosted-zone row says `(0+)` where a zone's
  records were read only to the end of one page, instead of a dimmed `(0)`
  contradicting the `(0+)` the zone's own CloudFront row shows.
- A Systems Manager parameter's name is read for a credential by the one rule
  that reads an environment variable's, so `/prod/api/aws_access_key_id`,
  `client_secret_v2`, `db_pass`, `auth_token` and `private_key` are flagged as
  plaintext on a String parameter, as the identical name already was in a
  Lambda or CodeBuild environment variable.
- An API Gateway's CloudFront row counts only the distributions fronting its
  own invoke host: the API id is the whole label before `.execute-api.`, so an
  API whose id merely contains another's no longer claims its distributions.
- A VPC peering connection's route-table row counts only the tables that still
  route to it; a blackhole route keeps the stale `pcx-` id after the
  connection is deleted, and every other route pivot already skipped it.
- A launch template lists the Auto Scaling groups that name it by name, not
  only those naming it by id — the Auto Scaling API requires either — as the
  node-group row already did.

- Both directions of a relationship now read it the same way, so a resource no
  longer lists a neighbour the neighbour denies. An ECR repository lists only
  the tasks, services, build projects and functions running an image of that
  repository — `api` no longer lists `api-worker`'s or `team/api`'s images, nor
  the same repository name in another account or region — and each of those
  lists back only the repository its image belongs to; a container-packaged
  function's repository is read from its image URI instead of every
  image-packaged function being offered. An internet, NAT or transit gateway no
  longer lists a route table whose only route to it is a blackhole, matching
  what the route table already showed. A Lambda hyperplane ENI and its function
  find each other through the interface type EC2 gives them, and an ordinary
  interface that merely mentions Lambda in its description is a resolved zero.
  A file system and a subnet find each other through the file system id written
  in the mount-target interface's description, whole, so `fs-9a13661e` is no
  longer the prefix of another file system. A CloudFront distribution and a
  load balancer match on the DNS name whatever the load balancer's kind and
  whatever case the origin was typed in, a hosted zone's alias record now finds
  a network load balancer as it finds an application one, and a distribution
  lists the zones whose records actually point at it instead of every zone
  whose name covers one of its aliases.
- An Auto Scaling group, node group or cluster that names a launch template
  without a version now opens the version it launches from — the template's
  default — where it previously opened the latest one, so the AMI, security
  groups and role shown are a canary's only when the group is pinned to it.
- A Systems Manager parameter is judged once: the Status cell, the row colour
  and the finding come from one rule, so `/prod/orders/db/password` no longer
  reads "plaintext" in a row carrying no finding and coloured healthy. A value
  unchanged in over a year is flagged whether it is encrypted or not.
- An Aurora or Multi-AZ DB cluster answered by the RDS API gets the same
  findings as the DocumentDB API gives the same cluster, including a cluster
  AWS reported without a status, which previously crashed the fetch.

- A DB, cluster or EBS snapshot copied from another region or account is no
  longer flagged "orphan: source ... deleted": its parent was never in this
  region's list, and its source pivot no longer points at a local volume,
  instance or cluster that happens to share the source's name. A cluster
  snapshot copied within the same region and account still resolves its
  cluster. DB and cluster snapshots are matched to the instance or cluster
  they were taken from by its resource ID (by name and creation time for
  DocumentDB), so a snapshot of a renamed instance keeps its parent, and a new
  instance or cluster that reuses a deleted one's name no longer claims its
  snapshots, its retention check or its Backup plans; the orphan's Source row
  then says a newer cluster or instance has that name. The DB snapshot's
  instance field opens the instance its DB Instances row names, and an EBS
  snapshot's EC2 Instance row counts the CreateImage instance only while it
  is still in the loaded instance list.
- Related-panel rows walk every page of the AWS list they read, so a count is
  the whole answer and not the first page: an IAM group's members and
  policies, a user's groups and policies, a role's policies, a policy's
  roles, users and groups, a function's event sources, an API's
  integrations, custom domains, mappings, VPC links and authorizers, a
  cluster's node groups and instances, a load balancer's listeners, a
  gateway's attachments, a VPC's transit gateways, a log group's
  subscription filters, a plan's backup selections, a stack's resources, a
  rule's targets and the EventBridge rules that target a pipeline, a state
  machine or a queue. A walk that stops at its page cap renders `(N+)` and
  stays navigable instead of showing a short count as exact. The ECS service
  and task lists now show every service and task of a cluster, resuming
  inside a large cluster instead of skipping to the next one.
- A related row says how far it looked: only a search that read every place
  the relation is recorded shows the dimmed `(0)` dead end. A pivot AWS
  records no link for, a lookup that had nothing to search with, and
  matches found by a shared property (an instance's target groups in its
  VPC, an RDS-managed network interface on a shared security group, the
  account-wide transit-gateway service-linked role, a secret whose name
  mentions CodeArtifact, a rotation Lambda's default log group after a
  failed read) now render as a blank, navigable row rather than a count or
  a proven zero. A target list holding rows whose details could not be read
  is reported as a lower bound. ECS clusters are fetched with their
  configuration and tags, so the execute-command key and the CloudFormation
  stack rows are answered from what was read. The Glue → Athena and
  CodePipeline → CodeArtifact pivots are gone: neither AWS API records the
  link.
- A partial read stays visible all the way to the count. A pivot that reaches
  its targets through an intermediate list — an ECS service's load balancers
  through its target groups, an ECS task's security groups and a subnet's
  file systems through network interfaces — renders `(N+)` when that
  intermediate list was read in part. A target list holding a row of another
  type, or a row whose details could not be read, is a lower bound for the
  pivots that scan it directly, and a list the detail view prefetched reports
  the same completeness as the same list fetched on demand. A Redis
  replication group's security groups and subnets, and every backup-plan
  pivot, leave the row blank when the list they match against was never read,
  instead of showing a dead-end zero. Candidate matches stay candidates when
  the scan stops short, and the per-resource docs now mark every pivot that
  can answer with a lower bound.
- Resource and trust policies are read the way IAM applies them: an explicit
  Deny that takes a grant from everyone, or fences it to an account,
  organisation, VPC endpoint, address range or the principals a NotPrincipal
  block names, clears the "open to anyone" finding on DynamoDB, SQS, SNS,
  ECR, EFS, KMS, Secrets Manager, CodeArtifact, API Gateway, OpenSearch and
  VPC endpoint rows, and a grant only AWS service principals satisfy (`aws:PrincipalIsAWSService`) is no longer public. The
  role, user and group pivots of roles, SNS topics, KMS keys, ECR
  repositories, secrets and buckets no longer list a principal the policy
  denies or match another account's principal to a local row. When STS cannot
  name the session's account, the resource's ARN supplies it, so a secret or
  table granting its own account's role is not reported as shared. A policy
  that does not parse leaves the row or pivot unknown instead of flagged or
  empty, and an API Gateway REST API's escaped policy is read as the
  document it encodes.
- A policy condition that holds for a request without the key
  (`ForAllValues:`), or that names the resource being called
  (`aws:ResourceAccount`, `aws:ResourceOrgID`, `aws:ResourceOrgPaths`,
  `s3:ResourceAccount`) on that resource's own policy, no longer hides an
  "open to anyone" or "anyone can assume this role" finding; a
  `ForAnyValue:` negated Deny no longer counts as a fence. An API Gateway
  REST API whose resource policy grants only named principals, only denies,
  or loses its wildcard grant to a Deny is no longer reported as open to the
  internet. An IAM policy that allows `*` on `*` beside an unconditional Deny is no longer
  reported as full administrator, and a Deny with `NotAction` (for example
  "deny everything but S3 and Logs") now removes the privilege-escalation
  combinations it covers.
- Backup coverage reads each backup selection on its own, as AWS Backup
  does: an exclusion in one selection no longer hides a resource another
  selection of the same plan takes in, a selection's tag conditions now
  narrow its resource list instead of widening it, and the EBS snapshot
  Backup panel matches wildcard selections. A plan whose selections could
  not all be read, or whose verdict turns on tags a9s could not read, shows
  the Backup Plans count as unknown and raises no "not covered by a backup
  plan" warning.
- Backup coverage follows what AWS Backup actually protects: an Aurora,
  DocumentDB or Neptune instance is judged by its cluster, a bucket in
  another Region is covered by none of the session's plans, and a match on
  `*`, a service name or tags alone counts only for resource types the
  Region has opted in to AWS Backup; an Aurora, DocumentDB or Neptune
  cluster counts as covered only while its engine is opted in, however a
  plan names it. A row the coverage check cannot decide is marked
  `not inspected` with the check that stopped it, and a backup list restored
  from disk is read live before the check runs.
- A row that the attention checks could only partly answer keeps what they
  did prove: the finding shows in the list, colours the row and counts in the
  menu badge, beside the `not inspected` mark for the check that did not
  answer.
- A row whose check was never sent because the Wave 2 deadline passed is
  marked `not inspected: stopped at the Wave 2 deadline` instead of looking
  clean, and the enrichment reports the timeout.
- An EventBridge rule whose target list could not be read no longer shows
  "enabled rule has no targets", and its Targets column is left blank
  instead of reading 0.
- An account-wide check stopped by a refused or throttled call names that
  call on the rows it never reached instead of "stopped at the inspection
  cap".
- The 50-resource inspection cap is spent only on resources a check applies
  to: SES email addresses no longer crowd out domains for the DKIM check,
  Lambda log groups no longer crowd out CloudTrail log groups for the
  metric-filter check, and automated RDS snapshots no longer crowd out manual
  ones for the public-share check. Resources a check never applies to are no
  longer marked `not inspected`.
- A check that joins against another list (backup plans, snapshots,
  security groups, network interfaces, route tables, AMIs, buckets,
  addresses) marks the rows it could not judge `not inspected: <list> list
  incomplete` when that list cannot be read or is not loaded in full,
  instead of clearing their earlier findings. A list opened before the
  startup sweep has loaded that other list reads its first page itself.
- A KMS key whose rotation status was refused, a Lambda function whose
  policy could not be parsed, a bucket whose public access block could not be
  read, a CloudFront origin bucket whose HeadBucket did not answer, a resource
  policy naming an account while the session's own account is unknown, and an
  ECS or CodeBuild item a batch describe did not return are all marked
  `not inspected` instead of looking clean.
- The menu issue badge reads `N+` by one rule on the startup sweep, after a
  single-row check and after a restart: only when a check that can raise a
  `!` issue did not answer. Types whose checks raise only `~` findings, such
  as Redshift, keep an exact count.
- A CloudFormation stack that both failed and drifted shows both findings.
- A CodeBuild project whose latest build could not be read is marked
  `not inspected` instead of looking clean.
- A related-resources row that shows a count now opens the resources it
  counted. Every type reads the references other resources hold to it the
  same way, whether the reference is a full ARN, a qualified Lambda ARN, a KMS
  alias, a secret ARN with its random suffix or a container's JSON-key tail,
  an EFS access point, or a Route 53 zone ID. Before, API Gateway
  certificates, ECS task secrets, SSM parameter keys and several other rows
  showed a count and opened an empty list.
- A field in the detail view that names another resource opens the same
  resource its related row counts. Target group load balancers,
  internet gateways and peering connections now open; a gateway value of
  `local` is no longer offered.
- A reference to a resource in another account or region is no longer
  counted as the local resource with the same name, and the count is marked
  as a lower bound.
- CloudWatch alarms count an ECS or EKS cluster only under that service's
  metric namespace, so an EKS alarm no longer shows up as an ECS cluster.
- A WAF web ACL's Load Balancers row lists load balancers only, and its Log
  Groups row lists CloudWatch log groups only.
- A KMS row counts the AWS-managed key behind an `alias/aws/...` alias (for
  example the default SSM or S3 key), and a key named by any of its aliases,
  not only the one the key list shows; Enter opens that key.
- A CloudFront distribution's S3 Buckets row counts its standard-logging
  bucket beside its origin buckets.
- An ECS task on EC2 lists the EC2 instance it runs on, read from its
  container instance; before, the row named the container instance's ID,
  which is not an instance.
- A CloudWatch alarm on an API Gateway or WAF web ACL finds the API or ACL
  by the name its dimension carries, and no longer offers a name that matches
  no loaded row.
- An Auto Scaling group's Load Balancers row no longer counts Classic load
  balancer names, which the Load Balancers list does not hold.
- A KMS row keeps the keys it could read when looking up one of several
  aliases fails, and marks its count as a lower bound instead of failing
  outright. A KMS key's Secrets, Volumes and RDS rows match references to
  the key by any of its aliases.
- A detail field naming a KMS alias opens the key even when the KMS list has
  not been loaded.
- A CloudTrail event from another account no longer fills the role and user
  of the local namesake.
- A Step Functions execution history shows the state name a person wrote in
  their state machine definition, verbatim, in its State column, and carries
  the event's own verdict in a new Status column beside it. A failed event
  names the kind of failure it was — a Lambda error, an execution timeout, a
  manual abort — instead of every one of them reading `task failed`.

### Changed

- Three related-panel rows are renamed to say what they list: a stream's
  "DynamoDB Streams" is "DynamoDB Tables", a cluster snapshot's "DocumentDB
  Cluster" is "DB Cluster" (the type covers Aurora and Multi-AZ RDS clusters
  too), and a bucket's "Backup" is "Backup Plans", as on every other type.

### Removed

- The Log Groups row of a CloudFront distribution and the SSM Parameters row
  of an EC2 instance. A distribution names no log group (its access logs go
  to S3, now counted under S3 Buckets), and no SSM parameter stands for an
  instance; both rows showed a count that opened nothing.

## [3.57.2] - 2026-09-16

### Added

- A bucket whose access control list grants a permission to anyone at all, or
  to every signed-in AWS account, now reports "publicly accessible", the same
  broken-tier finding a public bucket policy reports, with a row naming the
  group and the permission.
  A bucket that ignores public access control lists does not report it. A
  bucket public both ways reports it once and shows both rows.

### Fixed

- The Principal row of a CloudTrail event opens the IAM role when the caller
  arrived as the role itself, not only through an assumed-role session. A role
  or user that lives under an IAM path opens by its own name instead of
  failing to resolve; the row still shows the full ARN. An ARN that names no
  principal is shown but not offered to open.

- The TARGET of a CloudTrail event whose record names no resource no longer
  changes between two viewings of the same event. Among the request parameters
  a9s now prefers an ARN, then an id, then a name, so a call carrying both a
  role name and a role ARN always shows the ARN.

- The reason a CloudTrail event was flagged (a failed call, a destructive or
  modifying action, root or cross-account activity) is now stored on the row
  and declared in its field list, so it travels with the event instead of
  being recomputed from the severity tier alone.

- A bucket row now carries every event notification destination, not the first
  of each kind, so the Lambda, SNS and SQS rows of a bucket that fans one event
  out to several targets list all of them. A lookup that was refused reports
  the refusal instead of an empty list, and a bucket in another region shows
  "0+" rather than a confident zero. The S3 Buckets row of a Lambda function
  shows "N+" when any bucket's notification lookup did not answer, since one of
  those buckets may be notifying the function.

- The Route 53 row of a bucket, and the S3 Buckets row of a hosted zone, now
  agree when a zone has more DNS records than a9s reads in one page: both show
  "N+" instead of a count that silently omits the records nobody fetched.

- The S3 Buckets row of a hosted zone now finds the buckets its website alias
  records point at. The bucket is taken from the record's own name, which is
  what AWS requires it to be; previously it was read out of the alias target,
  which never contains it, and the row was always empty.

- The CloudFront and S3 rows now match a bucket against the whole origin
  hostname. A distribution serving "my-assets" no longer appears on the bucket
  "assets", and a host that merely contains "s3", such as a proxy, no longer
  reads as a bucket. A bucket whose own name contains dots or an "s3" label is
  now matched whole, in the origin list and in the access-log destination.

- The S3 Buckets and EventBridge Rules rows of a CloudFormation stack now show
  "(N+)" when the stack has more resources than the one page a9s reads, so a
  stack whose buckets all sit on a later page no longer shows a dead-end "(0)".

- Two clusters that each own a node group of the same name now show two node
  group rows. The list identifies a node group by its cluster and its name, so
  the second "workers" is no longer dropped or shown as the first cluster's
  node group. The Node Group column, the console link and the CloudTrail pivot
  still use the bare name.

- The "CT events by SharedEventId" pivot on a cross-account CloudTrail event
  now returns the sibling events instead of an error. CloudTrail cannot filter
  on the shared event id, so a9s fetches the page and keeps the events whose
  shared event id matches. An event whose record carries no shared event id
  scopes the drill by its own event id.

- A cluster whose node groups do not fit in one page now contributes all of
  them to the EKS cluster's AMI and EC2 Instances rows; previously only the
  first page counted. A cluster with more than fifty node group scaling groups
  no longer turns its EC2 Instances row into an error.

- The CloudTrail Events row of an EKS cluster counts only that cluster's own
  events. Events belonging to a cluster whose name merely contains this one's
  ("prod" inside "prod-blue"), and events about other kinds of resource that
  happen to share the name, are no longer counted.

- The snapshot tool writes its JSON file atomically and places its output
  directory under `--out` with the same escaping the on-disk cache uses. An
  interrupted write leaves the previous snapshot intact, so a later partial
  refresh still carries every other section.

## [3.57.1] - 2026-09-15

### Fixed

- The error log's "failed for N of M IDs" line counts resources in both
  numbers. A check that reads several things about one resource and is refused
  on two of them used to count both refusals, so the line could claim more
  failures than there are resources — "failed for 220 of 50 IDs" for fifty
  buckets. The reasons after the colon still say how many calls each refusal
  covered. The state-machine line's total now counts every machine the check
  read, so an EXPRESS workflow whose configuration read is refused reads
  "failed for 1 of 1 IDs" instead of "1 of 0".

- Every check that reads several things about one resource names the check in
  the error log instead of one of its calls. A repository whose two policy
  reads were refused read as "DescribeImages failed", the one call that
  answered, and a web ACL whose associations could not be listed read as
  "GetLoggingConfiguration failed". They now read "repository posture", "load
  balancer attributes and listeners", "function policy and URL posture", "web
  ACL logging and associations", "hosted zone posture and records" and "state
  machine executions and configuration", the way the bucket and key posture
  lines already did. The reason after the colon still names the exact action
  the role lacks. The load-balancer line's total counts each balancer once
  rather than once per call.

## [3.57.0] - 2026-09-15

### Fixed

- A live start whose on-disk cache loads before the AWS connection completes
  now runs its availability scan. When that order happened the menu stayed at
  "verifying 0/70" for the whole session, no row ever got a count or an issue
  badge from the scan, and only the types the operator opened by hand showed
  anything at all.

- The main menu's "refreshing…" line clears when the start-up scan finishes.
  In the terminal it stayed on screen for the rest of the session, so a
  finished start-up looked like a stuck one. It now shows exactly while the
  scan is running, the same as the frame title's progress and the web menu.

- A role's attached AWS-managed AdministratorAccess and PowerUserAccess
  policies are two different rows in the role-policies view: "administrator
  access" and "broad power access", at the same severity. Both read
  "over-privileged" before, so the Status cell said the same for full admin
  and broad power. The demo carries one role of each.

- A row the last sweep could not inspect still says so after a restart. The
  check that refused is saved with the row on the sweep's own save and comes
  back with it, so a row whose posture is unknown no longer reads as verified
  until the next sweep runs. The issue badge saved with the type stays a
  lower bound while such rows exist, as the menu already showed it.

- Opening the detail of a row the sweep left at its inspection cap runs that
  row's checks on demand: the Attention block shows what they found, or a
  clean row, and the list's Status cell agrees. The answer is saved with the
  row, so it survives a restart and a sweep that was already running when the
  detail opened, and a global refresh forgets it with everything else. A
  check refused on demand still lands the fields it read before the refusal,
  and a column a check rewrote shows on the open detail as it does in the
  list. The check runs on the live row only: a row still shown from the
  cache stays at its cap until the list lands.
  The cap itself is unchanged; every other row keeps the sweep's answer.

- The web page's `:profile` and `:region` commands open their selectors; they
  showed nothing before. `:theme` on the web page says that themes are a
  terminal setting instead of opening a blank screen.

- `a9s --web --no-cache -c <resource>` opens the resource once connected, as
  the terminal does; the startup command was dropped without a cache.

- A profile or region switched at startup, before the background connect has
  been dispatched, is the pair the web session signs in to. It connected the
  pair it was started with, so a session that had already moved on reported
  another account's resources under the new profile's name.

- `a9s --demo --web` keeps its cache unless `--no-cache` is passed, the way
  the terminal demo does. The web demo always ran cacheless, so the menu's
  issue badges came up on a path the installed app never takes.

- A refused AWS call that has run out of retries returns as soon as the last
  attempt fails, instead of sleeping one more backoff first.

- The SNS topic, Route 53 zone and API Gateway posture sweeps read each row's
  AWS answer without holding the others behind it, so a slow account's Wave-2
  sweep finishes in the time the slowest row takes rather than the sum.

- Two web sessions on one profile no longer trip over each other saving the
  Cost Explorer cache: each save writes its own temporary file, and saves of
  one file take turns, which Windows requires before a rename onto it.

- A JSON action posted to the web server is capped at 1 MiB like a form
  action.

- The detail view masks a value the secret scanner flagged, wherever the
  resource's own configuration is shown (a Lambda's environment, a CloudTrail
  event's raw request block). The scanner's rows name where a credential
  sits; the dump beside them printed the credential.

- Leftover view files from before two resource types were renamed no longer
  produce a config error on every start. A file written for `docdb-snap` or
  `rds-snap` is moved to the name in use, or set aside if you already have a
  file under that name, and either way it is recorded in the debug log rather
  than shown as your mistake. A file naming a type a9s has never had is still
  reported.

- The menu count for a resource type now follows a full list downward. A list
  that reached the end of the type and found five is the answer for that type,
  so a badge left at 200 by an earlier count is replaced instead of kept, even
  when that earlier count was itself exact. The stale number could also reach
  the on-disk count for the type, where it outlived the session that produced
  it.

- A Redis replication group or database cluster whose subnets cannot be reached
  now says which it is. The panel showed a bare `?` for three different
  answers: the group has no member cluster to read, the member is not in a
  subnet group at all, or the call to look failed. The first two now read as a
  proven zero and the third reads as the error, on the Subnets and VPC rows of
  both types. A group with no members reads zero on its Security Groups and SNS
  Topics rows too, which used to render a label with no count beside it.
- A CloudTrail event that names a secret by its full ARN now finds it. Secrets
  Manager appends six random characters to the ARN that the secret's name does
  not carry, so the event could never be matched against the secrets list and
  the row read zero. The panel now matches an event's ARN against the list's
  own ARN, which is exact rather than guessed.
- A hosted zone no longer reports load balancers, CloudFront distributions or
  other targets that do not exist. Its alias records name a DNS target, and the
  panel used to turn that name straight into a count, so a zone whose alias
  pointed at a deleted load balancer showed one anyway and dead-ended on Enter.
  Every alias pivot now reports only what the target list confirms, and reads
  as unknown when no list has been read.

- A related row no longer reads as a confident zero when nothing behind it was
  read at all. Twenty-nine pivots across S3, Redis, Document DB, RDS, DynamoDB,
  EC2, ECS, EKS, EFS, Lambda, SES and WAF now read as unknown when the list they
  answer from was never fetched, instead of a zero, or a zero with a "more to
  come" marker that implied a list had been seen. A cluster snapshot no longer
  reports the parent cluster it names as present without checking. A list that
  was fetched but came back partial still reports what it found, marked as a
  lower bound.

- The role a CloudTrail event names is now reported only once the role list
  confirms it still exists. An event body records what was there at the time,
  so an event naming a since-deleted role used to answer with a count that
  went nowhere on Enter. With no role list read yet, the row now reads as
  unknown rather than guessing, and a role filed under a path is matched by
  its whole name instead of a trailing fragment that could belong to a
  different role. Where only part of the list was read, every CloudTrail event
  pivot now reports what those pages confirmed, marked as a lower bound, which
  is the same reading the rest of the related panel uses.

- A load balancer with several listeners in the clear, or several on a weak
  TLS policy, now names every affected port rather than the first one, and its
  listeners are read to the end instead of one page deep, so a listener no
  longer hides behind whichever listeners AWS returned first. Each supporting
  row leads with its port, so a balancer with three of them says which three.

- An IAM user whose access-key last use could not be read now reads as
  unknown rather than clean. The key that could not be read is exactly the
  one that might be idle.

- A role opened from another view now reports the same problems as the same
  role in its list. The drill skipped inline policies, so a privilege-
  escalation policy was visible one way and invisible the other.

- Pending-maintenance results survive a failed page. A later page failing
  used to discard the instances the earlier pages had already named.

- CodeArtifact repository policies are read by parsing them, not by matching
  text, so a pretty-printed policy is no longer missed and one scoped to an
  organisation is no longer called public.

- A VPC endpoint that grants every action of its own service to every
  principal now reports as open. The endpoint only ever fronts that service,
  so the narrower wildcard withholds nothing.

- Policy documents decode one way everywhere. A literal "+" inside a policy
  survived at one site and became a space at another, so the same document
  read differently depending on which view asked.

- Redshift parameter groups are read once each and concurrently, instead of
  serialising every cluster in the pass behind one lock.

- An ECS service event newer than the window is no longer missed because an
  older event preceded it in the list.
- Demo mode showed sixteen database instances with deletion protection
  turned off, burying the one instance that exists to demonstrate the
  signal. The bulk filler pool left the setting unstated, so every filler
  row inherited the warning. One instance carries it now.

- Demo mode stated two different public addresses for the same instance:
  the instance said one and its Elastic IP said another. They agree now,
  on both the public and the private address.

- Demo mode had no network load balancer carrying a cleartext listener, so
  half of that signal went unshown. One network balancer now serves TCP on
  port 443, where the port promises TLS and the protocol never terminates
  it.

- Demo mode had no resource whose related panel drilled to an IAM role with
  a finding on it, so the role's issues could only be seen from the role
  list. One build project now uses the role whose inline policy allows
  privilege escalation.

- Detail rows say what is true of the account rather than how the SDK spells
  it. A public image and a public snapshot read `yes` instead of `true`, an
  auto-scaling group's health check reads `ec2` instead of `EC2`, its public
  address assignment reads `enabled`, Redshift's encrypted-connection
  parameter and the four S3 public-access-block flags read `off` beside the
  parameter name they name, and an Athena workgroup's unenforced settings
  read `no` with its unencrypted results reading `off` rather than `nil`.

- Demo mode flagged four Athena workgroups for unencrypted query results and
  none for unenforced settings, so the signal had no single carrier and the
  type never appeared in the sweeps that check every other type's rendered
  rows. One workgroup now carries both halves and the rest encrypt their
  results.

- An Athena workgroup's governance problems now read as sentences. The list
  cell said `Workgroup settings enforced (2 findings)`, which was the label of
  the row underneath it and left the reader to work out which way "enforced"
  pointed. Unenforced settings and unencrypted results are two independent
  settings, so they are two signals: `settings can be overridden per query`
  and `query results stored unencrypted`, each with a sentence saying what it
  exposes and what to change, and the second naming where the results land.

- A load balancer with one listener in the clear now says `port 443`, not
  `ports 443`, and its explanation says "this listener" rather than "these
  listeners". The same on weak TLS policies. A single port under a plural
  heading reads as a list that got truncated.

- An Elastic IP attached to a NAT gateway no longer shows as idle. The colour
  was decided a second time from two of the three attachment fields, and a NAT
  gateway's address — which has an interface but no association and no
  instance — looked unattached to it. The one place that decides attachment is
  the finding the list already carries.

- Demo mode said three different things about one instance's addresses: its
  Elastic IP, its network interface and the instance list each named a
  different pair, and the address was a NAT gateway's allocation, which cannot
  belong to an instance. All three now agree, and the allocation belongs to
  the NAT gateway alone.

- Every demo address now has one owner. Two NAT gateway allocations were also
  serving as instance Elastic IPs, one of them advertised on two interfaces
  with two different public addresses, and a staging allocation named a
  production instance's interface. The instances keep their own allocations,
  the NAT gateways keep theirs, and each address appears on one interface and
  one instance.

- Demo mode listed every KMS key twice, in a different order on each run.
  The list was being built from the lookup table that deliberately holds each
  key under both its bare ID and its full ARN, rather than from the account's
  key list. Each key now appears once, in a stable order.

- Drilling into a related resource no longer overwrites the full list it
  came from. After loading all 200 instances of a type, opening a pivot
  that matched 3 of them replaced the cached list with just those 3 —
  the main menu then reported `3` as an exact count, and the wrong count
  was written to the on-disk cache, so it survived a restart. Lookups by
  ID and child lists corrupted the same way. Each fetch now states which
  kind it is, and only a full list of a type may replace that type's
  cached rows. The same corruption was reachable by a second route — a
  late drill or by-ID result arriving while that type's full list was
  open on screen — which is closed too; such a result now finds the view
  it actually belongs to instead of overwriting the list it merely
  shares a type with.

- A failed "load more" no longer leaves a resource list stuck. In the
  web UI, when loading the next page failed, the list kept showing its
  loading indicator indefinitely with no way to retry — only that one
  failure path forgot to switch it off. Every path that ends a fetch now
  clears all of its indicators together.

- A fetch that partly failed no longer erases its own error message.
  When a result came back with some rows and an error, the rows landing
  cleared the error marker, so the failure went unreported.

- Fixed a crash and occasional wrong rows in resource lists. A list
  screen and the shared cache held the same rows in memory while
  guarding them with separate locks, so loading another page could
  overwrite what the cache held without it noticing, and a background
  refresh landing at the wrong moment could take the app down. Each now
  keeps its own copy.

- A related-resource pivot no longer reports a confident `0` when the
  AWS call behind it failed or was denied. Fifteen checkers turned an
  error into a proven dead end — a log group actively streaming to
  Kinesis showed `(0)` if `logs:DescribeSubscriptionFilters` was not
  granted, a Redis replication group showed `(0)` across four pivots
  when one lookup was throttled, an IAM group with three inline
  policies showed `(0)` when only one of two list calls was permitted.
  These now render as unknown, which is the truth: we could not look.
  Where several calls back one pivot and only some succeed, the count
  renders as `N+` instead of a false exact total. A throttled
  EventBridge enrichment also no longer invents a critical "enabled
  rule has no targets" alarm for a healthy rule.

  The pipeline pivots on CodeBuild projects and ECR repositories were
  the last two holdouts: they inspect each pipeline in turn, and a
  lookup that failed was quietly skipped, so a project used by five
  pipelines reported an exact `2` when three lookups were throttled.
  The ECR one was worse — without permission to read pipelines at all
  it reported an exact `0`, a definitive "nothing uses this
  repository" arrived at without a single successful call.

- Web mode: detail enrichment now works end to end — results fold into
  the shared controller state and directly opened YAML/JSON views
  dispatch enrichment, so the web view shows what the terminal shows.
- Web mode: related-panel drill-ins find targets outside the cached
  list (lazy-add previously ran only in the terminal), and background
  task execution no longer reads session state unlocked while request
  handlers mutate it.
- Enrichment and related-panel errors surface as an error flash in the
  terminal again; both previously rendered no feedback at all.
- Documents keep numeric fidelity: integers above 2^53 in policy
  documents, templates, ASL definitions, and topic attributes no longer
  silently round (9007199254740993 stayed ...992 before), and a
  malformed document with a stray trailing brace still displays
  verbatim rather than being reshaped into structure.
- YAML and JSON views render the same shape for the same resource: the
  YAML view promotes embedded struct fields exactly like the JSON view
  (`encoding/json` semantics) instead of nesting them under the
  embedded type's name.
- Related-panel counts over truncated target populations render "N+"
  instead of a misleading exact "N", and an empty truncated page no
  longer erases the truncation marker from the cached row store.
- A CloudFormation stack's colour no longer comes from reading its own status
  phrase back; stacks, CloudFront distributions, log groups, certificates and
  hosted zones all take their colour from their findings.
- A certificate whose validation timed out now says `validation timed out`
  instead of the SDK's `validation_timed_out`.
- A row rebuilt from a cache, a search result or a scripted probe now reaches
  the same colour as the fetched row it came from, for CloudFront
  distributions, log groups, certificates, hosted zones, stacks, EKS clusters
  and node groups.
- A cluster or node group whose details could not be read keeps its warning
  colour when the row is rebuilt from fields alone.
- A list column no longer shows the row's own name just because its heading or its field path contains "name". On a row restored from the cache, or one whose fetch degraded, an alarm's Metric, a CodeArtifact Domain, a Redshift Database, an EventBridge target Resource and a CodePipeline Action now read blank instead of repeating the row's name under a foreign heading. The name still fills the column that names the row.
- On an EC2 list the attention marker now sits on the instance's Name instead of its Status, and the Status column gives back the space it reserved for the marker, so the Instance ID column is no longer cut off.
- A credential in an environment variable, a stage variable, a job argument, a
  stack output, user data or a state-machine definition is now listed once. A
  generated value under a credential-named key satisfied two of the scanner's
  rules at once and was listed twice, one line per reason.
- A credential written with a quoted key and a bare value, `"password":
  hunter2`, is now reported. It is valid YAML and a real shape in task
  parameters and CloudFormation templates, and the scanner skipped it unless
  the value was quoted too.
- An API Gateway stage with more than one leaking variable now lists them all.
  The stage reported one issue per leaking variable, and each report replaced
  the previous one's supporting rows, so only the last variable was named.
- An issue found on more than one part of a resource now names every part it
  was found on, and is stated once. An API with two stages missing access logs
  raised the issue twice and named only the last stage, leaving nothing to say
  the first had been inspected.
- A CloudTrail event list whose rows came from the on-disk cache no longer
  leaves the column the attention marker sits on blank, and sorting by that
  column now orders those rows instead of leaving them in arrival order.
- Sorting a child list by one of its columns now works. Child types resolved
  no columns at all through the controller, so the column a sort named was
  never found and the sort was silently dropped.
- Sorting by a date or a size column now orders by the value rather than by
  the text on screen, so April no longer sorts before March and 9 KB no
  longer sorts after 10 MB. Affects the event time, status, size, duration
  and memory columns of CloudTrail events, RDS clusters and instances,
  Redis, Redshift, DynamoDB, ECR images, log groups, S3 objects and Lambda
  invocations. Existing view files in `~/.a9s/views/` are never overwritten;
  delete the file for a resource type to pick up its corrected column.
- A resource with two failed pipeline stages, two access keys past rotation, or
  two containers that exited non-zero now names all of them. The status column
  reads the condition once and every offending item is a supporting row, where
  before the first item's wording stood for the whole resource and the rest were
  dropped.
- A transit gateway with several failed attachments lists them all instead of
  only the worst one, and a node group or EKS cluster lists every health issue
  AWS reports instead of promoting the first into the status column.
- The status column, the detail view and the attention-signals page now agree on
  what a finding says: the wording is registered once with the finding and the
  emitters read it from there.
- A list restored from the cache after a restart now shows the same cells the
  fetch showed. Nine columns across eight types used to change wording on the
  way back from disk: AMIs and certificates and distributions flipped `Yes` to
  `true`, alarm thresholds grew trailing zeros, secret timestamps lost their
  time of day, log group retention turned into a word that was not a retention,
  an ECS task's identifier shrank to a bare id, and a Kinesis stream's status
  went blank.
- A cached row could render two different lists on two consecutive starts. The
  same column answered to its title under two spellings at once and whichever
  one came back first decided the cell.
- A node group flagged for a health issue now shows the issue AWS reported
  under the finding in its detail view. The code was reaching the screen only
  as a plain field further down, while the finding promised to list it.
- The per-resource docs now point at the signals page as it is written today:
  every reference names a category and a row, or a section heading, instead of
  a line number or a table cell that no longer exists.
- The EKS cluster, CloudTrail event, CodeArtifact and RDS snapshot docs now
  describe the wordings, severities and checks the app actually ships, and the
  signals page no longer lists a Secrets Manager check that already ships as
  not implemented.
- Every resource page now lists exactly the attention signals its type ships, with the colour, the marker and the places each one shows up. Sixty-five pages promised something else: a certificate page listing `revoked` when the app says `<status, in words>`, an API Gateway page describing one signal out of seven, an EBS page calling a broken volume a warning, and three hundred and twenty rows telling the reader a yellow or red row stays out of the menu issue count when it is exactly what the count is made of.
- The pages described the `!` and `~` marker as something that sits before the name of a green row in the list. It does not, and cannot: a row with a finding is never green. The marker is one line per finding in the detail view's Attention section, and every page now says so.
- The rule for where a signal shows up is written once, in the signals reference, instead of being restated on all seventy pages in wording that had drifted from the app. Each page cites it and names the places per signal.
- Nineteen rows claimed a signal has no finding behind it while the app registers one. A KMS key that is creating or updating is a red row reading its key state, not a yellow rotation warning. A web ACL that allows everything with no rules is on the backlog list, not a shipped signal. An ECR repository with high-severity findings and no critical ones reaches the menu count like any other broken row.
- A signal a page marks "not implemented" is now recorded once, on the signals reference's own backlog list, in one wording. ECR's scan-on-push warning ships today, and the CloudFront, Secrets Manager and Subnet deferrals now say the same thing the reference says.
- A policy whose only condition demands a key be absent, or names it under a
  negated, IfExists or unrecognised operator, no longer reads as scoped: the
  grant it leaves open to every caller is now reported public.
- A grant to every account's root user in the China, GovCloud and isolated
  partitions is now recognised as public, as the commercial partition already
  was.
- A service trust is now counted as protected against the confused-deputy
  problem only when the source key is compared against a concrete value, so a
  trust conditioned on that key being absent is reported unscoped.
- A condition on a key that scopes the request rather than the caller no
  longer counts as scoping the caller: a function URL pinned to auth type
  NONE is reported public, a KMS key open to any account through a named
  service and an SNS topic open to any account for a named delivery endpoint
  are no longer reported as scoped, and only AWS_IAM on the auth type
  restricts.
- A condition that compares the caller's ARN against a pattern with a wildcard
  account no longer counts as scoping, because every account matches it; such
  a policy is now reported open to anyone.
- A finding's explanation in the detail view now wraps to the panel instead of
  being cut at its edge, so the sentence that says what to change reaches the
  reader without turning wrap on.
- A Lambda function whose function-URL read is denied still reports a resource
  policy open to the internet, and the reverse. One denied check no longer
  throws away the other check's answer.
- An EKS cluster whose Kubernetes minor AWS does not publish, or whose version
  catalogue could not be read, now says its support status is unknown instead
  of claiming standard support.
- ECS tasks running the task definitions past the inspection cap, and EC2
  instances past the user-data cap, are now recorded as uninspected instead of
  clean, and the type's menu count carries its "+" for them. A privileged
  container on the 51st definition and a credential in the 51st instance's
  boot script were reported nowhere. The rows themselves still render as
  before: a9s has no per-row marker for an uninspected row yet.
- Backup plan selections are now read across every page, a tag selection
  written as a structured condition is matched as well as the flat tag list,
  and a plan whose selection list could not be read to the end no longer lets
  any resource be called "not covered by a backup plan".
- A backup plan that selects by excluding a tag, or by requiring two tags at
  once, no longer looks like a plan that covers everything either tag names.
  a9s cannot work out the real reach of such a selection, so it now says
  nothing about coverage instead of hiding a resource that is genuinely
  unprotected.
- An EBS volume selected by tag keeps its backup verdict after a restart. The
  volume's tags live only on data the disk cache does not keep, so a covered
  volume turned into a warning on the next launch.
- A denied EBS volume-status read no longer discards the backup and snapshot
  findings a9s had already worked out for the same volume.
- An ECR repository whose lifecycle-policy read is denied is now recorded as
  uninspected. Anything other than a genuine "no such policy" was being read
  as "the policy is there".
- A Redshift parameter group whose pages run out before require_ssl appears no
  longer reports "SSL not required", and the empty result is no longer cached
  onto every other cluster sharing the group; the check is recorded as
  uninspected and retried on the next look.
- Lambda functions, Auto Scaling groups and CodeBuild projects past the
  inspection cap are recorded as uninspected instead of clean, the same as EC2
  instances and ECS tasks, with the menu count's "+" as the visible signal.
  Past the 50th, a public function policy, a launch configuration's posture
  and a failed build were reported nowhere.
- A cluster or security group reachable from every IPv6 address now reads as open to the internet. Reachability is decided by the address range itself, so a rule written `::/0` counts exactly as one written `0.0.0.0/0`, and a range covering the whole address space counts however it is spelled.
- A CloudFront origin whose bucket name contains dots, and one served from a China endpoint, are now checked like any other. Both were silently skipped, so a missing origin bucket and an origin without an origin access control went unreported for them.
- Resources in the China and GovCloud partitions are no longer treated as absent. Every identifier a9s builds now carries the partition of the region the session is connected to, and every identifier AWS returns is matched on what it names rather than on which partition it came from. Alarm topics, Lambda and ECS secrets, log and Airflow buckets, EventBridge targets, backup plans, Glue jobs and pipelines all resolve, and an administrator policy attached in either partition is recognised as one.
- A volume in a Local Zone is now matched against its parent region's backup plans. Its region was previously read off the availability zone name, which for a Local Zone names a region that does not exist, so the volume reported itself unprotected.
- A DNS record pointing outside the account no longer reports a broken record. Nothing a read-only session can read proves that an address it has never seen was once yours, so a name served by a content delivery network, a partner account or your own hardware is left alone. What is still reported, and now says so, is a record pointing at an elastic IP you hold with nothing attached to it.
- A CloudFront origin bucket in another account is no longer reported as deleted. Absence from your own bucket list says nothing about a bucket you do not own, so a9s now asks AWS directly and reports the bucket missing only when AWS says it is not there.
- A network load balancer passing TLS through on port 443 is no longer reported as carrying traffic in the clear. The connection is encrypted end to end and terminates on the target. Plain traffic on ports 80 and 8080 is still reported.
- The main menu no longer dims every type whose count came from the cache
  while the live sweep re-checks it. A cached count is a real count and its
  list opens on Enter, so the row renders like any other; only a type the
  sweep confirmed empty is dimmed.
- Opening a resource list now marks that type verified on the menu. It used to keep showing last session's count as unverified until the background sweep happened to reach it.
- Switching profile or region no longer leaves menu rows claiming they were verified under the previous account: every per-type fact the old pair established is dropped with the counts.
- A failed enrichment now flashes what went wrong instead of the raw AWS error, so a request id, a host id and an encoded authorization message no longer reach the status bar.
- A service the selected region does not offer now says `no service` on its menu row instead of reading like a network failure.
- A menu row whose probe timed out now says `timeout`, and one that could not reach the service says `transport`, instead of both reading a bare `error` while the log said otherwise.
- A timed-out or unreachable-endpoint failure reads as its cause; the `operation error <Service>: <Op>` preamble is gone from every error class, not just from API errors.
- A sort you set on a resource list now survives leaving the list and coming back. For many column layouts the sort was quietly discarded on re-entry, and the list came back in its default order.
- Sorting a list on its Size or Status column now gives the same order whether the list is showing cached rows or freshly fetched ones. The order used to change under the cursor the moment a fetch landed. This affects RDS instances, DocumentDB and Aurora clusters, ElastiCache, Redshift, DynamoDB tables, log groups, ECR images and S3 objects.
- CloudTrail events sort by their real timestamp again in the column header, and the header arrow now appears on the column being sorted.
- A sorted column keeps its arrow at any width. A column just wide enough for its title, or squeezed by a narrow terminal, used to lose the arrow to the ellipsis, so the header read as unsorted while the rows below it were sorted.
- A resource whose posture check ran out of pages before reaching it now says `not inspected` instead of rendering as healthy. On large accounts the checks for EC2 instances, EBS volumes, RDS instances, DocumentDB clusters and backup plans stop after a fixed number of pages, and every row past that point used to look clean.
- A check that finished its last batch without an error no longer erases the fact that an earlier part of the same check was cut short. The list could report a complete count when it had really seen only part of the account.
- A supporting line whose own text ends in wording like `+3 more` is no longer swallowed and miscounted when a second batch adds lines to the same finding.
- The backup-plan coverage check no longer reads tags whose result it then throws away.
- The `… +K more` line that closes a long finding no longer borrows the label of the line above it. It used to read `State: … +5 more` on a backup plan and `Combo: … +12 more` on an IAM policy, as though it were one more failed job or one more privilege-escalation path.
- A backup plan with more than five failed jobs in the last day no longer shows five of them and drops the rest without saying so. The detail now lists as many as any other finding does and closes with `… +K more` for the remainder, with the most recent failure and the partial-job count kept at the top where a long list cannot push them off.
- The reason a call failed is now read from the error's own fields, so an AWS
  message that legitimately mentions a request id keeps its words instead of
  being cut short there, and a failure whose response carries a request id, a
  host id or an encoded authorization blob never puts any of them on screen.
- An AWS response that carries no error code is no longer shown as a success:
  the row says the call failed.
- A multi-line AWS message no longer breaks the flash and the menu row it is
  rendered on.
- A failure reported for a resource type a9s could not name no longer reads
  with a stray colon, as in "fetch : connection reset".
- When the last resource type checked at startup is the one that fails, its
  message stays on screen. Finishing the check used to clear it in the same
  breath, so that one failure was never seen.
- Cached counts and rows loaded for one profile or region no longer land on another's menu when you switch while the load is still in flight, and a cache write prepared for one pair is never written into the other's directory.
- Two profiles whose names differ only in a slash, a backslash or a space no longer share one cache directory and overwrite each other's answers.
- A Wave-2 check that was denied, timed out, or could not inspect a row no longer wipes the findings already on screen or persists those rows as clean; it now replaces only what it actually answered, and the row keeps its finding across a later list refresh too.
- A late cache load no longer regresses a count, an issue badge or a list the current session already verified, including a live answer of "none".
- Two cache writes for the same resource type can no longer land out of order: the older one is skipped instead of overwriting the newer state on the next start.
- Loading a resource list no longer holds the app while its cache file is written, so keys and web requests stay responsive on a slow filesystem.
- An issue badge now drops to zero once every issue for that type is fixed and re-verified, instead of showing and persisting the old count for the rest of the session.
- The issue badge on the menu and the one saved for the next launch are now the same number, so restarting no longer changes a badge that nothing in the account answered for.
- A Wave-2 warning is no longer saved as an issue, so a restart cannot show an issue badge the previous screen never had.
- A warm list of a type with more resources than the stored page now re-verifies to the full known total instead of stopping at the stored rows and falling back to "50+".
- Re-entering a profile or region you already visited this session verifies it again, instead of showing the values on disk as if they had just been checked.
- A cache file written under a resource type's alias name now supplies that type's rows, not only its count.
- A cached type known to be empty renders as an empty list and can still be opened; only a type verified empty this session is dimmed shut.
- A Wave-2 finding's provenance is stamped once, where the runtime merges the
  enricher's result under its registered type, instead of being spelled out by
  hand at every one of the 122 places a finding is raised.
- A finding's severity is the signal catalog's, everywhere: the two
  constructors no longer accept one, so a row's colour and the tier on its
  supporting rows cannot disagree with the tier the docs print.
- Wave-2 findings read their wording from the signal catalog too: the helper
  every enricher emits through no longer takes a phrase at all, so the text on
  a row cannot differ from the text the docs and the detail view show.
- Every Wave-1 finding is now built in one place and reads its wording from
  the signal catalog, so the text on a row, the sentence in its detail view
  and the generated signals page can no longer drift apart. A value AWS
  supplies that contains an angle bracket no longer swallows the rest of the
  phrase.
- Errors now reach the `!` log wherever they happen. A failure that raised a banner in the terminal but left no trace in the web session log is recorded once for both, and the web error log shows the same entries.
- A list no longer re-orders itself when a fetch lands over cached rows. A column sorts the same whether the rows came from the cache or from AWS.
- The detail cursor stays on the finding you are reading when a new one arrives above it, instead of jumping back to the Attention heading.
- Refreshing a list while it was still loading no longer lets the older result win. A list that was opened and then refreshed before the first fetch came back could end up showing, and saving, the rows the refresh had already replaced.
- Opening a list, going back and opening it again now re-checks it against AWS instead of showing the earlier visit's rows as if they were current. The list still appears instantly, marked as refreshing while the check runs.
- A refresh that comes back with fewer rows than the list is known to have no longer shrinks the count in the title. A list of 55 whose first page holds 50 stays "55+" instead of dropping to "50+".
- Pressing Ctrl+R on a fully loaded list now shows the refreshed first page instead of silently keeping the old rows.
- A list opened from retained rows no longer renders as a finished list when more rows are known to exist than were kept. It says it has more to load.
- Pressing Ctrl+R and then loading more before the refresh answers no longer loses the extra page when the refresh finally lands.
- A cached main menu loaded for one profile could briefly seed the screen of another. On startup the app resolves a region from the local AWS config so the cache can render before the connection settles, but it kept that resolution to itself, so until the connection landed there was nothing to compare an incoming cache read against. The resolved profile and region are now the session's from the moment the cache is read, and a read that answers for any other pair is discarded.
- The main menu's saved counts and issue badges could go backwards. Two places wrote them: the background scan, from the rows the session had actually observed, and the menu itself, from a copy of what it was showing when the save was queued. The menu's copy could land last and put the older numbers back. Both now write the same answer, derived from the observed rows.
- A scan failure for a type reachable under two names (`rds` and `dbi` are the same type) could raise its banner and log its error twice in one sweep. One type is now one entry per sweep whichever name the result arrives under.
- The detail cursor stays on the row you were reading when an enrichment result lands, including a field below the Attention block and a wrapped sentence two findings word identically.
- Jumping to the bottom of a detail that has only findings no longer parks the cursor on a blank line.
- A list column whose title carries a wide character (CJK, an emoji) now reserves the room it is painted into, so the columns stay lined up with their rows and the sort arrow survives.
- The reason a resource type's count is missing on the main menu now reads in the warning colour instead of the dim one the alias uses.
- Columns stay lined up when a value is written in characters the terminal
  paints two cells wide. A CJK service name in the cost grid, a resource
  alias on the main menu or a title in a list header used to leave its cell
  one cell short, and every column to its right slid over by one.
- A value carrying a tab or another invisible control character no longer
  shortens the cell it is painted into and shifts the rest of the row.
- The header keeps the profile and region when a status message is written in
  wide characters. The message was cut to fit by counting characters rather
  than the width they paint, so a message twice as wide as its slot squeezed
  the account out of the header.
- A detail field named in non-Latin characters no longer pushes every value on
  the screen to the right. The key column was sized by the bytes the name takes
  to store instead of the columns it paints.
- A finding's wording now agrees with its own number: a certificate one day from expiry reads "expires in 1 day", a single failed backup job reads "1 job failed", and one exposed load-balancer listener reads "port 80 in the clear" instead of "ports 80".
- A CloudTrail event whose error code was not recorded no longer renders "failed:" with nothing after it.
- A bucket that refused two different permission checks now names both in the failure line, instead of reporting only the first and failing again once that one was granted.
- A backup or DocumentDB scan stopped by a refused page now says which page it was, instead of offering "page 3" as if it were a resource you could go and look at.
- A node group or cluster whose details could not be read keeps its warning colour after a cache reload, even if the wording of the status cell changes.
- The SNS list's Topic Name column shows the topic's name instead of its ARN, and the subscription list's Confirmed column shows whether the endpoint confirmed instead of repeating the subscription ARN. Both corrections reach an existing installation on the next launch: a view file an earlier build wrote takes the new source for a column you have not edited yourself.
- A DocumentDB cluster AWS reported no status for no longer renders a bare ": in progress", and an EKS cluster past standard support says so even when the version number is missing from a restored row.
- A security group opening one sensitive port now reads "port 22 open to 0.0.0.0/0" instead of "ports 22", and the instance exposure check reads the group's port list from a field of its own rather than by taking that sentence apart.
- A backup plan with one job in the window reads "partial: 1 of 1 resource skipped" instead of "1 resources".
- An auto scaling group with one unhealthy instance reads "1 unhealthy instance" instead of "1 unhealthy instance(s)".
- An SNS subscription AWS returned no ARN for no longer shows as confirmed on the by-topic subscription list, and a deleted one says so; both subscription lists now read the confirmation state the same way.
- Two AWS profiles whose names differ only around a hyphen (`team-` with `us-east-1`, `team` with `-us-east-1`) shared one cache directory and overwrote each other's cached rows. Each pair now gets its own directory.
- A profile or region name containing a slash, backslash or space no longer reads the cache directory of a different pair whose name happens to sanitize the same way. Such a pair starts cold once and keeps its own cache from then on.
- An IAM role whose inline policies a9s is not allowed to read no longer renders as inspected and clean. The refusal is reported with the rest of the list's partial failures, and the role's policy facts read `?`.
- A backup plan seen once on an early page no longer counts as fully checked when the job walk stops at its limit: a failed job could be on a page a9s never read, so the plan reads `?`.
- A snapshot past the limit of the public-share walk reads `?` instead of private.
- An IAM policy that grants everything on everything is now flagged whether its `Statement` is written as an object or as a list. It was only detected as a list.
- A VPC endpoint policy that grants a wildcard action to everyone but confines it to named buckets is no longer reported as open to anyone. The grant must be unrestricted on all three of principal, action and resource.
- `PowerUserAccess` is no longer reported as an administrator policy. AWS's definition of it withholds IAM, Organizations and Account, so its holder cannot grant itself permissions.
- S3 throttling (`SlowDown`) is now shown as throttling, and EC2's `UnauthorizedOperation` as access denied, on every surface that phrases a failure. Both used to read as a generic error.
- A list column whose title matches two stored field names differing only by case now shows the same value on every start instead of one at random.
- The role's policy list no longer highlights a customer-managed policy in red just because someone named it `AdministratorAccess`. AWS's own policies are matched by their ARN, in every partition.
- A role's inline policy written with a single `Statement` object no longer loses the resources it names, so the pivots that read them resolve.
- An IAM role that is deleted while a9s is looking at it no longer reports as a failed lookup. It is treated as the ordinary race it is, like every other resource type.
- A refused call while checking IAM roles or groups is now reported instead of passing silently. Those two checks built a failure list and threw it away.
- A resource that is deleted while a9s is checking it no longer counts as a failed check anywhere. The row still says it was not inspected.
- A refused lookup of an RDS engine version is now reported instead of only greying the row. That check built a failure list and threw it away, the third such lane found.
- An internet-exposed EC2 instance now reads "port 22" or "ports 22, 3389" instead of the literal "port(s)".
- Deleted and unconfirmed SNS subscriptions are now separate rows on both the topic's subscription list and the account-wide one. They shared one identity before, so paging a list kept only the first of them.
- The Subscription ARN column is now empty for a subscription that has none, instead of showing the word "PendingConfirmation" under a heading that promises an identifier.
- A list cell now reads the same whether it came from a live fetch or a warm cache. A yes/no value said "true" down one path and "Yes" down the other, and a timestamp showed the raw stamp or the readable one, depending on which.
- The CloudWatch alarm Threshold, ECS task Task ID, CloudWatch Logs Retention, EKS Node Group name and Secrets Manager timestamps now show the same value the rest of a9s shows for them. The Task ID column shows the ID rather than the full task ARN, and the secret timestamps show the date Secrets Manager reports without a time of day it does not.
- A detail field name wider than the terminal no longer pushes its value off the right edge; the label column now takes at most two fifths of the width.
- An error in the header no longer takes the profile and region off it. The message is cut to the room that remains.
- A demo Redshift cluster named for an expired maintenance window, which reports nothing, is now named for what it shows: a lapsed deferral.
- A log group with no retention policy now shows "never expire" in the Retention column instead of leaving it blank next to the warning that explains it; a group with one shows "30 days".
- A session that lost its region no longer builds commercial ARNs and then reports a confident zero from them: the backup pivot on a bucket and the CloudFormation pivot on a Glue job show their name with no count at all, which is what a9s shows for anything it could not work out.
- Regions in the isolated, secret and European Sovereign partitions are recognised as their own partitions, read from the SDK's own catalogue, so an ARN built for them is no longer a commercial one that matches nothing.
- Two failures that arrive together are now shown on one line instead of spilling a second line into a flash or a menu row.
- A service response the SDK could not model is shown by its leading clause, so a host or a socket address in it cannot push the failure off the line.
- An ECS service that cannot place a task now shows AWS's own reason for it, so the operator can tell insufficient memory from ports in use without leaving a9s; the same applies to a failing load balancer health check, which now shows the codes AWS reported.
- A failed ECS deployment shows its rollout reason on a row of its own, the same way the service events do, instead of crammed behind a colon with AWS's raw status word in it.
- The demo account now has an ECS service that cannot place its tasks and one whose tasks fail their health checks, so both read the same as they would against a real account.
- A local file a9s cannot read no longer reports itself as a network failure; a missing, unreadable or wrong-shaped file now says what the operating system said.
- An ECS task's state is one field again: the Status column and the row colour were reading two different keys for it, so a row carrying only the column's key coloured a stopped task that failed to start as healthy; the health-status branch was unaffected.
- A value now reads the same everywhere it appears. A boolean shows as Yes or No and a timestamp as a date and time, in the detail view as well as the list, whether AWS reported it as a real bool and time or as text. A date AWS reports without a time of day, such as when a secret was last accessed or when an AMI is deprecated, no longer gains a midnight that was never measured.
- The filter matches what is on screen. Typing the words a column shows finds the row, and a raw AWS constant that appears nowhere finds nothing.
- The ECS task Stop Code and the NAT gateway Failure show a readable cause instead of the raw AWS constant, in the detail view as well as the list.
- A CloudTrail event's RAW EVENT block is the event exactly as AWS sent it, down to the last line. The sections above it read in a9s's own words.
- Upgrading now brings a corrected column order, and corrected columns, to an installation you have already run rather than only to a fresh one. A view file you have edited keeps the order you gave it, and a column you changed keeps what you set while the rest of the correction still reaches you.
- The profile selector explains a failure to read the local AWS config instead of showing the raw error text.
- Saving a list to the on-disk cache no longer happens in the latency of the
  fetch that produced it: absorbing 6000 rows returns in about 20 ms instead
  of 65.
- Two browser tabs reading the same session no longer take turns: a page view
  that changes nothing takes a read lock.
- A large list no longer freezes the interface while it lands. Absorbing a
  6000-row result blocked every key press for about 50 ms and a 12000-row one
  for about 80; the wait is now a few milliseconds and no longer grows with
  the number of rows.
- A list that could not finish loading no longer records its rows as the
  complete set of that type, and no longer offers "more" when there is none.
- A page loaded on one list no longer lands on another list of the same type
  opened on top of it. Each list screen now owns the fetches it starts.
- A refresh started while an earlier one is still running no longer clears the
  "refreshing" marker when the earlier one returns.
- A failed fetch for a type opened under an alias now reaches its own screen
  instead of leaving it loading for ever, and a failure that a newer request
  has already replaced no longer marks the screen.
- A list whose first page came back incomplete is no longer recorded as the
  type's complete population when a later page reports there are no more.
- Switching away from a profile and back no longer lets a save prepared before
  the switch write the other profile's numbers into this one's cache.
- A background sweep's saved snapshot no longer overwrites newer rows that
  arrived while it was queued.
- Cost anomaly marks now follow the range on screen: zooming out past the
  cached range shows the marks that cover it, with the partial warning,
  instead of showing none.
- A closed month whose costs came from a capped fetch is now repaired by the
  next complete fetch instead of being re-fetched every time the screen opens.
- A Lambda whose permission check could not be completed is reported as
  unchecked rather than healthy.
- The cached row count for a type no longer flips between "exact" and
  "at least" depending on which of two background saves happened to finish
  first. A restart now reads the same number the session ended with.
- A cached type file is no longer briefly written without its rows, so a
  restart during a refresh no longer opens the list empty.
- Load-more and Ctrl+R on a related drill now act on the drill, not on the
  list underneath it. A refreshed drill keeps showing what it found instead of
  the type's whole list, and its title counts the drill, not the account. The
  issue count beside that title counts the drill too, so a refreshed drill no
  longer reports the account's issue total over the rows it is showing.
- A page cap inside one check no longer hides the findings the same check
  already established: the capped number is marked with a "+", and the
  resource keeps its other answers. Affects SNS subscriptions, CodeArtifact
  packages, API Gateway stages, EFS mount targets and EventBridge rule
  targets.
- The API Gateway list and detail now show the API ID, protocol and endpoint
  for REST APIs, which showed a dash before.
- The main menu's issue badge no longer restores a confident "0 issues" for a
  type whose deeper checks never ran in the previous session.
- Two failures on one related check now read as one sentence in the status
  line instead of overwriting each other.
- A failed profile read is phrased the same way wherever it happens.
- Cost anomaly marks and cost totals now say when the data behind them is
  partial rather than presenting a gap as a number.
- Two profiles whose names differ only by a slash or a space no longer share
  one cost cache file.
- A Lambda whose function was deleted mid-check is no longer reported as a
  function with no resource policy.
- ECS task rows show the short task id instead of the full ARN.
- Detail screens no longer show a raw AWS constant beside the readable form of
  the same fact. Every declared field now reads as words wherever it appears,
  including the ones no list column shows and which therefore had no way to
  ask: a Managed Airflow environment's endpoint
  management and last update status, an API Gateway API's protocol, an ECS
  service's launch type and status, and a node group's status. A field reads
  the same way in its column and in its detail row, because both read one
  declaration on the resource type.
- A CodeBuild project's source type, an ECR repository's tag mutability and a
  Kinesis stream's mode read as words on a real account. They were correct in
  the demo and raw on screen: the per-resource view files an installation
  carries name those columns by their AWS field path, and the readable-wording
  declaration did not recognise that spelling.
- A list column shows the same value on a real account as in the demo. The
  column set was resolved by two different rules — one for an installation
  with view files, which is all of them, and another for the demo — so a cell
  could be right in `--demo` and wrong on screen. The Handler column was
  missing from the Lambda list on every real account for the same reason.
- A log event's status reads as a word. The classification is a9s's own
  judgement about the line rather than anything CloudWatch returned, and it
  showed as `ERROR`, `WARN`, `REPORT` or `META`. The same applies to a
  CloudTrail event's outcome, which showed the raw AWS error code, and to a
  role whose trust policy allows anyone, which read `WILDCARD`.
- A CloudWatch alarm's state, a CloudFormation stack's status and an ECS
  task's last and desired status read as words on the detail screen. They read
  as words in the list already: the same fact is rendered from the AWS struct
  under a different spelling there, and only the list's spelling had been
  declared.
- A nested field reads as words too. A Kinesis stream's mode sits under a
  struct on the detail screen, and the row it renders in was labelled by its
  parent, so nothing could tell it apart from the struct around it.
- A view file you have edited keeps a column you deleted. The upgrade added
  back every built-in column the file did not carry, so deleting one lasted
  until the next start, and deleting it again did not help. An upgrade now
  adds only the columns the new version introduced.
- Demo mode shows an empty history for an alarm it does not model, rather
  than an error. AWS answers an unknown alarm name with an empty list, and
  only a fake was answering otherwise.
- A folder inside an S3 folder now opens. The second level of the object
  browser dispatched nothing at all, so the screen stayed where it was.
- An S3 folder row no longer renders three blank cells. A folder has no size,
  no last-modified instant and no storage class, and a blank cell reads the
  same as a value nobody managed to fetch. Those cells say so now, and folders
  still sort first.
- A related panel no longer answers "none" for a resource the demo account
  does not model. Drilling into one now says there is no such thing, which is
  what it always was.
- A request a9s builds wrong is no longer reported as a resource that went
  away. Auto Scaling, CloudFormation and Athena answer a missing resource with
  the same error code they use for a malformed request, so a bad call was
  silently marked "not inspected" and the operator was told nothing had
  failed.
- An AMI row no longer carries its id under four field names, and a Transfer
  agreement no longer carries each resolved partner profile under two. One
  fact under two names is a fact that can disagree with itself.
- A view file you edited keeps working when you rename its status column. The
  key `status`, which older versions accepted on any type, is migrated to the
  key that type actually uses, so the column still shows the finding phrase and
  still colours the row. A key that names nothing at all is now reported when
  a9s starts, once, naming the file and the key — and the rest of your file is
  used as written. The web UI shows that report on the page, where the terminal
  shows its own; it used to discard your whole file over one such line and
  write a message only to the log. The message no longer claims defaults are in
  use when your file is.
- Five more ways an edited view file was not read the way it was written. A key
  you typed on a column the built-in view leaves blank is kept instead of being
  taken for one the upgrade moved, and the rest of that file is no longer
  replaced along with it. A status column you renamed keeps working: the upgrade
  maps it to the field the type now uses. Files for the views you drill into,
  like a target group's health checks, are upgraded like any other. A file named
  `EC2.yaml` is used for EC2, and one named after nothing at all is reported at
  startup instead of being ignored in silence. And a column of your own that
  reads an AWS field by path is no longer reported as unfillable — it renders,
  live and after a restart.
- Two view files in one directory naming the same resource type are reported at
  startup, saying which of them is the one on screen. One of them is used whole
  rather than half of each.
- A resource whose status the list computes now shows that status, not another
  value stored beside it. A target group whose own column said `unhealthy
  targets: 2/5` displayed `available`, and a build project reading `last build
  failed` displayed `succeeded`. The cell now reads the field its column names
  and nothing else, live and after a restart, so it says the same thing on both.
- A tag value, a description or a name that carries terminal control
  characters can no longer steer the terminal a9s is drawn in. Anyone who can
  tag a resource can put an escape sequence in a value AWS hands back
  verbatim, and it used to reach the screen intact: it recoloured the rest of
  the display, rang the bell and cost the cell columns the layout never
  counted. Such text is now made inert where it enters a9s — on a loaded page,
  on an enrichment result, on a detail screen opened directly, and in the text
  of an AWS error — so the list cell, the detail row, the filter, the frame
  title and the clipboard all show the readable value and nothing else. In the
  demo, one EC2 instance is named through such a tag, so the behaviour is
  visible in its list row, its filter, its detail title and its copy without
  an account.
- The highlight positions a text screen publishes for a search are now the
  display columns they are named for, rather than byte offsets. On a line with
  a Japanese name the two are different numbers, so anything reading them
  placed its highlight several columns away from the match.
- The detail key column is decided once, where the screen is laid out, instead
  of being recomputed by the terminal renderer from a different width on every
  frame. The values on a detail screen now start in the same place whatever is
  rendering them, including with the related panel open.
- The error a failed refresh leaves over a list is inert too. It is the same
  AWS message the banner shows, and it was painted verbatim.
- A search finds the match where it is painted. A name holding a character
  whose lowercase form is a different length, a Turkish dotted I among them,
  used to shift the highlight off the word by one column for the rest of the
  line.
- The status column is as wide as the list body says it is. It was declared in
  one place and widened again in the terminal renderer, so a second lane
  reading the same body laid the column out differently.
- A Cost Explorer refusal and an identity failure read as text, not as
  terminal commands. Both quote what they refused — a dimension value, a tag
  key, a profile name — and both were painted verbatim.
- A revealed secret is painted inert while the clipboard still yields it
  exactly as stored, and the screen says so when the two differ. A secret is
  the one value taken away to be used verbatim, so it is not cleaned on its
  way to the clipboard — but painting its control characters would let it
  drive the terminal.
- Text an operator can put in AWS no longer reaches the screen raw from the
  places the first pass missed: a description read straight off the SDK
  struct, an identifier painted in a frame title, a row cached by the
  background availability probe, and the banner the terminal paints for a
  failed fetch. Identifiers are still copied exactly as AWS knows them.
- Searching a text screen highlights the match itself, whatever the text
  holds: a combining mark before or inside it, a double-width name, a letter
  whose lowercase form is a different length. The scan also runs once per
  document and query instead of on every keypress and every frame.
- Shrinking the terminal re-lays-out an open detail screen instead of
  clipping the text that was wrapped for the old width.
- A row the attention checks could not inspect now names the check that did not answer: its detail view reads "Not inspected: DescribeInstanceStatus" instead of only saying that something refused.
- A drill and the list it was opened from now order their own refreshes separately. They shared one counter, so each superseded the other's requests and a refreshed drill could revert to the rows the refresh replaced.
- A child list is drawn from the same resource definition as the rest of its screen: it shows its own title instead of an internal short name, and a finding on a child row now colours it.
- The main menu no longer stalls behind a cache write. A large type file was encoded while holding a lock the screen needs, so one key press per write waited out the whole encode.
- A failed page now reaches the list that asked for it. It carried neither the screen nor the request number its successful twin carried, so it was applied to whichever list of that type was on top and a failure a later refresh had already replaced could not be recognised as stale.
- An ECS task whose definition came back without its definition now says which call answered short, instead of reporting "no reason given" about a call a9s can name.
- A filtered drill and a child list now receive only their own pages. Like the failed page above, they answered without naming the screen that asked, so a page for the drill beneath landed on the one on top.
- A page that names no screen now reaches none, instead of being applied to whichever list of that type was on top. Every fetch carries the identity of the screen that dispatched it, including the one a navigation builds for the list it is opening, so nothing lands on a screen that did not ask for it.
- A refresh that a newer one has already superseded no longer clears the newer one's spinner. Pressing Ctrl+R twice reported that loading was over while the second fetch was still running; each list now records which request raised its own marker.
- A snapshot whose share attributes came back without the attributes result no longer reads as "checked, not shared publicly". The same silence is closed for a node group whose launch template could not be read, a hosted zone whose record sets were refused, an AS2 agreement whose partner profile did not resolve, and the Auto Scaling and Secrets Manager panels that reported a confident count from a call that did not answer.
- `--demo` no longer forces the disk cache off. The demo now runs the same cache-load-then-background-sweep path an installation runs, which is how the menu's issue badges are written.
- Six signals no longer fire on a healthy resource:
  - A queue using the encryption Amazon SQS manages for you is no longer
    reported as unencrypted. Only a queue with neither that nor a key of your
    own is.
  - An SNS topic without a key of your own is described as what it is, a topic
    whose message encryption uses a key you cannot audit, rather than as one
    whose messages sit in the clear.
  - An EKS cluster on Kubernetes 1.28 or newer is no longer told its secrets
    are unencrypted. Those versions encrypt secrets with an AWS-owned key
    without being asked; only an older cluster has none.
  - A VPC whose subnets are covered by flow logs no longer reads as having no
    record of its traffic. A flow log attached to a subnet or a network
    interface writes the same records as one attached to the VPC, and all three
    now count.
  - A task the scheduler stopped during a deployment, or that Spot reclaimed,
    is no longer red. Those are the platform doing its job, and they now grey
    out like any other clean stop; a task that failed to start or whose
    essential container exited is still red.
  - A CloudFront distribution in front of an S3 static-website endpoint is no
    longer told to talk to that origin over HTTPS. The endpoint only serves
    HTTP, so there is nothing to change.
- The detail row under a CloudFront distribution reaching its origin without
  TLS is labelled in words. It read `OriginProtocolPolicy`, which is the name
  of the API field rather than anything an operator says.
- Demo mode now shows the corrected checks working. It carries a queue using
  the encryption SQS manages, a cluster on a version that encrypts secrets by
  itself, a VPC covered by a flow log on its subnet, a distribution in front of
  an S3 website endpoint, and a task Spot reclaimed, none of which is flagged,
  beside the rows that still are.
- An EC2 instance whose status checks report nothing now reads "status unknown: checks not reporting" instead of ending in the raw API token.
- A CloudFront distribution reaching an S3 website endpoint no longer carries a finding for a missing origin access control, which that endpoint cannot have.
- When a task definition cannot be read, the ECS task row says DescribeTaskDefinition failed, not DescribeTasks; the same holds for an inline group-policy listing behind a policy lookup.

### Added

- Volumes, databases, clusters and tables that no backup plan selects now say
  so. The check joins each resource's ARN against the backup plans already
  loaded, and it only answers from a plan list read to the end: a list nobody
  fetched, or one cut short, reports nothing rather than calling a resource
  unprotected on the strength of a page nobody read. A plan that selects by tag
  is matched too: volumes carry their tags in the list already, and for
  databases, clusters and tables the tags are read one resource at a time, only
  where a plan's ARNs have not already covered them. A resource whose tags
  cannot be read is left alone rather than called unprotected. An attached
  volume with no snapshot behind it is flagged too. Closes Prowler `ec2_ebs_volume_protected_by_backup_plan`,
  `ec2_ebs_volume_snapshots_exists`, `rds_instance_protected_by_backup_plan`,
  `rds_cluster_protected_by_backup_plan` and
  `dynamodb_table_protected_by_backup_plan`.

- Listing backup plans without a Backup client configured returns an empty page
  instead of crashing.
- CloudFormation stacks now flag termination protection being off, and a
  credential pasted into a stack output. Stack status also reads in words
  (`update rollback complete`) instead of the raw status keyword.
- CodeBuild projects now flag build results being publicly visible, a buildspec
  taken from the source repository, a credential embedded in the source
  repository address, and a credential in a plaintext environment variable.
  Closes Prowler codebuild_project_not_publicly_accessible,
  codebuild_project_user_controlled_buildspec,
  codebuild_project_source_repo_url_no_sensitive_credentials and
  codebuild_project_no_secrets_in_variables.
- ECR repositories now flag scan-on-push being off, mutable tags, a repository
  policy open to anyone, and the absence of a lifecycle policy. Closes Prowler
  ecr_repositories_scan_images_on_push_enabled,
  ecr_repositories_tag_immutability,
  ecr_repositories_not_publicly_accessible and
  ecr_repositories_lifecycle_policy_enabled.
- Glue jobs now flag having no security configuration, continuous logging being
  off, and a credential in the job arguments. Closes Prowler
  glue_etl_jobs_amazon_s3_encryption_enabled,
  glue_etl_jobs_cloudwatch_logs_encryption_enabled,
  glue_etl_jobs_job_bookmark_encryption_enabled, glue_etl_jobs_logging_enabled
  and glue_etl_jobs_no_secrets_in_arguments.
- EKS clusters now flag an endpoint reachable from the internet, incomplete
  control-plane logging, secrets without their own KMS key, and a Kubernetes
  version out of standard support. The support state is read from AWS rather
  than a version constant compiled into the binary, so it stays correct when
  the calendar moves. Closes Prowler eks_cluster_not_publicly_accessible,
  eks_cluster_private_nodes_enabled,
  eks_control_plane_logging_all_types_enabled,
  eks_cluster_kms_cmk_encryption_in_secrets_enabled and
  eks_cluster_uses_a_supported_version.
- The Health column on an ECS service's task list now reads `healthy` /
  `unhealthy` / `unknown` instead of the API's uppercase spelling.
- SQS queues now flag an access policy that grants send or receive to every
  principal. Closes prowler `sqs_queues_not_publicly_accessible`.
- SNS topics now flag an access policy open to every principal, and a topic
  stored without a KMS key. Closes prowler
  `sns_topics_not_publicly_accessible` and
  `sns_topics_kms_encryption_at_rest_enabled`.
- SNS subscriptions delivering over plain HTTP are now flagged. The endpoint
  is shown as scheme and host only, because a webhook path is routinely the
  secret that authenticates the caller. Closes prowler
  `sns_subscription_not_using_http_endpoints`.
- MSK clusters now flag brokers published to the internet and clusters that
  accept clients presenting no credentials. Closes prowler
  `kafka_cluster_is_public` and `kafka_cluster_unrestricted_access_disabled`.
- Kinesis streams now flag records stored unencrypted and streams still on
  the 24-hour default retention. Closes prowler
  `kinesis_stream_encrypted_at_rest` and
  `kinesis_stream_data_retention_period`.
- Step Functions state machines now flag execution logging turned off,
  encryption on an AWS-owned key rather than your own, and a credential
  written into the definition. Closes prowler
  `stepfunctions_statemachine_logging_enabled`,
  `stepfunctions_statemachine_encrypted_with_cmk` and
  `stepfunctions_statemachine_no_secrets_in_definition`.
- SES domain identities that do not sign their outbound mail are now
  flagged. Closes prowler `ses_identity_dkim_enabled`.
- Elastic Beanstalk environments now flag managed platform updates turned
  off, basic rather than enhanced health reporting, and instance logs not
  streaming to CloudWatch. Closes prowler
  `elasticbeanstalk_environment_managed_updates_enabled`,
  `elasticbeanstalk_environment_enhanced_health_reporting` and
  `elasticbeanstalk_environment_cloudwatch_logging_enabled`.
- CloudTrail trails now say when the trail itself is under-configured: one
  delivering to the bucket only rather than to a log group, and one whose log
  files carry no KMS key of your own. The trail's log bucket is checked too,
  so a bucket AWS reports as public, or one recording no access logging, now
  colours the trail that writes its audit history there.
- CloudWatch log groups with no KMS key of your own now read as a warning.
- A CloudWatch alarm with its actions switched off now says so. It used to
  read the same as an alarm with no actions at all, so an alarm that was wired
  up and muted looked identical to one nobody had finished.
- Route 53 public zones now say when nothing records who resolves their names,
  and when a record still answers with an address the account has released,
  which is how a subdomain gets taken over.
- CloudFront distributions now say when an origin names a bucket the account
  does not hold, when viewers may still negotiate a protocol below TLS 1.2,
  and when logging, a default root object, an origin access control, a
  matching certificate or a geographic restriction is missing.
- ACM certificates on an RSA key below 2048 bits now read as a warning.
- API Gateways now say when nothing checks the caller's identity, which reads
  as broken for a REST API reachable from the internet and as a warning
  otherwise. The REST list carries the endpoint type as a word, so a private
  API reads as the warning it is and an API whose endpoint type is not
  published says nothing at all rather than being called internet-facing. REST
  stages also say when they record no access logs, when tracing is off, and
  when a stage variable holds what looks like a credential.

- A database instance being deleted now reads as a warning instead of green.
- A snapshot in a state neither ready nor failed, such as one still copying,
  now reads as a warning instead of green, on both RDS and DocumentDB
  snapshots. Only three states were named and everything else fell through as
  ready.
- ECS services now say why they are short of capacity: a service that wants
  tasks and is running none reads `no tasks running`, and one running fewer
  than it asks for reads `running below desired count`. Both used to colour
  the row with nothing in the Status column to explain it.
- IAM users whose console sign-in has gone unused for over 90 days are now
  flagged, alongside the existing never-used check.
- ECS service task lists now work in demo mode — the demo backend matched
  clusters by ARN only, so no service ever listed its tasks.

- `make check-deps` reports outdated direct Go modules, a newer Go toolchain
  patch, and newer releases of pinned GitHub Actions, and fails the pre-push
  gate the same way `make security` does — dependency drift that was only
  visible in Dependabot on the remote is now visible before the push.
- Security groups now flag more of the ports that should never face the
  internet — FTP, Telnet, SMTP, SMB, Oracle, Kafka, Cassandra,
  Memcached and Kibana join SSH, RDP and the databases already covered.
  A VPC's default group is flagged when it still carries rules, since
  AWS attaches it to anything launched without an explicit group, and a
  group no network interface references is flagged as dead
  configuration. Closes Prowler
  `ec2_securitygroup_allow_ingress_from_internet_to_tcp_port_ftp_20_21`,
  `_telnet_23`, `_memcached_11211`, `_cassandra_7199_9160_8888`,
  `_kafka_9092`, `_oracle_1521_2483`, `_to_high_risk_tcp_ports`,
  `ec2_securitygroup_default_restrict_traffic` and
  `ec2_securitygroup_not_used`.

- Subnets that hand every instance a public IP address on launch are now
  flagged. Closes Prowler `vpc_subnet_no_public_ip_by_default`.

- Load balancers now report four more posture problems: HTTP desync
  mitigation left in monitor-only mode, invalid HTTP headers forwarded
  to targets instead of dropped, a listener carrying traffic in the
  clear, and a listener on a TLS policy that predates TLS 1.2. Closes
  Prowler `elbv2_desync_mitigation_mode`,
  `elbv2_alb_drop_invalid_header_fields_enabled`, `elbv2_ssl_listeners`,
  `elbv2_nlb_tls_termination_enabled` and `elbv2_insecure_ssl_ciphers`.

- Transit gateways that accept shared VPC attachments without review are
  now flagged. Closes Prowler
  `ec2_transitgateway_auto_accept_vpc_attachments`.

- VPC endpoints whose policy grants every action to every principal —
  the policy AWS attaches when none is supplied — are now flagged.
  Closes Prowler `vpc_endpoint_connections_trust_boundaries`.
- IAM roles now report three trust and permission problems the list was
  silent about: a trust policy any AWS account can use, an AWS service
  trusted with nothing scoping which caller it acts for, and an inline
  policy whose action set adds up to full administrator. A role carrying
  AdministratorAccess or PowerUserAccess is flagged too. The wildcard-trust
  check moved off string matching onto the shared policy engine, so a
  wildcard principal paired with an external ID no longer reads as
  wide open. Closes Prowler `iam_role_cross_service_confused_deputy_prevention`,
  `iam_inline_policy_allows_privilege_escalation`,
  `iam_role_administratoraccess_policy` and part of
  `iam_role_cross_account_readonlyaccess_policy`.

- IAM policies now report a customer-managed policy whose actions combine
  into a path to full administrator, even when no single action looks
  privileged. A policy already reported as wildcard admin is not reported
  twice. Closes Prowler `iam_policy_allows_privilege_escalation`.

- IAM users now report a console password that has never been used, an
  access key that has gone 90 days without signing a request, both
  access-key slots active at once, and AdministratorAccess attached
  directly to the user. Access keys are named by their last four
  characters only. Each condition is now its own entry, so a user with a
  stale key and no MFA no longer has one problem hidden behind the other.
  Closes Prowler `iam_user_console_access_unused`,
  `iam_user_accesskey_unused`, `iam_user_two_active_access_key` and
  `iam_user_administrator_access_policy`.

- IAM groups now report AdministratorAccess attached to the group, which
  hands administrator access to every member. Closes Prowler
  `iam_group_administrator_access_policy`.

- WAF web ACLs now report an ACL with no rules at all, which lets every
  request through while still reading as protection. Closes Prowler
  `wafv2_webacl_with_rules`.

- Secrets Manager secrets now report a resource policy any AWS account can
  read the secret through, and one that names a principal in another
  account. Closes Prowler `secretsmanager_not_publicly_accessible` and
  `secretsmanager_has_restrictive_resource_policy`.

- KMS keys now report a key policy that lets any AWS principal decrypt with
  the key. Closes Prowler `kms_key_not_publicly_accessible`.
- EC2 instances now flag three security-posture problems on the list row
  itself: instance metadata that still answers without a session token, a
  routable public address, and a credential pasted into user data. A running
  instance with a public address whose security groups leave a sensitive port
  open to the world is reported as reachable from the internet, with the
  ports named — read entirely from data a9s already holds, at no extra API
  cost. Closes Prowler `ec2_instance_imdsv2_enabled`,
  `ec2_instance_public_ip`, `ec2_instance_secrets_user_data` and
  `ec2_instance_port_ssh_exposed_to_internet` with its sixteen sibling port
  checks.
- AMIs owned by the account and shared with every AWS account are now
  reported. Closes Prowler `ec2_ami_public`.
- ECS services that hand their tasks routable public addresses are now
  flagged. Closes Prowler `ecs_service_no_assign_public_ip`.
- ECS tasks now report what their task definition bakes in: a privileged
  container, the host network or process namespace, a container that can
  write its own root filesystem, a container with no log driver, and a
  credential stored as a plaintext environment variable. Closes Prowler
  `ecs_task_definitions_no_privileged_containers`,
  `ecs_task_definitions_host_namespace_not_shared`,
  `ecs_task_definitions_containers_readonly_access`,
  `ecs_task_definitions_logging_enabled` and
  `ecs_task_definitions_no_environment_secrets`.
- Lambda functions now report a credential in their environment variables, a
  resource policy any caller can invoke, and a function URL that requires no
  authentication. Closes Prowler
  `awslambda_function_no_secrets_in_variables`,
  `awslambda_function_not_publicly_accessible`, `awslambda_function_url_public`
  and `awslambda_function_url_cors_policy`.
- Auto Scaling groups now report a legacy launch configuration, a single
  availability zone, and a group behind a load balancer that still decides
  health from EC2 status checks. For groups that still reference a launch
  configuration, one batched call reports whether it permits IMDSv1, assigns
  public addresses, or carries a credential in its user data. Closes Prowler
  `autoscaling_group_using_ec2_launch_template`,
  `autoscaling_group_multiple_az`,
  `autoscaling_group_elb_health_check_enabled`,
  `autoscaling_group_launch_configuration_requires_imdsv2`,
  `autoscaling_group_launch_configuration_no_public_ip` and
  `autoscaling_find_secrets_ec2_launch_configuration`.
- EBS snapshots restorable by every AWS account are now reported, from one
  account-wide call rather than a per-snapshot query. Closes Prowler
  `ec2_ebs_public_snapshot`.
- Launch templates now report a credential pasted into the default version's
  user data. Closes Prowler `ec2_launch_template_no_secrets`.
- Databases and storage now report the security posture an auditor asks
  about, not just the lifecycle state. Every signal below is read-only
  and shows up in the list status column, the row color, and the detail
  view's attention section. Supporting rows read as words (`on`/`off`,
  `yes`/`no`), and a row that only restated its finding was dropped.
- **S3 buckets**: a bucket AWS reports as public by policy, versioning
  never enabled, MFA delete off on a versioned bucket, server access
  logging off, no enabled lifecycle rule, and object lock off. Closes
  Prowler `s3_bucket_public_access`,
  `s3_bucket_policy_public_write_access`, `s3_bucket_object_versioning`,
  `s3_bucket_no_mfa_delete`, `s3_bucket_server_access_logging_enabled`,
  `s3_bucket_lifecycle_enabled`, `s3_bucket_object_lock`.
- **ElastiCache Redis**: encryption at rest off, encryption in transit
  off, no authentication token on a group that does encrypt in transit, and
  automatic backups off. Closes Prowler
  `elasticache_redis_cluster_rest_encryption_enabled`,
  `elasticache_redis_cluster_in_transit_encryption_enabled`,
  `elasticache_redis_replication_group_auth_enabled`,
  `elasticache_redis_cluster_backup_enabled`.
- **RDS DB instances**: single-AZ, auto minor version upgrade off, IAM
  database authentication off, a vendor-default master username, a CA
  certificate inside 90 days of expiry, and an engine version AWS no
  longer supports. Closes Prowler `rds_instance_multi_az`,
  `rds_instance_minor_version_upgrade_enabled`,
  `rds_instance_iam_authentication_enabled`, `rds_instance_default_admin`,
  `rds_instance_certificate_expiration`,
  `rds_instance_deprecated_engine_version`,
  `rds_instance_extended_support`.
- **DB clusters** (Aurora and DocumentDB): the same four configuration
  checks on the cluster shape. Closes Prowler `rds_cluster_multi_az`,
  `rds_cluster_minor_version_upgrade_enabled`,
  `rds_cluster_iam_authentication_enabled`, `rds_cluster_default_admin`.
- **DB snapshots**, instance and cluster alike: a snapshot whose restore
  attribute is shared with every AWS account. Closes Prowler
  `rds_snapshots_public_access`, `documentdb_cluster_public_snapshot`.
- **DynamoDB tables**: deletion protection off, and a resource policy
  that grants another account or any principal at all. Closes Prowler
  `dynamodb_table_deletion_protection_enabled`,
  `dynamodb_table_cross_account_access`.
- **OpenSearch domains**: reachable outside a VPC behind an open access
  policy, HTTPS not enforced, and node-to-node encryption off. Closes
  Prowler `opensearch_service_domains_not_publicly_accessible`,
  `opensearch_service_domains_https_communications_enforced`,
  `opensearch_service_domains_node_to_node_encryption_enabled`.
- **Redshift clusters**: audit logging off and a parameter group that
  does not require SSL. Closes Prowler `redshift_cluster_audit_logging`,
  `redshift_cluster_in_transit_encryption_enabled`.
- **EFS file systems**: not encrypted at rest, a file system policy open
  to anyone, and AWS Backup's automatic backups off. Closes Prowler
  `efs_encryption_at_rest_enabled`, `efs_not_publicly_accessible`,
  `efs_have_backup_enabled`.

- Detail views fetch what the list APIs don't return (#261). Opening a
  detail, YAML, or JSON view now enriches on demand: Step Functions
  show the full ASL definition, live status, and role; CloudFormation
  stacks show the template body (session-cached, version-keyed so an
  updated stack never serves its pre-update template); Lambda functions
  show state, code metadata, and reserved concurrency; EC2 instances
  show decoded user data (base64 and gzip handled); SNS topics show
  their full attribute set including effective delivery policy; S3
  buckets show bucket policy, CORS rules, and lifecycle configuration.
  These six and the two IAM document enrichers run on one generic
  engine (Transfer agreements keep their own resolver), and a dedicated
  demo smoke gate walks all nine of them on every push.
- Detail open/refresh runs under a single operation identity: the
  enrichment and every related-panel check created by one user action
  share one generation, one set of AWS clients, and one call-coalescing
  namespace, and their results are accepted only while that operation
  is still the active one. A refresh supersedes in-flight work instead
  of racing it; concurrent calls within one operation collapse to a
  single AWS request per API (an SFN refresh performs one
  `DescribeStateMachine` in total); rotation invalidates everything
  in flight.
- `--trace <path>` writes a structured, JSON-lines diagnostic stream of
  the detail-operation lifecycle — an operation beginning, each AWS
  call as executed or served without a new request, an enrichment
  cache hit/miss/write, and a result fold's accept/reject decision
  (#488). Off by default; writes only to the given file, never stdout.
- `scripts/task-file-overlap.sh` names the files two task branches both touch,
  which is the check the "no two live tasks share a file" rule needed.
- An expired certificate, an EventBridge rule with no targets, and a target
  group whose targets are all unhealthy each carry their own finding now, so the
  status column says which of them it is and the row's colour matches.
- A CloudTrail event says why it is flagged under its own finding: a failed
  call, a destructive call, a modifying call, root activity, cross-account
  access, or a read of sensitive data.
- A row a9s could not inspect now says so. Its Status cell reads `not inspected` instead of a lifecycle word, and its detail view carries an Attention entry reading `Not inspected`, saying the checks for that row did not answer because of a cap or an API error. Its colour is unchanged: an unknown posture is not an issue, it is just not a clean bill of health.
- Types with more resources than one sweep inspects now mark the whole tail. Past the 50th row a list no longer shows rows that look inspected and healthy when nothing looked at them.
- The first screen now says what it is doing. While a9s re-checks which resource types exist, the menu title counts its way through them (`verifying 12/71`), in the same place the enrichment counter already used, and clears when the sweep is done.
- A resource type whose check was refused now says why. The row keeps its last known count and reads `denied`, `expired`, `throttled` or `error` where its alias sits, so "not checked yet" no longer looks identical to "checked and refused".
- When every check fails the same way, the title says it once (`session expired`, `sweep: access denied`) instead of marking all 71 rows.
- A TLS failure, a DNS failure and a refused connection now say which one
  happened, in the menu row, the sweep title and the error log. They used to
  share one word, "transport", though the fix for each is different: a
  certificate is a proxy or a wrong clock, a resolver failure is name
  resolution, and a refused connection is the network path.
- A web ACL attached to nothing now says `not associated with any resource`
  instead of borrowing the logging finding's wording, so the two conditions
  read as the two problems they are.
- Target-health rows in a target group's child view now carry a finding and a
  colour: an unhealthy or unreachable target no longer renders green with its
  reason in a plain cell.
- An EC2 instance behind a security group that admits every protocol from the internet now says "every port reachable from the internet" as its own signal, instead of listing a port called "all".

### Changed

- An SQS queue missing encryption now says so. It previously reported the
  missing dead-letter queue code with an encryption message, so a queue that
  had a dead-letter queue and no key was filed under the wrong issue.
- Step Functions express workflows are now checked for logging, encryption
  and definition secrets. The whole workflow used to be skipped because the
  execution listing rejects that type, which silently exempted every express
  workflow in an account from all three checks.
- The SES Type column reads `domain` and `email address` instead of the raw
  API values.
- A credential written as a JSON object key, which is how one reaches a state
  machine definition or a task definition, is now found by the secret
  scanner. Only unquoted `KEY=value` and `KEY: value` forms matched before.
- CloudFront, ACM and CloudWatch log group rows take their colour from their
  findings alone. Each used to re-derive a colour from raw fields as well, so a
  row could be coloured for a reason the detail view never named.
- A single-region CloudTrail trail is no longer flagged. The check is
  satisfied by one multi-region trail anywhere in the account, so it is a
  property of the account rather than of any one trail: flagging it per row
  means either flagging every trail or none, and neither reads as the truth.
  It moves to the backlog as an account-level signal.

- Row colour and the Status column now come from one selection for every
  resource type, EventBridge rules, Kinesis streams and MSK clusters
  included. A row that carries several findings shows the worst one and
  counts the rest, instead of showing whichever finding happened to be first.
  Route tables, SNS subscriptions, SSM parameters, CloudTrail trails,
  CloudWatch alarms, CloudTrail events, SES identities, IAM users and
  policies, auto scaling groups, ECS clusters and services, RDS and DocumentDB
  instances, clusters and snapshots, Redis, DynamoDB, Redshift, OpenSearch and
  EFS all classified from raw AWS fields or from the rendered Status text
  beside the findings that described the same thing; they no longer do.
- SES identities now colour when the account's 24-hour sending quota is over
  80% consumed, instead of showing the warning glyph on a green row.
- An OpenSearch domain with a forced software update pending now reads as a
  warning rather than as broken: the update is scheduled, not a failure.
- Every OpenSearch signal, including the internet-reachable, plaintext-HTTP and
  node-to-node-encryption checks, is now on screen the moment the list loads.
  They were reported a moment later by a second pass that made no AWS call and
  only re-read what the list load had already fetched.
- OpenSearch domains report the software-update and encryption-at-rest checks
  as soon as the list loads rather than a moment later, and the "+N" in the
  Status column now matches the number of findings the detail view shows.
- ECS tasks listed under a service now carry the same unhealthy and
  stop-reason findings the top-level task list has always shown.
- The queue, topic and Kafka cluster checks now say when a run was cut short
  by the per-type inspection cap. All three can report a broken-severity
  issue, so a capped run is a lower bound and the badge said it was a total.
- The secret scanner no longer reports a value that names where the secret
  lives rather than carrying one: an environment variable reference such as
  `$ACME_API_KEY`, and a Secrets Manager ARN, whose own `secret:` segment
  used to be read as a credential followed by its value. A hash whose own
  syntax opens with a dollar, such as bcrypt or crypt, is the credential
  itself and is still reported.
- A sentence mentioning a credential word in quotes, such as `The "password":
  rotate it every ninety days`, is no longer reported as a leak. A quoted key
  now counts only when its value is quoted too, which is the JSON shape.

- Redis and Redshift rows now take their color from the worst finding on
  the row rather than the first Wave 1 one, so a Broken signal can no
  longer hide behind a Warning that happened to be evaluated earlier.
- `docs/attention-signals.md` states every signal once, generated from the
  registered findings, instead of a hand-written table per category that every
  change had to edit. The ideas no code emits yet moved to a "Not yet
  implemented" list on the same page.
- Each resource type's demo row count, issue badge and state-coverage
  allowlist now live beside its fixtures instead of in two shared test files.
- A finding in the detail Attention section now lists at most 10 supporting rows and closes with `… +K more`, so a target group with hundreds of unhealthy targets no longer pushes the rest of a resource's posture off the screen.
- The per-resource design docs now quote only Status text a9s actually shows. The "At 3am" paragraph in each doc named phrases no finding produces (`issuance failed` for certificates, `no data` for alarms, `CRITICAL CVEs in latest` for repositories); every one is now the phrase the list renders, under the colour the row actually takes.
- The related-panel section of each design doc now lists exactly the pivots the panel builds. Blocks describing pivots a9s does not register — target groups to backups, endpoints to certificates, buckets to WAF — have been removed, and the reason each is excluded is kept where the other exclusions live.
- References to the related-resources contract now name a heading instead of a line number, so a reader following one lands on the section rather than on whatever moved into that line.
- A check that a role is not allowed to run is now one log line for the whole resource type: the action the role lacks, how many resources it covered, and one example. It used to be one line per resource, each carrying a request id, a host id and an encoded authorization message.
- View files in `~/.a9s/views/` carry a `generated:` stamp. When a9s ships new columns for a resource type, an existing file gets them added on the next launch, in place: the columns, widths, paths and keys you set are kept, though the file is rewritten from its parsed form, so YAML comments do not survive. Files already at the current stamp are never touched.
- The demo account now has a target group with more failing targets than one detail view shows, so the closing `… +2 more` line of a long finding is visible in `--demo`.
- Every entry in the `!` error log now reads the same way: what was being
  fetched, then why it failed, with the region named only when the region is
  the reason. A partial result, a service the region does not offer and a
  failed connect used to arrive in three different shapes.
- A failed connect now shows the same sentence in the flash and in the error
  log instead of the raw error in one and its own phrasing in the other.
- An AWS error shown on the status bar now says the reason the call failed
  rather than the raw AWS message, so a denial no longer fills the line with
  an encoded authorization blob.
- A probe that fails with nothing to show now names the reason on the status
  bar. It used to show the internal outcome and class names, as in
  "probe ec2: failed: transport".
- A failed list fetch, a failed detail enrichment, a failed related check and
  a secret that could not be revealed now say the reason on the status bar
  instead of the raw AWS error, so none of them fills the line with a request
  id or an encoded authorization blob. A failed enrichment also names the type
  it was enriching.
- A service the region does not offer now names the region wherever it is
  reported, including the related panel, which used to drop it.
- A check a9s could not run reads the same way everywhere: one line naming what was refused, how many resources it covered and one example, with no request ids or SDK preamble.
- A batch refused for one reason is recognised as a refusal on the main menu, instead of showing as an unclassified error.
- A failed check now names the call it was making, so a batch that makes two different calls says which one refused.
- A DynamoDB table whose backup setting could not be read says so in the error log, instead of only showing "?" with no reason.
- A check that could not read a resource now says so in the error log, everywhere it happens. Rows that show "?" because a call was refused no longer leave the reason out.
- The status bar no longer repeats the resource type when a partial failure is reported.
- A failed check names its resource type once: "enrich ddb: DescribeContinuousBackups failed for 2 of 2 IDs", not the type twice. Failures from a check that makes two passes stay on one line.
- A database instance whose server certificate expires within a month now
  colours its row red rather than yellow, and says so under its own signal;
  beyond a month it stays a yellow warning.
- A CodeBuild project whose last build failed now reads `latest build failed`
  and carries the build's end date as a row in the detail view, instead of
  folding the date into the status text only when AWS reported one.
- A container repository whose worst finding is a high vulnerability is now a
  yellow warning reading `3 high vulnerabilities`, not a red row; one with a
  critical stays red and names both counts.
- An EKS cluster whose Kubernetes endpoint is public but restricted to named
  address ranges is now a yellow warning reading `cluster endpoint reachable
  from listed networks`; one open to the whole internet stays red.
- A stopped ECS task now reads its stop code in plain English —
  `stopped: essential container exited` rather than
  `stopped: EssentialContainerExited` — and the raw identifier is stated once,
  in the finding's supporting row.
- A disabled AMI now reads `disabled` and a deregistered one `deregistered`
  under one signal, rather than the doc promising only the second.
- An Aurora or DocumentDB cluster in a status a9s does not recognise now reads
  `<status>: in progress` like every other transitional status, instead of the
  bare keyword.
- `make test-race` allows 900 seconds instead of 300. Under the race detector the unit tests take around 200 seconds on an idle machine, so the old ceiling reported a timeout whenever the machine was busy.
- On a large account the public-snapshot check now reads up to 50 pages instead of 10, so fewer snapshots fall past it and read `?`.
- On a new installation the CloudTrail events list shows TIME before Status and the load balancer list shows DNS Name second, matching the order the built-in lists already used. A view file written by an earlier build keeps the column order it has; the upgrade adds columns and corrects sources but does not reorder.
- Per-resource view files in `~/.a9s/views/` are regenerated on next start.
  Whether a field reads as words is a property of the resource type now, not
  of one column, so the `humanize` key a column could carry is no longer read.
  Widths, sources and column order an operator has changed stay theirs.
- Sixteen detail rows now read as words instead of an AWS constant: a
  certificate's renewal eligibility, an alarm's comparison operator, an auto
  scaling group's health check type, a DynamoDB table's status, an ECS
  service's scheduling strategy, an ECS task's connectivity, five KMS key
  fields (manager, spec, state, usage and origin), a log group's data
  protection status and class, an Airflow environment's status, a pipeline's
  execution mode, and a target group's protocol version. A key waiting to be
  deleted reads `pending deletion`.
- The columns a resource type shows are written down once. They used to be
  written twice, and the two copies had drifted apart, so which one a change
  reached depended on which file it was made in. Every list looks exactly as
  it did: same columns, same order, same widths. The view files under
  `.a9s/views/` now also record which field each cell reads, including every
  status column, which used to be matched to a field by its heading alone. A
  view file written by an earlier version picks all of that up on the next
  start, and anything you changed in it stays yours.
- Every attention signal a9s can raise now carries a sentence saying what the
  condition means for your workload and what to do about it. Two hundred and
  sixty-eight signals previously showed a two- or three-word status and nothing
  else, on the detail view and in the generated signal tables alike.
- A status phrase now names one condition at one colour. Words that used to
  appear in both yellow and red say which is which: an instance AWS stopped
  itself reads `stopped by AWS`, a database you stopped reads
  `stopped (storage still billed)`, a secret inside its recovery window reads
  `scheduled for deletion`, and a database or warehouse with a routable address
  reads `public endpoint` rather than borrowing the wording S3 uses for objects
  anyone can download. Redshift's two different `modifying` states, and the
  certificate expiry tiers on certificates and database instances, now read
  differently from each other too.
- A signal that only greys a row no longer declares an explanation nothing
  shows. The seven grey signals that carried one now carry the phrase alone,
  which is all the list and the status cell ever rendered.
- A placeholder in a signal's list text is written one way. `latest run <status>`
  and `shard <shard id>` replace the two spellings that shouted, and the two
  CloudTrail delivery signals no longer name an SDK field where the value goes.
  What you see on a row is unchanged; this is the wording in the signal tables.
- A CloudTrail delivery failure reads as what went wrong rather than as the
  API's name for it. The status cell led with the error code (`AccessDenied:`)
  and pushed the sentence that names the cause off the end of the line.
- A timestamp shown in a status cell reads as the day, the way every other
  date on the screen does. One trail row showed the raw value the SDK returned.
- Fifty attention signals that described a condition and stopped now say what
  to do about it, or say plainly that nothing can be done for a state nobody
  can act on. A row whose details could not be read says which permission to
  grant, instead of only that the name is all a9s can show.
- The six broken Redshift cluster states read as what is wrong rather than as
  the colour and the API's status word: `out of storage`, `node hardware
  failed`, `parameter group rejected`, `restore did not complete`, `subnet
  group cannot host the cluster`, `encryption key store unreachable`.
- Twenty-nine signal explanations that stated something AWS does not do have
  been rewritten against the service documentation. Among them: a Step
  Functions workflow without logging still keeps ninety days of execution
  history unless it is an express workflow, adding brokers to an MSK cluster
  does not restart the ones already running, a Kinesis stream that is updating
  is only resharding some of the time, and a Simple Email Service identity that
  cannot send is usually incomplete rather than switched off.

### Fixed (security)

- Switching profile or region could leave the previous account's data on
  screen: its caller identity in the header, a revealed secret's
  decrypted value, or its Cost Explorer figures — all attributed to the
  newly-selected account. Work started before the switch carried a
  freshness stamp that still looked current afterwards, because one of
  the four generation counters started at zero instead of one. A failed
  identity fetch on the new account also left the old ARN in the header
  indefinitely. Both are closed, with regression coverage for identity,
  revealed values and costs.

### Removed

- The `!` / `~` glyph on a list row. A row carrying a finding is already coloured for it, so the glyph could never appear.
- The unused row-marker glyph plumbing in the list. A row's colour already carries its worst finding, so no marker was ever produced.
- The new-since-last-scan finding counts, which were computed and stored on every cache write and read by nothing. The first-seen timestamps themselves are unchanged and still persisted.

## [3.56.0] - 2026-07-21

### Added

- `o` opens the selected resource in the AWS console; `O` copies the
  console URL (#477). Every top-level type (70) and child-view type (29)
  resolves a deep link — each URL shape verified against AWS's own
  `/go/view` ARN resolver (78 live captures, including the GovCloud and
  China partition domains) and official documentation. Works on lists,
  child lists, detail, and the focused related-panel row; region,
  partition, and per-service quirks (global consoles, WAF scope,
  DocumentDB vs Aurora vs Neptune engines, account-in-path consoles)
  are handled per type. Demo mode shows a notice instead of opening —
  `O` still copies.
- `$BROWSER` is honored as the opener command (whitespace-split into
  argv, so `BROWSER="firefox --new-tab"` works; never passed through a
  shell); unset, the platform opener is used (`open`/`xdg-open`/
  `rundll32`). Opened URLs must pass an https + console-domain
  allow-list guard before any process is spawned.
- Web mode parity: the same keys work in `--web`, via `window.open` and
  the async clipboard API inside the keydown handler — the server never
  executes anything.
- Footer `o Open` hints on list and detail; help-overlay entries; the
  keybindings reference documents both keys.
- New wiki page: Environment Variables — every variable a9s honors,
  including three that were previously documented nowhere
  (`A9S_MODE`, `A9S_LOG_FILE`, `A9S_CONFIG_FOLDER`); README and website
  now point there.

### Fixed

- Cache-restored rows keep their console links: `trail`, `msk`, and
  `codeartifact` wrote fields at fetch time that were missing from
  their `FieldKeys` lists and silently dropped on the cache round-trip;
  builders that needed `RawStruct` (which never survives the cache)
  were migrated to Wave-1 `Fields`.
- Neptune clusters open the Neptune console (the generic ARN resolver
  lands them on the RDS console).

## [3.55.2] - 2026-07-20

### Fixed

- Web mode's `c` copy key works (#478): it was a silent no-op — the
  client POSTed the action to a server that treats copy as
  renderer-only, and the browser half was never implemented. Copy
  resolution now lives once in the controller
  (`Controller.CopyContent`), exposed through
  `ViewState.CopyText/CopyLabel` and rendered as `data-copy-*`
  attributes; the web client writes the clipboard in the keydown
  handler and shows a client-side flash. The TUI's `handleCopy`
  delegates to the same resolution, deleting its duplicated logic.
- `CopyField` actually resolves (#478): every `CopyField` in the
  catalog is registered on a child type, but the copy path consulted
  only the top-level registry — so copy always fell back to the row ID.
  The shared lookup consults both registries; on an
  `sns_subscriptions` child list, `c` now copies the endpoint.
- `Controller.CopyContent` takes the write lock: the detail branch
  reaches the mutating detail-body builder, and the read lock allowed
  concurrent map writes (crash) under concurrent web requests.
- Identity no longer survives a profile/region rotation stale: a new
  `ClearIdentityIntent` (emitted by `HandleProfileSelected` /
  `HandleRegionSelected`) clears the controller's cached identity and
  the TUI identity screen's renderer state, so neither renderer shows
  or copies the previous pair's ARN. Repopulation is owned exclusively
  by the post-connect identity fetch — rotation itself never fetches
  (the retained pre-rotation clients would re-land the old identity
  stamped with the new generation). On `--no-cache` rotations (demo
  included), where no post-connect refetch exists, the identity screen
  resets to blank instead of a never-resolving loading state.

### Added

- `core/` exports: `app.Controller.CopyContent`,
  `app.ViewState.CopyText/CopyLabel`, `runtime.ClearIdentityIntent`.

## [3.55.1] - 2026-07-20

### Fixed

- Deleted-resource 404s no longer surface in the `!` error log as
  enrichment failures (#456): a resource deleted between the list call
  and a per-ID describe (`NoSuchBucket`, bare `NotFound`,
  `NoSuchHostedZone`) is classified as an operational race — the row is
  marked data-incomplete (`?`), no finding is emitted, and the failure
  aggregate stays clean. The S3 public-access-block and Route 53
  enrichers adopt the shared classifier; the four S3 related-panel
  checkers switch from message-substring to error-code matching and
  render a deleted bucket as an honest zero instead of an error cell.
- Stale disk-cache rows can no longer outlive a deletion indefinitely
  (#457): an exact observation is now authoritative at the per-type disk
  reconcile chokepoint and shrinks stored rows to the live population
  (truncated first pages still never lose deeper rows), and a type whose
  population went to zero persists its emptiness. This ends the
  startup-loop where a deleted resource's cached row re-seeded every
  session and fed Wave-2 describes against a deleted ID. Wave-2 finding
  carry and `FindingFirstSeen` survive the shrink
  (`docs/design/cache-requirements.md` C6a amended, defect D18).
- S3 throttling (`SlowDown`, 503) is retried like every other throttle
  code instead of failing the call on the first attempt.

### Added

- `core/aws.IsNotFoundErr` — the canonical deleted-between-list-and-describe
  classifier for fetchers, checkers, and enrichers (`core/` importers).

## [3.55.0] - 2026-07-20

### Added

- Opt-in diagnostics: `--log-file` / `A9S_LOG_FILE` install a JSON file
  logger (off by default); cache skip reports route through it, probe
  failures/timeouts appear in the `!` error log (one entry per type per
  sweep), and web mode logs requests and render errors when enabled.
- New pre-push gates: `verify-renderer-free` (core/ compiles with zero
  renderer or internal/ deps), `verify-hooks` (git hooks installed),
  `check-catalogen` (generated doc blocks match catalog declarations);
  `verify-readonly` reimplemented as an AST checker (`cmd/readonlycheck`)
  immune to comment/string/formatting bypasses; a dead-export baseline in
  arch-review; drift-guard tests pinning the process doc's gate list to
  the Makefile and attention-signals prose to its generated tables.

### Changed

- List rendering memoized: 7.3 ms → 72 µs per frame on a 3,000-row list
  (105.7k → 16 allocs); invalidation covers filter, sort, attention,
  row-store generations, and enrichment state.
- Cache saves skip byte-identical type files and perform disk I/O outside
  the session-wide pair lock (prepare-under-lock, commit-outside split).
- Wave-2 enrichment dispatches through a bounded 4-probe window with live
  refills instead of ~50 concurrent probes per sweep.
- ACM expiry/orphan findings compute in wave 1 from the list call —
  the per-certificate wave-2 sweep and its >50-cert blind spot are gone.
- Severities aligned with the attention-signals contract: tg graduated
  (partial-unhealthy warns, all-unhealthy breaks; initial/draining/unused
  don't count), s3 public-access-block findings warn, acm graduated
  30d/7d, ec2's four instance-status conditions split into four codes.
- **BREAKING (`core/`)**: `IssueEnricherResult.IssueCount` and
  `messages.EnrichmentChecked.Issues` deleted; 24 dead exports removed
  (superseded whole-page fetchers, `projection.Generic` — use
  `GenericWithConfig` — and others); 17 test-only exports renamed to
  `*ForTest`; `scripts/verify-readonly.sh` removed in favor of
  `cmd/readonlycheck`.

### Fixed

- Fatal `concurrent map read and map write` crash when opening a list
  during the wave-2 enrichment sweep.
- Eternal spinner on stalled networks: all interactive fetch lanes,
  including server-side filtered drills, carry a 30s deadline; profile or
  region switches cancel in-flight background tasks.
- EKS node-group pagination lost every page after the first for clusters
  spanning multiple `ListNodegroups` pages, and a result-capped fetch
  returned an unresumable empty continuation token — both fixed.
- Related-checker panics surfaced nowhere (permanent `?`); they now reach
  the error flash and log. Four related checkers (dbc, dbi, ddb, redis)
  reported a false proven-zero on an unloaded alarm cache; they now
  report unknown per the engine contract.
- RELATED panel filter mode: Up/Down moved a dead widget cursor and Enter
  never navigated; movement now drives the real cursor (arrow keys only —
  `j`/`k` still type into the filter), Enter confirms the filter and
  stays, and the next Enter navigates, with the cursor surviving the
  confirm.
- `SaveTheme` silently destroyed `config.yaml` on a corrupt parse and
  wrote non-atomically; child-view fetches dropped partial results on
  composite errors in both live paths.
- Enrichment dispatcher races: stale completions starved the queue,
  list-open probes stole refills or triggered duplicate dispatches, and a
  rerun-invalidated final completion stranded the progress badge.
- Stale list rows when a background availability update replaced the
  row store under a screen that had not adopted its own rows yet.

## [3.54.1] - 2026-07-19

### Changed

- Replaced the retired Go Report Card badge (goreportcard.com globally
  retired its hosted badge service) with a golangci-lint badge in the README.
- **BREAKING (`core/resource`)**: `FormatApproximate` and
  `CellKindApproximate` are renamed to `FormatTruncated` and
  `CellKindTruncated`. External importers of the now-public `core/resource`
  package must update references. AWS wire field names
  (`ApproximateNumberOfMessages`, ...) and the SQS `approx_messages` /
  `approx_not_visible` domain keys are unchanged — they are AWS's own
  semantics, not the a9s related-count truncation concept.

### Fixed

- The per-resource docs' related-panel **"Truncated?"** column was derived
  from `NeedsTargetCache` — a prefetch flag that does not imply whether a
  count can be a truncated lower bound — so it carried stale yes/no values
  across every `docs/resources/*.md`. It is now sourced from a new
  `domain.RelatedDef.Truncated` flag set from each checker's actual
  behavior, and the affected docs are corrected.
- 13 reverse-scan / count related checkers dropped the truncation flag
  (returned an exact `relatedResult` where the honest answer is a truncated
  lower bound), so a partially-scanned cache rendered a misleading exact
  count instead of `N+`. They now carry the flag via `relatedResultTrunc`;
  identity-resolvers that miss on a truncated parent return `?` (unknown)
  rather than a false `0`. The 8 corresponding catalog `Truncated` flags are
  flipped to match.
- Six Cost Explorer resource-drill tests began failing once the calendar
  passed the 14th of the month: they drilled into a first-of-month cell that
  the (correct) 14-day resource-retention guard refuses. The tests now drill
  into the current day and share one clock across their headless and TUI
  lanes; application behavior is unchanged.
- A CodeQL path-injection finding on the cache path is closed by an
  `IsLocal` containment guard, and a controller close-discipline test gate
  fixes 8 leaked controllers surfaced under `-shuffle=on` test ordering.
- The four newest resource types (`mwaa`, `transfer`, `vpc-peer`, `lt`)
  omitted `LifecycleKey: "status"` in their catalog definitions, so their
  Status column skipped the lifecycle-aware decoration sibling types get and
  the generated docs mislabeled the lifecycle key as "none". All four now
  declare it.
- Cost Explorer no longer overflows its pane at a one-row height:
  `RenderCosts` appended a blank line plus footer (2 lines) even at height
  1; it now renders a single pinned footer row.

### Removed

- ~70 unreachable view-model functions left by the headless-controller
  migration (old stateful `DetailModel`/`MainMenuModel`/`ResourceListModel`
  lifecycles and accessors). Pure internal cleanup, no behavior change;
  `deadcode` reports zero dead functions in `internal/tui`, and unit-test
  coverage of `internal/tui` rose from 76% to 90.7%.

## [3.54.0] - 2026-07-15

### Changed

- The platform-agnostic core moved from `internal/*` to `core/*` (16
  packages; `internal/tui` stays), making it importable by external Go
  modules. Pure move + import rewrite — zero behavior change; a9s remains
  read-only toward AWS.
- LICENSE now carries the full GPL-3.0 text (previously a pointer). The
  `core/` packages are additionally offered under a commercial license
  (COMMERCIAL-LICENSE.md); contributions to `core/` require a CLA
  (CONTRIBUTING.md). SPDX headers added across `core/` and `internal/tui/`.
- `make test-race` now runs with `-shuffle=on`, matching CI's test-order
  shuffling so order-dependent leaks fail locally before any push.

### Fixed

- A test-order-dependent flake (macOS CI, `-shuffle=on`): the session's
  on-disk cache root was resolved lazily at first write, so a background
  cache writer leaked by a never-closed controller could follow a
  since-changed `A9S_CONFIG_FOLDER` into an unrelated test's temp directory
  mid-cleanup. The cache root is now pinned once at session construction.
- `cache.Store.SaveType` now enforces an explicit path-containment check:
  a resolved cache file path outside the profile--region pair directory is
  rejected with an error instead of relying on `os.CreateTemp`'s incidental
  separator rejection.
- The web session cookie sets `Secure` when the request arrives over TLS.
  It stays unset on plain loopback HTTP because WebKit does not treat
  `http://localhost` as trustworthy for Secure cookies (webkit.org/b/281149)
  and an unconditional flag would break `--web` in Safari.

## [3.53.2] - 2026-07-15

### Fixed

- Degraded "details denied" rows now distinguish a genuine authorization
  denial from a non-auth failure. A nil/empty describe response, a throttle,
  a cancellation, or a row absent from a batch response renders the neutral
  "details unavailable" instead of falsely reporting an IAM denial; EC2's
  `UnauthorizedOperation` code (used by Launch Templates) is now correctly
  classified as a denial. Applies to MWAA, Transfer, Launch Templates,
  DynamoDB, OpenSearch, EKS clusters, and node groups. Row color, menu
  counts, and severity are unchanged.
- EKS node-group related panels no longer risk associating EC2 instances or
  EBS volumes from another cluster: an instance matches only when its
  `eks:cluster-name` tag exactly equals the node group's cluster (an absent
  tag previously slipped through, so two clusters with a same-named node
  group could cross-contaminate).

## [3.53.1] - 2026-07-15

### Changed

- Internal duplication audit across the mwaa/transfer/lt/vpc-peer series
  removed ~340 lines with no behavior change: a shared details-denied finding
  builder, per-state finding lookup tables, merged launch-template/vpc-peer/
  Lambda helpers, one shared row-color function, and de-duplicated demo
  fixtures/fakes. All status phrases, related-panel counts, and findings are
  unchanged.

## [3.53.0] - 2026-07-15

### Added

- New resource type: **VPC Peering (`vpc-peer`, aliases `pcx`, `peering`)**
  — the 70th type (main menu 71), closing the four-type series started in
  v3.50.0. One paginated call carries the whole story. Status phrases per
  lifecycle state, including the actionable countdown `pending acceptance:
  expires in <N>d` (AWS expires unaccepted requests at 7 days — the number
  IS the escalation) and verbatim `Status.Message` causes for rejected /
  failed connections. An active-only IPv4 CIDR-overlap warning names the
  clashing ranges; CIDR fields are nil on every non-active state per the
  API contract and render nil-safe.
- **Two zero-API route checks** ride the route-table cache as `~`
  background annotations: `no local route to peer` (an accepted tunnel
  nobody routes into) and `route to peer blackholed` (the other side tore
  down; your route eats packets). An absent or truncated route-table list
  produces no verdict — never a guess.
- **Related panel**: the route tables that actually route to the peer
  (truncated lists render the honest `N+` lower bound), the local VPC
  through a symmetric membership gate — the cross-account remote side
  renders as plain OwnerId/VpcId facts, a9s never pretends to see the
  other account — and the CloudTrail audit trail ("who accepted this").

### Fixed

- The web-UI e2e error-log expectation caught up with the v3.51.0
  honest-degradation contract: the demo session legitimately carries the
  denied-witness composite errors, so `!` opens the error-log screen.

## [3.52.0] - 2026-07-15

### Added

- New resource type: **EC2 Launch Templates (`lt`, aliases `launch-template`,
  `launchtemplate`, `launch-templates`, `lts`)** — the 69th type (main menu
  70). One extra call per template reads the `$Default` version — what ASGs,
  node groups and instances actually resolve at launch — funding every pivot
  and every warning. Two security warnings a fleet owner actually chases:
  `IMDSv1 allowed` (HttpTokens not `required` — and unset DEFAULTS to
  optional; templates with the metadata endpoint explicitly disabled are
  exempt) and `EBS encryption disabled` (explicit `Encrypted=false` only —
  nil is unknown in default-encryption accounts, never flagged). A `~`
  background check marks templates whose default version references a
  deprecated AMI, cross-referenced against the already-loaded AMI list with
  zero extra API calls.
- **Blast-radius related panel for templates**: which Auto Scaling Groups
  (plain, mixed-instances policy, and per-Overrides), which EKS node groups,
  and which running instances (via the `aws:ec2launchtemplate:id` auto-tag)
  launch from this template — plus the template's own AMI, KMS key, security
  groups (ids ∪ per-ENI groups) and pinned subnets. Truncated sibling lists
  answer `?`, never a fake zero. A template whose `$Default` version is
  denied keeps every listed field plus `details denied`.

### Fixed

- Transfer agreement details now show the RESOLVED AS2 IDs for both trading
  partners (previously the bare profile ids), and certificate findings —
  expired AND expiring — all reach the Attention section (previously at
  most one survived the fold). Detail enrichment now carries every finding
  for all types.
- OpenSearch domains listed by a role denied `es:DescribeDomains` degrade
  to `details denied` rows instead of vanishing with a hard error.
- Humanize-flagged columns render humanized on warm-cache rows too — a
  cached list no longer shows raw enums (`AMAZON_ISSUED`) where the live
  render shows `Amazon Issued`.
- Zooming out on a resource-level Cost Explorer drill no longer fires a
  multi-month resource query past the 14-day retention (which replaced the
  grid with a validation error) — the zoom stops at the retention boundary.

### Changed

- `make ready-to-release` is additive on top of `make ready-to-push`
  (integration + live read-only smokes only) instead of re-running the
  whole push gate.

## [3.51.0] - 2026-07-14

### Added

- New resource type: **Transfer Family (`transfer`, aliases `sftp`, `as2`,
  `ftps`)** — the 68th type (main menu 69). Lists servers and describes each
  in the same pass; status phrases per lifecycle state (`offline: not
  accepting transfers`, `start failed`, …) plus two operator warnings: a
  legacy security policy (weak ciphers / old TLS, denylist — FIPS/restricted
  variants never false-positive) and no activity logging at all. Nine
  related pivots — ACM certificate, Elastic IPs (internet-facing endpoints),
  Lambda authorizer, log groups, logging role, subnets, VPC, VPC endpoint,
  CloudTrail events — and seven navigable detail fields, including the
  lambda authorizer ARN via a new central lambda name extractor.
- **Agreements child view** (`e` on a server) — AS2 agreements with local /
  partner profiles and base directory; an INACTIVE agreement warns
  `inactive: partner traffic rejected`, and the agreement detail resolves
  each profile's `As2Id` and certificate expiry on demand (expired → Broken,
  under 30 days → Warning).
- **Rich degraded rows**: a server whose `DescribeServer` is denied keeps
  every field the list already returned — state finding included — and adds
  `details denied`, extending the v3.50.0 honest-degradation contract.
- **The availability sweep runs once per session per profile–region pair.**
  Switching profiles back and forth no longer re-probes every type and
  re-runs every background check — a revisited pair seeds instantly from the
  session's own disk cache. An interrupted sweep finishes on revisit, and
  `Ctrl+R` on the main menu always forces a full re-sweep.

### Fixed

- `y` (YAML), `J` (JSON) and `t` (CloudTrail) now work while the related
  column holds the cursor; `h` correctly returns focus to the detail body.
  The related-panel `/` filter is unaffected.

## [3.50.0] - 2026-07-14

### Added

- New resource type: **Managed Airflow (`mwaa`, alias `airflow`)** — the 67th
  type (main menu 68). Lists environments and describes each one in the same
  pass (the API returns names only), with status phrases per state, warnings
  for a silently failed last update and an internet-reachable webserver, and
  related pivots to CloudWatch alarms (by `EnvironmentName` dimension), KMS,
  the five per-component log groups, the execution role, the DAG source
  bucket, security groups, subnets, and CloudTrail events. 17 demo fixtures
  including a fully connected showroom environment.

### Changed

- **Honest degradation is now a fleet-wide contract.** A resource the list
  API names but the per-item describe cannot deliver (an IAM denial, a nil
  body) is KEPT as a name-only row with a `details denied` warning instead of
  silently vanishing — adopted by mwaa, EKS clusters, node groups, DynamoDB
  tables, and OpenSearch domains, with a single shared implementation so the
  behavior cannot diverge per type.
- Partial fetch success (rows plus a per-item composite error) no longer
  raises a blocking startup banner: the rows render with their degraded-state
  findings and the detail goes to the `!` error log. A row-less failure still
  banners. Related-panel target caches keep partially fetched rows instead of
  answering `?`.
- A service endpoint that does not resolve in the selected region (e.g.
  CodeArtifact in eu-central-2) now logs `service not available in region X`
  instead of raw DNS transport jargon.
- MWAA list pagination respects the API's `MaxResults` cap of 25 (the shared
  default of 50 was rejected with a ValidationException).
- The live smoke reads the `!` error log after its full walk: request-level
  errors fail the smoke, IAM denials print as loud warnings — previously a
  type whose fetch errored rendered no count and was silently skipped by the
  sweep.

## [3.49.1] - 2026-07-14

### Fixed

- `-c events` / `:events` no longer relies on registration order to resolve:
  the alias was registered on both CloudTrail events and EventBridge rules.
  It now belongs to CloudTrail events only (the documented behavior);
  EventBridge rules keep `eb-rule` and `eventbridge`. A catalog-wide gate now
  asserts every command name — alias or short name — maps to exactly one
  resource type.

## [3.49.0] - 2026-07-14

### Fixed

- Text screens (YAML/JSON views) regained four documented keys that had been
  silently dead since the controller migration: `y`/`J` (YAML↔JSON toggle),
  `t` (CloudTrail events for the resource), and `d` (open detail view). Only
  legacy tests had pinned them; they are now pinned on the live key path.
- YAML syntax coloring no longer corrupts keys containing colons (e.g. the
  EC2 tag `aws:autoscaling:groupName`): the colorizer split every line on the
  first colon, producing display text that was no longer valid YAML. The
  key/value splitter is now quote- and escape-aware, and the invariant
  "stripping colors yields the original text" is pinned by a regression test.

### Changed

- Codebase cleanup release: net ~37,700 lines removed with behavior pinned
  before every deletion. The legacy pre-controller view-model layer (dead
  self-render paths, constructors, and accessors superseded by the
  controller/ViewState architecture) is gone, along with its orphaned tests —
  every unique behavior those tests pinned was first ported onto the live
  seams (44+ new controller-path tests landed in the process).
- One truth source for list-column resolution: the identity/marker-column
  cascade previously existed in three near-identical copies (app list lane,
  runtime save lane, dead views mirror); all callers now delegate to a single
  shared `resource.ResolveListColumnCascade`.
- README generation consolidated on `cmd/readmegen` (the duplicate shell
  script is gone); `cmd/snapshot` uses SDK paginators instead of ~44
  hand-rolled pagination loops; 100+ copy-pasted client-assertion preludes
  and 50+ byte-identical related-resource wrappers collapsed into shared
  helpers; 110+ test-only all-pages fetch wrappers replaced by one test
  helper.
- Dependencies dropped: `testify` (with `go-spew`, `go-difflib`) and
  `gopkg.in/ini.v1` (AWS profile/region parsing now uses a minimal built-in
  scanner; behavior pinned by existing tests).
- Homebrew formula publishing no longer uses GoReleaser's deprecated `brews:`
  generator (#455): the release workflow renders `Formula/a9s.rb` from the
  release checksums and pushes it to the tap directly, validating the
  generation path before anything publishes. `brew install k2m30/a9s/a9s`
  stays a formula — no cask, no Gatekeeper quarantine dialog.

### Removed

- Dead one-shot design-mockup binaries (`cmd/preview-pagination`,
  `cmd/preview_detail`, `cmd/preview-policy-doc`, `cmd/preview/ct_event`),
  the never-wired Lambda code-download module, and assorted zero-caller
  functions verified individually before deletion.

## [3.48.0] - 2026-07-12

### Added

- Cost Explorer (`:costs` / `:ce`, `-c costs`, or the main-menu entry): a
  spend grid — services (or region / account / usage type / purchase option /
  charge category pivots via `1`-`6`) in rows, periods in columns, the
  invoice-mode amount in cells so column totals match the AWS invoice.
  `+`/`-` zoom between years, months, weeks, and days anchored at the
  cursor; `b` cycles cost metrics; Enter drills a cell down to usage types
  and (last 14 days, EC2) individual instances, and once more into the
  standard resource detail view. Cost anomalies mark their cells with the
  root cause and dollar impact in the footer; cells color by
  period-over-period change with a neutral band so spikes stand out from
  noise. Closed months are fetched once and cached on disk per profile
  (surviving restarts and rendering offline); only the current month
  refreshes, and `Ctrl+R` forces it. Available in the web UI with the same
  keys. Demo mode ships a planted growth story end to end.
- EC2 instances resolve by ID (`FetchByIDs`), so exact-ID drills from the
  related panel and the Cost Explorer land on the instance detail directly.
- IAM policy availability probes on group-heavy accounts no longer time out:
  the probe counts managed policies only, the inline group-policy sweep runs
  with bounded parallelism, and partial-failure logs summarize instead of
  enumerating every group.

### Changed

- Cost-screen decisions live in an explicit domain state machine
  (`internal/costs/screen`): fetch planning, drill transitions, window
  construction, and the computed view are pure functions with typed
  outcomes; fetch results carry their own authority (a skipped fetch can
  never masquerade as authoritative data), and money keeps its currency
  unit until a total is proven single-currency — mixed-currency grids
  suppress the total with an explanation instead of summing units.
- Failed by-ID drills travel as one typed message in both the terminal
  and web lanes; the placeholder pops only on an exact target match
  (previously any error while an empty list was on top could navigate
  the user away).
- Region-less charges ("NoRegion") drill correctly: Cost Explorer
  filters them by empty string while reporting them as "NoRegion" — the
  translation now happens at one seam, and a drill whose finer
  granularity has no records falls back once to the parent granularity
  instead of rendering silent zeros.

### Fixed

- A cost delivery landing during a background cache save could crash the
  process (concurrent map access) — the store now owns its own lock.
- `--no-cache` and demo sessions keep the cost cache in memory only.
- Cost rows rank by the visible window; day-level drills cover exactly
  the selected day; year drills cover the selected year's months;
  drilling before AWS connect completes recovers automatically when
  clients arrive.

## [3.47.0] - 2026-07-10

### Added

- Wave-2 enrichers emit a slice of findings per resource; each problem is its
  own Attention entry (OpenSearch surfaces "update forced" and "encryption at
  rest off" separately), keyed by finding code.
- Child views join the findings-color doctrine — unhealthy targets color
  themselves and name the cause in lowercase; web child lists match the TUI and
  Enter opens child views from the browser.
- The menu issue badge shows `+` when the count is truncated.
- Demo mode gained dozens of witnesses (ecs-task/MSK/API Gateway/CloudFormation
  lifecycles, execution-history failures, 34+ finding codes) so every color
  bucket and most related-panel pivots have a live demo witness.

### Changed

- Related navigation resolves through one shared path for the TUI and web
  renderers — the same rows and the same fetch on both surfaces.
- CloudTrail-event, networking, RDS instance→cluster, and five forward
  IAM-role pivots resolve their counts from event data with no extra list
  fetch.
- The related-panel four-state row contract (`(N)` / `(N+)`·`(0+)` / `(0)` /
  blank drill-in) is enforced everywhere; the ambiguous `(?)` row is gone.

### Fixed

- Truncated related rows (`(N+)`/`(0+)`) are navigable — Enter opens the scoped
  list and keeps discovering matches as pages load; `(0+)` behaves identically
  to `(N+)`.
- A truncated single-match pivot opens the scoped scan list, not one detail.
- A cache-hit filtered related list renders lazily-fetched (by-ID) rows instead
  of appearing empty; the web no longer navigates a related row into an empty,
  stuck list.
- A popped related list no longer leaks its scan filter onto later lists of the
  same type.
- ACM certificates are keyed by ARN — multiple certificates sharing one domain
  no longer collide in the related panel.
- CloudTrail-event pivots resolve named targets by identity (never a scoreless
  `(0+)`) and drill into the correct target; blackhole route targets are
  skipped; secrets/ECR role pivots emit role names, not ARNs; IAM policy
  lazy-add resolves by name.
- Issue counts are consistent — a list title counts issues like the menu badge
  (per resource); `~`-only enrichers no longer lower-bound the badge; failed
  batches surface a per-row `?` or error.
- Detail: Tab focus lands on the first drillable pivot; the viewport follows
  the field cursor; nested CloudTrail REQUEST/RESPONSE render as compact JSON.
- The availability sweep waits for AWS client readiness; a profile/region
  switch can no longer race the availability save loop.

## [3.46.0] - 2026-07-07

### Changed

- **One Status column everywhere** — every list view has exactly one status
  column, titled `Status`; the duplicate `State`/`Issues`/`Risk`/`State
  Reason`/`Logging` columns are gone. The cell renders the row's finding
  phrase, else its humanized lifecycle state; no raw AWS enum reaches any
  rendered cell.
- **Row color derives from findings** — classifiers resolve color
  findings-first (worst severity wins); color, status text and the detail
  Attention block share one source, so a colored row always explains
  itself. Enforced by an empty-allowlist conformance gate over the demo
  bench.
- **Finding phrases are operator sentences** — cause, not severity or
  benchmark citations ("reads sensitive data (ListSecrets)", "deletion
  protection disabled", "access key >90d old").
- **One row store** — the five in-memory copies of per-type list rows
  (probe buffer, session caches, controller mirror, screen rows) collapse
  into a single session-scoped `RowStore`; screens adopt what the store's
  reconciler accepts, both save lanes share one materializer with the
  user's column config honored, and a conformance test bans new shadow
  row maps at the source level.
- **Related-panel contract hardened** — 24 pivots that returned zero or
  garbage on any data now implement their documented mechanisms (five new
  AWS API integrations); 21 structurally-uncomputable pivots were removed
  from the registry under the one-extra-call policy rule; checkers return
  IDs the drill-down can actually resolve.

### Added

- Demo smoke joins `make ready-to-push`; a live readonly smoke
  (`make smoke-live`) sweeps every non-empty type in the account for raw
  enums and vacuous statuses.
- Dynamic witness gate: a registered finding that never fires on a demo
  row is a coverage failure.
- **Persistent cache survives restarts in both UIs** — every list column,
  status text and `!`/`~` issue glyph renders in the first frame from the
  per-type cache files and is silently re-verified in the background; a
  Wave-1 refresh can no longer strip previously learned findings from the
  file or the screen (Wave-2 carry rule C6b).
- **Machine findings registry** — every resource type declares its complete
  finding inventory (code, phrase, severity, wave) on the catalog; the
  findings tables in `docs/resources/*.md` and `docs/attention-signals.md`
  are generated from it.
- **Demo mode is a full verification bench** — background checks run in
  demo; every registered related-panel pivot has a live witness; every
  witnessed ID resolves on drill-down; issue-carrying fixtures exist for
  every issue-capable type; per-type color-state coverage is inventoried
  by ratchet tests that only shrink.
- **Filtered related drill-downs cache per session** — re-entering e.g.
  CloudTrail Events from a key renders instantly from the session cache
  with a background refresh instead of a bare full-screen Loading.

### Fixed

- ebs orphan/unencrypted volumes, ebs-snap and dbc-snap unencrypted/orphan/
  aged snapshots emit findings — yellow rows carry a cause in Status and
  Attention.
- elb: warn-level misconfiguration no longer renders red.
- opensearch: the epoch zero date no longer counts as a forced-update
  deadline; encryption-at-rest has its own sentence.
- ec2 → IAM Role related pivot resolves through `GetInstanceProfile`
  (profile name is not role name).
- Availability sweep waits for AWS client readiness; the menu issue badge
  counts findings from a single source.
- EC2 status-check glyphs restored on the Status column.
- KMS color states never worked (classifier read a field the fetcher never
  wrote); console users without MFA now classify Broken as documented;
  Lambda state precedence follows the spec (Inactive dims before the
  missing-DLQ warning); CloudTrail emits findings for all four documented
  conditions including stale delivery.
- Related panel: all zero-count rows dim consistently; Tab lands on the
  first actionable row; cursor movement skips dead ends; count badges
  render on the legacy TUI lane; results without display names bind to
  their row instead of appending phantom rows.
- Sort order, filter and cursor position survive list re-entry.
- Render tests are hermetic: one deterministic color profile for the
  whole suite regardless of the invoking terminal.

## [3.45.0] - 2026-05-12

### Changed (BREAKING — resource type renames, no aliases)

- **`rds-snap` → `dbi-snap`** — the RDS DBSnapshot resource type was
  renamed to match its parent shortName (`dbi`). The shortName is the
  primary identifier for views, themes, scripts, etc; users who scripted
  against the old name must update. No backward-compat alias is provided.
- **`docdb-snap` → `dbc-snap`** — the cluster-snapshot resource type was
  renamed to match its parent shortName (`dbc`). This resource type covers
  BOTH DocumentDB cluster snapshots AND Aurora cluster snapshots — they
  share the AWS API (`DescribeDBClusterSnapshots`). Display name is now
  `DB Cluster Snapshots`. No backward-compat alias.
- **Display names** — `RDS Snapshots` → `DB Instance Snapshots`,
  `DocDB Snapshots` → `DB Cluster Snapshots`. Aligns with parent display
  names (`DB Instances` / `DB Clusters`).

### Added

- **Generic `SnapshotCrossRef` enricher helper**
  (`internal/aws/snapshot_cross_ref.go`) parameterized by parent shortName,
  parent-ID extractor, parent-retention extractor, and a retention-rule
  flag. Covers the orphan + past-retention pattern shared across snapshot
  types. Both `dbi-snap` and `dbc-snap` enrichers are now thin
  configuration wrappers (~60 lines each); the future `ebs-snap` consumer
  can disable the retention rule (`ec2.Volume` has no
  `BackupRetentionPeriod`).
- **`dbc-snap` cross-ref enricher activated** — was `NoOpIssueEnricher`.
  Orphan and past-retention signals now fire for both DocumentDB and
  Aurora cluster snapshots whose parent cluster is missing or past its
  declared retention period.
- **`dbc-snap` drill-through coverage** —
  `tests/integration/scenario_related_drill_through_test.go` now includes
  Aurora and DocumentDB graph-roots; the `dbc-snap → backup` pivot was
  rewritten to use cache scan + plan-IDs (was returning recovery-point
  ARNs that didn't drill).

### Removed (no aliases)

- The `rds-snap → dbc` (now `dbi-snap → dbc`) related-pivot registration
  and its checker are gone. Aurora cluster snapshots are not stored as
  `DBSnapshot`s in real AWS (`CreateDBSnapshot` is rejected on Aurora
  cluster members), so the pivot had no realistic non-zero case. Aurora
  cluster snapshots live in `dbc-snap`.
- The bogus `ProdRDSSnapAuroraID` / `ARN` demo fixture and its associated
  backup recovery points. CodeRabbit flagged this in a prior review; we
  waved it away with a "legal at SDK type level" comment. The fixture
  shape is rejected by real AWS — drop it. The `dbi-snap` graph-root is
  now `ProdDBISnapID`.

### Fixed

- **Retention threshold reconciled to 1.0×** for both `dbi-snap` and
  `dbc-snap`. The previous `dbc-snap` 1.5× multiplier was authoring drift —
  `BackupRetentionPeriod` IS the operator's declared retention policy; any
  snapshot kept past it is policy drift regardless of engine. The N4
  "intentional divergence" note in the spec doc has been deleted.
- **`dbc-snap → backup` pivot** now resolves plan IDs via cache scan
  instead of recovery-point ARNs via API call. Drilling into the pivot
  lands on a non-empty backup-plan list (was empty).
- **`dbc-snap` fetcher now populates `Resource.Issues` and computes the
  §4 phrase via `ComputeDBCSnapStatusAndIssues`** — mirroring the
  `dbi-snap` pattern. Adds `failed`, `incompatible-*` (Broken),
  `creating` (Warning), and `manual age > 365d` (Warning) signals.
  Previously the fetcher set `Status` to a raw AWS keyword passthrough
  and left `Issues=nil`, breaking universal rule U7f and the detail-view
  Attention section.
- **`computeMergedStatus` reverted to honor the fetcher's §4 phrase** —
  removed a defensive gate added in ab1d7c1 that masked the missing-Issues
  bug above by silently letting cross-ref phrases override
  fetcher-emitted Broken phrases (a `failed + orphan` row would render
  as just `orphan: source cluster deleted`, losing the Broken signal).
  The fetcher contract (Issues populated for every active Wave-1 phrase)
  is now load-bearing; the helper trusts it.
- **`SnapshotCrossRefConfig.OrphanRowLabel` renamed to `ParentRowLabel`** —
  the field is used both for the orphan citation row AND the
  past-retention parent-cite row; the original name implied
  orphan-specific use.
- **dbc-snap fetcher now calls both DocDB and RDS SDKs and merges results** —
  reverses an earlier wrong claim that the DocDB-side
  `DescribeDBClusterSnapshots` returned Aurora rows via a "shared backend".
  AWS SDK docstrings are explicit: docdb-side is DocDB-scoped
  (docdb@v1.48.12/api_op_DescribeDBClusterSnapshots.go:14); rds-side
  covers Aurora + Multi-AZ
  (rds@v1.116.3/api_op_DescribeDBClusterSnapshots.go:19-25). Without the
  merge, every Aurora cluster snapshot would (a) be invisible to a9s
  entirely, or (b) once visible via demo fixtures only, register as orphan
  in real accounts because the dbc parent cache was DocDB-only too. Same
  merge applied to the dbc parent fetcher. `dbc_snap_issue_enrichment.go`
  and `dbc_snap_related.go` regain the `rdstypes.DBClusterSnapshot`
  extractor branches that were wrongly deleted in commit a07331e.
- **`checkDbcSnapBackup` truncation handling** — when the dbc cache is
  truncated AND the parent ARN cannot be resolved from the visible
  window, the checker now returns `UnknownRelated("backup")` instead
  of `Count: 0`. Previously the pivot lied with a definitive zero
  for snapshots whose parent cluster fell past page 1 of `dbc`.
- **`dbc → subnet` and `dbc → vpc` pivots now resolve correctly for Aurora
  clusters** — the subnet-group lookup now dispatches by RawStruct shape:
  Aurora rows (`rdstypes.DBCluster`) call `c.RDS.DescribeDBSubnetGroups`,
  DocDB rows (`docdbtypes.DBCluster`) call `c.DocDB.DescribeDBSubnetGroups`.
  Previously the DocDB-only call returned empty for Aurora rows.

### Spec

- `docs/resources/dbc-snap.md` §3.1 + §4 now list the `incompatible-*`
  Broken signal (defensive parity with the documented `DBSnapshot`
  status family).

### Internal (Phase-05 architecture refactor)

- **`internal/runtime` package** — platform-agnostic app core (`Core`,
  handlers, probes, fetchers, orchestrator) extracted from `internal/tui`.
  `tui.Model` shrunk from ~1200 LOC to ~420 LOC; all behavior preserved.
- **`session.Session` owns all session-scoped mutable state** — resource
  cache, related cache, enrichment findings, generation counters, identity.
  Accessed via `m.core.Session()`; `Rotate()` invalidates in-flight gens
  on profile/region switch. Replaces the former `sessionRuntime` embed.
- **`domain.Gen` unified generation counters** — `AvailabilityGen`,
  `EnrichmentGen`, `ConnectGen` are now typed `domain.Gen` values with
  shared `IsStale` / `Stamp` helpers (AS-73).
- **Typed Cmd/Event message taxonomy** — `runtime/messages/cmd.go` (user
  intent) and `event.go` (async results) with `GenStamped` embed for
  compile-time gen-guard guarantees (AS-74).
- **`KindFetchMore` carries token via `FetchMorePayload`** — pagination
  token bundled with type + gen to eliminate token-mismatch races (AS-270).
- **Wave-2 enrichers migrated to Findings API** — database enrichers no
  longer write `FieldUpdates["status"]`; they emit `Findings` with
  `Source="wave2"`. The status column applies a two-layer priority rule:
  Wave-1 issue phrases first, Wave-2 findings appended only when no Wave-1
  issue is present (AS-140).
- **Glyphs only on `ColorHealthy` rows** — `"! "` and `"~ "` decorators
  are applied only when `ResolveColor(r) == ColorHealthy`; non-Healthy
  rows are colored instead.
- **S3 cross-region related-defs soft-truncate to 0+** — out-of-region
  buckets show empty count instead of error flash (AS-489).
- **Related-panel literal `(N)` count suffix** — avoids ANSI-width
  miscalculation when Lipgloss measures badge glyphs (AS-378).
- **`verify-readonly` Makefile grep widened** to cover `internal/runtime/`
  (AS-236).
- **DBC/DBC-snap dual-API dedup** — rows appearing in both standard and
  Aurora-specific API responses are deduplicated (AS-145).

## [3.44.0] - 2026-04-25

### Changed

- **Partial-success contract end-to-end** — paginated fetchers, the synchronous demo prefetch, the per-type availability probe, and Wave-2 enrichers all now preserve partial results when an error accompanies them. `ResourcesLoadedMsg`, `AvailabilityCheckedMsg`, and `EnrichmentCheckedMsg` carry the partial slice + composite error simultaneously; the app surfaces the error via `FlashMsg` while still applying the partial state. Previously a single per-item failure inside any of these layers blanked the menu badge or list view for that resource type.
- **Never-silent-skip rule** — every AWS SDK call across the codebase now wraps in `RetryOnThrottle` and surfaces per-item failures through the operator-visible error channel. Previously, ~50 files silently swallowed per-item describe/get errors, so a resource list could look complete while permission or throttling issues silently degraded the view. Operators now see aggregated composite errors via the `!` error log.
- New shared helper `internal/aws/partial_errors.go` (`AggregateFailures`, `AggregateMissing`) standardizes composite-error formatting across fetchers, related checkers, and Wave-2 enrichers.
- Wave-2 enrichers now set `Truncated`/`TruncatedIDs` (per-row `?` marker) AND return an aggregated top-level error (feeds `EnrichmentCheckedMsg.Err` → FlashMsg) — both channels fire on per-item failure.
- Related-panel checkers (`*_related.go`) set `RelatedCheckResult.Err` to the aggregated composite; the app layer converts it to `FlashMsg{IsError:true}` so the error log captures the reason the pivot shows `?`.
- Top-level fetchers (`backup.go`, `dbc.go`, `ddb.go`, `efs.go`, `eks.go`, `kms.go`, `ng.go`, `opensearch.go`, `redis.go`, `redshift.go`, `s3.go`, `sg.go`, `sqs.go`, plus the lazy-add fetchers) aggregate per-item describe failures; `ResourcesLoadedMsg.Err` already surfaces as a flash.
- ECS-task fetcher decouples join-failure signaling from `Pagination.IsTruncated` — per-task `Fields["task_def_join_error"]="true"` marks affected tasks; `checkEFSECSTask` reports `Approximate=true` without the fetcher advertising a bogus "m: load more" footer.
- `a9s-implement-resource` skill: new **Error handling and throttle rules** section (E1–E6) with banned-pattern list, category/surface-channel table, and enforcement hooks in phases 5, 7.5, 8, 9. Coverage matrix gains U12 (partial-failure FlashMsg) and U13 (throttle-wrap static audit).
- Lazy-add cache snapshot now marks lazy-only entries as `IsTruncated:true` (sparse, not authoritative). The related-panel prefetch decision uses a `mainCacheKeys` set built from `resourceCache` only — a lazy-only entry no longer suppresses the real first-page fetch when a `NeedsTargetCache:true` checker scans it.
- IAM policy `FetchIAMPoliciesByIDsFull` builds also index entries by ARN alongside `PolicyName` so checkers that emit ARN form (e.g. role → managed policy) drill into the cached row.

### Added

- `tui` package split into smaller files to keep each under the 500-line file-size budget: `app_probes.go` (availability + enrichment probes), `app_handlers_availability.go` (their handlers + `unifiedIssueCount`), `app_handlers_related_navigate.go` (`handleRelatedNavigate` and child variant), `related_cache.go` (LRU + replay helpers).
- `EnrichmentCheckedMsg.Err` (existing) and new `ResourcesLoadedMsg.Err` carry partial-success errors alongside resources.
- Lazy-only fast path in related navigation now requires ALL requested IDs to short-circuit (`len(filtered) == len(result.RelatedIDs)`); partial coverage falls through to a full fetch instead of rendering only the lazily-cached subset.
- Lazy-add path for related-panel drill-through: when a checker emits IDs outside the top-level fetcher's scope filter (KMS customer-managed, AMI `Owners=self`, EBS snapshot `OwnerIds=self`, IAM Policy `Scope=Local`), the orchestrator calls `FetchByIDs` to resolve them and populates `lazyResourceCache`. Drilling into a KMS pivot for an `aws/rds` key, an AMI pivot for a public marketplace AMI, or an IAM role's `AdministratorAccess` now lands on a real entry instead of an empty list.
- `lazyResourceCache` session map (separate from `resourceCache`) consulted only by related-navigation, never by main-menu top-level list. Prevents lazy-added out-of-scope entries from polluting the scope-filtered top-level view.
- `ResetIAMPoliciesCache()` exported and wired into `sessionRuntime.resetForSessionSwitch` — IAM policy memoization now clears on profile/region switch so account-A policies never leak into account-B drills.
- `RelatedCheckResultMsg.LazyAddError` field routes FetchByIDs failures into FlashMsg without masking partial successes.
- `AvailabilityPrefetchedMsg.PrefetchErr` surfaces per-type failures from the synchronous availability prefetch in no-cache / demo mode.
- User-story set `tests/stories/lazy_add.md` — 44 given/when/then stories across 9 sections covering cross-scope drill-through, session lifecycle, idempotence, race/timing, and size extremes.

### Fixed

- `probeEnrichment` no longer drops the `IssueEnricherResult` when the enricher returns a composite error alongside partial findings — Wave-2 menu badges, FieldUpdates, and per-row `?` markers now survive across per-item failures.
- `probeResourceAvailability` no longer drops the partial resource list when the fetcher returns a composite error — the menu count + `Issues` badge update from the partial slice and a FlashMsg surfaces the error.
- `handleEnrichmentChecked` and `handleAvailabilityChecked` now apply state changes when the message carries partial success (Err+Resources/Findings populated). Pure failure (Err alone) still leaves the menu entry as "unknown".
- `FetchAMIsByIDs` now sets `IncludeDeprecated: true` to match the single-ID `FetchAMIByID` path; deprecated AMIs referenced from EC2 / ASG / EKS pivots no longer silently vanish from batch drills.
- `efs_issue_enrichment` uses the typed `efstypes.LifeCycleStateAvailable` constant instead of the string literal `"available"` for safer future SDK upgrades.
- `EnrichEC2InstanceStatus` no longer panics when called with a nil `*ServiceClients` — `probeEnrichment` re-instates the nil-clients guard and returns a clear "AWS clients not initialized" error.
- `handleEnrichmentChecked` no longer silently swallows `EnrichmentCheckedMsg.Err` — failures now emit `FlashMsg{IsError:true}` so the error log (`!` key) captures them.
- `handleRelatedNavigate` cache-hit path now consults `lazyResourceCache` alongside `resourceCache`, so a drill through a cache-hit pivot finds lazy-added out-of-scope targets.
- ENI list no longer renders `m: load more` on a fully-resolved exact-ID filter — `handleRelatedNavigate` strips `IsTruncated` on the pagination passed to the list view when every `RelatedIDs` entry matched.
- `FetchKMSKeysPage` `DescribeKey` and `ListAliases` per-item failures now aggregate into a composite returned error instead of silently skipping keys or stopping the alias-page loop.
- `FetchDynamoDBTablesPage` per-table `DescribeTable` failures aggregate into a composite error (previously: silent `continue`).
- `sfnDescribe` signature returns `(out, err)` — `checkSFNRole`, `checkSFNKMS`, `checkSFNLambda`, and `ecs-svc` cross-references now set `Result.Err` on API failure instead of collapsing to bare `Count=-1`.
- `redshiftLoggingStatus` signature returns `(status, err)` — `checkRedshiftLogs` and `checkRedshiftS3` surface the underlying error via `Result.Err`.
- `checkEbTG` per-LB `DescribeLoadBalancers`/`DescribeListeners` failures aggregate into `Result.Err` (previously silent `continue`, undercounting TG relationships).
- `secrets-related: DescribeTaskDefinition` treats ECS `ClientException` ("task definition does not exist") as definitive absence rather than a real error — mirrors the `ecs_task.go` carve-out so demo fixtures and real environments with soft-deleted task definitions don't spuriously flash.
- Enricher tests pinning the old `err == nil` silent-skip contract updated to accept the new aggregated-error contract across ASG, CFN, ECR, ECS-svc, EFS, Logs, MSK, R53, SFN, SQS, TG, TGW, WAF, plus EKS top-level fetcher.

## [3.43.0] - 2026-04-24

### Changed

- Redis, DynamoDB, DBI (RDS instance), DBC (RDS cluster), S3, SES, and Backup resources re-implemented from spec (#295, #296) — spec-compliant §4 phrases, Wave-2 findings, graph-root pivot accuracy
- Detail view: unified `Attention (N)` section replaces per-type issue sections (Pending Maintenance, Target Health, Latest Build, etc.) — one consistent format for every resource type
- Redis fetcher now lists `ReplicationGroup` (was `CacheCluster`); engine filter excludes Valkey/Memcached
- Backup enricher surfaces Wave-2 job-state findings via the unified Status column instead of a parallel column

### Added

- Shard-level Wave-1 phrases for cluster-mode-enabled Redis (e.g. `shard ng-1: modifying (+2)`)
- Table-driven drill-through integration tests pin every registered related-panel pivot + navigable field across nine graph-root fixtures
- Central `NavIDFromValue` registry normalizes ARNs to bare IDs at navigation time for KMS, IAM role, ECS cluster, CloudWatch Logs, S3, and IAM user
- `ApproximateZero` / `Approximate=true` contract for truncated reverse-scan related checkers (DDB, S3, SES, Redis)
- Backup plan coverage detection honors `arn:aws:<service>:*:*:<type>/*` wildcards, `NotResources` exclusions, and tag-based selections (#296)
- API Gateway REST v1 APIs now appear in the `apigw` list alongside HTTP/WebSocket APIs
- API Gateway detail view resolves ACM certificates attached via custom domain mappings

### Fixed

- Navigable fields in detail view now land on the actual resource — highlighting a KMS ARN, role ARN, bucket name, or ECS cluster ARN and pressing enter previously produced empty landing lists
- SES `DescribeActiveReceiptRuleSet` cache clears on profile/region switch — previously stale Lambda/S3 related-panel counts persisted after `Ctrl+R` or profile switch
- SES related pivots: lambda/eb-rule ID-format mismatch, kinesis type mismatch, Ctrl+R staleness (#295)
- S3 related-panel joins now use boundary-safe resource-ID matching (no more substring collisions)
- Attention entry color capped at row's S2 color bucket (no more green glyphs on red rows)
- Redis color function matches §4 phrases via `StripFindingSuffix` so the Status column paints correctly under multi-finding rows
- EKS clusters whose `DescribeCluster` call fails now surface as a `DescribeFailed` row instead of silently vanishing from the list
- KMS paginated fetcher fully paginates `ListAliases` so customer-managed keys on later alias pages no longer render with a blank alias
- API Gateway enricher emits the documented "no deployed stages" warning when `GetStages` returns empty, matching `docs/attention-signals.md`

## [3.42.0] - 2026-04-14

### Added

- Inter-navigation between detail, JSON, and YAML views — press `d`/`y`/`J` to switch freely between them without going back first (#269)
- Sort by column position with `1`–`0` keys — pressing the same key toggles sort direction (#267)
- Error log view with `!` key — shows session errors with timestamps (#268)

### Fixed

- View-switch keys (`d`/`J`) are blocked in raw-text viewer mode (error log) to prevent navigation with empty resource context (#269)

### Changed

- Architecture guide updated with all recent features: full message catalog, ReplaceCurrent navigation pattern, sorting, error log, resource type categories

## [3.41.0] - 2026-04-13

### Added

- `:root` / `:main` colon command to navigate back to the main menu from any view depth (#258)
- COMMANDS section in all help screens showing available colon commands (`:q`, `:ctx`, `:profile`, `:region`, `:theme`, `:help`, `:root`, `:main`, `:<resource>`) (#258)
- Tab completion for `:root` and `:main` commands (#258)
- Auto-detect and pretty-print JSON in detail view field values — top-level and sub-field JSON strings expand as indented YAML sub-fields (#262)
- Syntax-colored JSON pretty-printing in secret/parameter reveal view (`x` key) with raw copy preserved (#262)
- AWS tags render as flat `Key: Value` pairs in detail views instead of verbose `Key/Value` struct fields; rich tag structs (e.g., ASG with PropagateAtLaunch) are left unflattened (#210)

## [3.40.0] - 2026-04-13

### Fixed

- Detail view nested structures (arrays, maps, sub-objects) now render with proper YAML hierarchy instead of flat 5-space indentation (#265)
- Bare YAML list items like `- '*'` no longer misrendered as key:value pairs in detail view
- Fields-map and RawStruct data sources now produce identical YAML list format for array sections (e.g., SecurityGroups)
- Detail search matches are cursor-position-independent — canonical `": "` spacing on all sub-field types
- EC2 status-check sub-fields store raw values; cursor row no longer leaks ANSI color escapes

### Changed

- `make test` runs without `-race` for fast local iteration (4s); `make test-race` added for pre-push race detection
- Unit test suite optimized: removed real timer waits, replaced full-app journeys with direct model setup, sampled representative resource types in exhaustive sweeps (86.3% coverage maintained)

### Added

- Shared YAML line tokenizer (`yaml_line.go`) ensuring markers and spacing stay identical across cursor states and views
- `"impaired"` and `"initializing"` status colors in row color cache for EC2 status checks

## [3.39.0] - 2026-04-12

### Added

- Auto-create default view config files (`~/.a9s/views/*.yaml`) on first launch — no source checkout needed to customize views
- Auto-create and auto-refresh `~/.a9s/views_reference.yaml` field reference on each launch — always up-to-date with the binary version
- `--reset-views` flag to delete all view configs and regenerate defaults on next launch (with confirmation prompt)
- `--reset-themes` flag to delete all theme files and regenerate defaults on next launch (with confirmation prompt)
- Synthetic child view entries (`lambda_invocations`, `lambda_invocation_logs`, `pipeline_stages`) in `views_reference.yaml`
- View Customization and Color Themes wiki pages

## [3.38.0] - 2026-04-12

### Added

- JSON view for raw resource data (`J` key). Opens from resource list and detail views, complementing the existing YAML view (`y`). Marshals the AWS SDK response struct directly via `json.MarshalIndent` with 2-space indentation, preserving native JSON types (booleans, numbers, nulls) for direct use in AWS CLI `--cli-input-json`, jq, and other tooling. Supports search (`/`), scroll, line wrap (`w`), copy (`c`), and CloudTrail jump (`t`). Help screen (`?`) lists the new binding.

### Fixed

- Lambda invocation logs fetcher now paginates through empty CloudWatch `FilterLogEvents` pages. Previously made a single API call, returning zero results whenever matching events lived in a later log stream page.

## [3.37.0] - 2026-04-12

### Added

- `-c` / `--command` CLI flag to open a resource list directly on startup, skipping the main menu (k9s-style). Accepts any resource short name or alias (e.g. `a9s -c ec2`, `a9s -c events`). Combinable with `-p`, `-r`, `--demo`, `--no-cache`. Resolves via `resource.FindResourceType`; unknown names fail fast with exit 1 before the TUI starts.

### Fixed

- Auto-navigation from `-c` is guarded to startup-only: if the initial AWS connection is slow and the user navigates away from the main menu before `ClientsReadyMsg` arrives, the flag is silently consumed without pushing a view on top of the user's current screen.

## [3.36.1] - 2026-04-11

### Fixed

- `cache.Save` is now crash-atomic and concurrent-safe. Previously wrote directly to the target path with `os.WriteFile`, which truncated the file mid-write — concurrent readers could observe a zero-length cache, and two a9s processes sharing the same `~/.a9s/cache/<profile>--<region>.yaml` raced on a deterministic `.tmp` name and silently lost updates. Save now uses `os.CreateTemp` for a unique per-invocation temp file, followed by `os.Rename`.
- `cache.Path` now sanitizes backslash in addition to `/` and space. On Windows, profile names containing `\` could previously create unintended subdirectories.
- App context cancellation now fires reliably on exit. `defer model.Cancel()` was added around `tea.Program.Run` via a `main` → `runProgram` refactor, so in-flight AWS fetcher goroutines are cancelled on normal return, error path, and panic — previously only normal `QuitMsg` dispatched the cancel.
- `ClientsReadyMsg` with an unexpected `Clients` type now surfaces an internal error via `APIErrorMsg` instead of silently falling back. The demo-mode `nil` path still correctly routes to pre-supplied clients.

## [3.36.0] - 2026-04-10

### Added

- Configurable color themes: 11 built-in themes (Tokyo Night Dark/Light, Catppuccin Mocha/Latte, Dracula, Nord/Nord Light, Gruvbox Dark/Light, Solarized Dark/Light) shipped as embedded YAML files, auto-extracted to `~/.a9s/themes/` on first run.
- `:theme` command opens a selector overlay (same UX as `:region`) for runtime theme switching with immediate re-render and config persistence.
- `~/.a9s/config.yaml` configuration file for app-level settings, starting with `theme:` key.
- Custom themes: copy any built-in YAML file, edit colors, point config at it. Partial themes inherit missing colors from the Tokyo Night Dark default.
- Active theme name displayed in help view (`?`).
- Path traversal protection on theme filename validation (rejects `../`, absolute paths, path separators).

### Changed

- Extracted 33 hardcoded Tokyo Night Dark palette colors into a `Theme` struct with `DefaultTheme()`, `ApplyTheme()`, `ThemeFromYAML()`, and `ActiveTheme()` API.
- Migrated 13 package-level style captures from 4 view files (help, identity, yaml, search) into centralized `styles.go` composed styles, rebuilt on every `ApplyTheme()` call.
- `NoColorActive()` now correctly returns `true` for `NO_COLOR=` (empty value) per the NO_COLOR spec. Previously required a non-empty value.
- `:theme` command persists before applying — if config save fails, the change is aborted and the user sees an error flash instead of a silent partial state.
- Theme file operations guard against missing config directory (`$HOME` unset, no `$A9S_CONFIG_FOLDER`) — no accidental writes to the working directory.
- `:theme` selector always marks the active theme as "(current)", including the default Tokyo Night Dark on first run with no config.

## [3.35.0] - 2026-04-10

### Added

- CloudTrail Events related view extended to all 66 resource types. Every resource now shows "CloudTrail Events" in the right-column related panel with correct per-service filters.
- `t` keyboard shortcut for direct CloudTrail Events navigation from resource list, detail, and YAML views.
- Deterministic `CloudTrailKey` per-type configuration on `ResourceTypeDef` — no heuristics, no reflection. Each resource type explicitly declares its CloudTrail lookup attribute and value source.
- ARN-based CloudTrail filters for Lambda, RDS, EKS, Secrets Manager, DocumentDB, and SQS (types where CloudTrail indexes by ARN, not name).
- SQS resources now expose `Fields["arn"]` extracted from queue attributes.
- 9 new demo CloudTrail fixture events covering Lambda, RDS, ECS, DynamoDB, Secrets Manager, EKS, and CloudFormation.
- Demo CloudTrail fake now supports suffix matching on ResourceName (bare name matches ARN-prefixed events).
- `t` / `cloudtrail` added to help overlay (`?`) for resource list, detail, and YAML views.
- `TestFullRelatedViewValidation` comprehensive integration test: validates all related-resource entries and navigable fields across all resource types in both demo and live AWS modes (1,133 demo subtests, 610 live subtests).
- 15 live integration scenario tests for CloudTrail `t` key against real AWS.
- 40+ new unit tests covering filter logic, key handlers, hints, help overlay, coverage gaps.

### Changed

- File splits: `resourcelist.go`, `detail.go`, `app_handlers.go`, `help.go` each split into two files to stay under 500 lines per the codebase checklist.
- YAML view (`NewYAML`) now accepts `resourceType` parameter for child-type detection.
- `t` hint and key suppressed on ct-events lists (no self-reference), child resource lists, child detail/YAML views, and types with no CloudTrail support.
- Pre-push rules now require `TestFullRelatedViewValidation` against a real AWS profile before any push.
- Test count updated from 4,400+ to 4,500+ in README and website.
- `website/content/resources.md`: CloudTrail Events short name corrected to `ct-events`.

### Removed

- Reflection-based ARN extraction (`extractARNFromRawStruct`) replaced by deterministic `CloudTrailKey` config.

## [3.34.0] - 2026-04-10

### Changed

- Demo mode (`--demo`) fully migrated from legacy HTTP transport to per-service typed fakes. All 66 resource types now served by 42 typed fakes in `internal/demo/fakes/` backed by SDK-typed fixture data in `internal/demo/fixtures/`. Deleted the legacy fixture stores (`demoData`, `childDemoData`, `RegisterRelatedDemo`), all `fixtures_*.go` category files, all `handlers_*.go` transport handlers, and the parallel demo-related registry. Only the STS handler remains for `GetCallerIdentity` probes.
- IAM Policies list now includes inline group policies alongside managed policies. Replaced "Policy ID" column with "Type" (managed/inline). Related panel for inline policies shows the parent group.
- CloudTrail navigable fields fixed: AWSService events no longer pollute `Fields["user"]` and `Fields["role_name"]` with service principals; AssumedRole events no longer copy role names into the user navigation field.
- Demo main menu now shows resource counts on startup (availability probes run in noCache mode).
- Main menu command hint shows first alias (e.g., `:event`) instead of canonical short name (`:ct-events`).
- Go toolchain bumped from 1.26.1 to 1.26.2 (fixes 4 crypto/x509 + crypto/tls stdlib vulnerabilities).

## [3.33.0] - 2026-04-07

### Changed

- CloudTrail events list view redesigned (v2): one row one color, severity-based tinting (`ct-info` dim / `ct-attention` yellow / `ct-danger` red) replacing the per-cell ANSI composition pipeline.
- Verb classification table updated: `BatchGet*`, `Decrypt`, `Encrypt`, `Sign`, `GenerateDataKey*` now correctly classified as read (`R`).
- `AssumeRole` and `AssumeRoleWithSAML` reclassified from write (`W`) to read (`R`) — STS session vending is identity exchange, not a state mutation. Ordinary AssumeRole events now render as `ct-info` instead of `ct-attention`; cross-account, Root, and error paths still escalate.
- Cross-account events in ct-events now show the counterparty account ID inline in the ACTOR column (`999988887777/alice`) and TARGET column (for ARNs from other accounts).
- TIME column now renders as `Apr 07 17:00:59` (15 chars) instead of ISO timestamp.
- TARGET column strips ARN prefix to show just the resource portion.
- Sort indicator glyph now bound to exactly one column per sort mode (fixes double-glyph on ct-events TIME/EVENT columns).
- IAM `ListEntitiesForPolicy` consolidated from three filtered calls per policy to one unfiltered call partitioned client-side, with a 5-second per-policy cache. Reduces API quota use on policy detail views by 3×.
- Help screen ct-events legend now shows the three real row-tint colors (dim/yellow/red) instead of seven decorative palette colors that contradicted the design spec.
- `cache.Load` now validates resource keys against the registry and skips unknown keys instead of silently retaining them.

### Added

- `ctrl+z` — global "show only attention-worthy rows" filter on every resource list view. Hides dim/neutral rows (e.g. ct-info events, terminated EC2 instances).
- CloudTrail target fallback table for management events with empty `resources[]` (`DescribeInstances`, `GetParameter`, `GetSecretValue`, `AssumeRole`, etc.).
- Sensitive-reads allowlist: events reading secret material (Secrets Manager, SSM Parameters, STS AssumeRole, IAM credential reports, ACM exports) escalate to `ct-attention` severity.
- App-wide cancellation context. `tui.Model` now owns an `appCtx` created in `New()` and cancelled on quit; fetchers and IAM related-checkers use it instead of `context.Background()`, so navigating away or quitting actually cancels in-flight AWS calls.

### Fixed

- Demo-mode related counters now match the navigation target lists. Previously a `policy` detail could show "5 Roles" but pressing Enter opened an empty list; affected `policy → role/iam-user/iam-group` and `role → lambda/glue` fixtures.
- Demo handlers no longer swallow `Sscanf`/`Unmarshal` errors — malformed pagination tokens or request bodies now produce HTTP 400 instead of zero-offset silent success.
- Demo fixture `mustParseTime` panic on bad RFC3339 literal replaced with `ParseTime` returning an error.
- Removed deprecated `SecretName` field from `ValueRevealedMsg`; all callers use `ResourceID`.

### Removed

- `ListColumn.Color` field — per-cell color classifiers are no longer supported.
- Per-cell ANSI composition helpers (`ApplyCellColor`, `applyVerbColor`, `applyActorColor`, `applyOutcomeColor`, `applyOriginColor`, etc.) and their tests.
- Legacy `ct-write`/`ct-read` status values and `[cross]` actor prefix.

## [3.32.3] - 2026-04-07

### Fixed

- CloudTrail Events `User` column now shows `invokedBy` (e.g., `ec2.amazonaws.com`) for `AWSService` identity events (EC2 instance profile credential refresh via STS)

## [3.32.2] - 2026-04-07

### Fixed

- Cmd+V and ctrl+V paste now work in filter mode (`/`) — pasted text is applied as a filter immediately
- Cmd+V and ctrl+V paste now work in search mode (`/` in detail/YAML views) — pasted text is appended to the search query
- CloudTrail Events `User` column is no longer empty for `AssumeRole` events — the role name from `userIdentity.sessionContext.sessionIssuer.userName` is shown as a fallback when `Username` is nil

## [3.32.1] - 2026-04-07

### Fixed

- IAM User → CloudTrail Events counter in the related panel no longer shows a misleading partial count (e.g., `(4)`) when the event cache is truncated — the panel now shows the entry without a count and navigates to the full server-side filtered result
- EC2 → CloudTrail Events has the same fix — truncated cache no longer produces a wrong counter
- CloudTrail AssumedRole events now correctly identify the associated IAM Role via `userIdentity.sessionContext.sessionIssuer.userName` in the raw event JSON; the role name is stored as `Fields["role_name"]` and the `IAM Roles` related panel now shows a non-zero count
- `ct-events` detail view now registers `user` → `iam-user` and `role_name` → `role` as navigable fields, making usernames and role names clickable
- IAM User → IAM Policies, IAM Role → Policies, IAM Group → Policies were navigating to empty lists because the policy ID comparison was using `PolicyArn` while the policy fetcher stores `PolicyName` as the resource ID

## [3.32.0] - 2026-04-06

### Added

- EC2 status check indicators in list view — `! running` for impaired, `~ running` for initializing (#188)
- EC2 Status Checks section in detail view with color-coded System/Instance values (#188)
- `DescribeInstanceStatus` API call integrated into EC2 fetcher with graceful degradation
- Demo mode fixtures with impaired and initializing EC2 instances

### Fixed

- Pre-existing lint warning in `cmd/preview/main.go` (if-else chain → switch)

[3.61.0]: https://github.com/k2m30/a9s/compare/v3.60.1...v3.61.0
[3.60.1]: https://github.com/k2m30/a9s/compare/v3.60.0...v3.60.1
[3.60.0]: https://github.com/k2m30/a9s/compare/v3.59.0...v3.60.0
[3.46.0]: https://github.com/k2m30/a9s/compare/v3.45.0...v3.46.0
[3.45.0]: https://github.com/k2m30/a9s/compare/v3.44.0...v3.45.0
[3.44.0]: https://github.com/k2m30/a9s/compare/v3.43.0...v3.44.0
[3.43.0]: https://github.com/k2m30/a9s/compare/v3.42.0...v3.43.0
[3.42.0]: https://github.com/k2m30/a9s/compare/v3.41.0...v3.42.0
[3.41.0]: https://github.com/k2m30/a9s/compare/v3.40.0...v3.41.0
[3.40.0]: https://github.com/k2m30/a9s/compare/v3.39.0...v3.40.0
[3.39.0]: https://github.com/k2m30/a9s/compare/v3.38.0...v3.39.0
[3.38.0]: https://github.com/k2m30/a9s/compare/v3.37.0...v3.38.0
[3.37.0]: https://github.com/k2m30/a9s/compare/v3.36.1...v3.37.0
[3.36.1]: https://github.com/k2m30/a9s/compare/v3.36.0...v3.36.1
[3.36.0]: https://github.com/k2m30/a9s/compare/v3.35.0...v3.36.0
[3.35.0]: https://github.com/k2m30/a9s/compare/v3.34.0...v3.35.0
[3.34.0]: https://github.com/k2m30/a9s/compare/v3.33.0...v3.34.0
[3.33.0]: https://github.com/k2m30/a9s/compare/v3.32.3...v3.33.0
[3.32.3]: https://github.com/k2m30/a9s/compare/v3.32.2...v3.32.3
[3.32.2]: https://github.com/k2m30/a9s/compare/v3.32.1...v3.32.2
[3.32.1]: https://github.com/k2m30/a9s/compare/v3.32.0...v3.32.1
[3.32.0]: https://github.com/k2m30/a9s/releases/tag/v3.32.0
