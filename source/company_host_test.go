package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDedicatedServerCopySurvivesBBSImageNameSelectionAndUpdates(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "openomsi.exe")
	first := []byte("official server version one")
	if err := os.WriteFile(original, first, 0600); err != nil {
		t.Fatal(err)
	}
	copyPath, err := isolatedCompanyHostExecutable(original)
	if err != nil {
		t.Fatal(err)
	}
	// BBS uses taskkill /F /IM openomsi.exe and a fallback path suffix match.
	if strings.EqualFold(filepath.Base(copyPath), "openomsi.exe") || strings.HasSuffix(strings.ToLower(copyPath), "\\openomsi.exe") {
		t.Fatal("BBS would still select the dedicated server for termination")
	}
	if filepath.Dir(copyPath) != dir {
		t.Fatal("official runtime resources are no longer next to the executable")
	}
	for _, path := range []string{original, copyPath} {
		b, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(b, first) {
			t.Fatal("official bytes changed", path, err)
		}
	}
	reused, err := isolatedCompanyHostExecutable(original)
	if err != nil || reused != copyPath {
		t.Fatal("unchanged server copy was not reused", err)
	}
	// Repair a damaged unused copy, and preserve an older running version when
	// the administrator selects an updated official server in the same folder.
	if err := os.WriteFile(copyPath, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := isolatedCompanyHostExecutable(original); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(copyPath); !bytes.Equal(b, first) {
		t.Fatal("damaged copy was reused")
	}
	second := []byte("official server version two")
	if err := os.WriteFile(original, second, 0600); err != nil {
		t.Fatal(err)
	}
	updated, err := isolatedCompanyHostExecutable(original)
	if err != nil || updated == copyPath {
		t.Fatal("updated server replaced the old running image", err)
	}
	if b, _ := os.ReadFile(copyPath); !bytes.Equal(b, first) {
		t.Fatal("previous server version changed")
	}
	if b, _ := os.ReadFile(updated); !bytes.Equal(b, second) {
		t.Fatal("updated server copy differs from the official version")
	}
}

func TestCompanyHostCreatesMissingConfigAndPreservesExistingSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.cfg")
	session, fleet := hostTestSession(), hostTestFleet()
	profile := CompanyProfile{CompanyName: "Transfort - BR"}
	civil := time.Date(2026, 10, 7, 13, 18, 20, 0, time.UTC)
	cfg, created, err := loadCompanyHostConfig(path, profile, session, fleet, civil)
	if err != nil || !created || cfg.Port != 27015 || cfg.WebPort != 27025 {
		t.Fatal(cfg, created, err)
	}
	for _, line := range []string{"name = Transfort - BR", "map = " + session.MapFile, "date = 2026-10-07", "time = 13:18:20", "real_time = 0", "vehicles = \n", "free_player_vehicles = 1", "fallback_vehicles = " + strings.Join(fleet, ";"), "admin_password = \n"} {
		if !strings.Contains(string(cfg.Text), line) {
			t.Fatal("missing initial setting", line)
		}
	}
	custom := []byte("# owner's settings\r\nport = 27115\r\nweb_port = 27125\r\nmax_players = 10\r\ntunnel = 0\r\n")
	if err := os.WriteFile(path, custom, 0644); err != nil {
		t.Fatal(err)
	}
	cfg, created, err = loadCompanyHostConfig(path, profile, session, fleet, civil.Add(time.Hour))
	if err != nil || created || cfg.Port != 27115 || cfg.WebPort != 27125 {
		t.Fatal(cfg, created, err)
	}
	current, _ := os.ReadFile(path)
	if !bytes.Equal(custom, current) {
		t.Fatal("overwrote existing user settings")
	}
	if err := os.WriteFile(path, []byte("port = invalid\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, created, err := loadCompanyHostConfig(path, profile, session, fleet, civil); err == nil || created {
		t.Fatal("invalid existing config replaced with defaults")
	}
	directory := t.TempDir()
	if _, created, err := loadCompanyHostConfig(directory, profile, session, fleet, civil); err == nil || created {
		t.Fatal("a directory/read error treated as a missing configuration")
	}
}

