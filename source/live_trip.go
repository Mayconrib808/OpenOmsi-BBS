package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed live_trip_plugin.lua
var liveTripPlugin string

type liveBCSTrip struct {
	ID, Map, Line, Tour, Start, End, Route, Hof string
}

var liveShiftRE = regexp.MustCompile(`(?m)\bSchicht ID:[ \t]*([1-9][0-9]*)[ \t]*\r?$`)
var liveClosedRE = regexp.MustCompile(`(?m)\bSchicht abschlie(?:ß|ss)en:[ \t]*([1-9][0-9]*)[ \t]*\r?$`)
var liveTourRE = regexp.MustCompile(`Tour:\s*([0-9]{1,2}:[0-9]{2})(?::[0-9]{2})?\s*-\s*([0-9]{1,2}:[0-9]{2})(?::[0-9]{2})?\s*\(Linie:\s*(.*?)\s*\)`)
var liveUmlaufRE = regexp.MustCompile(`\(Umlauf:\s*(.*?)\s*\)\s*$`)

func liveShiftClosed(text, id string) bool {
	for _, m := range liveClosedRE.FindAllStringSubmatch(text, -1) {
		if m[1] == id {
			return true
		}
	}
	return false
}

type liveLogSelection struct {
	trip              liveBCSTrip
	hof               string
	wantRoute, closed bool
}

func (s *liveLogSelection) accept(line string) {
	if startsBCSSelection(line) {
		*s = liveLogSelection{}
		return
	}
	if strings.Contains(line, "Hof-Datei:") && s.trip.Tour != "" {
		*s = liveLogSelection{}
	}
	if i := strings.Index(line, "Zielpfad Hof-Datei:"); i >= 0 {
		value := strings.TrimSpace(line[i+len("Zielpfad Hof-Datei:"):])
		if s.trip.ID == "" {
			s.hof = value
		} else {
			s.trip.Hof = value
		}
	}
	if strings.Contains(line, "Schicht ID:") {
		v := liveShiftRE.FindStringSubmatch(line)
		if len(v) != 2 {
			*s = liveLogSelection{}
			return
		}
		s.trip = liveBCSTrip{ID: v[1], Hof: s.hof}
		s.hof = ""
		s.wantRoute, s.closed = false, false
	}
	if s.trip.ID == "" {
		return
	}
	if v := liveClosedRE.FindStringSubmatch(line); len(v) == 2 && v[1] == s.trip.ID {
		s.closed = true
	}
	if s.wantRoute {
		s.wantRoute = false
		if u := liveUmlaufRE.FindStringSubmatch(strings.TrimSpace(line)); len(u) == 2 {
			s.trip.Tour = strings.TrimSpace(u[1])
			s.trip.Route = strings.TrimSpace(liveUmlaufRE.ReplaceAllString(strings.TrimSpace(line), ""))
		}
	}
	if i := strings.Index(line, "Karte:"); i >= 0 {
		s.trip = liveBCSTrip{ID: s.trip.ID, Hof: s.trip.Hof, Map: strings.TrimSpace(line[i+len("Karte:"):])}
		s.wantRoute = false
	}
	if strings.Contains(line, "Tour:") {
		s.trip.Start, s.trip.End, s.trip.Line = "", "", ""
		s.trip.Route, s.trip.Tour = "", ""
		s.wantRoute = false
		if v := liveTourRE.FindStringSubmatch(line); len(v) == 4 {
			s.trip.Start, s.trip.End, s.trip.Line = v[1], v[2], strings.TrimSpace(v[3])
			s.wantRoute = true
		}
	}
}

func (s *liveLogSelection) selected() (liveBCSTrip, error) {
	t := s.trip
	if t.ID == "" || t.Map == "" || t.Line == "" || t.Tour == "" || t.Start == "" || t.End == "" || t.Route == "" || s.closed {
		return t, fmt.Errorf("BCS selection is incomplete or closed")
	}
	return t, nil
}

