package main

import (
	"context"
	"io"
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type MultiplayerTrip struct{ MapName, MapFile, BusFile, Date, Start, Weather string }

type MultiplayerPlan struct {
	CompanyID, CompanyName, PlayerName string
	Session                            CompanySession
	Trip                               MultiplayerTrip
	Clock                              *CompanyClock
	BusTransfers                       bool
	AdminClock                         bool
	ClientProtocol                     int
	Language                           string
}

type companyServerStatus struct {
	Name         string          `json:"name"`
	Map          string          `json:"map"`
	Version      string          `json:"version"`
	Protocol     int             `json:"protocol"`
	Time         string          `json:"time"`
	Players      int             `json:"players"`
	MaxPlayers   int             `json:"max_players"`
	Password     bool            `json:"password"`
	Vehicles     json.RawMessage `json:"vehicles"`
	World        json.RawMessage `json:"world"`
	BusTransfers bool            `json:"bbs_bus_transfers"`
	AdminClock   bool            `json:"bbs_admin_time_authoritative"`
}

func multiplayerClock(s string) (float64, error) {
	p := strings.Split(s, ":")
	if len(p) < 2 || len(p) > 3 {
		return 0, fmt.Errorf("invalid clock: %s", s)
	}
	h, e1 := strconv.Atoi(p[0])
	m, e2 := strconv.Atoi(p[1])
	sec := 0.0
	var e3 error
	if len(p) == 3 {
		sec, e3 = strconv.ParseFloat(p[2], 64)
	}
	if e1 != nil || e2 != nil || e3 != nil || h < 0 || h > 23 || m < 0 || m > 59 || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec >= 60 {
		return 0, fmt.Errorf("invalid clock: %s", s)
	}
	return float64(h*3600+m*60) + sec, nil
}

func companyVehicleList(raw json.RawMessage) ([]string, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		var result []string
		for _, s := range strings.Split(text, ";") {
			if strings.TrimSpace(s) != "" {
				result = append(result, s)
			}
		}
		return result, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("server did not provide its vehicle list")
	}
	return list, nil
}

func readCompanyServer(ctx context.Context, client *http.Client, session CompanySession) (companyServerStatus, error) {
	var status companyServerStatus
	b, err := companyReadHTTP(ctx, client, strings.TrimRight(session.ServerURL, "/")+"/status", 128<<10)
	if err != nil {
		return status, err
	}
	if err = json.Unmarshal(b, &status); err != nil {
		return status, fmt.Errorf("server status is not valid JSON: %w", err)
	}
	return status, nil
}

func validateCompanyServer(status companyServerStatus, session CompanySession, trip MultiplayerTrip) error {
	return validateCompanyServerAt(status, session, trip, nil, time.Now())
}

func validateCompanyServerAt(status companyServerStatus, session CompanySession, trip MultiplayerTrip, clock *CompanyClock, now time.Time) error {
	if !compatibleCompanyServer(status.Version, status.Protocol) {
		return fmt.Errorf("openOMSI server compatibility check failed: %s / protocol %d; this bridge supports network protocols 6, 7, 14, 15, 16, 17, 18 and 20", status.Version, status.Protocol)
	}
	if !companyText(status.Name, 120) || companyAssetKey(status.Map) != companyAssetKey(session.MapFile) {
		return fmt.Errorf("server map differs from the company profile")
	}
	if status.Password {
		return fmt.Errorf("password-protected sessions are not supported by this development build")
	}
	if status.Players < 0 || status.MaxPlayers <= 0 || status.MaxPlayers > 128 || status.Players >= status.MaxPlayers {
		return fmt.Errorf("session is full or did not provide a valid player limit")
	}
	if clock != nil && !companyActiveWorld(status.World) {
		return fmt.Errorf("Servidor ainda sem mundo ativo. Para a sessão com relógio da empresa, aguarde SINCRONIZADO no CompanyHost antes de iniciar a viagem. / Company world is not active yet; wait for SINCRONIZADO in CompanyHost before starting the trip")
	}
	serverTime, err := multiplayerClock(status.Time)
	if err != nil {
		return err
	}
	expected := trip.Start
	if clock != nil {
		civil, e := companyNow(*clock, now)
		if e != nil {
			return e
		}
		expected = civil.Format("15:04:05")
	}
	startTime, err := multiplayerClock(expected)
	if err != nil {
		return err
	}
	gap := math.Abs(serverTime - startTime)
	if clock != nil && gap > 43200 {
		gap = 86400 - gap
	}
	// The managed HostAgent must explicitly advertise this mode *after* its
	// initial BCS synchronization. The validated game server is thereafter
	// authoritative: do not reject its legitimate admin clock change.
	if gap > float64(session.ClockToleranceSec) && !(clock != nil && status.AdminClock && companyActiveWorld(status.World)) {
		return fmt.Errorf("horário incompatível / incompatible clock: sessão %s, referência %s (limite %d s)", status.Time, expected, session.ClockToleranceSec)
	}
	return nil
}

