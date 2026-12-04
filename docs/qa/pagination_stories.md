# QA User Stories: Unified Pagination, Lazy-Load, and Retry

Covers three GitHub issues as a combined QA document:
- **Issue #83:** Pagination and lazy-load with `M` (load more) key
- **Issue #80:** Rate limiting / retry with exponential backoff
- **Issue #19:** Configurable time range for log event fetching (closed as not planned; see section K)

All stories are written from a black-box perspective against the design spec
(`docs/design/design.md`, `docs/design/child-views/`), the per-type view files
(`~/.a9s/views/<shortName>.yaml`), and `views_reference.yaml`. No source code is referenced.

AWS CLI equivalents are cited so testers can verify data parity.

**Page size:** a9s asks AWS for 50 items per page (`resource.DefaultPageSize`) on top-level lists and most child views. Some stories below use 200 items per page as an example; with the shipped build, read `200+` as `50+` and scale the page arithmetic by four. The load-more hint is `── m: load more ──`; `m` and `M` both load more.

---

## A. Frame Title -- Count and Truncation Indicator

The frame title (centered in the top border of the frame box) shows the resource
type name and the item count, e.g. `ec2(42)`. A child list is titled with its
parent's display name instead of the child type: the log streams of
`/aws/lambda/my-func` read `/aws/lambda/my-func(200+)`, the executions of
`order-workflow` read `order-workflow(200+)`. When only a partial page has been
fetched and more data is available on the server, the count includes a `+`
suffix to signal truncation. When all data has been loaded (no remaining pages),
the count is exact. A filtered list reads `name(matched/total)`. When rows carry
issues, `!N` follows the parentheses after a space, e.g. `order-workflow(1) !1`.

### A.1 Exact Count (All Data Loaded)

### Story: Frame title shows exact count when all data fits in one fetch

**Given:** My AWS account has 42 EC2 instances
**When:** I open the EC2 Instances resource list
**Then:** The frame title reads `ec2(42)` with no `+` suffix. All 42 instances appear in the list.

**AWS comparison:**
aws ec2 describe-instances --query 'Reservations[].Instances[] | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/ec2.yaml`

### Story: Single item shows exact count

**Given:** My AWS account has exactly 1 Lambda function
**When:** I open the Lambda Functions list
**Then:** The frame title reads `lambda(1)`. The single function row is displayed.

**AWS comparison:**
aws lambda list-functions --query 'Functions | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/lambda.yaml`

### Story: Empty result set shows zero count

**Given:** My AWS account has 0 RDS instances in the current region
**When:** I open the RDS Instances list
**Then:** The frame title reads `dbi(0)`. The content area shows an empty-state message (e.g., "No resources found"). No pagination indicator, no `M` key hint.

**AWS comparison:**
aws rds describe-db-instances --query 'DBInstances | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/dbi.yaml`

### Story: Exactly page-size items show exact count without truncation

**Given:** My AWS account has exactly 200 Step Function executions for a state machine
**When:** I drill into that state machine's executions
**Then:** The frame title reads `my-workflow(200)`. There is no `+` suffix because there are no further pages to fetch.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn arn:aws:states:us-east-1:123456789012:stateMachine:my-workflow --query 'executions | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/sfn_executions.yaml`

---

### A.2 Truncated Count (More Data Available)

### Story: Frame title shows truncation indicator when first page is returned

**Given:** A CloudWatch log group has 2,000 log streams
**When:** I drill into that log group
**Then:** The loading spinner appears, then the first page of results loads. The frame title reads `/aws/lambda/my-function(200+)`, indicating that more pages exist on the server.

**AWS comparison:**
aws logs describe-log-streams --log-group-name /aws/lambda/my-function --order-by LastEventTime --descending --query 'logStreams | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/log_streams.yaml`

### Story: 201 items trigger truncation indicator

**Given:** An ECR repository has 201 images
**When:** I drill into the ECR Images child view for that repository
**Then:** The frame title reads `payment-api(200+)`. The first 200 images are displayed. The `+` indicates at least one more page is available.

**AWS comparison:**
aws ecr describe-images --repository-name payment-api --query 'imageDetails | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/ecr_images.yaml`

### Story: Frame title with truncation for CloudFormation events

**Given:** A long-lived CloudFormation stack has 3,000 events
**When:** I press Enter on that stack to view its events
**Then:** The frame title reads `payment-service-prod(200+)`. The most recent 200 events are shown (reverse chronological order). The `+` signals more historical events are available.

**AWS comparison:**
aws cloudformation describe-stack-events --stack-name payment-service-prod --query 'StackEvents | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/cfn_events.yaml`

---

### A.3 Filter Count with Truncation

### Story: Filtered view shows matched/total with truncation indicator

**Given:** I am viewing SFN executions with frame title `order-workflow(200+)`
**When:** I press `/` and type `FAILED`
**Then:** The frame title changes to `order-workflow(15/200+)`. Only the 15 executions whose visible fields match "FAILED" are displayed. The `200+` indicates the total loaded set is truncated.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn arn:aws:states:us-east-1:123456789012:stateMachine:order-workflow --status-filter FAILED --query 'executions | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/sfn_executions.yaml`