func readLiveBCSTrip(text string) (liveBCSTrip, error) {
	var selection liveLogSelection
	for _, line := range strings.Split(text, "\n") {
		selection.accept(line)
	}
	t, err := selection.selected()
	if err == nil && liveShiftClosed(text, t.ID) {
		return t, fmt.Errorf("BCS selection is incomplete or closed")
	}
	return t, err
}

type liveTripCommand struct {
	Token    string `json:"token"`
	ID       string `json:"id"`
	Phase    string `json:"phase"`
	Map      string `json:"map"`
	Bus      string `json:"bus"`
	Line     string `json:"line"`
	Tour     string `json:"tour"`
	Minute   int    `json:"minute"`
	Origin   string `json:"origin,omitempty"`
	Terminus string `json:"terminus,omitempty"`
}
type liveTripStatus struct {
	Token        string  `json:"token"`
	ID           string  `json:"id"`
	Phase        string  `json:"phase"`
	Error        string  `json:"error"`
	Map          string  `json:"map"`
	Bus          string  `json:"bus"`
	Line         string  `json:"line"`
	Tour         string  `json:"tour"`
	Trip         int     `json:"trip"`
	SelectedTrip int     `json:"selected_trip"`
	TripName     string  `json:"trip_name"`
	Destination  string  `json:"destination"`
	SignOK       bool    `json:"sign_ok"`
	Departure    float64 `json:"departure"`
}
type liveTripMonitor struct {
	cfg                              Config
	in                               pedepeNativeInvocation
	logPath, bcsPath, dataDir, token string
	current                          liveBCSTrip
	historical                       map[string]bool
	closed                           bool
	candidate                        liveBCSTrip
	stableAt                         time.Time
	pending                          *liveBCSTrip
	command                          liveTripCommand
	deadline                         time.Time
	preparedBytes                    []byte
	openBase, nativeBase             driverRecord
	nativeHash                       [32]byte
	blocked                          string
	retryID                          string
	retryAt                          time.Time
	retries                          int
	cursor                           liveLogCursor
	selection                        liveLogSelection
	closeObserved, historyFull       bool
	receiptsRequired                 bool
	receiptDir                       string
}

func findLiveBCSLog(c Config) string {
	if c.BCSLog != "" && !strings.EqualFold(c.BCSLog, "auto") {
		return c.BCSLog
	}
	for _, dir := range []string{"Busbetrieb-Simulator", "Bus Company Simulator", "Busbetriebs-Simulator", "BBS", ""} {
		p := filepath.Join(c.Root, dir, "log.txt")
		text, e := readLiveTripLog(p)
		if e == nil && liveShiftRE.MatchString(text) {
			return p
		}
	}
	return ""
}

func readLiveTripLog(path string) (string, error) {
	f, e := openLiveBCSLog(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return "", e
	}
	const limit int64 = 2 << 20
	head := make([]byte, 2)
	n, _ := f.ReadAt(head, 0)
	utf16 := n == 2 && ((head[0] == 0xff && head[1] == 0xfe) || (head[0] == 0xfe && head[1] == 0xff))
	start := st.Size() - limit
	if start < 0 {
		start = 0
	}
	if utf16 && start > 0 {
		start -= start % 2
	}
	if _, e = f.Seek(start, 0); e != nil {
		return "", e
	}
	b, e := io.ReadAll(io.LimitReader(f, limit+2))
	if e != nil {
		return "", e
	}
	if utf16 && start > 0 {
		b = append(head, b...)
	}
	return decodeText(b), nil
}

// Each pass consumes only complete appended lines. Keep the old handle until
// drained on rotation; a checkpoint also detects truncation/rewrite in place.
// No unbounded log body is held, and partial UTF-16 code units stay on disk.
type liveLogCursor struct {
	file       *os.File
	offset     int64
	bom        []byte
	line       []byte
	skip       bool
	checkpoint []byte
}

const liveLogReadBudget int64 = 8 << 20

func (c *liveLogCursor) close() {
	if c.file != nil {
		_ = c.file.Close()
		c.file = nil
	}
}

