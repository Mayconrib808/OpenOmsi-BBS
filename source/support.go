package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// Set only at build time. Never take an upload destination from the game,
// a company profile, user-supplied files or an update manifest.
var supportOrigin string
var flushingFaults sync.Mutex
var supportVersion = regexp.MustCompile("^2[.][0-9]{1,3}([.][0-9]{1,4}){1,3}(-hotfix[.][0-9]{1,3})?$")

type supportPayload struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Locale  string `json:"locale"`
	Version string `json:"version"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Stage   string `json:"stage"`
	Code    string `json:"code"`
}

type supportReply struct {
	ID       string
	Status   string
	Response string
	Release  string
	Revision int64
	Updated  int64
}

type supportEntry struct {
	Payload supportPayload
	Origin  string
	Secret  string
	Reply   supportReply
	Created int64
}

type supportDesk struct {
	dir, origin string
	client      *http.Client
}

func playerSupport(dir string) supportDesk {
	cache := filepath.Join(managedDataDir(dir), "Support", filepath.Base(installationConfigPath(dir))+".d")
	return supportDesk{cache, strings.TrimRight(supportOrigin, "/"), &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (d supportDesk) configured() bool {
	u, err := url.Parse(d.origin)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		u.Path == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func supportID(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func isSupportID(s string, n int) bool {
	if len(s) != 2*n {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

func (p supportPayload) valid() bool {
	if !isSupportID(p.ID, 16) || p.Locale != normalizeLanguage(p.Locale) || !supportVersion.MatchString(p.Version) {
		return false
	}
	if p.Kind == "idea" {
		n, m := utf8.RuneCountInString(strings.TrimSpace(p.Title)), utf8.RuneCountInString(strings.TrimSpace(p.Body))
		return n >= 3 && n <= 80 && m >= 8 && m <= 2000 && !strings.ContainsAny(p.Title, "\n\r\x00") &&
			!strings.ContainsRune(p.Body, 0) && p.Stage == "" && p.Code == ""
	}
	if p.Kind != "fault" || p.Title != "" || p.Body != "" {
		return false
	}
	switch p.Stage {
	case "activation", "backup", "update", "multiplayer", "trip", "launch", "config", "game":
	default:
		return false
	}
	switch p.Code {
	case "permission", "missing", "timeout", "connection", "invalid", "failure", "exit",
		"disk_full", "in_use", "bad_image", "missing_runtime", "access_violation", "no_memory", "refused":
		return true
	}
	return false
}

func (d supportDesk) save(e supportEntry) error {
	if !e.Payload.valid() || !isSupportID(e.Secret, 32) {
		return os.ErrInvalid
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return writeManagedFileAtomic(filepath.Join(d.dir, e.Payload.ID+".json"), b)
}

func (d supportDesk) create(p supportPayload) (supportEntry, error) {
	var e supportEntry
	id, err := supportID(16)
	if err != nil {
		return e, err
	}
	secret, err := supportID(32)
	if err != nil {
		return e, err
	}
	p.ID, p.Version, p.Locale = id, bridgeVersion, normalizeLanguage(p.Locale)
	p.Title, p.Body = strings.TrimSpace(p.Title), strings.TrimSpace(p.Body)
	e = supportEntry{Payload: p, Secret: secret, Created: time.Now().Unix()}
	if d.configured() {
		e.Origin = d.origin
	}
	return e, d.save(e)
}

func (d supportDesk) entries() []supportEntry {
	list, _ := os.ReadDir(d.dir)
	var rows []supportEntry
	for _, item := range list {
		name := item.Name()
		if !strings.HasSuffix(name, ".json") || !isSupportID(strings.TrimSuffix(name, ".json"), 16) {
			continue
		}
		info, err := item.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 32768 {
			continue
		}
		b, err := os.ReadFile(filepath.Join(d.dir, name))
		var e supportEntry
		if err == nil && json.Unmarshal(b, &e) == nil && e.Payload.valid() && isSupportID(e.Secret, 32) && e.Payload.ID+".json" == name {
			rows = append(rows, e)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Created > rows[j].Created })
	return rows
}

func (d supportDesk) enabled() bool {
	if !d.configured() {
		return false
	}
	b, err := os.ReadFile(filepath.Join(d.dir, "diagnostics.opt-in"))
	return err == nil && string(b) == "v1 "+d.origin
}

func (d supportDesk) consent(on bool) error {
	if on && !d.configured() {
		return os.ErrInvalid
	}
	path := filepath.Join(d.dir, "diagnostics.opt-in")
	if on {
		return writeManagedFileAtomic(path, []byte("v1 "+d.origin))
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range d.entries() {
		if e.Payload.Kind == "fault" && e.Reply.Status == "" {
			if err := os.Remove(filepath.Join(d.dir, e.Payload.ID+".json")); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

func (d supportDesk) sync(ctx context.Context, e supportEntry) error {
	if !d.configured() || !e.Payload.valid() || !isSupportID(e.Secret, 32) {
		return os.ErrInvalid
	}
	if e.Origin != "" && e.Origin != d.origin {
		return os.ErrInvalid
	}
	if e.Origin == "" {
		e.Origin = d.origin
		if err := d.save(e); err != nil {
			return err
		}
	}
	method, path := http.MethodGet, "/v1/items/"+e.Payload.ID
	var data []byte
	if e.Reply.Status == "" {
		if e.Payload.Kind == "fault" && !d.enabled() {
			return context.Canceled
		}
		method, path = http.MethodPost, "/v1/items"
		data, _ = json.Marshal(e.Payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.origin+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+e.Secret)
	req.Header.Set("Content-Type", "application/json")
	res, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("support HTTP %d", res.StatusCode)
	}
	var reply supportReply
	b, err := io.ReadAll(io.LimitReader(res.Body, 16385))
	if err != nil || len(b) > 16384 || json.Unmarshal(b, &reply) != nil || reply.ID != e.Payload.ID ||
		reply.Revision < 1 || reply.Revision < e.Reply.Revision || strings.ContainsRune(reply.Response+reply.Release, 0) {
		return os.ErrInvalid
	}
	switch reply.Status {
	case "review", "planned", "doing":
	case "declined":
		if strings.TrimSpace(reply.Response) == "" {
			return os.ErrInvalid
		}
	case "shipped":
		if !supportVersion.MatchString(reply.Release) {
			return os.ErrInvalid
		}
	default:
		return os.ErrInvalid
	}
	if e.Payload.Kind == "fault" && e.Reply.Status == "" && !d.enabled() {
		return context.Canceled
	}
	if _, err := os.Stat(filepath.Join(d.dir, e.Payload.ID+".json")); err != nil {
		return err
	}
	e.Reply = reply
	return d.save(e)
}

// Match a small set of well-known Windows statuses without transmitting
// the error text, an arbitrary process exit value or part of a path.
func supportExitCode(code uint32) string {
	switch code {
	case 0xc0000005:
		return "access_violation"
	case 0xc0000135:
		return "missing_runtime"
	case 0xc000007b:
		return "bad_image"
	case 0xc0000017:
		return "no_memory"
	}
	return "exit"
}

func supportErrorCode(err error) string {
	if runtime.GOOS == "windows" {
		var status syscall.Errno
		if errors.As(err, &status) {
			switch status {
			case 32, 33:
				return "in_use"
			case 39, 112:
				return "disk_full"
			case 193:
				return "bad_image"
			case 10061:
				return "refused"
			}
		}
	}
	var netErr net.Error
	switch {
	case errors.Is(err, os.ErrPermission):
		return "permission"
	case errors.Is(err, os.ErrNotExist):
		return "missing"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &netErr):
		if netErr.Timeout() {
			return "timeout"
		}
		return "connection"
	case errors.Is(err, os.ErrInvalid):
		return "invalid"
	}
	return "failure"
}

// The diagnostic is built from a fixed vocabulary. Raw errors, logs,
// profiles, paths, server addresses and player names never enter this file.
func (d supportDesk) fault(lang, stage string, err error) {
	if err == nil || errors.Is(err, context.Canceled) || !d.enabled() {
		return
	}
	code := supportErrorCode(err)
	if runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(1223)) {
		return
	}
	if stage == "game" {
		code = "exit"
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = supportExitCode(uint32(exit.ExitCode()))
		}
	}
	recent := 0
	for _, e := range d.entries() {
		if e.Payload.Kind != "fault" || time.Since(time.Unix(e.Created, 0)) > 24*time.Hour {
			continue
		}
		if e.Payload.Stage == stage && e.Payload.Code == code {
			return
		}
		recent++
	}
	if recent < 5 {
		_, _ = d.create(supportPayload{Kind: "fault", Locale: lang, Stage: stage, Code: code})
	}
}

func (d supportDesk) flushFaults(ctx context.Context) {
	if !d.enabled() || !flushingFaults.TryLock() {
		return
	}
	defer flushingFaults.Unlock()
	for _, e := range d.entries() {
		if e.Payload.Kind != "fault" || e.Reply.Status != "" || e.Origin != d.origin {
			continue
		}
		if !d.enabled() || ctx.Err() != nil {
			return
		}
		if time.Since(time.Unix(e.Created, 0)) > 7*24*time.Hour {
			_ = os.Remove(filepath.Join(d.dir, e.Payload.ID+".json"))
			continue
		}
		if d.sync(ctx, e) != nil {
			return
		}
	}
}

func (d supportDesk) remove(ctx context.Context, e supportEntry) error {
	if !e.Payload.valid() || !isSupportID(e.Secret, 32) {
		return os.ErrInvalid
	}
	if e.Origin != "" {
		if !d.configured() || e.Origin != d.origin {
			return os.ErrInvalid
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, d.origin+"/v1/items/"+e.Payload.ID, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+e.Secret)
		res, err := d.client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("support HTTP %d", res.StatusCode)
		}
	}
	return os.Remove(filepath.Join(d.dir, e.Payload.ID+".json"))
}

func completedRequests(rows []supportEntry) []supportEntry {
	var completed []supportEntry
	for _, e := range rows {
		if e.Reply.Status == "declined" || e.Reply.Status == "shipped" {
			completed = append(completed, e)
		}
	}
	return completed
}

// Only delete the receipts present when the player confirmed. Keep unsent
// drafts, ongoing requests and any item that the service cannot acknowledge.
func (d supportDesk) clearCompleted(ctx context.Context, rows []supportEntry) error {
	for _, e := range completedRequests(rows) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := d.remove(ctx, e); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