### Story: Filtered view shows matched/total with exact count after all pages loaded

**Given:** I have loaded all 523 SFN executions (frame title: `order-workflow(523)`)
**When:** I press `/` and type `FAILED`
**Then:** The frame title changes to `order-workflow(15/523)`. The filter applies to the full loaded set. The denominator is the exact total with no `+`.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn arn:aws:states:us-east-1:123456789012:stateMachine:order-workflow --query 'executions | length(@)'

---

## B. Load More (`M` Key)

The `M` key fetches the next page of results from the server and appends them to the current list. It is only active when the list is truncated (the `+` indicator is present in the frame title).

### B.1 Basic Load More

### Story: Pressing M loads the next page and appends items

**Given:** I am viewing `/aws/lambda/payment-processor(200+)` with the first 200 log streams displayed
**When:** I press `M`
**Then:** A "loading more..." indicator appears briefly. The next page of log streams is fetched and appended to the list. The frame title updates: if more pages remain, it shows `/aws/lambda/payment-processor(400+)`; if this was the last page, it shows the final exact count, e.g., `/aws/lambda/payment-processor(347)`.

**AWS comparison:**
aws logs describe-log-streams --log-group-name /aws/lambda/payment-processor --order-by LastEventTime --descending --max-items 200
aws logs describe-log-streams --log-group-name /aws/lambda/payment-processor --order-by LastEventTime --descending --starting-token <NextToken>
Expected fields visible: the `list:` columns of `~/.a9s/views/log_streams.yaml`

### Story: Loading the last page removes the truncation indicator

**Given:** I am viewing `order-workflow(400+)` (two pages loaded so far)
**When:** I press `M` and the server returns 123 more executions with no further pagination token
**Then:** The 123 new executions are appended. The frame title changes to `order-workflow(523)`. The `+` is gone, indicating all data is loaded. Pressing `M` again has no effect.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn arn:aws:states:us-east-1:123456789012:stateMachine:order-workflow --query 'executions | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/sfn_executions.yaml`

### Story: M key is a no-op when list is not truncated

**Given:** I am viewing `ec2(42)` with all 42 instances loaded (no `+` indicator)
**When:** I press `M`
**Then:** Nothing happens. No spinner, no API call, no flash message. The list remains unchanged.

**AWS comparison:**
aws ec2 describe-instances --query 'Reservations[].Instances[] | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/ec2.yaml`

### Story: M key is a no-op while already loading more

**Given:** I am viewing a truncated list and have already pressed `M` (the "loading more..." indicator is visible)
**When:** I press `M` again before the first load completes
**Then:** The second press is ignored. Only one fetch request is in flight. No duplicate API calls are made.

**AWS comparison:**
N/A -- this is a UI debounce behavior, not an API-level concern.

---

### B.2 Cursor and Sort Preservation

### Story: Cursor position is preserved after load more

**Given:** I am viewing `my-stack(200+)` with the cursor on row 150 (the 150th event)
**When:** I press `M` and 200 more events are appended
**Then:** After the append, the cursor remains on row 150. The same event is still highlighted. The newly appended rows appear after the existing 200 rows. I can scroll down past row 200 to see the newly loaded events.

**AWS comparison:**
aws cloudformation describe-stack-events --stack-name my-stack --query 'StackEvents | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/cfn_events.yaml`

### Story: Sort order is reapplied after load more

**Given:** I am viewing `cpu-alarm(200+)` sorted by Timestamp descending (the `1` key was pressed twice)
**When:** I press `M` and the next page of alarm history events appends
**Then:** The newly appended items are merged into the sorted order. The full list of (now 400+) events remains sorted by Timestamp descending. The sort indicator arrow on the Timestamp column header is still visible.

**AWS comparison:**
aws cloudwatch describe-alarm-history --alarm-name cpu-alarm --query 'AlarmHistoryItems | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/alarm_history.yaml`

### Story: Filter is reapplied to appended items

**Given:** I am viewing `payment-api(200+)` with filter `/` active and text `v2.3` entered, showing `payment-api(8/200+)`
**When:** I press `M` and 100 more images are fetched (some matching `v2.3`, some not)
**Then:** The filter is applied to all 300 images (original 200 + appended 100). Only images whose visible fields match `v2.3` appear in the filtered view. The frame title updates to reflect the new match count, e.g., `payment-api(12/300)` if this was the last page, or `payment-api(12/300+)` if more pages remain.

**AWS comparison:**
aws ecr describe-images --repository-name payment-api --query 'imageDetails | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/ecr_images.yaml`

---

### B.3 Load More for Specific Child Views

### Story: Load more for Step Function executions

**Given:** A state machine `order-workflow` has 800 executions
**When:** I drill in and see `order-workflow(200+)`, then press `M` three times (waiting for each to complete)
**Then:** After the first `M`: `order-workflow(400+)`. After the second: `order-workflow(600+)`. After the third: `order-workflow(800)`. All 800 executions are now loaded. Row coloring applies: SUCCEEDED=green, FAILED=red, RUNNING=yellow, ABORTED=dim.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn arn:aws:states:us-east-1:123456789012:stateMachine:order-workflow --query 'executions | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/sfn_executions.yaml`