func hostTestSession() CompanySession {
	return CompanySession{ID: "carrao", Name: "Carrão", MapName: "SP_Carrao City", MapFile: "maps/Map Carrao City/global.cfg", Date: "company", RequiredPackages: []string{"map", "bus"}}
}

func hostTestFleet() []string {
	return []string{"Vehicles/Caio Apache Vip I OF 1721 4 portas by Victor/Vip 1 OF 1721 Auto.bus", "Vehicles/Caio Apache Vip I OF 1721 4 portas by Victor/Vip 1 OF 1721 Manual.bus"}
}

func hostTestStatus() companyHostStatus {
	return companyHostStatus{Name: "Transfort", Map: hostTestSession().MapFile, Version: "0.2.11", Protocol: 6, Time: "21:14", Players: 1, MaxPlayers: 16, FreePlayerVehicles: true, Vehicles: json.RawMessage(`""`), World: json.RawMessage(`{"cars":30}`)}
}

func TestCompanyHostConfigPreservesOwnerSettingsAndComments(t *testing.T) {
	original := []byte("\xef\xbb\xbf# my server\r\nmap = maps/Old/global.cfg\r\ndate = 1989-01-01\r\nreal_time = 1\r\nreal_time = 1\r\nweather = Weather/fog.owt\r\nport = 27016\r\nweb_port = 27026\r\ntunnel = 1\r\nadmin_password = oldsecret\r\n")
	copyBefore := append([]byte(nil), original...)
	cfg, err := parseCompanyHostConfig(original)
	if err != nil || cfg.WebPort != 27026 || cfg.Port != 27016 {
		t.Fatalf("config: %+v %v", cfg, err)
	}
	now := time.Date(2026, 10, 6, 21, 14, 37, 0, time.UTC)
	rendered := renderCompanyHostConfig(cfg, hostTestSession(), hostTestFleet(), now, "newsecret")
	for _, expected := range []string{"# my server\r\n", "map = maps/Map Carrao City/global.cfg\r\n", "date = 2026-10-06\r\n", "time = 21:14:37\r\n", "weather = Weather/fog.owt\r\n", "tunnel = 1\r\n", "time_speed = 1\r\n", "admin_password = newsecret\r\n"} {
		if !bytes.Contains(rendered, []byte(expected)) {
			t.Fatalf("missing %q in %s", expected, rendered)
		}
	}
	if bytes.Contains(rendered, []byte("oldsecret")) || bytes.Contains(rendered, []byte("real_time = 1")) || bytes.HasPrefix(rendered, []byte{0xef, 0xbb, 0xbf}) {
		t.Fatal("unsafe configuration carried into generated host config")
	}
	if strings.Count(string(rendered), "real_time = 0") != 2 || !bytes.Equal(original, copyBefore) {
		t.Fatal("duplicate override or original preservation failed")
	}
	if !bytes.Contains(rendered, []byte("fallback_vehicles = "+strings.Join(hostTestFleet(), ";"))) || !bytes.Contains(rendered, []byte("\r\nvehicles = \r\n")) || !bytes.Contains(rendered, []byte("free_player_vehicles = 1")) {
		t.Fatal("substitute preferences became an authorization list")
	}
}