// The launch can wake a cold dedicated server. Its complete startup budget must
// belong to this entry point, rather than a short HTTP-preflight timeout in main.
// Parent cancellation is still respected.
func prepareMultiplayerLaunch(parent context.Context, c Config, runtimeDir string, trip MultiplayerTrip, client *http.Client) (*MultiplayerPlan, []CompanyProblem, error) {
	ctx, cancel := context.WithTimeout(parent, startupTimeout)
	defer cancel()
	return prepareMultiplayer(ctx, c, runtimeDir, trip, client)
}

func prepareMultiplayer(ctx context.Context, c Config, runtimeDir string, trip MultiplayerTrip, client *http.Client) (*MultiplayerPlan, []CompanyProblem, error) {
	return prepareMultiplayerAt(ctx, c, runtimeDir, trip, client, time.Now())
}

func knownClientProtocol(executable string) int {
    if verifiedP20Executable(executable) { return 20 }
    if verifiedP18Executable(executable) { return 18 }
    return 0 // Custom builds retain the normal, runtime-discovered compatibility checks.
}

func checkClientServerProtocol(client, server int, language string) error {
    if client == 0 || client == server { return nil }
    return fmt.Errorf("%s (P%d / P%d)", localText6(language,
        "O jogo e o servidor usam protocolos diferentes. Atualize o HostAgent/servidor ou selecione um jogo compatível.",
        "The game and server use different network protocols. Update the HostAgent/server or select a compatible game.",
        "Spiel und Server nutzen unterschiedliche Netzwerkprotokolle. Aktualisiere HostAgent/Server oder wähle ein kompatibles Spiel.",
        "El juego y el servidor usan protocolos distintos. Actualiza HostAgent/servidor o selecciona un juego compatible.",
        "Le jeu et le serveur utilisent des protocoles différents. Mettez à jour HostAgent/serveur ou choisissez un jeu compatible.",
        "Игра и сервер используют разные сетевые протоколы. Обновите HostAgent/сервер или выберите совместимую игру."), client, server)
}

func prepareMultiplayerAt(ctx context.Context, c Config, runtimeDir string, trip MultiplayerTrip, client *http.Client, now time.Time) (*MultiplayerPlan, []CompanyProblem, error) {
	if !c.Multiplayer {
		return nil, nil, nil
	}
	if c.CompanyProfile == "" || c.CompanyID == "" || !companyText(c.PlayerName, 32) || strings.Contains(c.PlayerName, "|") {
		return nil, nil, fmt.Errorf("configure the company and player name in Setup option 8")
	}
	p, err := loadInstalledCompanyProfile(ctx, c, runtimeDir, client)
	if err != nil {
		return nil, nil, err
	}
	if p.CompanyID != c.CompanyID {
		return nil, nil, fmt.Errorf("the company profile identity changed; configure the company again in Setup option 8")
	}
	weatherDate := trip.Date
	if p.Clock != nil && automaticBridgeDate(c.Date) {
		civil, e := companyNow(*p.Clock, now)
		if e != nil {
			return nil, nil, e
		}
		trip.Date = civil.Format("2006-01-02")
	}
	if trip.Date != weatherDate {
		trip.Weather, _, _ = readBCSWeather(c.Root, trip.MapFile, trip.Date, now)
	}
	if _, err = time.Parse("2006-01-02", trip.Date); err != nil {
		return nil, nil, fmt.Errorf("BBS trip date is not known; configure date=YYYY-MM-DD")
	}
	if _, err = multiplayerClock(trip.Start); err != nil {
		return nil, nil, err
	}
	var candidates []CompanySession
	for _, session := range p.Sessions {
		nameMatches := strings.EqualFold(strings.TrimSpace(session.MapName), strings.TrimSpace(trip.MapName))
		fileMatches := trip.MapFile != "" && companyAssetKey(session.MapFile) == companyAssetKey(trip.MapFile)
		matches := nameMatches || fileMatches
		date := session.Date
		if date == "company" {
			civil, e := companyNow(*p.Clock, now)
			if e != nil {
				return nil, nil, e
			}
			date = civil.Format("2006-01-02")
		}
		if matches && date == trip.Date {
			candidates = append(candidates, session)
		}
	}
	if len(candidates) == 0 {
		return nil, []CompanyProblem{{p.CompanyName, "Nenhuma sessão cadastrada para este mapa e esta data. / No registered session for this map and date: " + trip.MapName + " / " + trip.Date, ""}}, nil
	}
	if p.DirectoryURL != "" {
		// One demand starts one map. Do not wake every matching legacy session.
		fmt.Println(localText(c.Language, "Aguardando o servidor automático da empresa carregar o mapa...", "Waiting for the company server to load the map...", "Warte auf die automatische Firmen-Kartensitzung..."))
		session, e := waitCompanyDirectorySession(ctx, client, p, candidates[0].ID, trip.Weather)
		if e != nil {
			return nil, nil, e
		}
		candidates = []CompanySession{session}
		now = time.Now()
	}
	type answer struct {
		status companyServerStatus
		err    error
	}
	clientProtocol := knownClientProtocol(c.OpenOMSI)
	answers := make([]answer, len(candidates))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, session := range candidates {
		wg.Add(1)
		go func(i int, session CompanySession) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				answers[i].err = ctx.Err()
				return
			}
			defer func() { <-sem }()
			answers[i].status, answers[i].err = readCompanyServer(ctx, client, session)
			if answers[i].err == nil {
				var clock *CompanyClock
				if session.Date == "company" {
					clock = p.Clock
				}
				answers[i].err = validateCompanyServerAt(answers[i].status, session, trip, clock, now)
                if answers[i].err == nil {
                    answers[i].err = checkClientServerProtocol(clientProtocol, answers[i].status.Protocol, c.Language)
                }
			}
		}(i, session)
	}
	wg.Wait()
	var unavailable []CompanyProblem
	for i, session := range candidates {
		if answers[i].err != nil {
			unavailable = append(unavailable, CompanyProblem{session.Name, answers[i].err.Error(), ""})
			continue
		}
		var clock *CompanyClock
		if session.Date == "company" {
			clock = p.Clock
		}
		return &MultiplayerPlan{CompanyID: p.CompanyID, CompanyName: p.CompanyName, PlayerName: c.PlayerName, Session: session, Trip: trip, Clock: clock, BusTransfers: answers[i].status.BusTransfers, AdminClock: answers[i].status.AdminClock && clock != nil, ClientProtocol: clientProtocol, Language: c.Language}, nil, nil
	}
	return nil, unavailable, nil
}

