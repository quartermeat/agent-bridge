package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	pipeRequestLimit  = 64 << 10
	pipeBodyLimit     = 16 << 10
	pipeResponseLimit = 256 << 10
	pipeQueueLimit    = 500
	pipeByteLimit     = 4 << 20
	pipeDedupeLimit   = 20000
	pipeRemoteLimit   = 120
	pipeAuditIDLimit  = 16
	pipeAuditLimit    = 1 << 20
)

var (
	pipePeerRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	pipeUUIDRE      = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	pipeFailure     = errors.New("pipe_failed")
	pipeReadTimeout = 10 * time.Second
)

type pipeRequest struct {
	V    int      `json:"v"`
	Op   string   `json:"op"`
	ID   string   `json:"id,omitempty"`
	Body string   `json:"body,omitempty"`
	Max  int      `json:"max,omitempty"`
	IDs  []string `json:"ids,omitempty"`
}

type pipeMessage struct {
	ID   string `json:"id"`
	From string `json:"from"`
	At   string `json:"at"`
	Body string `json:"body"`
}

type pipeDedupe struct {
	Receipt *relayPhoneReceipt `json:"receipt,omitempty"`
	Hash    string             `json:"hash"`
	Target  string             `json:"target"`
	At      int64              `json:"at"`
}

type pipeQueues struct {
	Inbound  []pipeMessage `json:"inbound"`
	Outbound []pipeMessage `json:"outbound"`
}

type pipeState struct {
	Peers       map[string]*pipeQueues    `json:"peers"`
	Dedupe      map[string]pipeDedupe     `json:"dedupe"`
	Rates       map[string][]int64        `json:"rates"`
	RemoteRates map[string]pipeRemoteRate `json:"remote_rates,omitempty"`
}

type pipeRemoteRate struct {
	Calls        []int64 `json:"calls"`
	RejectMinute int64   `json:"reject_minute"`
}

type pipeAudit struct {
	Time   string   `json:"time"`
	Peer   string   `json:"peer"`
	Op     string   `json:"op"`
	ID     string   `json:"id,omitempty"`
	IDs    []string `json:"ids,omitempty"`
	Size   int      `json:"size"`
	Result string   `json:"result"`
}

func pipeCommand(args []string) error {
	if len(args) == 0 {
		return pipeFailure
	}
	switch args[0] {
	case "serve":
		return pipeServe(args[1:], os.Stdin, os.Stdout)
	case "send", "inbox", "ack", "status":
		return pipeLocal(args[0], args[1:], os.Stdin, os.Stdout)
	case "authorized-key":
		return pipeAuthorizedKey(args[1:], os.Stdout, os.Stderr)
	default:
		return pipeFailure
	}
}

func pipePeer(name string) bool { return pipePeerRE.MatchString(name) }
func pipeUUID(id string) bool   { return pipeUUIDRE.MatchString(id) }

func pipeNormalizeID(id string) string { return strings.ToLower(id) }