func TestCompanyHostRejectsInvalidPorts(t *testing.T) {
	for _, text := range []string{"web_port = 0", "web_port = 65536", "web_port = https://evil", "port = -1", "port = 27015\nport = broken", "web_port = 27025 # comment", "name = \x00"} {
		if _, err := parseCompanyHostConfig([]byte(text)); err == nil {
			t.Fatalf("accepted invalid config %q", text)
		}
	}
	cfg, err := parseCompanyHostConfig([]byte("# default ports\n"))
	if err != nil || cfg.WebPort != 27025 || cfg.Port != 27015 {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
}

// Exact status observed in HostAgent(4).zip: the old manager rejected the
// running 0.3.47 server after its tunnel connected successfully.
func TestCompanyHostAcceptsReported0347P16Build(t *testing.T) {
	status := hostTestStatus()
	status.Version = "0.3.47-coop.16-2.2.2.4 (b155415 2026-11-02 18:29)"
	status.Protocol = 16
	if err := validateCompanyHostStatus(status, hostTestSession(), hostTestFleet()); err != nil {
		t.Fatal("reported P16 server must be accepted by the P16 companion:", err)
	}
	status.Version = "0.3.49-coop.17-2.2.3.1"
	status.Protocol = 17
	if err := validateCompanyHostStatus(status, hostTestSession(), hostTestFleet()); err != nil {
		t.Fatal("P17 server rejected", err)
	}
	status.Protocol = 18
	status.Version = "0.3.60.1-coop.18"
	if err := validateCompanyHostStatus(status, hostTestSession(), hostTestFleet()); err != nil {
		t.Fatal("P18 server rejected", err)
	}
	status.Protocol = 20
	status.Version = "0.3.64-coop.20-candidate"
	if err := validateCompanyHostStatus(status, hostTestSession(), hostTestFleet()); err != nil {
		t.Fatal("P20 server rejected", err)
	}
	status.Protocol = 19
	if err := validateCompanyHostStatus(status, hostTestSession(), hostTestFleet()); err == nil {
		t.Fatal("an unsupported future protocol must still be rejected")
	}
}

func TestCompanyHostFleetIsRestrictedToSessionPackages(t *testing.T) {
	p := CompanyProfile{Packages: []CompanyPackage{
		{ID: "bus", Files: []CompanyFile{{Path: hostTestFleet()[1]}, {Path: hostTestFleet()[0]}}},
		{ID: "unused", Files: []CompanyFile{{Path: "Vehicles/Other/other.bus"}}},
	}}
	fleet, err := companyHostFleet(p, hostTestSession())
	if err != nil || strings.Join(fleet, "|") != strings.Join(hostTestFleet(), "|") {
		t.Fatalf("fleet: %v %v", fleet, err)
	}
	p.Packages[0].Files[0].Path = "Vehicles/Evil/path;extra.bus"
	if _, err := companyHostFleet(p, hostTestSession()); err == nil {
		t.Fatal("accepted config fleet separator in a bus filename")
	}
	if fleet, err := companyHostFleet(CompanyProfile{}, hostTestSession()); err != nil || len(fleet) != 0 {
		t.Fatal("empty optional substitutes blocked the host", fleet, err)
	}
}

func TestCompanyHostStatusRejectsWrongServerAndFleet(t *testing.T) {
	if err := validateCompanyHostStatus(hostTestStatus(), hostTestSession(), hostTestFleet()); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		edit func(*companyHostStatus)
	}{
		{"protocol", func(s *companyHostStatus) { s.Protocol = 8 }},
		{"version", func(s *companyHostStatus) { s.Version = "not-openomsi" }},
		{"map", func(s *companyHostStatus) { s.Map = "maps/Other/global.cfg" }},
		{"clock", func(s *companyHostStatus) { s.Time = "24:00" }},
		{"legacy server without free mode", func(s *companyHostStatus) { s.FreePlayerVehicles = false }},
		{"extrabus", func(s *companyHostStatus) { s.Vehicles = json.RawMessage(`"Vehicles/Other/bus.bus"`) }},
		{"invalidplayers", func(s *companyHostStatus) { s.Players = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status := hostTestStatus()
			tc.edit(&status)
			if err := validateCompanyHostStatus(status, hostTestSession(), hostTestFleet()); err == nil {
				t.Fatal("accepted incompatible local status")
			}
		})
	}
}

func TestCompanyHostUpdatedServerPreservesPrivatePlayerBusAdmission(t *testing.T) {
	status := hostTestStatus()
	status.Version = "0.2.20-bbs-free2"
	status.Vehicles = json.RawMessage(`[]`)
	if err := validateCompanyHostStatus(status, hostTestSession(), []string{"Vehicles/Private/Player.bus"}); err != nil {
		t.Fatal("updated free-bus server rejected a private player bus", err)
	}
	status.Version = "0.2.20"
	status.FreePlayerVehicles = false
	err := validateCompanyHostStatus(status, hostTestSession(), nil)
	if err == nil || !strings.Contains(err.Error(), "0.2.20") || !strings.Contains(err.Error(), "adaptação") {
		t.Fatal("unadapted raw server status did not explain the required host adaptation", err)
	}
}

