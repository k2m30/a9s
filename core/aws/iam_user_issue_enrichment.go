// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// iam_user_issue_enrichment.go — Wave 2 issue enrichment for the iam-user resource type.
package aws

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// iam-user canonical FindingCodes.
const (
	iamUserCodeNoMFA            domain.FindingCode = "iam-user.no-mfa"
	iamUserCodeOldKey           domain.FindingCode = "iam-user.old-key"
	iamUserCodeAdminAttached    domain.FindingCode = "iam-user.admin-attached"
	iamUserCodePrivEsc          domain.FindingCode = "iam-user.privilege-escalation"
	iamUserCodeConsoleNeverUsed domain.FindingCode = "iam-user.console-never-used"
	iamUserCodeKeyUnused        domain.FindingCode = "iam-user.access-key-unused"
	iamUserCodeTwoActiveKeys    domain.FindingCode = "iam-user.two-active-keys"
	iamUserCodeConsoleDormant   domain.FindingCode = "iam-user.console-dormant"
)

// EnrichIAMUserMFA runs userSignals: GetLoginProfile + ListMFADevices +
// ListAccessKeys per user to surface console users without MFA and stale
// access keys.
//
// Findings:
//   - GetLoginProfile succeeds AND ListMFADevices empty → "!" finding "console user without MFA"
//   - Any active access key with CreateDate >90d → "~" finding "key <id> >90d (rotation)"
func EnrichIAMUserMFA(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, userSignals...)
}

func iamUserNameOf(r resource.Resource) string {
	if name := r.Fields["user_name"]; name != "" {
		return name
	}
	return r.ID
}

// iamUserVerdict is one finding a user's answer raises, with the Risk label
// it gives the row when it is the first that stands.
type iamUserVerdict struct {
	risk    string
	finding domain.Finding
	rows    []domain.DetailRow
}

// iamUserLogin is the user's GetLoginProfile answer, which the MFA and the
// console-use verdicts both judge: known is false when the read failed.
type iamUserLogin struct {
	known, password bool
}

type iamUserMFA struct {
	login  iamUserLogin
	hasMFA bool
	mfaErr error
	errs   []error
}

type iamUserKeys struct {
	keys   []iamtypes.AccessKeyMetadata
	unused []idleKey
	errs   []error
}

type iamUserPolicies struct {
	verdict principalVerdict
	errs    []error
}

// iamUserRisk is every answer of the user the Risk column names the first
// standing verdict of.
type iamUserRisk struct {
	login    iamUserLogin
	loginErr error
	mfa      iamUserMFA
	keys     iamUserKeys
	policies iamUserPolicies
}

var userSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[iamUserMFA]{
		Name:    "MFA",
		Codes:   []domain.FindingCode{iamUserCodeNoMFA},
		Fields:  []string{"mfa"},
		Applies: iamUserServed,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (iamUserMFA, error) {
			return readIAMUserMFA(ctx, p, r), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a iamUserMFA) error {
			// ListMFADevices is not called for a programmatic-only user, so
			// MFA was never looked at there — "true" would claim coverage
			// nobody checked; the field is answered with no value. An unread
			// read leaves the column unwritten.
			mfa := ""
			switch {
			case a.login.known && !a.login.password:
			case a.mfaErr != nil:
			case a.hasMFA:
				mfa = "true"
			case a.login.known:
				mfa = "false"
			}
			if mfa != "" {
				out.FieldUpdates[r.ID] = map[string]string{"mfa": mfa}
			}
			iamUserRaise(out, r, iamUserMFAVerdicts(a))
			return errors.Join(a.errs...)
		},
	},
	&Signal[iamUserLogin]{
		Name:    "console use",
		Codes:   []domain.FindingCode{iamUserCodeConsoleDormant, iamUserCodeConsoleNeverUsed},
		Fields:  []string{"has_console_password"},
		Applies: iamUserServed,
		Read:    readIAMUserLogin,
		Judge: func(out *IssueEnricherResult, r resource.Resource, login iamUserLogin) error {
			out.FieldUpdates[r.ID] = map[string]string{"has_console_password": strconv.FormatBool(login.password)}
			iamUserRaise(out, r, iamUserConsoleVerdicts(login, r))
			return nil
		},
	},
	&Signal[iamUserKeys]{
		Name:    "access keys",
		Codes:   []domain.FindingCode{iamUserCodeOldKey, iamUserCodeKeyUnused, iamUserCodeTwoActiveKeys},
		Applies: iamUserServed,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (iamUserKeys, error) {
			return readIAMUserKeys(ctx, p, r), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a iamUserKeys) error {
			iamUserRaise(out, r, iamUserKeyVerdicts(a))
			return errors.Join(a.errs...)
		},
	},
	&Signal[iamUserPolicies]{
		Name:    "attached, inline and group policies",
		Codes:   []domain.FindingCode{iamUserCodeAdminAttached, iamUserCodePrivEsc},
		Applies: iamUserServed,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (iamUserPolicies, error) {
			return readIAMUserPolicies(ctx, p, r), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a iamUserPolicies) error {
			iamUserRaise(out, r, iamUserPolicyVerdicts(a))
			return errors.Join(a.errs...)
		},
	},
	&Signal[iamUserRisk]{
		Name:    "risk",
		Fields:  []string{"risk"},
		Applies: iamUserServed,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (iamUserRisk, error) {
			login, err := readIAMUserLogin(ctx, p, r)
			return iamUserRisk{login: login, loginErr: err, mfa: readIAMUserMFA(ctx, p, r), keys: readIAMUserKeys(ctx, p, r), policies: readIAMUserPolicies(ctx, p, r)}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a iamUserRisk) error {
			// The column names the first verdict that stands once every read
			// before it answered; an unanswered one before it leaves the
			// column unknown.
			for _, g := range []struct {
				verdicts []iamUserVerdict
				errs     []error
			}{
				{iamUserMFAVerdicts(a.mfa), a.mfa.errs},
				{iamUserConsoleVerdicts(a.login, r), []error{a.loginErr}},
				{iamUserKeyVerdicts(a.keys), a.keys.errs},
				{iamUserPolicyVerdicts(a.policies), a.policies.errs},
			} {
				if len(g.verdicts) > 0 {
					out.FieldUpdates[r.ID] = map[string]string{"risk": g.verdicts[0].risk}
					return nil
				}
				if err := errors.Join(g.errs...); err != nil {
					return err
				}
			}
			return nil
		},
	},
}

// iamUserServed keeps the users a client that serves the user reads can
// answer for.
func iamUserServed(p SignalPass, _ resource.Resource) bool {
	_, ok1 := p.Clients.IAM.(IAMGetLoginProfileAPI)
	_, ok2 := p.Clients.IAM.(IAMListMFADevicesAPI)
	_, ok3 := p.Clients.IAM.(IAMListAccessKeysAPI)
	return ok1 && ok2 && ok3
}

func iamUserRaise(out *IssueEnricherResult, r resource.Resource, verdicts []iamUserVerdict) {
	for _, v := range verdicts {
		addWave2Finding(out, r.ID, v.finding, v.rows)
	}
}

// readIAMUserLogin is the pass's one GetLoginProfile of the user.
func readIAMUserLogin(ctx context.Context, p SignalPass, r resource.Resource) (iamUserLogin, error) {
	userName := iamUserNameOf(r)
	return passOnce(ctx, p, "iam-user/login/"+userName, func(ctx context.Context) (iamUserLogin, error) {
		_, err := p.Clients.IAM.(IAMGetLoginProfileAPI).GetLoginProfile(ctx, &iam.GetLoginProfileInput{UserName: aws.String(userName)})
		switch {
		case err == nil:
			return iamUserLogin{known: true, password: true}, nil
		case isNoSuchEntity(err):
			// NoSuchEntityException means the user has no console password.
			return iamUserLogin{known: true}, nil
		}
		return iamUserLogin{}, err
	})
}