### Story: Load more for CloudWatch log streams

**Given:** A log group `/aws/ecs/prod-cluster` has 1,500 log streams
**When:** I drill in and see `/aws/ecs/prod-cluster(200+)`, then press `M` repeatedly until all are loaded
**Then:** Each `M` press appends the next page. Eventually the frame title shows `/aws/ecs/prod-cluster(1500)` with no `+`. Streams are ordered by last event time, most recent first.

**AWS comparison:**
aws logs describe-log-streams --log-group-name /aws/ecs/prod-cluster --order-by LastEventTime --descending --query 'logStreams | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/log_streams.yaml`

### Story: Load more for ASG scaling activities

**Given:** An Auto Scaling Group `web-asg` has 500 scaling activities
**When:** I drill into the ASG activities child view and see `web-asg(200+)`, then press `M`
**Then:** The next page loads. Activities are ordered newest first. The frame title updates to reflect the new total loaded.

**AWS comparison:**
aws autoscaling describe-scaling-activities --auto-scaling-group-name web-asg --query 'Activities | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/asg_activities.yaml`

### Story: Load more for CodeBuild builds

**Given:** A CodeBuild project `payment-build` has 400 builds
**When:** I drill in and see `payment-build(200+)`, then press `M`
**Then:** The next page of builds appends. The frame title updates.

**AWS comparison:**
aws codebuild list-builds-for-project --project-name payment-build --query 'ids | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/cb_builds.yaml`

### Story: Load more for Glue job runs

**Given:** A Glue job `etl-daily` has 600 runs
**When:** I drill in and see `etl-daily(200+)`, then press `M`
**Then:** The next page of runs appends. Runs are ordered newest first.

**AWS comparison:**
aws glue get-job-runs --job-name etl-daily --query 'JobRuns | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/glue_runs.yaml`

### Story: Load more for CloudWatch log events

**Given:** A log stream has 50,000 log events
**When:** I open the log events child view and see `2026/03/22/[$LATEST]8a4b2c1d(200+)`, then press `M`
**Then:** Older log events are appended. The view continues to show events ordered by timestamp. Row coloring applies: ERROR/FATAL lines in red, WARN lines in yellow, REPORT lines in green, START/END lines dim.

**AWS comparison:**
aws logs get-log-events --log-group-name /aws/lambda/my-func --log-stream-name "2026/03/22/[\$LATEST]8a4b2c1d" --limit 200
Expected fields visible: the `list:` columns of `~/.a9s/views/log_events.yaml`

---

## C. Help View -- `M` Key Visibility

### Story: Help screen shows M key when list is truncated

**Given:** I am viewing a truncated child view `order-workflow(200+)`
**When:** I press `?` to open the help screen
**Then:** The help screen displays in 4-column layout. The RESOURCE or equivalent column includes `<M>    Load More` as an available key binding, alongside `<esc>  Back`, `<enter> View History`, `<d>  Detail`, `<y>  YAML`, `<c>  Copy ARN`. Help key color is green, category headers are orange/yellow, descriptions are plain white.

**AWS comparison:**
N/A -- help screen is a UI-only view.

### Story: Help screen does not show M key when list is fully loaded

**Given:** I am viewing a fully loaded list `ec2(42)` (no truncation)
**When:** I press `?` to open the help screen
**Then:** The help screen does NOT include `<M>  Load More` in the available key bindings. The `M` key is context-sensitive and only appears when relevant.

**AWS comparison:**
N/A -- help screen is a UI-only view.

### Story: Any key closes help

**Given:** The help screen is displayed
**When:** I press any key (including `M`, `Esc`, `?`, or any letter)
**Then:** The help screen closes and the previous view is restored.

**AWS comparison:**
N/A -- help screen is a UI-only view.

---

## D. Top-Level Pagination

Top-level resource lists are paged like child views. Each fetch asks AWS for one page of 50 items (`resource.DefaultPageSize`); the user loads the next page with `m` (or `M`). A list with more pages on the server shows a `+` after its count and the `── m: load more ──` hint.

### Story: EC2 list loads one page at a time

**Given:** My AWS account has 1,500 EC2 instances
**When:** I open the EC2 Instances list
**Then:** The loading spinner appears, then the first page loads. The frame title reads `ec2(50+)`. Each `m` press appends the next 50; after the last page the title reads `ec2(1500)`.

**AWS comparison:**
aws ec2 describe-instances --query 'Reservations[].Instances[] | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/ec2.yaml`

### Story: Lambda list loads one page at a time

**Given:** My account has 200 Lambda functions
**When:** I open the Lambda Functions list
**Then:** The frame title reads `lambda(50+)`. Three `m` presses load the rest; the title then reads `lambda(200)`. No function is dropped.

**AWS comparison:**
aws lambda list-functions --query 'Functions | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/lambda.yaml`

### Story: RDS list loads one page at a time

**Given:** My account has 250 RDS instances
**When:** I open the RDS Instances list and press `m` until no `+` remains
**Then:** The frame title goes from `dbi(50+)` to `dbi(250)`. All 250 are present.