func TestCompanyHostAdminIsLocalAuthenticatedAndVerified(t *testing.T) {
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_ = json.NewEncoder(w).Encode(hostTestStatus())
			return
		}
		posts++
		if r.URL.Path != "/admin" || r.Method != http.MethodPost || r.Header.Get("X-Admin-Password") != "local-secret" {
			t.Errorf("incorrect admin request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Forwarded-For") != "" {
			t.Error("unexpected proxy header")
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != "speed 1\nclock 76477.250\n" {
			t.Errorf("incorrect clock request %q", body)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	client := companyHostClient()
	defer client.CloseIdleConnections()
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	status, err := readCompanyHostStatus(context.Background(), client, server.URL)
	if err != nil || status.Time != "21:14" {
		t.Fatalf("status: %+v %v", status, err)
	}
	target := time.Date(2026, 10, 6, 21, 14, 37, 250000000, time.UTC)
	if err := postCompanyHostClock(context.Background(), client, server.URL, "local-secret", target); err != nil || posts != 1 {
		t.Fatalf("admin: %v, %d", err, posts)
	}
	// A 202 response alone is not considered synchronized by the monitor.
	monitor := companyHostMonitor{serverCivil: target.Add(-time.Hour), sampledAt: target, pending: true}
	if synced, err := monitor.observe(target.Add(5*time.Second), target.Add(5*time.Second), "20:14"); synced || err != nil {
		t.Fatalf("first unexecuted command should wait: %t %v", synced, err)
	}
	if _, err := monitor.observe(target.Add(5*time.Second+companyHostRecoveryGrace), target.Add(5*time.Second+companyHostRecoveryGrace), "20:14"); err == nil {
		t.Fatal("accepted queued clock commands that were never executed")
	}
}

func TestCompanyHostNeverRedirectsAdministrationPassword(t *testing.T) {
	reached := false
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	defer remote.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", remote.URL+"/admin")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer local.Close()
	client := companyHostClient()
	defer client.CloseIdleConnections()
	if err := postCompanyHostClock(context.Background(), client, local.URL, "secret", time.Now()); err == nil || reached {
		t.Fatal("followed admin redirect or treated it as accepted")
	}
	if _, err := readCompanyHostStatus(context.Background(), client, local.URL); err == nil || reached {
		t.Fatal("followed status redirect")
	}
}

func TestCompanyHostAdminRejectsAuthenticationAndHTTPFailures(t *testing.T) {
	for _, code := range []int{200, 401, 403, 404, 429, 500} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		client := companyHostClient()
		if err := postCompanyHostClock(context.Background(), client, server.URL, "secret", time.Now()); err == nil {
			t.Errorf("accepted HTTP %d", code)
		}
		client.CloseIdleConnections()
		server.Close()
	}
}

func TestCompanyHostMonitorTracksMidnightAndCalendarBoundaries(t *testing.T) {
	for _, start := range []time.Time{
		time.Date(2026, 10, 6, 23, 59, 57, 0, time.UTC),
		time.Date(2026, 12, 31, 23, 59, 57, 0, time.UTC),
		time.Date(2028, 2, 28, 23, 59, 57, 0, time.UTC),
	} {
		monitor := companyHostMonitor{serverCivil: start, sampledAt: start, pending: true}
		sampled := start.Add(5 * time.Second)
		if synced, err := monitor.observe(sampled, sampled, "00:00"); !synced || err != nil {
			t.Fatalf("midnight %s: %t %v", start, synced, err)
		}
		if monitor.serverCivil.Format("2006-01-02") != sampled.Format("2006-01-02") {
			t.Fatalf("wrong unwrapped date: %s", monitor.serverCivil)
		}
	}
}

func TestCompanyHostMonitorClockChangesAndSafetyGap(t *testing.T) {
	start := time.Date(2026, 10, 25, 1, 59, 57, 0, time.UTC)
	for _, change := range []time.Duration{-time.Hour, time.Hour} {
		monitor := companyHostMonitor{serverCivil: start, sampledAt: start}
		if synced, err := monitor.observe(start.Add(5*time.Second), start.Add(5*time.Second+change), "02:00"); synced || err != nil {
			t.Fatalf("one hour civil change must allow correction: %t %v", synced, err)
		}
	}
	monitor := companyHostMonitor{serverCivil: start, sampledAt: start}
	if _, err := monitor.observe(start.Add(12*time.Hour), start.Add(12*time.Hour), "14:00"); err == nil {
		t.Fatal("accepted ambiguous twelve-hour interruption")
	}
	monitor = companyHostMonitor{serverCivil: start, sampledAt: start}
	if _, err := monitor.observe(start.Add(5*time.Second), start.Add(24*time.Hour), "02:00"); err == nil {
		t.Fatal("accepted unknown calendar jump")
	}
}

func TestCompanyHostMidnightCorrectionUsesSignedWorldSeconds(t *testing.T) {
	// Match the upstream dedicated server's handler, which adjusts a running
	// seconds accumulator and advances the original calendar by that amount.
	start := time.Date(2026, 12, 31, 23, 59, 57, 0, time.UTC)
	current := start.Add(5 * time.Second)
	target := current.Add(120 * time.Second)
	secs := func(t time.Time) float64 { return float64(t.Hour()*3600 + t.Minute()*60 + t.Second()) }
	want, have := secs(target), secs(current)
	delta := math.Mod(want-have+43200+86400, 86400) - 43200
	corrected := start.Add(5*time.Second + time.Duration(delta)*time.Second)
	if !corrected.Equal(target) || corrected.Format("2006-01-02") != "2027-01-01" {
		t.Fatalf("midnight correction changed the wrong calendar: %s", corrected)
	}
	monitor := companyHostMonitor{serverCivil: current, sampledAt: current}
	if synced, err := monitor.observe(current.Add(5*time.Second), target.Add(5*time.Second), current.Format("15:04:05")); synced || err != nil {
		t.Fatalf("must allow startup lag correction across midnight: %t %v", synced, err)
	}
	monitor.pending = true
	if synced, err := monitor.observe(current.Add(10*time.Second), target.Add(10*time.Second), target.Add(10*time.Second).Format("15:04")); !synced || err != nil {
		t.Fatalf("corrected calendar must synchronize: %t %v", synced, err)
	}
}

func TestCompanyHostEnvironmentIsolatesVerifiedContent(t *testing.T) {
	parent := []string{"PATH=untouched", "omsi_content=old", "OMSI_CONTENT_ZIP=foreign.zip", "OMSI_NO_LAN_MODS=0", "bbs_managed_ports_file=foreign.txt", "OTHER=value"}
	before := append([]string(nil), parent...)
	env := companyHostEnvironment(parent, "private-empty", false)
	text := strings.Join(env, "\n")
	if !strings.Contains(text, "OMSI_CONTENT=private-empty") || !strings.Contains(text, "OMSI_NO_LAN_MODS=1") || strings.Contains(text, "foreign.zip") || strings.Contains(text, "omsi_content=old") || strings.Contains(text, "foreign.txt") {
		t.Fatalf("unsafe server content environment: %q", text)
	}
	if strings.Join(parent, "\n") != strings.Join(before, "\n") || !strings.Contains(text, "OTHER=value") {
		t.Fatal("changed unrelated or parent environment")
	}
}

func TestCompanyHostPortPrecheckDoesNotReuseRunningServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := ensureCompanyHostPortsFree(companyHostConfig{WebPort: listener.Addr().(*net.TCPAddr).Port, Port: 27015}); err == nil {
		t.Fatal("accepted a occupied web port")
	}
}