func readIAMUserMFA(ctx context.Context, p SignalPass, r resource.Resource) iamUserMFA {
	userName := iamUserNameOf(r)
	a, _ := passOnce(ctx, p, "iam-user/mfa/"+userName, func(ctx context.Context) (iamUserMFA, error) {
		login, err := readIAMUserLogin(ctx, p, r)
		a := iamUserMFA{login: login}
		if err != nil {
			a.errs = append(a.errs, err)
		}
		// A user whose login profile could not be read may be a console
		// user, so its MFA devices are read too.
		if login.known && !login.password {
			return a, nil
		}
		// ListMFADevices pages by IsTruncated and Marker
		// (https://docs.aws.amazon.com/IAM/latest/APIReference/API_ListMFADevices.html).
		var devices []iamtypes.MFADevice
		devices, _, a.mfaErr = PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]iamtypes.MFADevice, *string, error) {
			out, err := p.Clients.IAM.(IAMListMFADevicesAPI).ListMFADevices(ctx, &iam.ListMFADevicesInput{UserName: aws.String(userName), Marker: marker})
			if err != nil {
				return nil, nil, err
			}
			return out.MFADevices, iamNextMarker(out.IsTruncated, out.Marker), nil
		})
		if a.mfaErr != nil {
			a.errs = append(a.errs, a.mfaErr)
		}
		a.hasMFA = len(devices) > 0
		return a, nil
	})
	return a
}

func readIAMUserKeys(ctx context.Context, p SignalPass, r resource.Resource) iamUserKeys {
	userName := iamUserNameOf(r)
	a, _ := passOnce(ctx, p, "iam-user/keys/"+userName, func(ctx context.Context) (iamUserKeys, error) {
		// ListAccessKeys pages by IsTruncated and Marker
		// (https://docs.aws.amazon.com/IAM/latest/APIReference/API_ListAccessKeys.html).
		keys, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]iamtypes.AccessKeyMetadata, *string, error) {
			out, err := p.Clients.IAM.(IAMListAccessKeysAPI).ListAccessKeys(ctx, &iam.ListAccessKeysInput{UserName: aws.String(userName), Marker: marker})
			if err != nil {
				return nil, nil, err
			}
			return out.AccessKeyMetadata, iamNextMarker(out.IsTruncated, out.Marker), nil
		})
		if err == nil && !complete {
			err = errPageCap
		}
		if err != nil {
			return iamUserKeys{errs: []error{err}}, nil
		}
		lastUsedAPI, _ := p.Clients.IAM.(IAMGetAccessKeyLastUsedAPI)
		a := iamUserKeys{keys: keys}
		var useErr error
		a.unused, useErr = unusedAccessKeys(ctx, lastUsedAPI, activeAccessKeys(keys))
		if useErr != nil {
			a.errs = append(a.errs, useErr)
		}
		return a, nil
	})
	return a
}

func readIAMUserPolicies(ctx context.Context, p SignalPass, r resource.Resource) iamUserPolicies {
	userName := iamUserNameOf(r)
	a, _ := passOnce(ctx, p, "iam-user/policies/"+userName, func(ctx context.Context) (iamUserPolicies, error) {
		if p.Clients.IAM == nil {
			return iamUserPolicies{}, nil
		}
		boundaryARN, boundaryErr := userBoundary(ctx, p.Clients.IAM, r, userName)
		sets, listErrs := userPolicySets(ctx, p.Clients, userName)
		var a iamUserPolicies
		a.verdict = principalPolicyVerdict(ctx, p.Clients, sets, boundaryARN, len(listErrs) > 0 || boundaryErr != nil)
		a.errs = append(append(a.errs, listErrs...), a.verdict.errs...)
		if boundaryErr != nil {
			a.errs = append(a.errs, boundaryErr)
		}
		return a, nil
	})
	return a
}

func iamUserMFAVerdicts(a iamUserMFA) []iamUserVerdict {
	if !a.login.password || a.mfaErr != nil || a.hasMFA {
		return nil
	}
	return []iamUserVerdict{{riskNoMFA, wave2Finding(iamUserCodeNoMFA), []domain.DetailRow{{Label: "MFA device", Value: "none registered", Tier: tierOf(iamUserCodeNoMFA)}}}}
}