func (c *liveLogCursor) reset(tail bool) error {
	info, err := c.file.Stat()
	if err != nil {
		return err
	}
	c.offset, c.bom, c.line, c.checkpoint = 0, nil, nil, nil
	c.skip = false
	head := make([]byte, 2)
	if n, _ := c.file.ReadAt(head, 0); n == 2 && (bytes.Equal(head, []byte{0xff, 0xfe}) || bytes.Equal(head, []byte{0xfe, 0xff})) {
		c.bom = head
		c.offset = 2
	}
	if tail && info.Size() > 2<<20 {
		c.offset = info.Size() - (2 << 20)
		if len(c.bom) != 0 {
			c.offset -= c.offset % 2
		}
		c.skip = true // The first line may have started before the tail.
	}
	return nil
}

func (c *liveLogCursor) open(path string, tail bool) error {
	f, err := openLiveBCSLog(path)
	if err != nil {
		return err
	}
	c.file = f
	if err := c.reset(tail); err != nil {
		c.close()
		return err
	}
	return nil
}

func (c *liveLogCursor) decodeLine() string {
	if len(c.bom) == 0 {
		return decodeText(c.line)
	}
	return decodeText(append(append([]byte(nil), c.bom...), c.line...))
}

func (c *liveLogCursor) read(accept func(string)) (bool, error) {
	// A rotated file may be created empty before its UTF-16 BOM is written.
	if c.offset == 0 {
		if err := c.reset(false); err != nil {
			return false, err
		}
	}
	info, err := c.file.Stat()
	if err != nil {
		return false, err
	}
	end := info.Size()
	if len(c.bom) != 0 {
		end -= end % 2
	}
	goal := min(end, c.offset+liveLogReadBudget)
	if goal < c.offset {
		return false, fmt.Errorf("BCS log truncated during read")
	}
	var buf [32 << 10]byte
	width := 1
	if len(c.bom) != 0 {
		width = 2
	}
	for c.offset < goal {
		n, err := c.file.ReadAt(buf[:min(int64(len(buf)), goal-c.offset)], c.offset)
		if width == 2 {
			n -= n % 2
		}
		for pos := 0; pos < n; pos += width {
			unit := buf[pos : pos+width]
			newline := unit[0] == '\n'
			if width == 2 {
				if c.bom[0] == 0xff {
					newline = unit[0] == '\n' && unit[1] == 0
				} else {
					newline = unit[0] == 0 && unit[1] == '\n'
				}
			}
			if newline {
				if !c.skip {
					accept(c.decodeLine())
				}
				c.line = c.line[:0]
				c.skip = false
			} else if !c.skip {
				if len(c.line)+width > 64<<10 {
					c.line = c.line[:0]
					c.skip = true
				} else {
					c.line = append(c.line, unit...)
				}
			}
		}
		c.offset += int64(n)
		if n > 0 {
			length := min(n, 64)
			c.checkpoint = append(c.checkpoint[:0], buf[n-length:n]...)
		}
		if err != nil || n == 0 {
			return false, err
		}
	}
	return c.offset == info.Size(), nil
}

func (c *liveLogCursor) changed(info os.FileInfo) bool {
	if info.Size() < c.offset {
		return true
	}
	if len(c.checkpoint) == 0 {
		return false
	}
	var previous [64]byte
	n, err := c.file.ReadAt(previous[:len(c.checkpoint)], c.offset-int64(len(c.checkpoint)))
	return err != nil || n != len(c.checkpoint) || !bytes.Equal(previous[:n], c.checkpoint)
}

func (c *liveLogCursor) poll(path string, accept func(string), truncated func()) (bool, error) {
	if c.file == nil {
		if err := c.open(path, false); err != nil {
			return false, err
		}
	}
	info, err := c.file.Stat()
	if err != nil {
		return false, err
	}
	if c.changed(info) {
		truncated()
		if err := c.reset(false); err != nil {
			return false, err
		}
	}
	done, err := c.read(accept)
	if err != nil || !done {
		return false, err
	}
	// A missing path is normal during rotation. Keep the prior handle to
	// catch final writes, and do not apply a trip until the new path exists.
	current, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if os.SameFile(info, current) {
		return true, nil
	}
	// Recheck the old handle after discovering rotation, including writes
	// finishing between the old size snapshot and discovery of the new path.
	if done, err := c.read(accept); err != nil || !done {
		return false, err
	}
	c.close()
	if err := c.open(path, false); err != nil {
		return false, err
	}
	return c.read(accept)
}

