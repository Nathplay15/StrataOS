package sysdisk

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSigningKeyStableAndPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "key")
	a, err := signingKeyAt(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := signingKeyAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Equal(b) {
		t.Fatal("signing key changed between loads")
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("signing key mode %o, want 600", fi.Mode().Perm())
	}
}

func TestVerifyManifest(t *testing.T) {
	priv, err := signingKeyAt(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	m := Manifest{Format: 1, Hostname: "nas", Archive: "system.tar.zst",
		SigningKey: base64.StdEncoding.EncodeToString(pub), KeyFingerprint: KeyFingerprint(pub)}
	b, _ := json.MarshalIndent(m, "", "  ")
	b = append(b, '\n')
	sig := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b)) + "\n")
	got, err := VerifyManifest(b, sig)
	if err != nil || got.Hostname != "nas" {
		t.Fatalf("valid manifest rejected: %v %+v", err, got)
	}
	// Tampered identity/checksum fields must not verify.
	tampered := []byte(string(b))
	for i, c := range tampered {
		if c == 'n' && tampered[i+1] == 'a' {
			tampered[i] = 'x'
			break
		}
	}
	if _, err := VerifyManifest(tampered, sig); err == nil {
		t.Fatal("tampered manifest verified")
	}
	// A fingerprint that does not match the carried key is refused.
	m.KeyFingerprint = KeyFingerprint(make(ed25519.PublicKey, ed25519.PublicKeySize))
	b2, _ := json.MarshalIndent(m, "", "  ")
	sig2 := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b2)))
	if _, err := VerifyManifest(b2, sig2); err == nil {
		t.Fatal("mismatched fingerprint verified")
	}
	// Unsigned legacy manifest: no key, no signature.
	legacy, _ := json.Marshal(Manifest{Format: 1, Hostname: "nas"})
	if _, err := VerifyManifest(legacy, nil); err == nil {
		t.Fatal("unsigned manifest verified")
	}
}