func iamUserConsoleVerdicts(login iamUserLogin, r resource.Resource) []iamUserVerdict {
	var out []iamUserVerdict
	for _, f := range iamUserConsoleDormantFindings(strconv.FormatBool(login.password), r.Fields["password_last_used"]) {
		out = append(out, iamUserVerdict{riskConsoleDormant, f, []domain.DetailRow{{Label: "Last Sign-in", Value: domain.FormatValue(domain.KindTime, r.Fields["password_last_used"], time.Now()), Tier: tierOf(f.Code)}}})
	}
	if login.password && r.Fields["password_last_used"] == "" && olderThan(r.Fields["create_date"], days(unusedCredentialAfterDays)) {
		out = append(out, iamUserVerdict{riskConsoleNeverUsed, wave2Finding(iamUserCodeConsoleNeverUsed), []domain.DetailRow{{Label: "Created", Value: domain.FormatValue(domain.KindTime, r.Fields["create_date"], time.Now()), Tier: tierOf(iamUserCodeConsoleNeverUsed)}}})
	}
	return out
}

func iamUserKeyVerdicts(a iamUserKeys) []iamUserVerdict {
	var out []iamUserVerdict
	active := activeAccessKeys(a.keys)
	for _, key := range active {
		if key.CreateDate == nil || time.Since(*key.CreateDate) <= days(unusedCredentialAfterDays) {
			continue
		}
		out = append(out, iamUserVerdict{riskKeyTooOld, wave2Finding(iamUserCodeOldKey), []domain.DetailRow{{Label: "Access key", Value: lastFourOfKeyID(aws.ToString(key.AccessKeyId)), Tier: tierOf(iamUserCodeOldKey)}}})
	}
	for _, k := range a.unused {
		out = append(out, iamUserVerdict{riskKeyUnused, wave2Finding(iamUserCodeKeyUnused), []domain.DetailRow{
			{Label: "Key", Value: k.suffix, Tier: "~"},
			{Label: "Last used", Value: k.lastUsed, Tier: "~"},
			{Label: "Idle", Value: fmt.Sprintf("%d days", k.idleDays), Tier: "~"},
		}})
	}
	if len(active) >= 2 {
		out = append(out, iamUserVerdict{riskTwoActiveKeys, wave2Finding(iamUserCodeTwoActiveKeys), []domain.DetailRow{{Label: "Keys", Value: "2 active", Tier: tierOf(iamUserCodeTwoActiveKeys)}}})
	}
	return out
}

func iamUserPolicyVerdicts(a iamUserPolicies) []iamUserVerdict {
	var out []iamUserVerdict
	if a.verdict.admin != nil {
		out = append(out, iamUserVerdict{riskAdminPolicy, wave2Finding(iamUserCodeAdminAttached), a.verdict.adminRows()})
	}
	if len(a.verdict.privEsc) > 0 {
		out = append(out, iamUserVerdict{riskPrivEsc, wave2Finding(iamUserCodePrivEsc), a.verdict.privEscRows()})
	}
	return out
}

// userBoundary is the ARN of the user's permissions boundary, "" when it has
// none. ListUsers does not return the boundary, so it is read from GetUser; a
// client that does not serve GetUser leaves the boundary the row carries.
func userBoundary(ctx context.Context, api IAMAPI, r resource.Resource, userName string) (string, error) {
	user, _ := assertStruct[iamtypes.User](r.RawStruct)
	if getAPI, ok := api.(IAMGetUserAPI); ok {
		out, err := getAPI.GetUser(ctx, &iam.GetUserInput{UserName: aws.String(userName)})
		if err != nil {
			return "", err
		}
		if out.User == nil {
			return "", UnusableAnswerErr{Call: "GetUser", Field: "user"}
		}
		user = *out.User
	}
	if user.PermissionsBoundary == nil {
		return "", nil
	}
	return aws.ToString(user.PermissionsBoundary.PermissionsBoundaryArn), nil
}

