package auth_test

import (
	"testing"

	"keel/internal/auth"
)

func TestAllowlist_CaseAndSpaceInsensitive(t *testing.T) {
	a, err := auth.ParseAllowlist(" Me@Gmail.com , other@example.com ")
	if err != nil {
		t.Fatal(err)
	}
	if !a.Allows(auth.Identity{Email: "me@gmail.com", EmailVerified: true}) {
		t.Error("me@gmail.com 應被允許")
	}
	if !a.Allows(auth.Identity{Email: "OTHER@example.com", EmailVerified: true}) {
		t.Error("OTHER@example.com 應被允許")
	}
}

func TestAllowlist_RejectsUnverifiedEmail(t *testing.T) {
	a, _ := auth.ParseAllowlist("me@gmail.com")
	if a.Allows(auth.Identity{Email: "me@gmail.com", EmailVerified: false}) {
		t.Error("未驗證的 email 不應被允許")
	}
}

func TestAllowlist_RejectsUnknownEmail(t *testing.T) {
	a, _ := auth.ParseAllowlist("me@gmail.com")
	if a.Allows(auth.Identity{Email: "x@gmail.com", EmailVerified: true}) {
		t.Error("名單外的 email 不應被允許")
	}
}

func TestParseAllowlist_EmptyIsError(t *testing.T) {
	for _, s := range []string{"", " , "} {
		if _, err := auth.ParseAllowlist(s); err == nil {
			t.Errorf("%q 應回錯誤", s)
		}
	}
}