func recheckMultiplayer(ctx context.Context, plan *MultiplayerPlan, client *http.Client) error {
	if plan == nil {
		return nil
	}
	if plan.Clock != nil {
		civil, err := companyNow(*plan.Clock, time.Now())
		if err != nil {
			return err
		}
		if civil.Format("2006-01-02") != plan.Trip.Date {
			return fmt.Errorf("company day changed during launch; start the BBS trip again")
		}
	}
	status, err := readCompanyServer(ctx, client, plan.Session)
	if err != nil {
		return err
	}
	if err = validateCompanyServerAt(status, plan.Session, plan.Trip, plan.Clock, time.Now()); err != nil {
        return err
    }
    return checkClientServerProtocol(plan.ClientProtocol, status.Protocol, plan.Language)
}

func multiplayerArguments(plan *MultiplayerPlan) []string {
	if plan == nil {
		return nil
	}
	return []string{"--lan-join", strings.TrimRight(plan.Session.ServerURL, "/"), "--lan-name", plan.PlayerName}
}

func temporaryContentEnvironment(base []string, contentDir string) []string {
	result := make([]string, 0, len(base)+2)
	var previousContent, inputContent string
	var inputContentSet bool
	for _, entry := range base {
		key, value, _ := strings.Cut(entry, "=")
		switch {
		case strings.EqualFold(key, "OMSI_CONTENT"):
			previousContent = value
		case strings.EqualFold(key, "OMSI_INPUT_CONTENT"):
			inputContent, inputContentSet = value, true
		case strings.EqualFold(key, "OMSI_CONTENT_ZIP"):
		default:
			result = append(result, entry)
		}
	}
	// An empty input override selects the normal openOMSI profile, even though
	// OMSI_CONTENT now points at a directory that is deleted after this trip.
	if !inputContentSet {
		inputContent = previousContent
	}
	return append(result, "OMSI_CONTENT="+contentDir, "OMSI_INPUT_CONTENT="+inputContent)
}

func multiplayerEnvironment(base []string, contentDir string, transfers bool) []string {
	env := temporaryContentEnvironment(base, contentDir)
	result := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "OMSI_NO_LAN_MODS") {
			result = append(result, entry)
		}
	}
	if !transfers {
		result = append(result, "OMSI_NO_LAN_MODS=1")
	}
	return result
}

var multiplayerWorldLine = regexp.MustCompile(`LAN: taking the host's world: (\d{4}-\d{2}-\d{2}) (\d{1,2}:\d{2}:\d{2}(?:\.\d+)?) weather `)

