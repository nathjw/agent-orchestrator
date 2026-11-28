package browser

import "testing"

func TestAuthorityUsesLaunchScopedSessionSecrets(t *testing.T) {
	authority := NewAuthority()
	firstToken, firstVerifier, err := authority.Issue("s1")
	if err != nil {
		t.Fatal(err)
	}
	secondToken, secondVerifier, err := authority.Issue("s1")
	if err != nil {
		t.Fatal(err)
	}
	otherToken, _, err := authority.Issue("s2")
	if err != nil {
		t.Fatal(err)
	}
	if authority.Valid("s1", firstToken, secondVerifier) || !authority.Valid("s1", secondToken, secondVerifier) {
		t.Fatal("rotation did not reject the old bearer and accept the new bearer")
	}
	if firstToken == "" || firstToken == secondToken || firstToken == otherToken || firstVerifier == secondVerifier {
		t.Fatal("issued capabilities are not random and launch-scoped")
	}
}

func TestAuthorityValidatesDurableVerifierAcrossDaemonReplacement(t *testing.T) {
	first := NewAuthority()
	token, verifier, err := first.Issue("s1")
	if err != nil {
		t.Fatal(err)
	}
	replacement := NewAuthority()
	if !replacement.Valid("s1", token, verifier) {
		t.Fatal("replacement daemon rejected the surviving worker capability")
	}
	if replacement.Valid("s2", token, verifier) || replacement.Valid("s1", verifier, verifier) {
		t.Fatal("verifier authorized a different session or worked as a bearer token")
	}
}
