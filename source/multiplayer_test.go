package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testCompanyStatus() map[string]any {
	return map[string]any{"name": "Company server", "map": "maps/Sample/global.cfg", "version": "0.2.0 (test-build)", "protocol": multiplayerProtocol, "time": "09:20", "players": 1, "max_players": 16, "password": false, "world": map[string]int{"cars": 30}, "vehicles": `Vehicles/A/a.bus;Vehicles/B/b.bus`}
}

func companyStatusServer(t *testing.T, status map[string]any) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(status)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestAutomaticCompanyJoinPreservesOwnTripAndBuildsOnlyJoinFlags(t *testing.T) {
	c, p, trip, dir := companyFixture(t)
	server := companyStatusServer(t, testCompanyStatus())
	p.Sessions[0].ServerURL = server.URL
	saveTestCompany(t, dir, p)
	plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
	if err != nil || len(problems) != 0 || plan == nil {
		t.Fatal(plan, problems, err)
	}
	if plan.CompanyID != c.CompanyID || plan.Trip != trip || plan.Session.ID != "morning" {
		t.Fatal(plan)
	}
	want := []string{"--lan-join", server.URL, "--lan-name", "Maycon"}
	if got := multiplayerArguments(plan); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	if err := recheckMultiplayer(context.Background(), plan, companyHTTPClient()); err != nil {
		t.Fatal(err)
	}
	if got := multiplayerArguments(nil); len(got) != 0 {
		t.Fatal("single-player got network arguments")
	}
}

func TestCompanySelectsWorkingRoomWhenAnotherIsOfflineWrongMapOrWrongClock(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"wrong map", func(s map[string]any) { s["map"] = "maps/Other/global.cfg" }},
		{"wrong clock", func(s map[string]any) { s["time"] = "18:00" }},
		{"full", func(s map[string]any) { s["players"] = 16 }},
		{"wrong protocol", func(s map[string]any) { s["protocol"] = 5 }},
		{"invalid game description", func(s map[string]any) { s["version"] = "not-openomsi" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, p, trip, dir := companyFixture(t)
			bad := testCompanyStatus()
			tc.change(bad)
			first := companyStatusServer(t, bad)
			good := companyStatusServer(t, testCompanyStatus())
			p.Sessions[0].ServerURL = first.URL
			second := p.Sessions[0]
			second.ID = "second"
			second.Name = "Second"
			second.ServerURL = good.URL
			p.Sessions = append(p.Sessions, second)
			saveTestCompany(t, dir, p)
			plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
			if err != nil || len(problems) != 0 || plan == nil || plan.Session.ID != "second" {
				t.Fatal(plan, problems, err)
			}
		})
	}
	t.Run("offline", func(t *testing.T) {
		c, p, trip, dir := companyFixture(t)
		off := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		off.Close()
		good := companyStatusServer(t, testCompanyStatus())
		p.Sessions[0].ServerURL = off.URL
		second := p.Sessions[0]
		second.ID = "working"
		second.ServerURL = good.URL
		p.Sessions = append(p.Sessions, second)
		saveTestCompany(t, dir, p)
		plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
		if err != nil || len(problems) != 0 || plan == nil || plan.Session.ID != "working" {
			t.Fatal(plan, problems, err)
		}
	})
}

func TestCompanyAcceptsExtraRemoteBuses(t *testing.T) {
	c, p, trip, dir := companyFixture(t)
	status := testCompanyStatus()
	status["vehicles"] = "Vehicles/A/a.bus;Vehicles/B/b.bus;Vehicles/C/c.bus"
	server := companyStatusServer(t, status)
	p.Sessions[0].ServerURL = server.URL
	saveTestCompany(t, dir, p)
	plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
	if err != nil || len(problems) != 0 || plan == nil || plan.Session.ID != "morning" {
		t.Fatal("another player's/remote extra bus blocked joining", plan, problems, err)
	}
}