func liveDepartureMinute(t float64) int {
	if math.IsNaN(t) || math.IsInf(t, 0) {
		return -1
	}
	return ((int(math.Floor(t/60)) % 1440) + 1440) % 1440
}
func newLiveTripMonitor(cfg Config, in pedepeNativeInvocation, contentDir, logPath string) (*liveTripMonitor, error) {
	p := findLiveBCSLog(cfg)
	monitor := &liveTripMonitor{cfg: cfg, in: in, logPath: logPath, bcsPath: p, historical: map[string]bool{}}
	if e := monitor.cursor.open(p, true); e != nil {
		return nil, fmt.Errorf("BCS log unavailable: %w", e)
	}
	keep := false
	defer func() {
		if !keep {
			monitor.cursor.close()
		}
	}()
	completed := map[string]bool{}
	accept := func(line string) {
		monitor.acceptLogLine(line)
		if v := liveClosedRE.FindStringSubmatch(line); len(v) == 2 && len(completed) < 4096 {
			completed[v[1]] = true
		}
	}
	if _, e := monitor.cursor.read(accept); e != nil {
		return nil, e
	}
	// Keep the incomplete line in the cursor. For launch compatibility the
	// existing final line can provisionally describe the initial trip.
	initial := monitor.selection
	if !monitor.cursor.skip && len(monitor.cursor.line) != 0 {
		initial.accept(monitor.cursor.decodeLine())
	}
	t, e := initial.selected()
	if e == nil && completed[t.ID] {
		e = fmt.Errorf("BCS selection is incomplete or closed")
	}
	if e != nil {
		return nil, e
	}
	if !strings.EqualFold(t.Line, in.Line) || !strings.EqualFold(t.Tour, in.Tour) {
		return nil, fmt.Errorf("BCS selection differs from the native launch")
	}
	if strings.Contains(in.Trip, ":") && liveClock(t.Start) != liveClock(in.Trip) {
		return nil, fmt.Errorf("BCS departure differs from the native launch")
	}
	secret := make([]byte, 8)
	if _, e = rand.Read(secret); e != nil {
		return nil, e
	}
	token := hex.EncodeToString(secret)
	name := "bbs_next_trip_" + token
	dir := filepath.Join(contentDir, "plugins", name+".data")
	if e = os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	plugin := strings.ReplaceAll(liveTripPlugin, "__BRIDGE_TOKEN__", token)
	language, _ := json.Marshal(cfg.Language)
	plugin = strings.ReplaceAll(plugin, `"__BRIDGE_LANGUAGE__"`, string(language))
	if e = os.WriteFile(filepath.Join(contentDir, "plugins", name+".lua"), []byte(plugin), 0600); e != nil {
		return nil, e
	}
	monitor.dataDir, monitor.token, monitor.current = dir, token, t
	keep = true
	monitor.log("monitor ready for BCS shift " + t.ID + "; private plugin " + name)
	return monitor, nil
}
func liveClock(s string) int {
	p := strings.Split(s, ":")
	if len(p) < 2 {
		return -1
	}
	h, e1 := strconv.Atoi(p[0])
	m, e2 := strconv.Atoi(p[1])
	if e1 != nil || e2 != nil || h < 0 || h > 47 || m < 0 || m > 59 {
		return -1
	}
	return (h*60 + m) % 1440
}
func (m *liveTripMonitor) log(s string) {
	f, e := os.OpenFile(m.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if e != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "%s [Next trip] %s\r\n", time.Now().Format(time.RFC3339), s)
}

