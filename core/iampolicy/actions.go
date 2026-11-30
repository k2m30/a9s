// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package iampolicy

import (
	"slices"
	"strings"
)

// AllowsAction reports whether the document's Allow statements grant action
// on at least one resource that no unconditional Deny statement takes away.
// The Allow's conditions are ignored, as Prowler does for privilege
// escalation; a conditioned Deny is one the caller may satisfy, so it removes
// nothing. A Deny scoped to some resources leaves the action on the others.
// An outcome that depends on a policy variable's value is not an allow.
func (d Document) AllowsAction(action string) bool {
	return d.actionScope(action, nil) == yes
}

// actionScope says whether action is allowed on some resource by d and, when
// boundary is set, by the boundary too, with every unconditional Deny of
// either taken away: IAM grants an action on a resource only where an
// identity policy and the permissions boundary both allow it and no explicit
// Deny applies. The Denies are taken from the resources both allow together,
// so Denies that cover them only between them still remove the action.
func (d Document) actionScope(action string, boundary *Document) tri {
	denies := d.denies(action)
	bounded := [][]constraint{nil}
	if boundary != nil {
		denies = append(denies, boundary.denies(action)...)
		bounded = boundary.grantScopes(action)
	}
	var spared []constraint
	for _, st := range denies {
		spared = append(spared, st.spared())
	}
	answer := no
	for _, g := range d.grantScopes(action) {
		for _, b := range bounded {
			if answer = anyOf(answer, resourceExists(slices.Concat(g, b, spared)...)); answer == yes {
				return yes
			}
		}
	}
	return answer
}

func (d Document) denies(action string) []Statement {
	var out []Statement
	for _, st := range d.Statement {
		if st.Effect == "Deny" && len(st.Condition) == 0 && st.covers(action) {
			out = append(out, st)
		}
	}
	return out
}

func (d Document) grantScopes(action string) [][]constraint {
	var out [][]constraint
	for _, st := range d.Statement {
		if st.Effect != "Allow" || !st.covers(action) {
			continue
		}
		if scope, ok := st.grantScope(); ok {
			out = append(out, scope)
		}
	}
	return out
}

// Request is d as it applies to the requests resource stands for, a pattern
// when one target serves many requests: every Allow that reaches action on
// one of them, and every Deny that covers all of them an Allow reaches, their
// Action and Resource narrowed to action and resource, so Evaluate of it says
// who may make those requests. decided is false when whether a statement
// reaches them depends on a policy variable's value.
func (d Document) Request(action, resource string) (Document, bool) {
	var out Document
	var reached [][]constraint
	for _, st := range d.Statement {
		if st.Effect != "Allow" || !st.covers(action) {
			continue
		}
		scope, ok := st.grantScope()
		if !ok {
			continue
		}
		scope = append(scope, matching(resource))
		switch resourceExists(scope...) {
		case unknown:
			return Document{}, false
		case yes:
			reached = append(reached, scope)
			out.Statement = append(out.Statement, narrowed(st, action, resource))
		}
	}
	for _, st := range d.Statement {
		if st.Effect != "Deny" || !st.covers(action) || len(reached) == 0 {
			continue
		}
		covers := true
		for _, scope := range reached {
			left := resourceExists(append(slices.Clone(scope), st.spared())...)
			if left == unknown {
				return Document{}, false
			}
			covers = covers && left == no
		}
		if covers {
			out.Statement = append(out.Statement, narrowed(st, action, resource))
		}
	}
	return out, true
}

func narrowed(st Statement, action, resource string) Statement {
	st.Action, st.NotAction = []string{action}, nil
	st.Resource, st.NotResource = []string{resource}, nil
	return st
}

// covers reports whether st's Action or NotAction reaches action, which may
// itself be a pattern ("iam:*"). An Allow NotAction is read as covering
// concrete actions only, since a pattern spans actions the list may exclude;
// a Deny NotAction covers every action no listed entry overlaps.
func (st Statement) covers(action string) bool {
	switch {
	case len(st.NotAction) == 0:
		return matchesAny(st.Action, action)
	case st.Effect == "Deny":
		return !slices.ContainsFunc(st.NotAction, func(p string) bool { return overlaps(p, action) })
	default:
		return !strings.ContainsAny(action, "*?") && !matchesAny(st.NotAction, action)
	}
}

// caseMode is how a pattern compares letters: IAM matches action names
// without regard to case, and a resource ARN with it.
type caseMode bool

const (
	foldCase  caseMode = true
	exactCase caseMode = false
)

func (m caseMode) normalize(s string) string {
	if m == foldCase {
		return strings.ToLower(s)
	}
	return s
}

// overlaps reports whether two IAM action patterns match at least one action
// in common.
func overlaps(a, b string) bool { return overlapsIn(foldCase, a, b) }