**AWS comparison:**
aws rds describe-db-instances --query 'DBInstances | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/dbi.yaml`

### Story: IAM Roles list with thousands of roles

**Given:** My account has 3,000 IAM roles
**When:** I open the IAM Roles list
**Then:** The frame title reads `role(50+)`. Each `m` press appends 50 more roles.

**AWS comparison:**
aws iam list-roles --query 'Roles | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/role.yaml`

### Story: CloudWatch Logs list with many log groups

**Given:** My account has 500 log groups
**When:** I open the CloudWatch Logs list
**Then:** The frame title reads `logs(50+)`. Each `m` press appends 50 more log groups.

**AWS comparison:**
aws logs describe-log-groups --query 'logGroups | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/logs.yaml`

### Story: Security Groups list with many groups

**Given:** My account has 1,200 security groups
**When:** I open the Security Groups list
**Then:** The frame title reads `sg(50+)`. Each `m` press appends 50 more groups.

**AWS comparison:**
aws ec2 describe-security-groups --query 'SecurityGroups | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/sg.yaml`

### Story: S3 buckets are paged too

**Given:** My account has 85 S3 buckets
**When:** I open the S3 Buckets list
**Then:** The frame title reads `s3(50+)` (`ListBuckets` is called with `MaxBuckets = 50`). One `m` press loads the remaining 35, and the title reads `s3(85)`.

**AWS comparison:**
aws s3api list-buckets --query 'Buckets | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/s3.yaml`

---

## E. Retry with Exponential Backoff

Every AWS client uses one retry policy (`newRetryer` in `core/aws/retry.go`): the SDK standard retryer with at most 5 attempts, exponential backoff with jitter capped at 1 second per wait, and no client-side retry quota. It retries throttles (every error code the SDK lists as a throttle, and HTTP 429), 5xx responses, and transport failures. It does not retry other 4xx errors such as `AccessDenied`. A retry is skipped when the call's deadline is closer than the longest next wait. A list fetch has a 30-second deadline.

When a fetch still fails, the header shows a red error flash for 5 seconds. The flash text is the failure's own cause: the AWS error message for a denied or throttled call, `transport failure` for a network error, `timeout` for a deadline.

### E.1 Retryable Errors

### Story: Throttling error triggers retry and eventually succeeds

**Given:** I open the EC2 Instances list, and the first API call returns a `ThrottlingException`
**When:** The SDK retries (up to 5 attempts in total, waits of at most 1 second)
**Then:** On the second attempt the API succeeds. The spinner continues animating during the backoff wait. The EC2 instances load normally. The user sees no error -- the retry is transparent.

**AWS comparison:**
aws ec2 describe-instances
(ThrottlingException is rate-limit dependent and not easily reproduced with CLI)
Expected fields visible: the `list:` columns of `~/.a9s/views/ec2.yaml`

### Story: All retries exhausted shows error

**Given:** I open the Lambda Functions list, and every API attempt returns `ThrottlingException`
**When:** All 5 attempts are exhausted
**Then:** The spinner stops. A red error flash with the throttling message appears in the header right side for 5 seconds. The list shows no rows.

**AWS comparison:**
aws lambda list-functions
(When rate-limited, CLI shows: An error occurred (ThrottlingException))
Expected fields visible: the `list:` columns of `~/.a9s/views/lambda.yaml`

### Story: Throttling during load-more retries transparently

**Given:** I am viewing `order-workflow(200+)` and press `M` to load more
**When:** The load-more API call returns a `ThrottlingException` on the first attempt
**Then:** The SDK retries with backoff. If a later attempt succeeds, the new executions are appended normally. The cursor position is preserved. The user may notice a slightly longer load time but sees no error.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn arn:aws:states:us-east-1:123456789012:stateMachine:order-workflow --starting-token <NextToken>

---

### E.2 Non-Retryable Errors

### Story: AccessDenied error is not retried

**Given:** I open the Secrets Manager list, but my IAM credentials lack `secretsmanager:ListSecrets` permission
**When:** The API returns `AccessDeniedException`
**Then:** The error is NOT retried (it is a 4xx error and not a throttle). A red error flash with the AWS access-denied message appears in the header at once. No backoff delay occurs.

**AWS comparison:**
aws secretsmanager list-secrets
(Shows: An error occurred (AccessDeniedException) when calling the ListSecrets operation)
Expected fields visible: the `list:` columns of `~/.a9s/views/secrets.yaml`

### Story: A missing stack is not retried

**Given:** I drill into a CloudFormation stack that was deleted between page loads
**When:** The API returns a `ValidationError` ("Stack ... does not exist")
**Then:** The error is shown at once without retry. The error flash appears in the header.

**AWS comparison:**
aws cloudformation describe-stack-events --stack-name deleted-stack
(Shows: An error occurred (ValidationError) when calling the DescribeStackEvents operation: Stack [deleted-stack] does not exist)
Expected fields visible: the `list:` columns of `~/.a9s/views/cfn_events.yaml`

---

### E.3 Navigation During a Retry

### Story: Navigating away during backoff does not block

