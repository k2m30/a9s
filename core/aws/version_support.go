// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// version_support.go — the one rule every "is this version still supported"
// finding reads.
package aws

// versionSupport is what AWS's own answer says about one version.
type versionSupport int

// versionUnread and versionUnlisted know nothing about the version: the row
// is not inspected for the finding, and the finding is never raised. They
// differ in what the operator chases: the read that gave no answer, or a
// version AWS's answer does not list (checkVersionUnlisted).
const (
	versionUnread versionSupport = iota
	versionUnlisted
	versionSupported
	versionEnded
)

// versionSupportIn is the rule: a version listed has the support the listing
// gives it, ended when ended says so; a version the answer does not list is
// versionUnlisted, and a failed read or no answer at all (listed nil) is
// versionUnread. listed is AWS's answer keyed by version, for eks
// (DescribeClusterVersions), dbi (DescribeDBEngineVersions) and msk
// (ListKafkaVersions). lambda's runtimes have no API answer;
// isDeprecatedLambdaRuntime reads the table AWS's runtimes pages are copied
// into.
func versionSupportIn[V any](listed map[string]V, err error, version string, ended func(V) bool) versionSupport {
	v, ok := listed[version]
	switch {
	case err != nil || listed == nil:
		return versionUnread
	case !ok:
		return versionUnlisted
	case ended(v):
		return versionEnded
	}
	return versionSupported
}

// checkVersionUnlisted is what a row records when AWS's answer does not list
// the version it runs: whether that version is still supported is not known.
const checkVersionUnlisted = "version not listed by AWS"
