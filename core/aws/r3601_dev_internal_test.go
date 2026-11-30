// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"testing"

	"github.com/aws/smithy-go"
)

// The denial messages AWS returns name the action after "perform: ",
// followed by a space or a period; the cause names that action.
func TestR3601Dev_DeniedCauseReadsTheActionAWSNames(t *testing.T) {
	cases := []struct{ op, code, message, want string }{
		{"GetBucketNotificationConfiguration", "AccessDenied", "User: arn:aws:sts::123456789012:assumed-role/acme-ro/acme-session is not authorized to perform: s3:GetBucketNotification on resource: \"arn:aws:s3:::acme-bucket\" because no identity-based policy allows the s3:GetBucketNotification action", "s3:GetBucketNotification denied"},
		{"GetWorkGroup", "AccessDeniedException", "You are not authorized to perform: athena:GetWorkGroup on the resource. After your AWS administrator or you have updated your permissions, please try again.", "athena:GetWorkGroup denied"},
		{"DescribeInstanceAttribute", "UnauthorizedOperation", "You are not authorized to perform this operation. User: arn:aws:sts::123456789012:assumed-role/acme-ro/acme-session is not authorized to perform: ec2:DescribeInstanceAttribute on resource: arn:aws:ec2:us-east-1:123456789012:instance/i-0123456789abcdef0 because no identity-based policy allows the ec2:DescribeInstanceAttribute action.", "ec2:DescribeInstanceAttribute denied"},
		{"GetBucketPolicy", "AccessDenied", "Access Denied", "GetBucketPolicy denied"},
	}
	for _, c := range cases {
		err := &smithy.OperationError{ServiceID: "X", OperationName: c.op, Err: &smithy.GenericAPIError{Code: c.code, Message: c.message, Fault: smithy.FaultClient}}
		if got, _, _ := skipCause("acme", err); got != c.want {
			t.Errorf("%s %s: cause = %q, want %q", c.op, c.code, got, c.want)
		}
	}
}
