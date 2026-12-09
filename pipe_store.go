package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

var pipeNow = time.Now

const pipeStateLimit = 256 << 20

func pipeStateDir() (string, error) {
	r, err := root()
	if err != nil {
		return "", err
	}
	r, err = filepath.Abs(r)
	if err != nil {
		return "", err
	}
	// Reject symlinks in the state path, including the override's ancestors.
	for p := r; ; p = filepath.Dir(p) {
		info, e := os.Lstat(p)
		if e == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("symlink")
		}
		if e != nil && !os.IsNotExist(e) {
			return "", e
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	if err := os.MkdirAll(r, 0700); err != nil {
		return "", err
	}
	if err := pipeCheckDir(r); err != nil {
		return "", err
	}
	d := filepath.Join(r, "pipe")
	if err := os.Mkdir(d, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	if err := pipeCheckDir(d); err != nil {
		return "", err
	}
	return d, nil
}

func pipeCheckDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("unsafe directory")
	}
	return nil
}

func pipeCheckFile(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return errors.New("unsafe file")
	}
	return nil
}

func pipeOpenSafe(path string, flags int) (*os.File, error) {
	if err := pipeCheckFile(path); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(path, flags|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		f.Close()
		return nil, errors.New("unsafe file")
	}
	return f, nil
}

func pipeWithLock(fn func(string) (any, string)) (any, string) {
	d, err := pipeStateDir()
	if err != nil {
		return nil, "state_error"
	}
	f, err := pipeOpenSafe(filepath.Join(d, "lock"), syscall.O_CREAT|syscall.O_RDWR)
	if err != nil {
		return nil, "state_error"
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return nil, "state_error"
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if err := pipeCleanTemps(d); err != nil {
		return nil, "state_error"
	}
	return fn(d)
}

func pipeCleanTemps(d string) error {
	entries, err := os.ReadDir(d)
	if err != nil {
		return err
	}
	removed := false
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".state-") {
			continue
		}
		path := filepath.Join(d, entry.Name())
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			return errors.New("unsafe temp file")
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		removed = true
	}
	if removed {
		return pipeSyncDir(d)
	}
	return nil
}

func pipeLoad(d string) (pipeState, error) {
	s := pipeState{Peers: map[string]*pipeQueues{}, Dedupe: map[string]pipeDedupe{}, Rates: map[string][]int64{}, RemoteRates: map[string]pipeRemoteRate{}}
	f, err := pipeOpenSafe(filepath.Join(d, "state.json"), syscall.O_RDONLY)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return s, err
	}
	if info.Size() > pipeStateLimit {
		return s, errors.New("oversize state")
	}
	b, err := io.ReadAll(io.LimitReader(f, pipeStateLimit+1))
	if err != nil {
		return s, err
	}
	if len(b) > pipeStateLimit {
		return s, errors.New("oversize state")
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.Peers == nil || s.Dedupe == nil || s.Rates == nil {
		return s, errors.New("corrupt state")
	}
	if s.RemoteRates == nil {
		s.RemoteRates = map[string]pipeRemoteRate{}
	}
	return s, nil
}

