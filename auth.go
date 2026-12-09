package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const authAlias = "agent-bridge-launch-v1"
const authKeyValiditySeconds = 5
const authSkew = 2 * time.Minute
const authLifetime = 10 * time.Minute

type launchEnvelope struct {
	V            int    `json:"v"`
	RequestID    string `json:"request_id"`
	OpID         string `json:"op_id"`
	Action       string `json:"action"`
	Target       string `json:"target"`
	LaunchSHA256 string `json:"launch_sha256"`
	IssuedAt     string `json:"issued_at"`
	ExpiresAt    string `json:"expires_at"`
	KeyID        string `json:"key_id"`
	Sig          string `json:"sig,omitempty"`
}

// authSigner keeps Android-specific signing out of verification and tests.
type authSigner interface {
	PublicKey() (*ecdsa.PublicKey, error)
	Sign([]byte) ([]byte, error)
}

type termuxSigner struct{}

func termuxCommand(input []byte, args ...string) ([]byte, error) {
	c := exec.Command(args[0], args[1:]...)
	c.Stdin = bytes.NewReader(input)
	out, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", args[0], err)
	}
	return out, nil
}

func (termuxSigner) PublicKey() (*ecdsa.PublicKey, error) {
	out, err := termuxCommand(nil, "termux-keystore", "list", "-d")
	if err != nil {
		return nil, err
	}
	var entries []struct {
		Alias              string `json:"alias"`
		Algorithm          string `json:"algorithm"`
		Size               int    `json:"size"`
		X                  string `json:"x"`
		Y                  string `json:"y"`
		UserAuthentication struct {
			Required bool `json:"required"`
			Validity int  `json:"validity_duration_seconds"`
		} `json:"user_authentication"`
	}
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("keystore list: %w", err)
	}
	for _, e := range entries {
		if e.Alias != authAlias {
			continue
		}
		if e.Algorithm != "EC" || e.Size != 256 || !e.UserAuthentication.Required || e.UserAuthentication.Validity != authKeyValiditySeconds {
			return nil, errors.New("keystore key has wrong algorithm or authentication policy")
		}
		x, okx := new(big.Int).SetString(e.X, 16)
		y, oky := new(big.Int).SetString(e.Y, 16)
		if !okx || !oky || !elliptic.P256().IsOnCurve(x, y) {
			return nil, errors.New("invalid keystore public key")
		}
		return &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, nil
	}
	return nil, os.ErrNotExist
}

func (termuxSigner) Sign(data []byte) ([]byte, error) {
	out, err := termuxCommand(nil, "termux-fingerprint", "-t", "Authorize one agent-bridge launch")
	if err != nil {
		return nil, err
	}
	var result struct {
		AuthResult string   `json:"auth_result"`
		Errors     []string `json:"errors"`
	}
	if json.Unmarshal(out, &result) != nil || result.AuthResult != "AUTH_RESULT_SUCCESS" || len(result.Errors) != 0 {
		return nil, errors.New("fingerprint authentication failed")
	}
	return termuxCommand(data, "termux-keystore", "sign", authAlias, "SHA256withECDSA")
}

func authKeyID(pub *ecdsa.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(der)
	return hex.EncodeToString(h[:]), nil
}

func authCanonical(e launchEnvelope) ([]byte, error) {
	e.Sig = ""
	raw, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return json.Marshal(m) // encoding/json sorts map keys.
}

func authUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func authSign(s authSigner, target, requestID string, payload []byte, now time.Time) (launchEnvelope, error) {
	if target == "" || !authUUIDPattern.MatchString(requestID) {
		return launchEnvelope{}, errors.New("target and UUID request-id required")
	}
	pub, err := s.PublicKey()
	if err != nil {
		return launchEnvelope{}, err
	}
	id, err := authKeyID(pub)
	if err != nil {
		return launchEnvelope{}, err
	}
	op, err := authUUID()
	if err != nil {
		return launchEnvelope{}, err
	}
	h := sha256.Sum256(payload)
	now = now.UTC().Truncate(time.Second)
	e := launchEnvelope{V: 1, RequestID: requestID, OpID: op, Action: "start", Target: target, LaunchSHA256: hex.EncodeToString(h[:]), IssuedAt: now.Format(time.RFC3339), ExpiresAt: now.Add(5 * time.Minute).Format(time.RFC3339), KeyID: id}
	canonical, err := authCanonical(e)
	if err != nil {
		return e, err
	}
	sig, err := s.Sign(canonical)
	if err != nil {
		return launchEnvelope{}, err
	}
	if len(sig) == 0 {
		return launchEnvelope{}, errors.New("keystore returned an empty signature")
	}
	digest := sha256.Sum256(canonical)
	if !ecdsa.VerifyASN1(pub, digest[:], sig) {
		return launchEnvelope{}, errors.New("keystore returned an invalid signature")
	}
	e.Sig = base64.StdEncoding.EncodeToString(sig)
	return e, nil
}

var authUUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var authKeyIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func authPublicPEM(pub *ecdsa.PublicKey) ([]byte, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}
func authParsePublicPEM(data []byte) (*ecdsa.PublicKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("invalid public key PEM")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("public key must be ECDSA P-256")
	}
	return pub, nil
}

func authDir() (string, error) {
	r, err := root()
	if err != nil {
		return "", err
	}
	return filepath.Join(r, "auth"), nil
}
func authTrust(pub *ecdsa.PublicKey, dir string) (string, error) {
	id, err := authKeyID(pub)
	if err != nil {
		return "", err
	}
	data, err := authPublicPEM(pub)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(dir, "keys"), 0700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "keys", id+".pem")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		existing, e := os.ReadFile(path)
		if e != nil {
			return "", e
		}
		if !bytes.Equal(existing, data) {
			return "", errors.New("trusted key collision")
		}
		return id, nil
	}
	if err != nil {
		return "", err
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	return id, nil
}

func authEnvelopeField(key string) bool {
	switch key {
	case "v", "request_id", "op_id", "action", "target", "launch_sha256", "issued_at", "expires_at", "key_id", "sig":
		return true
	}
	return false
}

func authDecode(data []byte) (launchEnvelope, error) {
	var e launchEnvelope
	probe := json.NewDecoder(bytes.NewReader(data))
	start, err := probe.Token()
	if err != nil || start != json.Delim('{') {
		return e, errors.New("envelope must be a JSON object")
	}
	seen := map[string]bool{}
	for probe.More() {
		token, err := probe.Token()
		if err != nil {
			return e, err
		}
		key, ok := token.(string)
		if !ok || seen[key] || !authEnvelopeField(key) {
			return e, errors.New("duplicate or invalid envelope key")
		}
		seen[key] = true
		var value json.RawMessage
		if err := probe.Decode(&value); err != nil {
			return e, err
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return e, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return e, errors.New("trailing envelope data")
	}
	return e, nil
}

func authCheck(e launchEnvelope, payload []byte, target, dir string, now time.Time) string {
	if e.Sig == "" {
		return "unsigned"
	}
	if e.V != 1 || !authUUIDPattern.MatchString(e.RequestID) || !authUUIDPattern.MatchString(e.OpID) || !authKeyIDPattern.MatchString(e.KeyID) {
		return "invalid_envelope"
	}
	data, err := os.ReadFile(filepath.Join(dir, "keys", e.KeyID+".pem"))
	if err != nil {
		return "unknown_key"
	}
	pub, err := authParsePublicPEM(data)
	if err != nil {
		return "unknown_key"
	}
	id, _ := authKeyID(pub)
	if id != e.KeyID {
		return "unknown_key"
	}
	canonical, err := authCanonical(e)
	if err != nil {
		return "invalid_envelope"
	}
	sig, err := base64.StdEncoding.DecodeString(e.Sig)
	if err != nil {
		return "invalid_signature"
	}
	digest := sha256.Sum256(canonical)
	if !ecdsa.VerifyASN1(pub, digest[:], sig) {
		return "invalid_signature"
	}
	if e.Target != target {
		return "wrong_target"
	}
	if e.Action != "start" {
		return "wrong_action"
	}
	issued, err1 := time.Parse(time.RFC3339, e.IssuedAt)
	expires, err2 := time.Parse(time.RFC3339, e.ExpiresAt)
	if err1 != nil || err2 != nil || !strings.HasSuffix(e.IssuedAt, "Z") || !strings.HasSuffix(e.ExpiresAt, "Z") || !issued.Before(expires) || expires.Sub(issued) > authLifetime {
		return "invalid_time"
	}
	h := sha256.Sum256(payload)
	if hex.EncodeToString(h[:]) != e.LaunchSHA256 {
		return "payload_mismatch"
	}
	if now.Before(issued.Add(-authSkew)) || now.After(expires.Add(authSkew)) {
		return "expired"
	}
	return "valid"
}

func authVerify(e launchEnvelope, payload []byte, target, dir string, now time.Time) string {
	if reason := authCheck(e, payload, target, dir, now); reason != "valid" {
		return reason
	}
	expires, _ := time.Parse(time.RFC3339, e.ExpiresAt)
	if err := authRecordReplay(dir, e.OpID, expires, now); errors.Is(err, errAuthReplay) {
		return "replayed"
	} else if err != nil {
		return "store_error"
	}
	return "valid"
}

var errAuthReplay = errors.New("replayed")

func withAuthLock(dir string, fn func() error) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "replay.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return fn()
}