func TestCompanyMissingOtherPlayersBusDoesNotBlock(t *testing.T) {
	c, p, trip, dir := companyFixture(t)
	server := companyStatusServer(t, testCompanyStatus())
	p.Sessions[0].ServerURL = server.URL
	if err := os.Remove(filepath.Join(c.Root, "Vehicles/B/b.bus")); err != nil {
		t.Fatal(err)
	}
	saveTestCompany(t, dir, p)
	plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
	if err != nil || len(problems) != 0 || plan == nil {
		t.Fatal("missing another player's bus blocked joining", plan, problems, err)
	}
}

func TestOfflineCompanyServerReportsServerInsteadOfLocalModMismatch(t *testing.T) {
	c, p, trip, dir := companyFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	server.Close()
	p.Sessions[0].ServerURL = server.URL
	os.Remove(filepath.Join(c.Root, "Vehicles/B/b.bus"))
	saveTestCompany(t, dir, p)
	plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
	if err != nil || plan != nil || len(problems) == 0 || problems[0].DownloadURL != "" {
		t.Fatal(plan, problems, err)
	}
	if strings.Contains(strings.ToLower(problems[0].Detail), "vehicles/b/b.bus") {
		t.Fatal("offline session incorrectly blamed an unrelated local bus", problems)
	}
}

func TestCompanyIdentityDateAndOptionalModeCannotSilentlySwitchRooms(t *testing.T) {
	c, p, trip, dir := companyFixture(t)
	saveTestCompany(t, dir, p)
	c.Multiplayer = false
	if plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, nil); plan != nil || problems != nil || err != nil {
		t.Fatal(plan, problems, err)
	}
	c.Multiplayer = true
	c.CompanyID = "another-company"
	if _, _, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient()); err == nil {
		t.Fatal("changed company identity accepted")
	}
	c.CompanyID = p.CompanyID
	trip.Date = "2026-10-07"
	if plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient()); err != nil || plan != nil || len(problems) == 0 {
		t.Fatal(plan, problems, err)
	}
}

func TestCompanyCanTrySameDisplayNameWithDifferentLocalMapRevision(t *testing.T) {
	c, p, trip, dir := companyFixture(t)
	p.Sessions[0].ServerURL = companyStatusServer(t, testCompanyStatus()).URL
	saveTestCompany(t, dir, p)
	trip.MapFile = "maps/Other/global.cfg" // same display name, another local revision/path
	plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
	if err != nil || plan == nil || len(problems) != 0 {
		t.Fatal("bridge blocked a map revision before openOMSI could try it", plan, problems, err)
	}
}

func TestMultiplayerRecheckAllowsNewRemoteBus(t *testing.T) {
	c, p, trip, dir := companyFixture(t)
	var changed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := testCompanyStatus()
		if changed.Load() {
			s["vehicles"] = "Vehicles/A/a.bus;Vehicles/B/b.bus;Vehicles/C/c.bus"
		}
		json.NewEncoder(w).Encode(s)
	}))
	defer server.Close()
	p.Sessions[0].ServerURL = server.URL
	saveTestCompany(t, dir, p)
	plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
	if err != nil || plan == nil || len(problems) != 0 {
		t.Fatal(plan, problems, err)
	}
	changed.Store(true)
	if err := recheckMultiplayer(context.Background(), plan, companyHTTPClient()); err != nil {
		t.Fatal("another player's newly announced bus interrupted the session", err)
	}
}

func TestCompanyProfileCanBeReadFromAdminsHTTPSAddress(t *testing.T) {
	c, p, _, _ := companyFixture(t)
	b, _ := json.Marshal(p)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(b) }))
	defer server.Close()
	got, err := loadCompanyProfile(context.Background(), server.URL, "", server.Client())
	if err != nil || got.CompanyID != c.CompanyID {
		t.Fatal(got, err)
	}
}

func TestServerStatusBodyIsBoundedAndDeadlineCancelsUnavailableRoom(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, strings.Repeat("x", (128<<10)+1)) }))
	defer server.Close()
	if _, err := readCompanyServer(context.Background(), companyHTTPClient(), CompanySession{ServerURL: server.URL}); err == nil {
		t.Fatal("oversized status accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readCompanyServer(ctx, companyHTTPClient(), CompanySession{ServerURL: server.URL}); err == nil {
		t.Fatal("cancelled request accepted")
	}
}

