package unit_test

import "testing"

// The Risk column names the first verdict in its order once every read before
// it answered: a refused access-key list leaves a console user without MFA
// "no MFA", and a refused login profile, which the MFA verdict reads first,
// leaves every user's Risk blank. Neither marks a row, and the refusal is
// reported.
func TestCXDev2_RiskNamesTheFirstDecidedVerdict(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	sig := cxOnly(t, "iam-user", "risk")
	rows := byType["iam-user"]
	clean := t7bRun(t, sig, rows, cache, nil)
	var noMFA []string
	for _, r := range rows {
		if clean.res.FieldUpdates[r.ID]["risk"] == "no MFA" {
			noMFA = append(noMFA, r.ID)
		}
	}
	if len(noMFA) == 0 {
		t.Fatal("no demo user reads Risk \"no MFA\"; the test has no witness")
	}

	keysDenied := t7bRun(t, sig, rows, cache, t576DenyOp("ListAccessKeys"))
	if keysDenied.err == nil {
		t.Error("ListAccessKeys refused for every user and the pass reports no error")
	}
	for _, id := range noMFA {
		if got := keysDenied.res.FieldUpdates[id]["risk"]; got != "no MFA" {
			t.Errorf("%s Risk = %q after a refused ListAccessKeys, want %q", id, got, "no MFA")
		}
	}

	loginDenied := t7bRun(t, sig, rows, cache, t576DenyOp("GetLoginProfile"))
	if loginDenied.err == nil {
		t.Error("GetLoginProfile refused for every user and the pass reports no error")
	}
	for _, r := range rows {
		if got := loginDenied.res.FieldUpdates[r.ID]["risk"]; got != "" {
			t.Errorf("%s Risk = %q after a refused GetLoginProfile, want blank", r.ID, got)
		}
	}
	for _, run := range []t576Run{keysDenied, loginDenied} {
		for id, marks := range run.res.Marks {
			t.Errorf("%s marked %v by a read that decides no finding", id, marks)
		}
	}
}