func pipeSave(d string, s pipeState) error {
	if s.Peers == nil || s.Dedupe == nil || s.Rates == nil {
		return errors.New("corrupt state")
	}
	path := filepath.Join(d, "state.json")
	if err := pipeCheckFile(path); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(b) > pipeStateLimit {
		return errors.New("oversize state")
	}
	f, err := os.CreateTemp(d, ".state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	return pipeSyncDir(d)
}

func pipeSyncDir(d string) error {
	f, err := os.Open(d)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func pipeAppendAudit(d string, event pipeAudit) error {
	path := filepath.Join(d, "audit.jsonl")
	if err := pipeCheckFile(path); err != nil {
		return err
	}
	for i := 1; i <= 4; i++ {
		if err := pipeCheckFile(path + "." + string(rune('0'+i))); err != nil {
			return err
		}
	}
	b, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil && info.Size()+int64(len(b)+1) > pipeAuditLimit {
		for i := 4; i >= 1; i-- {
			to := path + "." + string(rune('0'+i))
			from := path
			if i > 1 {
				from = path + "." + string(rune('0'+i-1))
			}
			if _, err := os.Lstat(from); os.IsNotExist(err) {
				continue
			} else if err != nil {
				return err
			}
			if err := os.Rename(from, to); err != nil {
				return err
			}
		}
		if err := pipeSyncDir(d); err != nil {
			return err
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := pipeOpenSafe(path, syscall.O_CREAT|syscall.O_WRONLY|syscall.O_APPEND)
	if err != nil {
		return err
	}
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// Count every forced-command call, including invalid requests, before reading input.
func pipeAdmitRemote(peer string) string {
	_, code := pipeWithLock(func(d string) (any, string) {
		s, err := pipeLoad(d)
		if err != nil {
			return nil, "state_error"
		}
		now := pipeNow()
		r := s.RemoteRates[peer]
		cut := now.Add(-time.Minute).UnixNano()
		calls := r.Calls[:0]
		for _, at := range r.Calls {
			if at > cut {
				calls = append(calls, at)
			}
		}
		if len(calls) >= pipeRemoteLimit {
			pipeAppendReject(d, &s, peer, "rate_limited", 0, now)
			return nil, "rate_limited"
		}
		r.Calls = append(calls, now.UnixNano())
		s.RemoteRates[peer] = r
		if err := pipeSave(d, s); err != nil {
			return nil, "state_error"
		}
		return nil, ""
	})
	return code
}

// Rejects have at most one audit entry per peer and minute.
func pipeAppendReject(d string, s *pipeState, peer, code string, size int, now time.Time) {
	r := s.RemoteRates[peer]
	minute := now.Unix() / 60
	if r.RejectMinute == minute {
		return
	}
	r.RejectMinute = minute
	s.RemoteRates[peer] = r
	if pipeSave(d, *s) != nil {
		return
	}
	_ = pipeAppendAudit(d, pipeAudit{Time: now.UTC().Format(time.RFC3339Nano), Peer: peer, Op: "rejected", Size: size, Result: code})
}

// Failure to audit cannot expose storage errors to the peer.
func pipeAuditFailure(peer, code string, size int) {
	_, _ = pipeWithLock(func(d string) (any, string) {
		s, err := pipeLoad(d)
		if err == nil {
			pipeAppendReject(d, &s, peer, code, size, pipeNow())
		}
		return nil, ""
	})
}

func pipeExecute(peer string, req pipeRequest, remote bool) (any, string) {
	return pipeExecuteAs(peer, peer, req, remote)
}

func pipeExecuteLocal(peer, from string, req pipeRequest) (any, string) {
	return pipeExecuteAs(peer, from, req, false)
}

func pipeExecuteAs(peer, from string, req pipeRequest, remote bool) (any, string) {
	if !pipePeer(peer) || !pipePeer(from) {
		return nil, "bad_peer"
	}
	if !remote && req.Op == "send" && peer == from {
		return nil, "bad_request"
	}
	if req.Op == "send" && (!pipeUUID(req.ID) || req.Body == "" || len(req.Body) > pipeBodyLimit || !utf8.ValidString(req.Body) || strings.ContainsRune(req.Body, 0)) {
		return nil, "bad_request"
	}
	if req.Op == "ack" {
		for _, id := range req.IDs {
			if !pipeUUID(id) {
				return nil, "bad_request"
			}
		}
	}
	req.ID = pipeNormalizeID(req.ID)
	for i := range req.IDs {
		req.IDs[i] = pipeNormalizeID(req.IDs[i])
	}
	response, code := pipeWithLock(func(d string) (any, string) {
		s, err := pipeLoad(d)
		if err != nil {
			return nil, "state_error"
		}
		now := pipeNow()
		q := s.Peers[peer]
		if q == nil {
			q = &pipeQueues{Inbound: []pipeMessage{}, Outbound: []pipeMessage{}}
			s.Peers[peer] = q
		}
		var response any
		var code string
		dirty := false
		var ackedIDs []string
		switch req.Op {
		case "ping":
			response = map[string]any{"v": 1, "ok": true, "peer": peer}
		case "send":
			response, code, dirty = pipeSend(&s, q, peer, from, req, remote, now)
		case "recv":
			var messages []pipeMessage
			if remote {
				messages = q.Outbound
			} else {
				messages = q.Inbound
			}
			max := req.Max
			if max < 1 || max > 50 {
				code = "bad_request"
				break
			}
			selected := make([]pipeMessage, 0, max)
			for _, m := range messages {
				if len(selected) == max {
					break
				}
				candidate := append(selected, m)
				var wire any = candidate
				if !remote {
					v := make([]map[string]any, 0, len(candidate))
					for _, item := range candidate {
						v = append(v, map[string]any{"id": item.ID, "from": item.From, "at": item.At, "body": item.Body, "untrusted": true})
					}
					wire = v
				}
				b, _ := json.Marshal(map[string]any{"v": 1, "ok": true, "messages": wire})
				if len(b)+1 > pipeResponseLimit {
					break
				}
				selected = candidate
			}
			if !remote {
				v := make([]map[string]any, 0, len(selected))
				for _, m := range selected {
					v = append(v, map[string]any{"id": m.ID, "from": m.From, "at": m.At, "body": m.Body, "untrusted": true})
				}
				response = map[string]any{"v": 1, "ok": true, "messages": v}
			} else {
				response = map[string]any{"v": 1, "ok": true, "messages": selected}
			}
		case "ack":
			response, code, dirty, ackedIDs = pipeAck(q, req.IDs, remote)
		default:
			code = "bad_op"
		}
		if dirty {
			if err := pipeSave(d, s); err != nil {
				return nil, "state_error"
			}
		}
		result := "ok"
		if code != "" {
			result = code
		}
		if remote && code != "" {
			pipeAppendReject(d, &s, peer, code, len(req.Body), now)
			return response, code
		}
		if err := pipeAppendAudit(d, pipeAudit{Time: now.UTC().Format(time.RFC3339Nano), Peer: peer, Op: req.Op, ID: req.ID, IDs: ackedIDs, Size: len(req.Body), Result: result}); err != nil {
			return nil, "state_error"
		}
		return response, code
	})
	if code != "" || !remote || peer != "phone" || req.Op != "send" {
		return response, code
	}
	result := response.(map[string]any)
	receipt, _ := result["receipt"].(*relayPhoneReceipt)
	if receipt == nil {
		var err error
		receipt, err = relayPhoneDispatch("pipe", req.ID, []byte(req.Body))
		if err != nil {
			if receipt != nil {
				if code := relayPhoneQueue(peer, *receipt); code != "" {
					return nil, code
				}
				return nil, receipt.Reason
			}
			return nil, "state_error"
		}
		if receipt == nil {
			return result, ""
		}
		// Persist the winning receipt before attempting its return delivery.
		// Simultaneous retries may see a core replay after the first admission.
		saved, code := pipeWithLock(func(d string) (any, string) {
			state, err := pipeLoad(d)
			if err != nil {
				return nil, "state_error"
			}
			key := peer + ":in:" + peer + ":" + req.ID
			record, ok := state.Dedupe[key]
			if !ok {
				return nil, "state_error"
			}
			if record.Receipt != nil {
				return record.Receipt, ""
			}
			record.Receipt = receipt
			state.Dedupe[key] = record
			if err := pipeSave(d, state); err != nil {
				return nil, "state_error"
			}
			return receipt, ""
		})
		if code != "" {
			return nil, code
		}
		receipt = saved.(*relayPhoneReceipt)
	}
	if code := relayPhoneQueue(peer, *receipt); code != "" {
		return nil, code
	}
	result["receipt"] = receipt
	return result, ""
}

func pipeSend(s *pipeState, q *pipeQueues, peer, from string, req pipeRequest, remote bool, now time.Time) (any, string, bool) {
	cutoff := now.Add(-7 * 24 * time.Hour).UnixNano()
	active := make(map[string]bool)
	for name, queues := range s.Peers {
		for _, direction := range []struct {
			suffix   string
			messages []pipeMessage
		}{{":in", queues.Inbound}, {":out", queues.Outbound}} {
			for _, m := range direction.messages {
				active[name+direction.suffix+":"+m.From+":"+m.ID] = true
			}
		}
	}
	for k, d := range s.Dedupe {
		if d.At < cutoff && !active[k] {
			delete(s.Dedupe, k)
		}
	}
	target := peer + ":out"
	if remote {
		target = peer + ":in"
	}
	key := target + ":" + from + ":" + req.ID
	h := sha256.Sum256([]byte(req.Body))
	hash := hex.EncodeToString(h[:])
	if old, ok := s.Dedupe[key]; ok {
		if old.Hash != hash || old.Target != target {
			return nil, "id_conflict", false
		}
		result := map[string]any{"v": 1, "ok": true, "id": req.ID, "duplicate": true}
		if old.Receipt != nil {
			result["receipt"] = old.Receipt
		}
		return result, "", false
	}
	count := 0
	for _, record := range s.Dedupe {
		if record.Target == target {
			count++
		}
	}
	if count >= pipeDedupeLimit {
		return nil, "queue_full", false
	}
	rateKey := target
	cut := now.Add(-time.Minute).UnixNano()
	rates := s.Rates[rateKey][:0]
	for _, t := range s.Rates[rateKey] {
		if t > cut {
			rates = append(rates, t)
		}
	}
	if len(rates) >= 60 {
		return nil, "rate_limited", false
	}
	queue := &q.Outbound
	if remote {
		queue = &q.Inbound
	}
	size := len(req.Body)
	for _, m := range *queue {
		size += len(m.Body)
	}
	if len(*queue) >= pipeQueueLimit || size > pipeByteLimit {
		return nil, "queue_full", false
	}
	*queue = append(*queue, pipeMessage{ID: req.ID, From: from, At: now.UTC().Format(time.RFC3339Nano), Body: req.Body})
	s.Dedupe[key] = pipeDedupe{Hash: hash, Target: target, At: now.UnixNano()}
	s.Rates[rateKey] = append(rates, now.UnixNano())
	return map[string]any{"v": 1, "ok": true, "id": req.ID, "duplicate": false}, "", true
}

func pipeAck(q *pipeQueues, ids []string, remote bool) (any, string, bool, []string) {
	if len(ids) == 0 || len(ids) > pipeQueueLimit {
		return nil, "bad_request", false, nil
	}
	queue := &q.Inbound
	if remote {
		queue = &q.Outbound
	}
	want := map[string]bool{}
	for _, id := range ids {
		id = pipeNormalizeID(id)
		if !pipeUUID(id) || want[id] {
			return nil, "bad_request", false, nil
		}
		want[id] = true
	}
	keep := (*queue)[:0]
	acked := 0
	ackedIDs := make([]string, 0, pipeAuditIDLimit)
	for _, m := range *queue {
		if want[m.ID] {
			acked++
			if len(ackedIDs) < pipeAuditIDLimit {
				ackedIDs = append(ackedIDs, m.ID)
			}
		} else {
			keep = append(keep, m)
		}
	}
	*queue = keep
	return map[string]any{"v": 1, "ok": true, "acked": acked}, "", acked > 0, ackedIDs
}

func pipeStatus() (any, string) {
	return pipeWithLock(func(d string) (any, string) {
		s, err := pipeLoad(d)
		if err != nil {
			return nil, "state_error"
		}
		peers := map[string]any{}
		for name, q := range s.Peers {
			peers[name] = map[string]int{"inbound": len(q.Inbound), "outbound": len(q.Outbound)}
		}
		if err := pipeAppendAudit(d, pipeAudit{Time: pipeNow().UTC().Format(time.RFC3339Nano), Peer: "local", Op: "status", Result: "ok"}); err != nil {
			return nil, "state_error"
		}
		return map[string]any{"v": 1, "ok": true, "peers": peers, "dedupe": len(s.Dedupe)}, ""
	})
}