**Given:** An API call for EC2 instances has failed with ThrottlingException and the SDK is in a backoff wait before the next attempt
**When:** I press `Esc` to go back to the main menu
**Then:** I return to the main menu immediately. The fetch is not cancelled: it keeps its retries and its 30-second deadline in the background. Only a profile or region switch, or quitting, cancels in-flight fetches.

**AWS comparison:**
N/A -- this is a UI behavior, not an API-level concern.

### Story: Switching resource type during backoff

**Given:** The SDK is retrying a throttled Lambda list-functions call
**When:** I press `:` and type `ec2` + Enter to switch to EC2 Instances
**Then:** The EC2 list begins loading at once. The Lambda fetch continues in the background until it succeeds, fails, or reaches its deadline.

**AWS comparison:**
N/A -- this is a UI behavior.

### Story: Region switch cancels in-flight fetches

**Given:** The SDK is retrying a throttled fetch
**When:** I switch region with `:region`
**Then:** The fetch is cancelled with the old region's context, and the new region's data loads.

**AWS comparison:**
N/A -- this is a cancellation behavior.

---

### E.4 Network Errors During Load More

### Story: Network error during load more preserves existing data

**Given:** I am viewing `/aws/lambda/my-func(200+)` with 200 log streams loaded
**When:** I press `M` and the network connection drops, so every attempt fails with a transport error
**Then:** The existing 200 log streams remain visible and intact. A red error flash (`transport failure`) appears in the header. The frame title remains `/aws/lambda/my-func(200+)`. I can press `M` again to retry when connectivity is restored.

**AWS comparison:**
N/A -- network failure scenario.
Expected fields visible: the `list:` columns of `~/.a9s/views/log_streams.yaml`

---

## F. Refresh Behavior

### Story: Ctrl+R resets pagination and re-fetches from the first page

**Given:** I am viewing `order-workflow(523)` (all pages loaded after multiple `M` presses)
**When:** I press `Ctrl+R`
**Then:** The spinner appears. A full re-fetch starts from the first page. The previous 523 items are replaced. When the first page loads, the frame title shows `order-workflow(200+)` (assuming more than 200 executions still exist). Pagination state is reset -- I would need to press `M` again to load beyond the first page.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn arn:aws:states:us-east-1:123456789012:stateMachine:order-workflow --query 'executions | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/sfn_executions.yaml`

### Story: Ctrl+R on a top-level list re-fetches all pages

**Given:** I am viewing `ec2(1500)` (all instances loaded via top-level pagination)
**When:** I press `Ctrl+R`
**Then:** The spinner appears. All API pages are re-fetched. When complete, the frame title shows the updated count. The list contents reflect any changes that occurred since the previous fetch (new instances, terminated instances, state changes).

**AWS comparison:**
aws ec2 describe-instances --query 'Reservations[].Instances[] | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/ec2.yaml`

### Story: Ctrl+R during an empty list re-fetches

**Given:** I am viewing `dbi(0)` (no RDS instances in this region)
**When:** I press `Ctrl+R`
**Then:** The spinner appears, a fresh API call is made. If an RDS instance was just created, it now appears. The frame title updates accordingly.

**AWS comparison:**
aws rds describe-db-instances --query 'DBInstances | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/dbi.yaml`

---

## G. Navigation Across Views with Pagination State

### Story: Detail view and back preserves loaded data

**Given:** I pressed `M` twice on `my-stack(200+)` and now see `my-stack(600+)` with 600 events loaded
**When:** I select an event, press `d` to open the detail view, then press `Esc` to go back
**Then:** I return to the CFN events list with all 600 events still present. The frame title still shows `my-stack(600+)`. The cursor returns to the event I had selected. No data is lost or re-fetched.

**AWS comparison:**
aws cloudformation describe-stack-events --stack-name my-stack --query 'StackEvents | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/cfn_events.yaml`

### Story: YAML view and back preserves loaded data

**Given:** I loaded 400 SFN executions (`order-workflow(400+)`)
**When:** I select an execution, press `y` to view its YAML, then press `Esc`
**Then:** I return to the executions list with all 400 still present. Pagination state is intact.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn arn:aws:states:us-east-1:123456789012:stateMachine:order-workflow --output yaml
Expected fields visible: the YAML view shows the full API response of the execution in syntax-colored YAML (keys blue, strings green, numbers orange, booleans purple, null dim)

### Story: Switching resource type resets pagination state

**Given:** I loaded 600 CFN events via `M` presses
**When:** I press `Esc` to go back to the CFN stacks list, then drill into a different stack
**Then:** The new stack's events view starts fresh with its own first page. The previous 600 events from the other stack are no longer held. The frame title shows the new stack's count (possibly with `+` if truncated).

**AWS comparison:**
aws cloudformation describe-stack-events --stack-name other-stack --query 'StackEvents | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/cfn_events.yaml`

### Story: Navigating to parent and back resets child pagination

**Given:** I am viewing `/aws/lambda/my-func(400+)` after pressing `M` once
**When:** I press `Esc` to return to the Log Groups list, then drill back into the same log group
**Then:** The log streams view starts from the first page again. The frame title initially shows the truncated count from a fresh fetch, not the 400+ from the previous session.