// pipeDecode requires one complete JSON object. encoding/json alone silently replaces bad UTF-8.
func pipeDecode(data []byte) (pipeRequest, string) {
	var req pipeRequest
	if len(data) > pipeRequestLimit {
		return req, "too_large"
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return req, "bad_request"
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, "bad_request"
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return req, "bad_request"
	}
	if req.V != 1 {
		return req, "bad_version"
	}
	// Inspect top-level members separately because encoding/json accepts duplicate keys.
	raw := map[string]json.RawMessage{}
	members := json.NewDecoder(bytes.NewReader(data))
	open, err := members.Token()
	if err != nil || open != json.Delim('{') {
		return req, "bad_request"
	}
	for members.More() {
		key, err := members.Token()
		if err != nil {
			return req, "bad_request"
		}
		name, ok := key.(string)
		if !ok {
			return req, "bad_request"
		}
		if _, exists := raw[name]; exists {
			return req, "bad_request"
		}
		var value json.RawMessage
		if err := members.Decode(&value); err != nil {
			return req, "bad_request"
		}
		raw[name] = value
	}
	if len(raw) == 0 {
		return req, "bad_request"
	}
	allowed := map[string]bool{"v": true, "op": true}
	switch req.Op {
	case "ping":
	case "send":
		allowed["id"] = true
		allowed["body"] = true
	case "recv":
		allowed["max"] = true
	case "ack":
		allowed["ids"] = true
	default:
		return req, "bad_op"
	}
	for k := range raw {
		if !allowed[k] {
			return req, "bad_request"
		}
	}
	if _, ok := raw["op"]; !ok {
		return req, "bad_request"
	}
	switch req.Op {
	case "send":
		if !pipeUUID(req.ID) || req.Body == "" || len(req.Body) > pipeBodyLimit || !utf8.ValidString(req.Body) || strings.ContainsRune(req.Body, 0) {
			return req, "bad_request"
		}
		if _, ok := raw["id"]; !ok {
			return req, "bad_request"
		}
		if _, ok := raw["body"]; !ok {
			return req, "bad_request"
		}
		req.ID = pipeNormalizeID(req.ID)
	case "recv":
		if _, ok := raw["max"]; !ok || req.Max < 1 || req.Max > 50 {
			return req, "bad_request"
		}
	case "ack":
		if _, ok := raw["ids"]; !ok || len(req.IDs) == 0 || len(req.IDs) > pipeQueueLimit {
			return req, "bad_request"
		}
		seen := make(map[string]bool)
		for _, id := range req.IDs {
			id = pipeNormalizeID(id)
			if !pipeUUID(id) || seen[id] {
				return req, "bad_request"
			}
			seen[id] = true
		}
		for i := range req.IDs {
			req.IDs[i] = pipeNormalizeID(req.IDs[i])
		}
	}
	return req, ""
}

