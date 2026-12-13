package remotecrypto

import (
	"bytes"
	"testing"
)

func TestForwardSecureSessionIsDirectionalAndAuthenticated(t *testing.T) {
	secretEncoded, err := RandomToken(SecretBytes)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := DecodeSecret(secretEncoded)
	if err != nil {
		t.Fatal(err)
	}
	appPrivate, appPublic, err := GenerateEphemeral()
	if err != nil {
		t.Fatal(err)
	}
	boxPrivate, boxPublic, err := GenerateEphemeral()
	if err != nil {
		t.Fatal(err)
	}
	appNonce, _ := RandomToken(NonceBytes)
	boxNonce, _ := RandomToken(NonceBytes)
	transcript, err := Transcript("channel-1", appNonce, boxNonce, appPublic, boxPublic)
	if err != nil {
		t.Fatal(err)
	}
	appToBoxA, boxToAppA, err := DeriveForwardSecureSession(secret, appPrivate, boxPublic, transcript)
	if err != nil {
		t.Fatal(err)
	}
	appToBoxB, boxToAppB, err := DeriveForwardSecureSession(secret, boxPrivate, appPublic, transcript)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(appToBoxA, appToBoxB) || !bytes.Equal(boxToAppA, boxToAppB) {
		t.Fatal("both peers must derive identical directional keys")
	}
	if bytes.Equal(appToBoxA, boxToAppA) {
		t.Fatal("directional keys must differ")
	}
	boxProof, err := Proof(secret, transcript, ProofBox)
	if err != nil || !VerifyProof(secret, transcript, ProofBox, boxProof) {
		t.Fatalf("box proof failed: %v", err)
	}
	if VerifyProof(secret, transcript, ProofApp, boxProof) {
		t.Fatal("role-bound proof accepted for wrong role")
	}

	sealed, err := Seal(appToBoxA, "channel-1", DirectionAppToBox, 1, []byte(`{"action":"play"}`))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := Open(appToBoxB, "channel-1", DirectionAppToBox, 1, sealed)
	if err != nil || string(plain) != `{"action":"play"}` {
		t.Fatalf("round trip failed plain=%q err=%v", plain, err)
	}
	if _, err := Open(appToBoxB, "channel-1", DirectionAppToBox, 2, sealed); err == nil {
		t.Fatal("ciphertext accepted with a different sequence")
	}
	if _, err := Open(boxToAppB, "channel-1", DirectionBoxToApp, 1, sealed); err == nil {
		t.Fatal("ciphertext accepted in the wrong direction")
	}
}

func TestEphemeralKeysChangeSessionKeys(t *testing.T) {
	secretEncoded, _ := RandomToken(SecretBytes)
	secret, _ := DecodeSecret(secretEncoded)
	appNonce, _ := RandomToken(NonceBytes)
	boxNonce, _ := RandomToken(NonceBytes)

	app1, appPub1, _ := GenerateEphemeral()
	box1, boxPub1, _ := GenerateEphemeral()
	tr1, _ := Transcript("channel-1", appNonce, boxNonce, appPub1, boxPub1)
	k1, _, err := DeriveForwardSecureSession(secret, app1, boxPub1, tr1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DeriveForwardSecureSession(secret, box1, appPub1, tr1); err != nil {
		t.Fatal(err)
	}

	app2, appPub2, _ := GenerateEphemeral()
	_, boxPub2, _ := GenerateEphemeral()
	tr2, _ := Transcript("channel-1", appNonce, boxNonce, appPub2, boxPub2)
	k2, _, err := DeriveForwardSecureSession(secret, app2, boxPub2, tr2)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(k1, k2) {
		t.Fatal("fresh ephemeral ECDH keys must change session keys")
	}
}