**AWS comparison:**
aws logs describe-log-streams --log-group-name /aws/lambda/my-func --order-by LastEventTime --descending --query 'logStreams | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/log_streams.yaml`

---

## H. Demo Mode

### Story: Demo mode pages like live mode

**Given:** I launch a9s with `--demo` flag (synthetic demo data, no AWS credentials needed)
**When:** I open CloudWatch Log Groups
**Then:** The demo fixtures hold more log groups than one page, so the title shows a `+` and `m` loads the next page from the demo store. Types whose fixtures fit in one page show exact counts with no `+`. `go run ./cmd/democount` lists the demo count of every type.

**AWS comparison:**
N/A -- demo mode uses synthetic data, not real AWS APIs.

---

## I. Edge Cases

### Story: API returns zero items on load more (despite pagination token)

**Given:** I am viewing a truncated list and press `M`
**When:** The API returns a response with 0 new items but no further pagination token
**Then:** The truncation indicator is removed from the frame title (now shows exact count). The list is unchanged in content. No error is shown. The `M` key becomes a no-op.

**AWS comparison:**
N/A -- edge case in API behavior.

### Story: Rapid M key presses are debounced

**Given:** I am viewing a truncated list
**When:** I press `M` five times in rapid succession
**Then:** Only one load-more request is made at a time. Subsequent presses during an in-flight fetch are ignored. After the first load completes, I can press `M` again for the next page.

**AWS comparison:**
N/A -- UI debounce behavior.

### Story: Rapid Ctrl+R does not cause concurrent fetches

**Given:** I am viewing a resource list
**When:** I press `Ctrl+R` three times in rapid succession
**Then:** The application does not send three concurrent fetch requests. It either debounces (only the last refresh fires) or cancels the in-flight request before starting a new one.

**AWS comparison:**
N/A -- UI debounce behavior.

### Story: Load more after sort preserves sort order

**Given:** I am viewing `payment-api(200+)` sorted by Pushed At descending
**When:** I press `M` to load more images
**Then:** The newly loaded images are inserted into the correct positions according to the current sort order. The sort indicator on the Pushed At column remains visible. The overall list stays sorted.

**AWS comparison:**
aws ecr describe-images --repository-name payment-api --query 'imageDetails | sort_by(@, &imagePushedAt) | reverse(@) | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/ecr_images.yaml`

### Story: Load more while scrolled to bottom

**Given:** I am at the last row (row 200) of a truncated list `web-asg(200+)`
**When:** I press `M` and 100 more activities are appended
**Then:** My cursor remains on row 200. The new rows 201-300 are accessible by pressing `j` or `G`. The scroll position does not jump to the top.

**AWS comparison:**
aws autoscaling describe-scaling-activities --auto-scaling-group-name web-asg --query 'Activities | length(@)'
Expected fields visible: the `list:` columns of `~/.a9s/views/asg_activities.yaml`

---

## J. Cross-Cutting: Terminal Resize During Pagination

### Story: Terminal resize during load more does not interrupt the fetch

**Given:** I pressed `M` on a truncated list and the fetch is in progress
**When:** I resize the terminal window
**Then:** The layout reflows to the new dimensions. The in-progress fetch is NOT interrupted. When the fetch completes, the new items are appended and rendered in the new layout.

**AWS comparison:**
N/A -- terminal behavior.

### Story: Minimum terminal size error does not lose data

**Given:** I have 400 items loaded in a list (after pressing `M` once)
**When:** I resize the terminal below the minimum width (< 60 columns) or minimum height (< 7 lines)
**Then:** The application shows the "Terminal too narrow" or "Terminal too short" error message. When I resize back to a valid size, the 400 items are still present. No data is lost due to the resize.

**AWS comparison:**
N/A -- terminal behavior.

---

## K. Log Event Range (Issue #19)

**Not implemented:** issue #19 (configurable time range and max events) is closed as not planned. `~/.a9s/config.yaml` has only the `theme` key. The log events view reads by pages, as below.

### Story: Log events open on the newest page

**Given:** I drill into a log stream that has events spanning the past 30 days
**When:** The log events child view loads
**Then:** The newest page of the stream is fetched (`GetLogEvents` with `startFromHead=false`, up to 1 MB or 10,000 events). The frame title shows the count of loaded events with a `+` while older pages exist. Older events are available via the `M` key.

**AWS comparison:**
aws logs get-log-events --log-group-name /aws/lambda/my-func --log-stream-name "2026/03/22/[\$LATEST]8a4b2c1d" --no-start-from-head
Expected fields visible: the `list:` columns of `~/.a9s/views/log_events.yaml`

### Story: Load more on log events fetches older entries

**Given:** I am viewing `2026/03/22/[$LATEST]8a4b2c1d(200+)` with the newest page loaded
**When:** I press `M`
**Then:** The page before the oldest loaded event is fetched (`nextBackwardToken`) and added to the loaded events. The frame title updates to the new count. When AWS returns the token it was sent, the stream's start is reached and the `+` disappears.

**AWS comparison:**
aws logs get-log-events --log-group-name /aws/lambda/my-func --log-stream-name "2026/03/22/[\$LATEST]8a4b2c1d" --next-token <nextBackwardToken>
Expected fields visible: the `list:` columns of `~/.a9s/views/log_events.yaml`