func pipeWriteJSON(w io.Writer, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

func pipeErr(code string) map[string]any { return map[string]any{"v": 1, "ok": false, "error": code} }

func pipeServe(args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("pipe serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	peer := fs.String("peer", "", "")
	if fs.Parse(args) != nil || len(fs.Args()) != 0 || !pipePeer(*peer) {
		_ = pipeWriteJSON(out, pipeErr("bad_peer"))
		return pipeFailure
	}
	if code := pipeAdmitRemote(*peer); code != "" {
		_ = pipeWriteJSON(out, pipeErr(code))
		return pipeFailure
	}
	type readResult struct {
		data []byte
		err  error
	}
	result := make(chan readResult, 1)
	go func() { b, err := io.ReadAll(io.LimitReader(in, pipeRequestLimit+1)); result <- readResult{b, err} }()
	var data []byte
	select {
	case read := <-result:
		if read.err != nil {
			pipeAuditFailure(*peer, "bad_request", len(read.data))
			_ = pipeWriteJSON(out, pipeErr("bad_request"))
			return pipeFailure
		}
		data = read.data
	case <-time.After(pipeReadTimeout):
		pipeAuditFailure(*peer, "timeout", 0)
		_ = pipeWriteJSON(out, pipeErr("timeout"))
		return pipeFailure
	}
	req, code := pipeDecode(data)
	if code != "" {
		pipeAuditFailure(*peer, code, len(data))
		_ = pipeWriteJSON(out, pipeErr(code))
		return pipeFailure
	}
	response, code := pipeExecute(*peer, req, true)
	if code != "" {
		_ = pipeWriteJSON(out, pipeErr(code))
		return pipeFailure
	}
	if err := pipeWriteJSON(out, response); err != nil {
		return pipeFailure
	}
	return nil
}

func pipeLocal(op string, args []string, in io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("pipe "+op, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	peer := fs.String("peer", "", "")
	from := fs.String("from", "local", "")
	if fs.Parse(args) != nil || (op != "status" && !pipePeer(*peer)) || (op == "status" && (*peer != "" || len(fs.Args()) != 0)) || !pipePeer(*from) {
		_ = pipeWriteJSON(out, pipeErr("bad_request"))
		return pipeFailure
	}
	if op != "send" && *from != "local" {
		_ = pipeWriteJSON(out, pipeErr("bad_request"))
		return pipeFailure
	}
	if op == "status" {
		response, code := pipeStatus()
		if code != "" {
			_ = pipeWriteJSON(out, pipeErr(code))
			return pipeFailure
		}
		return pipeWriteJSON(out, response)
	}
	req := pipeRequest{V: 1, Op: op}
	switch op {
	case "send":
		if len(fs.Args()) != 0 {
			_ = pipeWriteJSON(out, pipeErr("bad_request"))
			return pipeFailure
		}
		body, err := io.ReadAll(io.LimitReader(in, pipeBodyLimit+1))
		if err != nil || len(body) == 0 || len(body) > pipeBodyLimit || !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
			_ = pipeWriteJSON(out, pipeErr("bad_request"))
			return pipeFailure
		}
		id, err := pipeNewUUID()
		if err != nil {
			_ = pipeWriteJSON(out, pipeErr("state_error"))
			return pipeFailure
		}
		req.ID = id
		req.Body = string(body)
	case "inbox":
		if len(fs.Args()) != 0 {
			_ = pipeWriteJSON(out, pipeErr("bad_request"))
			return pipeFailure
		}
		req.Op = "recv"
		req.Max = 50
	case "ack":
		if len(fs.Args()) == 0 || len(fs.Args()) > pipeQueueLimit {
			_ = pipeWriteJSON(out, pipeErr("bad_request"))
			return pipeFailure
		}
		req.IDs = fs.Args()
		for _, id := range req.IDs {
			if !pipeUUID(id) {
				_ = pipeWriteJSON(out, pipeErr("bad_request"))
				return pipeFailure
			}
		}
		for i := range req.IDs {
			req.IDs[i] = pipeNormalizeID(req.IDs[i])
		}
	}
	response, code := pipeExecuteLocal(*peer, *from, req)
	if code != "" {
		_ = pipeWriteJSON(out, pipeErr(code))
		return pipeFailure
	}
	return pipeWriteJSON(out, response)
}

func pipeNewUUID() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

func pipeAuthorizedKey(args []string, out, errout io.Writer) error {
	fs := flag.NewFlagSet("pipe authorized-key", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	peer := fs.String("peer", "", "")
	pub := fs.String("pub", "", "")
	if fs.Parse(args) != nil || len(fs.Args()) != 0 || !pipePeer(*peer) || *pub == "" {
		return pipeFailure
	}
	fd, err := syscall.Open(*pub, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return pipeFailure
	}
	f := os.NewFile(uintptr(fd), *pub)
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8192 {
		return pipeFailure
	}
	b, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(b) > 8192 || bytes.IndexByte(b, '\r') >= 0 {
		return pipeFailure
	}
	b = bytes.TrimSuffix(b, []byte{'\n'})
	if bytes.IndexByte(b, '\n') >= 0 {
		return pipeFailure
	}
	parts := strings.Fields(string(b))
	if len(parts) < 2 || len(parts) > 3 || parts[0] != "ssh-ed25519" {
		return pipeFailure
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(parts[1])
	if err != nil || !pipeValidEd25519(decoded) {
		return pipeFailure
	}
	exe, err := os.Executable()
	if err != nil {
		return pipeFailure
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil || !filepath.IsAbs(exe) {
		return pipeFailure
	}
	for _, c := range exe {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '/' || c == '.' || c == '_' || c == '-') {
			return pipeFailure
		}
	}
	sum := sha256.Sum256(decoded)
	fingerprint := base64.RawStdEncoding.EncodeToString(sum[:])
	if _, err := fmt.Fprintf(out, "restrict,command=\"%s pipe serve --peer %s\" ssh-ed25519 %s %s\n", exe, *peer, parts[1], *peer); err != nil {
		return pipeFailure
	}
	_, err = fmt.Fprintf(errout, "SHA256:%s\n", fingerprint)
	if err != nil {
		return pipeFailure
	}
	return nil
}

func pipeValidEd25519(b []byte) bool {
	if len(b) != 51 {
		return false
	}
	n := int(binary.BigEndian.Uint32(b[:4]))
	if n != 11 || string(b[4:15]) != "ssh-ed25519" {
		return false
	}
	return binary.BigEndian.Uint32(b[15:19]) == 32
}