func checkMultiplayerLog(text string, plan *MultiplayerPlan) (bool, error) {
	return checkMultiplayerLogAt(text, plan, time.Now())
}

func checkMultiplayerLogAt(text string, plan *MultiplayerPlan, now time.Time) (bool, error) {
	for _, failure := range []string{"LAN: cannot join", "LAN: cannot reach", "LAN: turned away:", "LAN: disconnected from the server:", "LAN: the session is on the host's map"} {
		if at := strings.Index(text, failure); at >= 0 {
			line := strings.SplitN(text[at:], "\n", 2)[0]
			return false, fmt.Errorf("multiplayer connection failed: %s", strings.TrimSpace(line))
		}
	}
	m := multiplayerWorldLine.FindStringSubmatch(text)
	if len(m) == 0 {
		return false, nil
	}
	if plan.Clock != nil {
		if m[1] != plan.Trip.Date {
			return false, fmt.Errorf("host date %s differs from BBS trip date %s; start the BBS trip again if the company day changed", m[1], plan.Trip.Date)
		}
		joined, e := time.Parse("2006-01-02 15:04:05", m[1]+" "+m[2])
		if e != nil {
			return false, e
		}
		expected, e := companyNow(*plan.Clock, now)
		if e != nil {
			return false, e
		}
		if expected.Format("2006-01-02") != plan.Trip.Date {
			return false, fmt.Errorf("company day changed during launch; start the BBS trip again")
		}
		if math.Abs(joined.Sub(expected).Seconds()) > float64(plan.Session.ClockToleranceSec) && !plan.AdminClock {
			return false, fmt.Errorf("host world %s differs from company clock %s", joined.Format("2006-01-02 15:04:05"), expected.Format("2006-01-02 15:04:05"))
		}
		return true, nil
	}
	if m[1] != plan.Trip.Date {
		return false, fmt.Errorf("host date %s differs from BBS trip date %s", m[1], plan.Trip.Date)
	}
	joined, err := multiplayerClock(m[2])
	if err != nil {
		return false, err
	}
	start, err := multiplayerClock(plan.Trip.Start)
	if err != nil {
		return false, err
	}
	if math.Abs(joined-start) > float64(plan.Session.ClockToleranceSec) {
		return false, fmt.Errorf("joined host clock %s differs from BBS departure %s", m[2], plan.Trip.Start)
	}
	return true, nil
}

// Track only bytes emitted by the current launch. A partial line stays
// pending so split readiness and LAN markers are never interpreted early.
type launchLogReader struct {
	offset int64
	pending string
	file os.FileInfo
}

func (r *launchLogReader) read(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil { return "", err }
	defer f.Close()
	st, err := f.Stat()
	if err != nil { return "", err }
	if st.Size() < r.offset || r.file != nil && !os.SameFile(st, r.file) {
		r.offset, r.pending = 0, ""
	}
	r.file = st
	if st.Size() == r.offset { return "", nil }
	if _, err := f.Seek(r.offset, io.SeekStart); err != nil { return "", err }
	data, err := io.ReadAll(io.LimitReader(f, 2<<20))
	if err != nil { return "", err }
	r.offset += int64(len(data))
	at := bytes.LastIndexByte(data, '\n') + 1
	if at == 0 {
		r.pending += string(data)
		if len(r.pending) > 64<<10 { r.pending = r.pending[len(r.pending)-(64<<10):] }
		return "", nil
	}
	lines := r.pending + string(data[:at])
	r.pending = string(data[at:])
	return lines, nil
}

func confirmCompanyServer(plan *MultiplayerPlan) error {
	if plan == nil { return nil }
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	client := companyHTTPClient()
	defer client.CloseIdleConnections()
	return recheckMultiplayer(ctx, plan, client)
}

type multiplayerWatch struct {
	Ready  <-chan struct{}
	Errors <-chan error
}

func watchMultiplayerLaunch(logPath string, offset int64, plan *MultiplayerPlan, done <-chan struct{}) multiplayerWatch {
	ready, failures := make(chan struct{}), make(chan error, 1)
	go func() {
		cursor := launchLogReader{offset: offset}
		deadline := time.NewTimer(startupTimeout)
		defer deadline.Stop()
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-deadline.C:
				failures <- fmt.Errorf("openOMSI did not confirm a compatible multiplayer world within %s", startupTimeout)
				return
			case <-tick.C:
				lines, err := cursor.read(logPath)
				if err != nil || lines == "" { continue }
				ok, err := checkMultiplayerLog(lines, plan)
				if err != nil {
					failures <- err
					return
				}
				if ok {
					close(ready)
					return
				}
			}
		}
	}()
	return multiplayerWatch{ready, failures}
}