func TestMultiplayerChildUsesVerifiedAssetsAndDisablesPeerDownloads(t *testing.T) {
	base := []string{"PATH=kept", "OMSI_PLUGIN_HOST32=helper", "omsi_content=other", "OMSI_CONTENT_ZIP=unsafe.zip", "omsi_no_lan_mods=0"}
	got := multiplayerEnvironment(base, "empty-content", false)
	want := []string{"PATH=kept", "OMSI_PLUGIN_HOST32=helper", "OMSI_CONTENT=empty-content", "OMSI_INPUT_CONTENT=other", "OMSI_NO_LAN_MODS=1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	if base[2] != "omsi_content=other" {
		t.Fatal("mutated parent's environment")
	}
}

func TestMultiplayerNativeFileChannelIsNegotiatedWithHost(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			c, p, trip, dir := companyFixture(t)
			status := testCompanyStatus()
			status["bbs_bus_transfers"] = enabled
			server := companyStatusServer(t, status)
			p.Sessions[0].ServerURL = server.URL
			saveTestCompany(t, dir, p)
			plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
			if err != nil || len(problems) != 0 || plan == nil || plan.BusTransfers != enabled {
				t.Fatal(plan, problems, err)
			}
			env := strings.Join(multiplayerEnvironment([]string{"OMSI_CONTENT=old", "OMSI_NO_LAN_MODS=1", "OMSI_PLUGIN_HOST32=helper"}, "native-content", plan.BusTransfers), "\n")
			if strings.Contains(env, "OMSI_NO_LAN_MODS=1") == enabled || !strings.Contains(env, "OMSI_CONTENT=native-content") || !strings.Contains(env, "OMSI_PLUGIN_HOST32=helper") {
				t.Fatal("native file channel or BCS telemetry root lost", env)
			}
		})
	}
}

func TestMultiplayerGuardRequiresActualJoinedWorldWithCorrectDateAndClock(t *testing.T) {
	_, p, trip, _ := companyFixture(t)
	plan := &MultiplayerPlan{Session: p.Sessions[0], Trip: trip}
	for _, tc := range []struct {
		text          string
		ready, failed bool
	}{
		{"LAN: welcome after 0.05 s\n", false, false},
		{"LAN: taking the host's world: 2026-10-06 09:20:01.20 weather clear season summer\n", true, false},
		{"LAN: taking the host's world: 2026-10-07 09:20:01.20 weather clear season summer\n", false, true},
		{"LAN: taking the host's world: 2026-10-06 18:00:00.00 weather clear season summer\n", false, true},
		{"LAN: cannot reach 'https://server': refused\n", false, true},
		{"LAN: disconnected from the server: version mismatch\n", false, true},
		{"LAN: the session is on the host's map maps/Other/global.cfg\n", false, true},
	} {
		ok, err := checkMultiplayerLog(tc.text, plan)
		if ok != tc.ready || (err != nil) != tc.failed {
			t.Fatal(tc.text, ok, err)
		}
	}
}

func TestMultiplayerWatcherIgnoresPreviousLaunchAndPartialLogLine(t *testing.T) {
	_, p, trip, dir := companyFixture(t)
	path := filepath.Join(dir, "game.log")
	old := "LAN: taking the host's world: 2026-10-07 18:00:00 weather clear season summer\n"
	os.WriteFile(path, []byte(old), 0644)
	done := make(chan struct{})
	defer close(done)
	watch := watchMultiplayerLaunch(path, int64(len(old)), &MultiplayerPlan{Session: p.Sessions[0], Trip: trip}, done)
	partial := "LAN: taking the host's world: 2026-10-06 09:20:02.00 weather clear season summer"
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	f.WriteString(partial)
	f.Close()
	select {
	case <-watch.Ready:
		t.Fatal("partial line confirmed")
	case err := <-watch.Errors:
		t.Fatal(err)
	case <-time.After(250 * time.Millisecond):
	}
	f, _ = os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	f.WriteString("\n")
	f.Close()
	select {
	case <-watch.Ready:
	case err := <-watch.Errors:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("joined world not confirmed")
	}
}