// Replay a stale minute-precision status during the join-time 53-second stall.
func TestCompanyHostMonitorSurvivesJoinStallAndResetsRecovery(t *testing.T) {
	start := time.Date(2026, 10, 25, 6, 2, 43, 0, time.UTC)
	m := companyHostMonitor{serverCivil: start, sampledAt: start, pending: true}
	for _, sec := range []int{5, 10, 53, 58, 63, 68} {
		now := start.Add(time.Duration(sec) * time.Second)
		if _, err := m.observe(now, now, "06:02"); err != nil {
			t.Fatalf("killed recoverable join at %ds: %v", sec, err)
		}
	}
	now := start.Add(75 * time.Second)
	if synced, err := m.observe(now, now, "06:03"); !synced || err != nil {
		t.Fatalf("failed recovery: %v %v", synced, err)
	}
	if !m.unsyncedSince.IsZero() {
		t.Fatal("recovery deadline was not reset")
	}
}
func TestCompanyHostMonitorStillRejectsPersistentlyFrozenClock(t *testing.T) {
	start := time.Date(2026, 10, 25, 6, 2, 0, 0, time.UTC)
	m := companyHostMonitor{serverCivil: start, sampledAt: start, pending: true}
	for sec := 5; sec <= 265; sec += 5 {
		now := start.Add(time.Duration(sec) * time.Second)
		if _, err := m.observe(now, now, "06:02"); err != nil {
			t.Fatalf("premature shutdown at %d: %v", sec, err)
		}
	}
	now := start.Add(270 * time.Second)
	if _, err := m.observe(now, now, "06:02"); err == nil {
		t.Fatal("persistently frozen clock must remain bounded")
	}
}