// Receipts survive adapter restarts. They are scoped to the selected BCS
// log and driver and contain no names, counters or route data. An explicit
// fresh launch still starts its selected shift; the receipt only suppresses
// automatic replay of an already completed or possibly applied transition.
func (m *liveTripMonitor) enableReceipts(driver *driverSync) error {
	m.receiptsRequired = true
	if driver == nil || driver.NativePath == "" || driver.StatePath == "" {
		return fmt.Errorf("no driver scope for live-trip receipts")
	}
	normalized := func(path string) string {
		path = filepath.Clean(path)
		if absolute, err := filepath.Abs(path); err == nil {
			path = absolute
		}
		if runtime.GOOS == "windows" {
			path = strings.ToLower(path)
		}
		return path
	}
	scope := sha256.Sum256([]byte(normalized(m.bcsPath) + "\x00" + normalized(driver.NativePath) + "\x00" + driver.Last.Ident[0]))
	dir := filepath.Join(filepath.Dir(driver.StatePath), "live-trip-receipts", hex.EncodeToString(scope[:]))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	m.receiptDir = dir
	m.pruneReceipts(time.Now())
	return nil
}

const liveReceiptRetention = 180 * 24 * time.Hour

// Limit maintenance work per launch. Only our own old, regular, empty marker
// files are removed; recent receipts are never evicted to make room for RAM.
func (m *liveTripMonitor) pruneReceipts(now time.Time) {
	f, err := os.Open(m.receiptDir)
	if err != nil {
		return
	}
	defer f.Close()
	for batch := 0; batch < 32; batch++ {
		entries, err := f.ReadDir(256)
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasPrefix(name, "shift-") || !strings.HasSuffix(name, ".used") || len(name) != 6+64+5 {
				continue
			}
			if _, err := hex.DecodeString(name[6:70]); err != nil {
				continue
			}
			info, err := entry.Info()
			if err == nil && info.Mode().IsRegular() && info.Size() == 0 && now.Sub(info.ModTime()) > liveReceiptRetention {
				_ = os.Remove(filepath.Join(m.receiptDir, name))
			}
		}
		if err != nil || len(entries) == 0 {
			return
		}
	}
}

func (m *liveTripMonitor) receiptPath(id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(m.receiptDir, "shift-"+hex.EncodeToString(sum[:])+".used")
}

