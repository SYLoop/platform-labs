package auth

import (
	"testing"

	"github.com/google/uuid"
)

func TestTokenRoundTrip(t *testing.T) {
	tn, id, s := uuid.New(), uuid.New(), NewSecret()
	for _, kind := range []string{KindAPIKey, KindEnrollment, KindAgent} {
		tok, err := Parse(Format(kind, tn, id, s), kind)
		if err != nil || tok.Tenant != tn || tok.ID != id || tok.Secret != s {
			t.Fatalf("%s: round trip failed: %+v %v", kind, tok, err)
		}
	}
}

func TestParseRejects(t *testing.T) {
	tn, id, s := uuid.New(), uuid.New(), NewSecret()
	cases := map[string]string{
		"wrong kind":     Format(KindAgent, tn, id, s),
		"short secret":   KindAPIKey + "." + tn.String() + "." + id.String() + ".abc",
		"bad tenant":     KindAPIKey + ".nope." + id.String() + "." + s,
		"missing parts":  KindAPIKey + "." + tn.String(),
		"empty":          "",
		"extra segments": Format(KindAPIKey, tn, id, s) + ".x",
	}
	for name, in := range cases {
		if _, err := Parse(in, KindAPIKey); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}

func TestVerify(t *testing.T) {
	s := NewSecret()
	if !Verify(s, Hash(s)) || Verify(NewSecret(), Hash(s)) {
		t.Fatal("verify")
	}
}

func TestBearer(t *testing.T) {
	if BearerToken("Bearer abc") != "abc" || BearerToken("bearer abc") != "abc" || BearerToken("Basic abc") != "" || BearerToken("") != "" {
		t.Fatal("bearer parsing")
	}
}
