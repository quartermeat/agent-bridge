package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type softwareAuthSigner struct{ key *ecdsa.PrivateKey }

func (s softwareAuthSigner) PublicKey() (*ecdsa.PublicKey, error) { return &s.key.PublicKey, nil }
func (s softwareAuthSigner) Sign(data []byte) ([]byte, error) {
	digest := sha256.Sum256(data)
	return ecdsa.SignASN1(rand.Reader, s.key, digest[:])
}

func TestAuthVerification(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer := softwareAuthSigner{key}
	dir := t.TempDir()
	id, err := authTrust(&key.PublicKey, dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)
	req := "12345678-1234-4234-8234-123456789abc"
	payload := []byte("launch: v1\n")
	makeEnv := func() launchEnvelope {
		e, err := authSign(signer, "pc", req, payload, now)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	base := makeEnv()
	cases := []struct {
		name    string
		edit    func(*launchEnvelope)
		payload []byte
		target  string
		at      time.Time
		want    string
	}{
		{"valid", nil, payload, "pc", now, "valid"},
		{"unsigned", func(e *launchEnvelope) { e.Sig = "" }, payload, "pc", now, "unsigned"},
		{"tampered field", func(e *launchEnvelope) { e.Action = "stop" }, payload, "pc", now, "invalid_signature"},
		{"wrong target", nil, payload, "other", now, "wrong_target"},
		{"unknown key", func(e *launchEnvelope) { e.KeyID = strings.Repeat("a", 64) }, payload, "pc", now, "unknown_key"},
		{"expired", nil, payload, "pc", now.Add(8 * time.Minute), "expired"},
		{"tampered payload", nil, []byte("different"), "pc", now, "payload_mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := makeEnv()
			if tc.edit != nil {
				tc.edit(&e)
			}
			got := authVerify(e, tc.payload, tc.target, dir, tc.at)
			if got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
	if got := authVerify(base, payload, "pc", dir, now); got != "valid" {
		t.Fatal(got)
	}
	if got := authVerify(base, payload, "pc", dir, now); got != "replayed" {
		t.Fatal(got)
	}
	info, err := os.Stat(filepath.Join(dir, "replay.json"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("replay file: %v %v", info, err)
	}
	if id == "" {
		t.Fatal("empty fingerprint")
	}
}

func TestAuthCanonicalAndConstraints(t *testing.T) {
	a := []byte(`{"target":"pc","v":1,"request_id":"r","op_id":"o","action":"start","launch_sha256":"h","issued_at":"t","expires_at":"e","key_id":"k","sig":"a"}`)
	b := []byte(`{"sig":"b","key_id":"k","expires_at":"e","issued_at":"t","launch_sha256":"h","action":"start","op_id":"o","request_id":"r","v":1,"target":"pc"}`)
	ea, err := authDecode(a)
	if err != nil {
		t.Fatal(err)
	}
	eb, err := authDecode(b)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := authCanonical(ea)
	cb, _ := authCanonical(eb)
	if string(ca) != string(cb) {
		t.Fatalf("noncanonical: %s vs %s", ca, cb)
	}
	if strings.Contains(string(ca), "sig") {
		t.Fatal("signature in canonical bytes")
	}
	var m map[string]any
	if err := json.Unmarshal(ca, &m); err != nil {
		t.Fatal(err)
	}
	if _, err := authDecode([]byte(`{"v":1,"v":2}`)); err == nil {
		t.Fatal("duplicate field accepted")
	}
	if _, err := authDecode([]byte(`{"v":1,"extra":true}`)); err == nil {
		t.Fatal("unknown field accepted")
	}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	s := softwareAuthSigner{key}
	dir := t.TempDir()
	_, _ = authTrust(&key.PublicKey, dir)
	now := time.Now().UTC().Truncate(time.Second)
	payload := []byte("x")
	e, _ := authSign(s, "pc", "12345678-1234-4234-8234-123456789abc", payload, now)
	resign := func(e *launchEnvelope) {
		raw, _ := authCanonical(*e)
		sig, _ := s.Sign(raw)
		e.Sig = base64Signature(sig)
	}
	e.ExpiresAt = now.Add(11 * time.Minute).Format(time.RFC3339)
	resign(&e)
	if got := authVerify(e, payload, "pc", dir, now); got != "invalid_time" {
		t.Fatal(got)
	}
	e.ExpiresAt = now.Add(5 * time.Minute).Format(time.RFC3339)
	e.Action = "stop"
	resign(&e)
	if got := authVerify(e, payload, "pc", dir, now); got != "wrong_action" {
		t.Fatal(got)
	}
}
func base64Signature(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func TestAuthClockSkewAndReplayPersistence(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s := softwareAuthSigner{key}
	dir := t.TempDir()
	if _, err := authTrust(&key.PublicKey, dir); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 2, 0, 0, 0, time.UTC)
	payload := []byte("launch: v1")
	e, err := authSign(s, "pc", "12345678-1234-4234-8234-123456789abc", payload, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := authVerify(e, payload, "pc", dir, now.Add(-authSkew)); got != "valid" {
		t.Fatal(got)
	}
	if got := authVerify(e, payload, "pc", dir, now); got != "replayed" {
		t.Fatal(got)
	}
	e2, err := authSign(s, "pc", "12345678-1234-4234-8234-123456789abc", payload, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := authVerify(e2, payload, "pc", dir, now.Add(7*time.Minute)); got != "valid" {
		t.Fatal(got)
	}
	e3, err := authSign(s, "pc", "12345678-1234-4234-8234-123456789abc", payload, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := authVerify(e3, payload, "pc", dir, now.Add(7*time.Minute+time.Second)); got != "expired" {
		t.Fatal(got)
	}
}

type fakeAuthSigner struct {
	pub  *ecdsa.PublicKey
	sign func([]byte) ([]byte, error)
}

func (s fakeAuthSigner) PublicKey() (*ecdsa.PublicKey, error) { return s.pub, nil }
func (s fakeAuthSigner) Sign(data []byte) ([]byte, error)     { return s.sign(data) }

func TestAuthSignRejectsBadSignatures(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		sign func([]byte) ([]byte, error)
	}{
		{"empty", func([]byte) ([]byte, error) { return nil, nil }},
		{"garbage", func([]byte) ([]byte, error) { return []byte("not DER"), nil }},
		{"wrong key", func(data []byte) ([]byte, error) {
			digest := sha256.Sum256(data)
			return ecdsa.SignASN1(rand.Reader, wrongKey, digest[:])
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, err := authSign(fakeAuthSigner{&key.PublicKey, tc.sign}, "pc", "12345678-1234-4234-8234-123456789abc", []byte("launch: v1"), time.Now())
			if err == nil {
				t.Fatal("authSign accepted invalid signature")
			}
			if e != (launchEnvelope{}) {
				t.Fatalf("authSign returned envelope on error: %+v", e)
			}
		})
	}
}