---

## L. Error Display Consistency

### Story: Error flash from failed fetch follows design spec

**Given:** Any API call fails (throttling exhausted, permissions error, network error)
**When:** The error is shown in the header
**Then:** The error flash appears on the right side of the header in red (`#f7768e`) bold text. It follows the format `Error: <message>`. It auto-clears after approximately 2 seconds. The header left side (app name, version, profile:region) is unchanged. This matches the design spec section 3.1 "Flash error" variant.

**AWS comparison:**
N/A -- UI behavior.

### Story: Error flash during load more does not displace the header hint

**Given:** I am viewing a list and `? for help` is shown in the header right
**When:** A load-more fetch fails
**Then:** The `? for help` hint is temporarily replaced by the red error flash. After the flash auto-clears (~2 seconds), the `? for help` hint returns.

**AWS comparison:**
N/A -- UI behavior.

---

## M. Fetcher Pagination Audit -- Child Views

Each child view's fetcher must handle server-side pagination tokens correctly.
This section verifies that each child view type's fetcher follows pagination
tokens until the page boundary (initial load) or until all pages are exhausted
(after repeated `M` presses).

| ID | Child View | AWS API | Pagination Mechanism | Page Size | Story |
|----|-----------|---------|---------------------|-----------|-------|
| M.1 | S3 Objects (`s3_objects`) | `ListObjectsV2` | `ContinuationToken` | 1,000 | Bucket with 5,000 objects: first load shows 200+, pressing `M` fetches next page. |
| M.2 | Log Streams (`log_streams`) | `DescribeLogStreams` | `nextToken` | 50 | Log group with 2,000 streams: first load shows 200+, `M` fetches more. |
| M.3 | Log Events (`log_events`) | `GetLogEvents` | `nextForwardToken` | ~10,000 events or 1MB | Stream with 50,000 events: first load shows 200+, `M` fetches older events. |
| M.4 | SFN Executions (`sfn_executions`) | `ListExecutions` | `nextToken` | 100 | State machine with 800 executions: first load shows 200+, `M` fetches more. |
| M.5 | SFN Execution History (`sfn_execution_history`) | `GetExecutionHistory` | `nextToken` | varies | Execution with 500 history events: first load shows 200+, `M` fetches more. |
| M.6 | CFN Events (`cfn_events`) | `DescribeStackEvents` | `NextToken` | varies | Stack with 3,000 events: first load shows 200+, `M` fetches older events. |
| M.7 | CFN Resources (`cfn_resources`) | `ListStackResources` | `NextToken` | varies | Stack with 500 resources: first load shows 200+, `M` fetches more. |
| M.8 | ASG Activities (`asg_activities`) | `DescribeScalingActivities` | `NextToken` | 100 | ASG with 500 activities: first load shows 200+, `M` fetches more. |
| M.9 | Alarm History (`alarm_history`) | `DescribeAlarmHistory` | `NextToken` | varies | Alarm with 300 history items: first load shows 200+, `M` fetches more. |
| M.10 | ECR Images (`ecr_images`) | `DescribeImages` | `nextToken` | varies | Repository with 400 images: first load shows 200+, `M` fetches more. |
| M.11 | CodeBuild Builds (`cb_builds`) | `ListBuildsForProject` | `nextToken` | varies | Project with 400 builds: first load shows 200+, `M` fetches more. |
| M.12 | Glue Job Runs (`glue_runs`) | `GetJobRuns` | `NextToken` | 200 | Job with 600 runs: first load shows 200+, `M` fetches more. |
| M.13 | ECS Tasks (`ecs_tasks`) | `ListTasks` + `DescribeTasks` | `nextToken` | 100 | Service with 500 tasks: first load shows 200+, `M` fetches more. |
| M.14 | R53 Records (`r53_records`) | `ListResourceRecordSets` | `NextRecordName`/`NextRecordType` | 300 | Zone with 10,000 records: first load shows 200+, `M` fetches more. |
| M.15 | SNS Subscriptions (`sns_subscriptions`) | `ListSubscriptionsByTopic` | `NextToken` | 100 | Topic with 500 subscriptions: first load shows 200+, `M` fetches more. |
| M.16 | Role Policies (`role_policies`) | `ListAttachedRolePolicies` + `ListRolePolicies` | `Marker`/`IsTruncated` | 100 | Role with 300 policies: first load shows 200+, `M` fetches more. |
| M.17 | IAM Group Members (`iam_group_members`) | `GetGroup` | `Marker`/`IsTruncated` | varies | Group with 500 members: first load shows 200+, `M` fetches more. |
| M.18 | DBI Events (`dbi_events`) | `DescribeEvents` | `Marker` | varies | Instance with 400 events: first load shows 200+, `M` fetches more. |
| M.19 | ELB Listeners (`elb_listeners`) | `DescribeListeners` | `Marker` | varies | LB with minimal listeners: typically all load in one page (no `M` needed). |
| M.20 | Pipeline Stages (`pipeline_stages`) | `GetPipelineState` | Not paginated | N/A | All stages load in one call. No `M` key needed. Frame title shows exact count. |
| M.21 | TG Health (`tg_health`) | `DescribeTargetHealth` | Not paginated | N/A | All targets load in one call. No `M` key needed. |
| M.22 | ECS Service Events (`ecs_svc_events`) | Service events from DescribeServices | Not paginated (last 100) | N/A | Events are embedded in the DescribeServices response. No `M` key needed. |

