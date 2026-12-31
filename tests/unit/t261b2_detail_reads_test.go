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