// isNoSuchEntity reports the IAM "this entity does not exist" error, which
// GetLoginProfile returns for a user with no console password — an answer,
// not a failure.
//
// Both spellings: IAM's modeled *NoSuchEntityException answers ErrorCode()
// "NoSuchEntity", while a response the SDK could not bind to it carries the
// exception name itself.
func isNoSuchEntity(err error) bool {
	return ErrCodeIs(err, "NoSuchEntity", "NoSuchEntityException")
}

// olderThan reports whether an RFC 3339 field value parses and is further in
// the past than age. An unparseable or absent date is never old:
// unknown is not misconfigured.
func olderThan(formatted string, age time.Duration) bool {
	t, err := time.Parse(time.RFC3339, formatted)
	return err == nil && time.Since(t) > age
}

func activeAccessKeys(keys []iamtypes.AccessKeyMetadata) []iamtypes.AccessKeyMetadata {
	var out []iamtypes.AccessKeyMetadata
	for _, k := range keys {
		if k.Status == iamtypes.StatusTypeActive {
			out = append(out, k)
		}
	}
	return out
}

// idleKey describes one active access key that has gone unused long enough
// to report. suffix is the last four characters of the key ID only — the
// full ID is a credential identifier and never leaves this package.
type idleKey struct {
	suffix   string
	lastUsed string
	idleDays int
}

// unusedAccessKeys calls GetAccessKeyLastUsed per active key and returns the
// keys whose last use (or, absent any use, whose creation) is older than
// unusedCredentialAfterDays. ok is false when any key's last use could not be read:
// the user is then unknown for this check, not clean, since the unread key is
// exactly the one that might be idle. A client that does not serve the API
// reports no keys and stays ok — nothing was attempted, so nothing is unknown.
func unusedAccessKeys(ctx context.Context, api IAMGetAccessKeyLastUsedAPI, keys []iamtypes.AccessKeyMetadata) (out []idleKey, err error) {
	if api == nil {
		return nil, nil
	}
	for _, k := range keys {
		keyID := aws.ToString(k.AccessKeyId)
		if keyID == "" {
			continue
		}
		lastUsedOut, keyErr := api.GetAccessKeyLastUsed(ctx, &iam.GetAccessKeyLastUsedInput{AccessKeyId: aws.String(keyID)})
		if keyErr != nil {
			err = keyErr
			continue
		}
		var lastUsedAt *time.Time
		if lastUsedOut.AccessKeyLastUsed != nil {
			lastUsedAt = lastUsedOut.AccessKeyLastUsed.LastUsedDate
		}
		since, label := lastUsedAt, "never"
		if lastUsedAt != nil {
			label = domain.FormatTime(*lastUsedAt)
		} else {
			// Never used: the key has been idle since it was created.
			since = k.CreateDate
		}
		if since == nil {
			continue
		}
		idle := time.Since(*since)
		if idle <= days(unusedCredentialAfterDays) {
			continue
		}
		out = append(out, idleKey{
			suffix:   lastFourOfKeyID(keyID),
			lastUsed: label,
			idleDays: int(idle.Hours() / 24),
		})
	}
	return out, err
}

// lastFourOfKeyID renders an access key ID as its last four characters only.
// Every surface that names a key goes through here: a key ID is a credential
// identifier and has no business in a list cell, a detail row or a log.
func lastFourOfKeyID(keyID string) string {
	if len(keyID) <= 4 {
		return keyID
	}
	return "…" + keyID[len(keyID)-4:]
}

// iamUserConsoleDormantFindings is the one predicate for a console login
// nobody has used in unusedCredentialAfterDays. A password that was never used at
// all is the separate iamUserCodeConsoleNeverUsed finding.
func iamUserConsoleDormantFindings(hasConsolePassword, passwordLastUsed string) []domain.Finding {
	if hasConsolePassword != "true" || !olderThan(passwordLastUsed, days(unusedCredentialAfterDays)) {
		return nil
	}
	return []domain.Finding{wave2Finding(iamUserCodeConsoleDormant, strconv.Itoa(unusedCredentialAfterDays))}
}