**AWS comparison (general pattern):**

```
aws <service> <list-operation> --<parent-filter> <parent-id> --query '<items> | length(@)'
```

---

## N. Interaction Matrix

This section verifies that pagination behaviors compose correctly with other features.

### Story: Copy ID works on items loaded via M

**Given:** I loaded 400 SFN executions (original 200 + 200 from `M`) and navigate to execution #350
**When:** I press `c`
**Then:** The execution ARN of row 350 is copied to the clipboard. "Copied!" flash appears in the header in green.

**AWS comparison:**
aws stepfunctions list-executions --state-machine-arn <arn> --query 'executions[349].executionArn'

### Story: Detail view works on items loaded via M

**Given:** I loaded 600 CFN events and select event #500
**When:** I press `d`
**Then:** The detail view opens for event #500, showing all detail fields: EventId, StackId, StackName, Timestamp, LogicalResourceId, PhysicalResourceId, ResourceType, ResourceStatus, ResourceStatusReason, ResourceProperties, ClientRequestToken (per the `detail:` section of `~/.a9s/views/cfn_events.yaml`).

**AWS comparison:**
aws cloudformation describe-stack-events --stack-name my-stack --query 'StackEvents[499]'

### Story: YAML view works on items loaded via M

**Given:** I loaded 400 ECR images and select image #350
**When:** I press `y`
**Then:** The YAML view opens showing the full resource as syntax-colored YAML. Keys are blue, strings green, numbers orange, booleans purple, null values dim. Tree connectors are visible for nested structures.

**AWS comparison:**
aws ecr describe-images --repository-name payment-api --output yaml

### Story: Sort toggle works after load more

**Given:** I loaded 400 log streams via `M`, currently sorted by Last Event descending
**When:** I press `1` to sort by Stream Name, then `1` again to toggle to descending
**Then:** The sort indicator moves to the Stream Name column header. First press: up-arrow (ascending). Second press: down-arrow (descending). All 400 streams are re-sorted both times. The cursor remains on a valid row.

**AWS comparison:**
aws logs describe-log-streams --log-group-name /aws/lambda/my-func --query 'logStreams | sort_by(@, &logStreamName) | [*].logStreamName'
Expected fields visible: the `list:` columns of `~/.a9s/views/log_streams.yaml`

### Story: Horizontal scroll works after load more

**Given:** I loaded 400 CFN events via `M`. The terminal is 80 columns wide, so only Timestamp, Logical ID, and part of Type columns are visible.
**When:** I press `l` to scroll right
**Then:** The Status and Reason columns come into view. Column headers scroll in sync with data rows. All 400 loaded events scroll horizontally in unison.

**AWS comparison:**
aws cloudformation describe-stack-events --stack-name my-stack --output table
Expected fields visible: the `list:` columns of `~/.a9s/views/cfn_events.yaml`

### Story: Page up/down works across load-more boundary

**Given:** I loaded 400 log streams (200 original + 200 from `M`). My terminal shows 20 rows at a time.
**When:** I press `PgDn` (or `Ctrl+D`) repeatedly to page through the list
**Then:** Paging is seamless across the original 200 and the appended 200. There is no visual break, stutter, or special handling at row 200. Row 201 follows row 200 naturally.

**AWS comparison:**
N/A -- UI navigation behavior.

---

## O. Key Binding Summary for Pagination Feature

All key bindings introduced or affected by this feature, mapped to the views where they apply:

| Key | View(s) | Action | Condition |
|-----|---------|--------|-----------|
| `M` | Resource List (child views) | Load next page of results | Only active when frame title shows `+` (truncated) |
| `Ctrl+R` | All list views | Full re-fetch from page 1, resets pagination state | Always active |
| `j`/`Down` | All list views | Move cursor down through all loaded items (including load-more items) | Always active |
| `k`/`Up` | All list views | Move cursor up | Always active |
| `g` | All list views | Jump to first item | Always active |
| `G` | All list views | Jump to last loaded item | Always active |
| `/` | All list views | Filter across all loaded items (both initial and load-more) | Always active |
| `1`-`0` | All list views | Sort all loaded items by column position | Always active |
| `c` | All list views | Copy resource ID of any loaded item | Always active |
| `d` | All list views | Detail view for any loaded item | Always active |
| `y` | All list views | YAML view for any loaded item | Always active |
| `h`/`l` | All list views | Horizontal scroll (all loaded items scroll in sync) | Always active |
| `PgUp`/`Ctrl+U` | All list views | Page up through all loaded items | Always active |
| `PgDn`/`Ctrl+D` | All list views | Page down through all loaded items | Always active |
| `?` | All views | Help screen (shows `M` key when applicable) | Always active |
| `Esc` | All views | Back (cancels in-flight retry/load-more) | Always active |