func TestAdminClockOverrideNeverRollsBackAuthenticatedServerTime(t *testing.T) {
	start := time.Date(2026, 10, 26, 13, 0, 0, 0, time.UTC)
	// Initial BCS/company sync is still mandatory.
	initial := companyHostMonitor{serverCivil: start, sampledAt: start, pending: true}
	ok, err := companyHostClockStatus(&initial, false, start.Add(5*time.Second), start.Add(5*time.Second), "13:00:05")
	if err != nil || !ok {
		t.Fatalf("initial synchronization: %v %v", ok, err)
	}
	// An administrator advances the native game by 17 minutes. Without the
	// setting it must be corrected; with it CompanyHost must not issue a clock
	// write and must keep the native authoritative time instead.
	standard := companyHostMonitor{serverCivil: start, sampledAt: start, pending: true}
	ok, err = companyHostClockStatus(&standard, false, start.Add(5*time.Second), start.Add(5*time.Second), "13:17:05")
	if err != nil || ok {
		t.Fatalf("default company sync should detect the change: %v %v", ok, err)
	}
	admin := companyHostMonitor{serverCivil: start, sampledAt: start, pending: true}
	before := admin.serverCivil
	ok, err = companyHostClockStatus(&admin, true, start.Add(5*time.Second), start.Add(5*time.Second), "13:17:05")
	if err != nil || !ok || !admin.serverCivil.Equal(before) {
		t.Fatalf("admin clock was overwritten or the monitor changed: %v %v", ok, err)
	}
	ok, err = companyHostClockStatus(&admin, true, start.Add(10*time.Second), start.Add(10*time.Second), "invalid")
	if err == nil || ok {
		t.Fatal("invalid native clock must still be rejected")
	}
}

func TestManagedHostRetainsNativeP15OptionsWithAdminClock(t *testing.T) {
	config := companyHostConfig{Text: []byte("voice = 0\nvoice_radio = 0\nvoice_range = 50\npublic_server = 0\nrequire_hardware_id = 0\nadmin_password = stale-but-ignored\n")}
	options := companyHostOptions{
		AllowAdminTime: true, Voice: true, VoiceRadio: true, VoiceRange: 135,
		PublicServer: true, RequireHardwareID: true, AdminPassword: "administrator-secret-example",
	}
	day := time.Date(2026, 10, 26, 14, 37, 5, 0, time.UTC)
	actual := string(renderCompanyHostConfig(config, hostTestSession(), hostTestFleet(), day, options.AdminPassword, options))
	for key, value := range map[string]string{
		"voice": "1", "voice_radio": "1", "voice_range": "135",
		"public_server": "1", "require_hardware_id": "1",
		"admin_password": "administrator-secret-example",
		"real_time":      "0", "time_speed": "1", "time": "14:37:05",
	} {
		line := key + " = " + value
		if strings.Count(actual, line+"\n") != 1 {
			t.Fatalf("native P15 configuration missing or duplicated %s", key)
		}
	}
	original := string(renderCompanyHostConfig(config, hostTestSession(), hostTestFleet(), day, "original-password"))
	if strings.Contains(original, "administrator-secret-example") {
		t.Fatal("administrator preference changed the default profile")
	}
}