// overlapsIn reports whether two IAM patterns match at least one string in
// common. A table over the two patterns rather than recursion, for the same
// reason Match avoids backtracking.
func overlapsIn(m caseMode, a, b string) bool {
	a, b = m.normalize(strings.TrimSpace(a)), m.normalize(strings.TrimSpace(b))
	// dp[i][j]: a[i:] and b[j:] match a common string.
	dp := make([][]bool, len(a)+1)
	for i := range dp {
		dp[i] = make([]bool, len(b)+1)
	}
	dp[len(a)][len(b)] = true
	for i := len(a); i >= 0; i-- {
		for j := len(b); j >= 0; j-- {
			switch {
			case i == len(a) && j == len(b):
			case i < len(a) && a[i] == '*':
				dp[i][j] = dp[i+1][j] || (j < len(b) && dp[i][j+1])
			case j < len(b) && b[j] == '*':
				dp[i][j] = dp[i][j+1] || (i < len(a) && dp[i+1][j])
			case i < len(a) && j < len(b):
				dp[i][j] = (a[i] == b[j] || a[i] == '?' || b[j] == '?') && dp[i+1][j+1]
			}
		}
	}
	return dp[0][0]
}

func matchesAny(patterns []string, action string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { return Match(p, action) })
}

// Match implements IAM wildcard matching for action names: '*' spans any
// run, '?' exactly one character, everything else is literal,
// case-insensitive.
func Match(pattern, value string) bool { return matchIn(foldCase, pattern, value) }

// matchIn is Match with the letter comparison m. A two-pointer scan rather
// than a translated regexp: '*'-heavy patterns come from the account being
// inspected and must not be able to backtrack.
func matchIn(m caseMode, pattern, value string) bool {
	p := m.normalize(strings.TrimSpace(pattern))
	v := m.normalize(value)
	pi, vi := 0, 0
	star, mark := -1, 0
	for vi < len(v) {
		switch {
		case pi < len(p) && (p[pi] == '?' || p[pi] == v[vi]):
			pi++
			vi++
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, vi
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			vi = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// PrivilegeEscalation returns the sorted names of every known
// privilege-escalation combination whose every required action the document
// allows on some resource.
func (d Document) PrivilegeEscalation() []string {
	combos, _ := d.Escalation(nil)
	return combos
}

// Escalation returns the sorted names of every known privilege-escalation
// combination whose every required action the document allows on some
// resource the boundary also allows (no boundary when nil), and whether that
// answer is decided: it is not when a combination none of whose actions is
// refused depends on a policy variable, and such a combination is not in the
// list.
func (d Document) Escalation(boundary *Document) ([]string, bool) {
	var out []string
	decided := true
	for name, required := range privEscCombos {
		answer := yes
		for _, a := range required {
			if answer = minTri(answer, d.actionScope(a, boundary)); answer == no {
				break
			}
		}
		switch answer {
		case yes:
			out = append(out, name)
		case unknown:
			decided = false
		}
	}
	slices.Sort(out)
	return out, decided
}

// EscalationActions returns the actions the named privilege-escalation
// combination requires, nil for a name PrivilegeEscalation never returns.
func EscalationActions(combo string) []string {
	return slices.Clone(privEscCombos[combo])
}

// IsAdmin reports an unconditioned Allow of every action on every resource
// that no unconditional Deny narrows: a Deny that takes any action away
// leaves less than every action.
func (d Document) IsAdmin() bool {
	admin := false
	for _, st := range d.Statement {
		switch {
		case st.Effect == "Deny" && len(st.Condition) == 0 && st.deniesAny():
			return false
		case st.Effect == "Allow" && len(st.Condition) == 0 &&
			(slices.Contains(st.Action, "*") || slices.Contains(st.Action, "*:*")) &&
			slices.Contains(st.Resource, "*"):
			admin = true
		}
	}
	return admin
}

// deniesAny reports whether a Deny statement names at least one action: an
// Action list always does, a NotAction list does unless it excepts "*".
func (st Statement) deniesAny() bool {
	if len(st.NotAction) > 0 {
		return !slices.ContainsFunc(st.NotAction, func(p string) bool { return Match(p, "*") })
	}
	return len(st.Action) > 0
}

// confusedDeputyServices are the service principals that act on behalf of a
// caller in another account and therefore need aws:SourceAccount /
// aws:SourceArn scoping on a trust policy.
var confusedDeputyServices = []string{
	"cloudformation", "cloudtrail", "cloudwatch", "codebuild", "codepipeline", "config", "ec2", "events",
	"lambda", "logs", "s3", "sns", "sqs", "ssm", "states", "backup", "glue", "apigateway", "eks", "ecs",
	"elasticmapreduce", "firehose", "kinesis", "opensearchservice", "es", "transfer", "ses", "iot", "rds",
}

// HasServicePrincipalWithoutSourceScope returns the sorted confused-deputy
// service prefixes trusted by Allow statements that carry no source scoping
// condition.
func (d Document) HasServicePrincipalWithoutSourceScope() []string {
	found := map[string]struct{}{}
	for _, st := range d.Statement {
		if st.Effect != "Allow" || isRestrictive(st.Condition, sourceScopeKeys) {
			continue
		}
		for _, svc := range st.Principal.Service {
			prefix, _, _ := strings.Cut(strings.ToLower(svc), ".")
			if slices.Contains(confusedDeputyServices, prefix) && d.grants(st, Principal{Kind: "Service", Value: svc}) {
				found[prefix] = struct{}{}
			}
		}
	}
	return sortedKeys(found)
}