func (m *liveTripMonitor) hasReceipt(id string) (bool, error) {
	if !m.receiptsRequired {
		return false, nil
	}
	if m.receiptDir == "" {
		return false, fmt.Errorf("live-trip receipts unavailable")
	}
	_, err := os.Lstat(m.receiptPath(id))
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// An empty file is itself the receipt. O_EXCL makes a concurrent claim fail,
// and a crash after claiming but before applying is conservatively ambiguous.
// Never issue an automatic apply if its claim could not be saved.
func (m *liveTripMonitor) claimReceipt(id string) (bool, error) {
	if !m.receiptsRequired {
		return true, nil
	}
	if m.receiptDir == "" {
		return false, fmt.Errorf("live-trip receipts unavailable")
	}
	f, err := os.OpenFile(m.receiptPath(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	err = f.Sync()
	closeErr := f.Close()
	if err != nil {
		return false, err
	}
	return closeErr == nil, closeErr
}

func (m *liveTripMonitor) writeCommand(phase string) error {
	m.command.Phase = phase
	b, e := json.Marshal(m.command)
	if e != nil {
		return e
	}
	return writeDriverAtomic(filepath.Join(m.dataDir, "command.json"), b)
}
func (m *liveTripMonitor) status() (liveTripStatus, error) {
	var s liveTripStatus
	f, e := os.Open(filepath.Join(m.dataDir, "status.json"))
	if e != nil {
		return s, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 16385))
	if e != nil {
		return s, e
	}
	if len(b) > 16384 {
		return s, fmt.Errorf("invalid companion response")
	}
	e = json.Unmarshal(b, &s)
	if e == nil && s.Token != m.token {
		e = fmt.Errorf("stale companion response")
	}
	return s, e
}
func (m *liveTripMonitor) fail(reason string) {
	if m.pending != nil {
		// Retrying after an apply may duplicate an already applied shift.
		// Only the pre-apply phase is safe to retry and only a bounded number.
		if m.command.Phase == "prepare" {
			if m.retryID != m.pending.ID {
				m.retryID = m.pending.ID
				m.retries = 0
			}
			m.retries++
			if m.retries <= 2 {
				m.retryAt = time.Now().Add(5 * time.Second)
			} else {
				m.blocked = m.pending.ID
			}
		} else {
			m.blocked = m.pending.ID
		}
		_ = m.writeCommand("cancel")
		m.log("shift " + m.pending.ID + ": " + reason)
	}
	m.pending = nil
	m.preparedBytes = nil
}
func (m *liveTripMonitor) rememberShift(id string) {
	if m.historical[id] {
		return
	}
	if len(m.historical) >= 4096 {
		if !m.historyFull {
			m.log("BCS shift history limit reached; keeping the current evaluation")
		}
		m.historyFull = true
		return
	}
	m.historical[id] = true
}

func (m *liveTripMonitor) acceptLogLine(line string) {
	if !m.selection.wantRoute && !strings.Contains(line, "Schicht") && !strings.Contains(line, "Karte:") &&
		!strings.Contains(line, "Tour:") && !strings.Contains(line, "Hof-Datei:") && !startsBCSSelection(line) {
		return
	}
	if v := liveShiftRE.FindStringSubmatch(line); len(v) == 2 && !m.closed && !m.closeObserved {
		m.rememberShift(v[1])
	}
	if v := liveClosedRE.FindStringSubmatch(line); len(v) == 2 {
		m.rememberShift(v[1])
		if v[1] == m.current.ID {
			m.closeObserved = true
		}
	}
	m.selection.accept(line)
}

func (m *liveTripMonitor) poll(now time.Time, driver *driverSync) {
	caughtUp, _ := m.cursor.poll(m.bcsPath, m.acceptLogLine, func() {
		m.selection = liveLogSelection{}
	})
	if !m.closed {
		if !m.closeObserved {
			return
		}
		m.closed = true
		// Freeze only after BCS explicitly accepts this exact shift.
		if driver != nil {
			if err := driver.freezeEvaluation(); err != nil {
				m.log("evaluation freeze: " + err.Error())
			}
		}
		if _, err := m.claimReceipt(m.current.ID); err != nil {
			m.log("completed shift receipt: " + err.Error())
		}
		m.log("BCS completed shift " + m.current.ID + "; retaining its evaluation")
	}
	if !caughtUp || m.historyFull {
		return
	}
	t, e := m.selection.selected()
	if m.pending != nil {
		if e != nil || t != *m.pending {
			m.fail("selection changed before confirmation")
			return
		}
		if now.After(m.deadline) {
			m.fail("confirmation timed out; current game kept open")
			return
		}
		s, e := m.status()
		if e != nil || s.ID != m.command.ID {
			return
		}
		if s.Phase == "error" {
			m.fail(s.Error)
			return
		}
		if s.Phase == "prepared" && m.command.Phase == "prepare" {
			if driver == nil {
				m.fail("no BCS personnel translator is active")
				return
			}
			open, e := readDriverFile(driver.OpenPath)
			if e != nil {
				return
			}
			if !bytes.Equal(open, m.preparedBytes) {
				m.preparedBytes = append([]byte(nil), open...)
				return
			}
			origin, e := parseDriver(open, true)
			if e != nil {
				m.fail(e.Error())
				return
			}
			native, e := readDriverFile(driver.NativePath)
			if e != nil {
				return
			}
			baseline, e := parseDriver(native, false)
			if e != nil {
				m.fail(e.Error())
				return
			}
			if origin.Ident[0] != baseline.Ident[0] {
				m.fail("BCS driver identity changed")
				return
			}
			m.openBase, m.nativeBase, m.nativeHash = origin, baseline, sha256.Sum256(native)
			claimed, err := m.claimReceipt(t.ID)
			if err != nil || !claimed {
				m.blocked = t.ID
				m.fail(fmt.Sprintf("next trip already claimed or receipt unavailable: %v", err))
				return
			}
			if e = m.writeCommand("apply"); e != nil {
				m.fail(e.Error())
			}
			return
		}
		if (s.Phase != "applied" && s.Phase != "applied_unverified") || m.command.Phase != "apply" {
			return
		}
		if s.Phase == "applied" && !s.SignOK {
			m.fail("the game reported a confirmed trip without confirming its destination")
			return
		}
		if s.Trip <= 0 || s.Trip != s.SelectedTrip || !strings.EqualFold(s.Line, t.Line) || !strings.EqualFold(s.Tour, t.Tour) || liveDepartureMinute(s.Departure) != m.command.Minute {
			m.fail("the game confirmed a different timetable")
			return
		}
		if !samePath(s.Map, m.command.Map) || companyAssetKey(s.Bus) != companyAssetKey(m.command.Bus) {
			m.fail("the game confirmed a different map/bus")
			return
		}
		if driver != nil {
			driver.beginLiveTrip(m.openBase, m.nativeBase, m.nativeHash)
		}
		m.log(fmt.Sprintf("BCS shift %s -> %s; timetable confirmed: %s / %s / trip %d (%s)", m.current.ID, t.ID, s.Line, s.Tour, s.Trip, s.TripName))
		if s.SignOK {
			m.log("destination confirmed: " + s.Destination)
		} else {
			m.log("destination warning: " + s.Error)
		}
		m.current = t
		m.rememberShift(t.ID)
		m.closed = false
		m.closeObserved = false
		m.pending = nil
		m.preparedBytes = nil
		m.candidate = liveBCSTrip{}
		return
	}
	if e != nil || t.ID == m.current.ID || m.historical[t.ID] || t.ID == m.blocked ||
		(t.ID == m.retryID && now.Before(m.retryAt)) {
		m.candidate = liveBCSTrip{}
		return
	}
	if t != m.candidate {
		used, err := m.hasReceipt(t.ID)
		if used || err != nil {
			m.blocked = t.ID
			m.log(fmt.Sprintf("not replaying automatic next trip %s (receipt exists or unavailable: %v)", t.ID, err))
			return
		}
		m.candidate = t
		m.stableAt = now
		return
	}
	if now.Sub(m.stableAt) < time.Second {
		return
	}
	if !strings.EqualFold(t.Map, m.current.Map) || (t.Hof != "" && m.current.Hof != "" && !samePath(t.Hof, m.current.Hof)) {
		m.blocked = t.ID
		m.log("map or HOF/vehicle selection changed; a fresh launch is required")
		return
	}
	if m.in.Situation != "" {
		if meta, err := readPeDePeSituation(m.cfg.Root, m.in.Situation); err == nil && meta.Bus != "" && companyAssetKey(normalizePeDePeAsset(m.cfg.Root, meta.Bus)) != companyAssetKey(m.in.Bus) {
			m.blocked = t.ID
			m.log("BCS selected another vehicle; a fresh launch is required")
			return
		}
	}
	mapFile := m.in.Map
	if !filepath.IsAbs(mapFile) {
		mapFile = filepath.Join(m.cfg.Root, filepath.FromSlash(mapFile))
	}
	route := strings.Split(t.Route, " - ")
	origin, terminus := "", ""
	if len(route) == 2 {
		origin, terminus = strings.TrimSpace(route[0]), strings.TrimSpace(route[1])
	}
	idBytes := make([]byte, 4)
	if _, err := rand.Read(idBytes); err != nil {
		m.log(err.Error())
		return
	}
	m.command = liveTripCommand{Token: m.token, ID: t.ID + "_" + hex.EncodeToString(idBytes), Phase: "prepare", Map: mapFile, Bus: m.in.Bus, Line: t.Line, Tour: t.Tour, Minute: liveClock(t.Start), Origin: origin, Terminus: terminus}
	if m.command.Minute < 0 {
		m.blocked = t.ID
		m.log("invalid BCS departure")
		return
	}
	m.pending = &t
	// Native dispatch can take 20 seconds, followed by up to 15 seconds of
	// destination verification. Include preparation and slow frames as well.
	m.deadline = now.Add(60 * time.Second)
	if e = m.writeCommand("prepare"); e != nil {
		m.fail(e.Error())
		return
	}
	m.log(fmt.Sprintf("next BCS shift %s selected: %s / %s / %s; waiting for native preparation", t.ID, t.Line, t.Tour, t.Start))
}