func TestMultiplayerWatchReportsServerLostDuringStartup(t *testing.T) {
	_, p, trip, dir := companyFixture(t)
	path := filepath.Join(dir, "game.log")
	old := "LAN: taking the host's world: 2026-10-06 09:20:02.00 weather clear season summer\n"
	if err := os.WriteFile(path, []byte(old), 0600); err != nil { t.Fatal(err) }
	done := make(chan struct{})
	defer close(done)
	watch := watchMultiplayerLaunch(path, int64(len(old)), &MultiplayerPlan{Session: p.Sessions[0], Trip: trip}, done)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil { t.Fatal(err) }
	_, err = f.WriteString("LAN: welcome after 0.05 s\nLAN: disconnected from the server: server offline\n")
	f.Close()
	if err != nil { t.Fatal(err) }
	select {
	case <-watch.Ready:
		t.Fatal("previous launch confirmed a failed join")
	case err := <-watch.Errors:
		if err == nil || !strings.Contains(err.Error(), "server offline") { t.Fatal(err) }
	case <-time.After(3 * time.Second):
		t.Fatal("server failure was not reported")
	}
}

func TestBBSReadyFlagWaitsForMultiplayerConfirmation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bridge.log")
	flag := filepath.Join(dir, "ready.flag")
	os.WriteFile(path, []byte("auto-start finished: ready\n"), 0644)
	network := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	watchOpenOMSIReady(path, 0, flag, network, done)
	time.Sleep(250 * time.Millisecond)
	if fileExists(flag) {
		t.Fatal("BBS-ready flag published before connection confirmation")
	}
	close(network)
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-deadline:
			t.Fatal("ready flag never published")
		case <-tick.C:
			if fileExists(flag) {
				return
			}
		}
	}
}

func TestPlayerPrivateBusNeedsNoHostFleetRegistration(t *testing.T) {
	for _, offered := range []any{"", "Vehicles/B/b.bus", nil, []string{}} {
		t.Run(fmt.Sprint(offered), func(t *testing.T) {
			c, p, trip, dir := companyFixture(t)
			trip.BusFile = "Vehicles/Private/Torino.bus"
			path := filepath.Join(c.Root, filepath.FromSlash(trip.BusFile))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("private player bus"), 0600); err != nil {
				t.Fatal(err)
			}
			// Obsolete fleet metadata and host-installed models are not permissions.
			p.Sessions[0].Fleet = []string{"Vehicles/A/a.bus"}
			status := testCompanyStatus()
			status["vehicles"] = offered
			status["free_player_vehicles"] = true
			p.Sessions[0].ServerURL = companyStatusServer(t, status).URL
			saveTestCompany(t, dir, p)
			plan, problems, err := prepareMultiplayer(context.Background(), c, dir, trip, companyHTTPClient())
			if err != nil || len(problems) != 0 || plan == nil || plan.Trip.BusFile != trip.BusFile {
				t.Fatal("private bus blocked or substituted in player trip", plan, problems, err)
			}
			if err := recheckMultiplayer(context.Background(), plan, companyHTTPClient()); err != nil {
				t.Fatal("startup recheck reintroduced fleet authorization", err)
			}
		})
	}
}

func TestKnownMultiplayerProtocolMismatch(t *testing.T) {
    for _, test := range []struct{client,server int; rejected bool}{
        {20,20,false},{18,18,false},{20,18,true},{18,20,true},{0,20,false},{0,18,false},
    } {
        for _, lang := range []string{"pt","en","de","es","fr","ru"} {
            err:=checkClientServerProtocol(test.client,test.server,lang)
            if (err!=nil)!=test.rejected {t.Fatalf("protocol %v, language %s: %v", test, lang, err)}
        }
    }
}
