package model

import "testing"

func TestConfigUpdateSignatureVerification(t *testing.T) {
	secret := "my-super-secret-owner-passphrase"
	paused := true
	freeOnly := false
	willingness := 4
	maxGP := 50000
	cookie := "ipb_member_id=123; ipb_pass_hash=abc"

	upd := &NodeConfigUpdate{
		RequestID:         "req-001",
		NodeID:            "node-alice",
		Timestamp:         1798800000,
		Paused:            &paused,
		FreeQuotaOnly:     &freeOnly,
		GPCostWillingness: &willingness,
		MaxGPCost:         &maxGP,
		Cookie:            &cookie,
	}
	upd.Signature = SignConfigUpdate(secret, upd)

	if !VerifyConfigUpdateSignature(secret, upd) {
		t.Fatalf("expected valid signature to verify")
	}

	// Wrong secret (e.g. admin trying to guess or forge) must fail
	if VerifyConfigUpdateSignature("wrong-secret-key", upd) {
		t.Fatalf("expected wrong secret to fail verification")
	}

	// Tampered parameter must fail
	tampered := *upd
	badWillingness := 5
	tampered.GPCostWillingness = &badWillingness
	if VerifyConfigUpdateSignature(secret, &tampered) {
		t.Fatalf("expected tampered willingness to fail verification")
	}

	// Tampered cookie must fail
	tamperedCookie := *upd
	badCookie := "ipb_member_id=999; ipb_pass_hash=xyz"
	tamperedCookie.Cookie = &badCookie
	if VerifyConfigUpdateSignature(secret, &tamperedCookie) {
		t.Fatalf("expected tampered cookie to fail verification")
	}
}