func TestStandaloneCompanyHostPreservesExistingNativeP15Settings(t *testing.T) {
	cfg := companyHostConfig{Text: []byte("voice = 1\nvoice_radio = 1\nvoice_range = 210\npublic_server = 1\nrequire_hardware_id = 1\n")}
	day := time.Date(2026, 10, 26, 14, 37, 5, 0, time.UTC)
	// The standalone entry point has no advanced-control flags. An empty
	// options struct must not silently mute an owner's existing server.
	actual := string(renderCompanyHostConfig(cfg, hostTestSession(), hostTestFleet(), day, "local-control-password", companyHostOptions{}))
	for _, line := range []string{"voice = 1\n", "voice_radio = 1\n", "voice_range = 210\n", "public_server = 1\n", "require_hardware_id = 1\n"} {
		if !strings.Contains(actual, line) {
			t.Fatalf("standalone host replaced existing native P15 configuration: missing %q", line)
		}
	}
}

func TestCompanyBackendPortRaceRetriesWithinOriginalStartupWindow(t *testing.T) {
	ctx := context.Background()
	calls := 0
	first := time.Now().Add(startupTimeout)
	err := retryCompanyBackendStartup(ctx, io.Discard, func(deadline *time.Time) error {
		calls++
		if calls == 1 {
			*deadline = first
		} else if !deadline.Equal(first) {
			t.Fatal("retry reset the map startup allowance")
		}
		if calls < 3 {
			return errCompanyBackendPortRace
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatal(err, calls)
	}
	calls = 0
	err = retryCompanyBackendStartup(ctx, io.Discard, func(deadline *time.Time) error {
		calls++
		return io.ErrUnexpectedEOF
	})
	if err != io.ErrUnexpectedEOF || calls != 1 {
		t.Fatal("unrelated native failure retried", err, calls)
	}
}

func TestCompanyGatewayDetectsPrivatePortOccupationAfterHandoff(t *testing.T) {
	f := newGatewayFixture(t)
	if !f.g.backendPortsOccupied() {
		t.Fatal("private listener collision not detected")
	}
}

func TestManagedCompanyBackendWaitsForOwnedPorts(t *testing.T) {
	g, err := newCompanyGatewayMode(context.Background(), companyHostConfig{}, hostTestSession(), nil, nil, "", true)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if g.reserveUDP != nil || g.reserveFiles != nil || g.reserveWeb != nil || g.backendPort != 0 || g.backendWeb != "" {
		t.Fatal("managed mode reserved a backend to hand off")
	}
	path := filepath.Join(t.TempDir(), "managed-ports.txt")
	if ok, err := g.acceptManagedBackend(path, os.Getpid()); ok || err != nil {
		t.Fatal("missing record accepted", ok, err)
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", g.webPort)
	resp, err := http.Get(base + "/icon.png")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatal("unannounced backend was reachable", resp.StatusCode)
	}
	native := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "actual backend icon")
	}))
	defer native.Close()
	web := native.Listener.Addr().(*net.TCPAddr).Port
	var udp *net.UDPConn
	for {
		udp, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		port := udp.LocalAddr().(*net.UDPAddr).Port
		if port != web && port != g.webPort {
			break
		}
		udp.Close()
	}
	defer udp.Close()
	port := udp.LocalAddr().(*net.UDPAddr).Port
	for _, invalid := range []string{
		fmt.Sprintf("%d %d %d", os.Getpid()+1, port, web),
		fmt.Sprintf("%d %d %d", os.Getpid(), g.port, web),
		fmt.Sprintf("%d %d %d", os.Getpid(), port, g.webPort),
		fmt.Sprintf("%d 0 %d", os.Getpid(), web),
		strings.Repeat("x", 129),
	} {
		if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if ok, err := g.acceptManagedBackend(path, os.Getpid()); ok || err == nil || g.backendBound.Load() {
			t.Fatal("accepted invalid native record", ok, err)
		}
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d %d %d\n", os.Getpid(), port, web)), 0600); err != nil {
		t.Fatal(err)
	}
	if ok, err := g.acceptManagedBackend(path, os.Getpid()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	resp, err = http.Get(base + "/icon.png")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(data) != "actual backend icon" {
		t.Fatal(resp.StatusCode, string(data), err)
	}
	// A subsequent record cannot silently redirect an active session.
	if err := os.WriteFile(path, []byte("1 2 3"), 0600); err != nil {
		t.Fatal(err)
	}
	if ok, err := g.acceptManagedBackend(path, os.Getpid()); !ok || err != nil || g.backendPort != port || g.backendWebPort != web {
		t.Fatal("backend changed after acceptance", ok, err)
	}
}
