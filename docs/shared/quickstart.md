a9s uses the standard [AWS credential chain](https://docs.aws.amazon.com/cli/latest/userguide/cli-configure-files.html). Any of these work:
- Environment variables (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`)
- Shared config and credentials files (`~/.aws/config`, `~/.aws/credentials`), read by the AWS SDK — a9s code itself reads only `~/.aws/config`, to list profiles
- EC2 instance metadata / ECS task role / SSO

```sh
a9s                       # use default profile
a9s -p production         # use a specific profile
a9s -r eu-west-1          # override region
a9s -c ec2                # open directly to EC2 instances, skipping the menu
a9s -p prod -c events     # open CloudTrail events list in a specific profile
a9s --version             # print version
a9s --demo                # run with synthetic demo data (no AWS credentials needed)
a9s --no-cache            # disable resource availability cache
a9s --log-file /tmp/a9s.log   # write diagnostics to a file; off by default
a9s --trace /tmp/a9s-trace.jsonl  # write detail-operation trace events (one JSON object per line: detail_op_begin/aws_call/cache/fold) to a file; diagnostic aid, not a stable format; off by default
a9s --reset-views         # delete view configs and regenerate defaults
a9s --reset-themes        # delete theme files and regenerate defaults
```