func authReplays(dir string) (map[string]time.Time, error) {
	path := filepath.Join(dir, "replay.json")
	seen := map[string]time.Time{}
	raw, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(raw, &seen); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if seen == nil {
		return nil, errors.New("invalid replay registry")
	}
	return seen, nil
}

func authRecordReplay(dir, op string, expires, now time.Time) error {
	return withAuthLock(dir, func() error {
		op = strings.ToLower(op)
		if _, err := os.Stat(phoneOpPath(dir, op)); err == nil {
			return errAuthReplay
		} else if !os.IsNotExist(err) {
			return err
		}
		seen, err := authReplays(dir)
		if err != nil {
			return err
		}
		if _, ok := seen[op]; ok {
			return errAuthReplay
		}
		for key, until := range seen {
			if now.After(until) {
				delete(seen, key)
			}
		}
		seen[op] = expires.Add(24 * time.Hour)
		return authSave(dir, "replay.json", seen)
	})
}

func authSave(dir, name string, value any) error {
	path := filepath.Join(dir, name)
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".replay-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func authCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: agent-bridge auth enroll|trust|sign|verify")
	}
	dir, err := authDir()
	if err != nil {
		return err
	}
	switch args[0] {
	case "enroll":
		if len(args) != 1 {
			return errors.New("usage: agent-bridge auth enroll")
		}
		signer := termuxSigner{}
		pub, err := signer.PublicKey()
		if errors.Is(err, os.ErrNotExist) {
			if _, err = termuxCommand(nil, "termux-keystore", "generate", authAlias, "-a", "EC", "-s", "256", "-u", fmt.Sprint(authKeyValiditySeconds)); err != nil {
				return err
			}
			pub, err = signer.PublicKey()
		}
		if err != nil {
			return err
		}
		pemData, err := authPublicPEM(pub)
		if err != nil {
			return err
		}
		id, err := authKeyID(pub)
		if err != nil {
			return err
		}
		fmt.Print(string(pemData))
		fmt.Println("fingerprint:", id)
		return nil
	case "trust":
		fs := flag.NewFlagSet("auth trust", flag.ContinueOnError)
		file := fs.String("pubkey", "", "public key PEM")
		expected := fs.String("fingerprint", "", "fingerprint confirmed on phone")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *file == "" || *expected == "" || fs.NArg() != 0 {
			return errors.New("usage: agent-bridge auth trust --pubkey FILE --fingerprint SHA256")
		}
		data, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		pub, err := authParsePublicPEM(data)
		if err != nil {
			return err
		}
		id, err := authKeyID(pub)
		if err != nil {
			return err
		}
		if id != *expected {
			return errors.New("fingerprint_mismatch")
		}
		_, err = authTrust(pub, dir)
		if err == nil {
			fmt.Println("trusted:", id)
		}
		return err
	case "sign":
		fs := flag.NewFlagSet("auth sign", flag.ContinueOnError)
		target := fs.String("target", "", "target device")
		req := fs.String("request-id", "", "request UUID")
		file := fs.String("payload", "", "launch payload")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *file == "" || fs.NArg() != 0 {
			return errors.New("usage: agent-bridge auth sign --target T --request-id UUID --payload FILE")
		}
		payload, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		e, err := authSign(termuxSigner{}, *target, *req, payload, time.Now())
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(e)
	case "verify":
		fs := flag.NewFlagSet("auth verify", flag.ContinueOnError)
		envelope := fs.String("envelope", "", "envelope JSON")
		file := fs.String("payload", "", "launch payload")
		target := fs.String("target", "", "this device name")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *target == "" {
			*target = os.Getenv("AGENT_BRIDGE_DEVICE_NAME")
		}
		if *target == "" {
			*target, err = os.Hostname()
			if err != nil {
				return err
			}
		}
		if *envelope == "" || *file == "" || fs.NArg() != 0 {
			return errors.New("usage: agent-bridge auth verify --envelope FILE --payload FILE [--target DEVICE]")
		}
		data, err := os.ReadFile(*envelope)
		if err != nil {
			return err
		}
		e, err := authDecode(data)
		if err != nil {
			return fmt.Errorf("invalid_envelope: %w", err)
		}
		payload, err := os.ReadFile(*file)
		if err != nil {
			return err
		}
		reason := authVerify(e, payload, *target, dir, time.Now())
		fmt.Println("auth:", reason)
		if reason != "valid" {
			return errors.New(reason)
		}
		return nil
	default:
		return fmt.Errorf("unknown auth command %q", args[0])
	}
}
