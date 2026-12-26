package main

// CompanyHost supervises only the dedicated server it starts on this machine.
// The shared company profile never carries the local administration password.
import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const companyHostPollInterval = 5 * time.Second
const companyHostMaxGap = 12 * time.Hour
const companyHostClockTolerance = 90 * time.Second

// Model/region loading can pause the simulation while HTTP still serves its last clock.
const companyHostRecoveryGrace = 3 * time.Minute

var companyHostExecutableMu sync.Mutex

// BBS closes every process named openomsi.exe, including unrelated map servers.
// Keep the official executable and its resources together, but launch a verified
// copy under a dedicated name. The content hash permits updates while an older
// server is still running, without replacing that running executable.
const maxHostExecutableSize = 512 << 20

func hostExecutableDigest(r io.Reader) (string, error) {
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(r, maxHostExecutableSize+1))
	if err != nil {
		return "", err
	}
	if n == 0 || n > maxHostExecutableSize {
		return "", fmt.Errorf("invalid dedicated server executable size")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func hostExecutableMatches(path, expected string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	digest, err := hostExecutableDigest(f)
	return err == nil && digest == expected
}

func isolatedCompanyHostExecutable(server string) (string, error) {
	companyHostExecutableMu.Lock()
	defer companyHostExecutableMu.Unlock()
	source, err := os.Open(server)
	if err != nil {
		return "", err
	}
	defer source.Close()
	digest, err := hostExecutableDigest(source)
	if err != nil {
		return "", err
	}
	path := filepath.Join(filepath.Dir(server), "OpenOmsi_BBS_Dedicated_"+digest[:32]+".exe")
	if hostExecutableMatches(path, digest) {
		return path, nil
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	copy, err := os.CreateTemp(filepath.Dir(path), "dedicated-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(copy.Name())
	actual, writeErr := hostExecutableDigest(io.TeeReader(source, copy))
	if writeErr == nil && actual != digest {
		writeErr = fmt.Errorf("dedicated server changed during copy")
	}
	if writeErr == nil {
		writeErr = copy.Sync()
	}
	closeErr := copy.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := os.Rename(copy.Name(), path); err != nil {
		// Another supervisor may have installed the identical copy already.
		if hostExecutableMatches(path, digest) {
			return path, nil
		}
		return "", fmt.Errorf("cannot prepare the isolated dedicated server: %w", err)
	}
	return path, nil
}

type companyHostOptions struct {
	Profile, Session, Server, Root, Config             string
	MaxPeople                                          int
	AllowAdminTime                                     bool
	Voice, VoiceRadio, PublicServer, RequireHardwareID bool
	VoiceRange                                         int
	AdminPassword                                      string
	Share                                              string
	onReady                                            func()
	onPublicReady                                      func(string)
	onStatus                                           func(companyHostStatus, bool)
}

type companyHostStatus struct {
	Name               string          `json:"name"`
	Map                string          `json:"map"`
	Version            string          `json:"version"`
	Protocol           int             `json:"protocol"`
	Time               string          `json:"time"`
	Players            int             `json:"players"`
	MaxPlayers         int             `json:"max_players"`
	Vehicles           json.RawMessage `json:"vehicles"`
	World              json.RawMessage `json:"world"`
	FreePlayerVehicles bool            `json:"free_player_vehicles"`
}

type companyHostConfig struct {
	Text          []byte
	WebPort, Port int
	Tunnel        bool
}

func parseCompanyHostConfig(text []byte) (companyHostConfig, error) {
	var cfg companyHostConfig
	if len(text) > 1<<20 {
		return cfg, fmt.Errorf("server.cfg exceeds 1 MiB")
	}
	if bytes.Contains(text, []byte{0}) {
		return cfg, fmt.Errorf("server.cfg contains invalid binary data")
	}
	cfg.Text = append([]byte(nil), text...)
	values := map[string]string{}
	for _, line := range strings.Split(string(bytes.TrimPrefix(text, []byte{0xef, 0xbb, 0xbf})), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if found {
			values[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
		}
	}
	port := func(key string, fallback int) (int, error) {
		value, found := values[key]
		if !found {
			return fallback, nil
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 65535 {
			return 0, fmt.Errorf("server.cfg %s must be 1-65535", key)
		}
		return n, nil
	}
	var err error
	if cfg.WebPort, err = port("web_port", 27025); err != nil {
		return cfg, err
	}
	cfg.Port, err = port("port", 27015)
	cfg.Tunnel = true
	if value, exists := values["tunnel"]; exists {
		switch strings.ToLower(value) {
		case "1", "true", "yes", "on":
		default:
			cfg.Tunnel = false
		}
	}
	return cfg, err
}

// A fresh official server ZIP need not contain server.cfg. Prepare a usable
// company configuration before launching, so an initial run never opens the
// upstream default map or starts an unsupervised server just to obtain a file.
func loadCompanyHostConfig(path string, profile CompanyProfile, session CompanySession, fleet []string, civil time.Time) (companyHostConfig, bool, error) {
	text, err := os.ReadFile(path)
	created := false
	if os.IsNotExist(err) {
		base := companyHostConfig{Text: []byte("# Created by OpenOmsi + BBS. Existing configurations are preserved.\n" +
			"name = " + profile.CompanyName + "\n" +
			"motd = OpenOmsi + BBS\nweather =\ntraffic = 30\ntimetable = 1\npassengers = 1\n" +
			"port = 27015\nweb_port = 27025\nmax_players = 16\ntunnel = 1\nradius = 0\n" +
			"metar_sync = 0\nshare_positions = 0\n")}
		text = renderCompanyHostConfig(base, session, fleet, civil, "")
		file, createErr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if os.IsExist(createErr) {
			// Another host/user created it after our read. Their settings win.
			text, err = os.ReadFile(path)
		} else if createErr != nil {
			return companyHostConfig{}, false, fmt.Errorf("cannot create server.cfg at %s: %w", path, createErr)
		} else {
			_, writeErr := file.Write(text)
			if writeErr == nil {
				writeErr = file.Sync()
			}
			closeErr := file.Close()
			if writeErr == nil {
				writeErr = closeErr
			}
			if writeErr != nil {
				_ = os.Remove(path)
				return companyHostConfig{}, false, fmt.Errorf("cannot write server.cfg at %s: %w", path, writeErr)
			}
			created, err = true, nil
		}
	}
	if err != nil {
		return companyHostConfig{}, false, fmt.Errorf("cannot read server.cfg at %s: %w", path, err)
	}
	cfg, err := parseCompanyHostConfig(text)
	return cfg, created, err
}

// Preserve the owner's comments and unrelated settings. Replace every occurrence
// of controlled keys, so a later duplicate cannot silently restore real_time.
func renderCompanyHostConfig(cfg companyHostConfig, session CompanySession, fleet []string, now time.Time, password string, extra ...companyHostOptions) []byte {
	values := map[string]string{
		"map": session.MapFile, "date": now.Format("2006-01-02"),
		"time": now.Format("15:04:05"), "real_time": "0", "time_speed": "1",
		"vehicles": "", "free_player_vehicles": "1", "fallback_vehicles": strings.Join(fleet, ";"), "admin_password": password,
	}
	keys := []string{"map", "date", "time", "real_time", "time_speed", "vehicles", "free_player_vehicles", "fallback_vehicles", "admin_password"}
	// HostAgent supplies a validated voice range with all per-map controls.
	// Standalone CompanyHost has no P15 overrides; retain its server.cfg values.
	if len(extra) > 0 && extra[0].VoiceRange > 0 {
		advanced := extra[0]
		flag := func(ok bool) string {
			if ok {
				return "1"
			}
			return "0"
		}
		values["voice"] = flag(advanced.Voice)
		values["voice_radio"] = flag(advanced.VoiceRadio)
		values["voice_range"] = strconv.Itoa(advanced.VoiceRange)
		values["public_server"] = flag(advanced.PublicServer)
		values["require_hardware_id"] = flag(advanced.RequireHardwareID)
		keys = append(keys, "voice", "voice_radio", "voice_range", "public_server", "require_hardware_id")
	}
	text := cfg.Text
	if bytes.HasPrefix(text, []byte{0xef, 0xbb, 0xbf}) {
		text = text[3:]
	}
	newline := "\n"
	if bytes.Contains(text, []byte("\r\n")) {
		newline = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(string(text), "\r\n", "\n"), "\n")
	seen := map[string]bool{}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, _, found := strings.Cut(trimmed, "=")
		key = strings.TrimSpace(key)
		if value, controlled := values[key]; found && controlled {
			lines[i] = key + " = " + value
			seen[key] = true
		}
	}
	for _, key := range keys {
		if !seen[key] {
			lines = append(lines, key+" = "+values[key])
		}
	}
	return []byte(strings.TrimRight(strings.Join(lines, newline), "\r\n") + newline)
}

func companyHostFleet(profile CompanyProfile, session CompanySession) ([]string, error) {
	if len(session.Fleet) != 0 {
		return append([]string(nil), session.Fleet...), nil
	}
	packages := map[string]bool{}
	for _, id := range session.RequiredPackages {
		packages[id] = true
	}
	paths := map[string]string{}
	for _, pkg := range profile.Packages {
		if !packages[pkg.ID] {
			continue
		}
		for _, file := range pkg.Files {
			key := companyAssetKey(file.Path)
			if strings.HasPrefix(key, "vehicles/") && strings.HasSuffix(key, ".bus") {
				if strings.ContainsAny(file.Path, ";\r\n") {
					return nil, fmt.Errorf("bus path cannot contain a server.cfg fleet separator")
				}
				paths[key] = strings.ReplaceAll(file.Path, `\`, "/")
			}
		}
	}
	fleet := make([]string, 0, len(paths))
	for _, path := range paths {
		fleet = append(fleet, path)
	}
	sort.Slice(fleet, func(i, j int) bool { return companyAssetKey(fleet[i]) < companyAssetKey(fleet[j]) })
	return fleet, nil
}

func companyHostClient() *http.Client {
	return &http.Client{
		Timeout:   4 * time.Second,
		Transport: &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("local host requests cannot follow redirects")
		},
	}
}

func readCompanyHostStatus(ctx context.Context, client *http.Client, base string) (companyHostStatus, error) {
	var status companyHostStatus
	b, err := companyReadHTTP(ctx, client, base+"/status", 128<<10)
	if err != nil {
		return status, err
	}
	if err := json.Unmarshal(b, &status); err != nil {
		return status, fmt.Errorf("local server returned invalid status JSON")
	}
	return status, nil
}

func companyHostClock(s string) (float64, error) {
	p := strings.Split(s, ":")
	if len(p) < 2 || len(p) > 3 {
		return 0, fmt.Errorf("local server returned an invalid clock")
	}
	h, e1 := strconv.Atoi(p[0])
	m, e2 := strconv.Atoi(p[1])
	sec := 0.0
	var e3 error
	if len(p) == 3 {
		sec, e3 = strconv.ParseFloat(p[2], 64)
	}
	if e1 != nil || e2 != nil || e3 != nil || h < 0 || h > 23 || m < 0 || m > 59 || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec >= 60 {
		return 0, fmt.Errorf("local server returned an invalid clock")
	}
	return float64(h*3600+m*60) + sec, nil
}

func validateCompanyHostStatus(status companyHostStatus, session CompanySession, _ []string) error {
	if !compatibleCompanyServer(status.Version, status.Protocol) {
		return fmt.Errorf("local server reported %q / protocol %d; its company multiplayer capabilities are not supported", status.Version, status.Protocol)
	}
	if !companyText(status.Name, 120) || companyAssetKey(status.Map) != companyAssetKey(session.MapFile) {
		return fmt.Errorf("local server map does not match the selected company session")
	}
	if status.Players < 0 || status.MaxPlayers < 1 || status.MaxPlayers > 128 || status.Players > status.MaxPlayers {
		return fmt.Errorf("local server returned invalid player limits")
	}
	if _, err := companyHostClock(status.Time); err != nil {
		return err
	}
	var vehicles []string
	var text string
	if err := json.Unmarshal(status.Vehicles, &text); err == nil {
		for _, path := range strings.Split(text, ";") {
			if strings.TrimSpace(path) != "" {
				vehicles = append(vehicles, path)
			}
		}
	} else if err := json.Unmarshal(status.Vehicles, &vehicles); err != nil {
		return fmt.Errorf("local server did not publish its fleet")
	}
	if !status.FreePlayerVehicles {
		return fmt.Errorf("a adaptação do host não confirmou suporte a ônibus livres para o servidor %s", status.Version)
	}
	if len(vehicles) != 0 {
		return fmt.Errorf("a adaptação do host ainda publica uma lista restrita de ônibus")
	}
	return nil
}

func postCompanyHostClock(ctx context.Context, client *http.Client, base, password string, target time.Time) error {
	seconds := float64(target.Hour()*3600+target.Minute()*60+target.Second()) + float64(target.Nanosecond())/1e9
	body := fmt.Sprintf("speed 1\nclock %.3f\n", seconds)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/admin", strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-Admin-Password", password)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("local clock administration could not be reached")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("local clock administration returned HTTP %d", resp.StatusCode)
	}
	return nil
}

type companyHostMonitor struct {
	serverCivil, sampledAt time.Time
	pending                bool
	unsyncedSince          time.Time
	lastGood               time.Time
}

func companyHostEnvironment(parent []string, contentDir string, transfers bool) []string {
	var result []string
	for _, entry := range parent {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "OMSI_CONTENT") && !strings.EqualFold(key, "OMSI_CONTENT_ZIP") && !strings.EqualFold(key, "OMSI_NO_LAN_MODS") && !strings.EqualFold(key, "BBS_MANAGED_PORTS_FILE") {
			result = append(result, entry)
		}
	}
	result = append(result, "OMSI_CONTENT="+contentDir)
	if !transfers {
		result = append(result, "OMSI_NO_LAN_MODS=1")
	}
	return result
}

// Status has only HH:MM. Unwrap it against the previously observed calendar,
// never against Windows' local date. More than twelve hours cannot be resolved
// safely from this protocol, so stop instead of guessing a day.
func (m *companyHostMonitor) observe(sampledAt, target time.Time, clock string) (bool, error) {
	elapsed := sampledAt.Sub(m.sampledAt)
	wallElapsed := sampledAt.Round(0).Sub(m.sampledAt.Round(0))
	if elapsed < 0 || elapsed >= companyHostMaxGap || wallElapsed <= -companyHostMaxGap || wallElapsed >= companyHostMaxGap {
		return false, fmt.Errorf("clock monitoring was interrupted for too long; the server calendar is uncertain")
	}
	seconds, err := companyHostClock(clock)
	if err != nil {
		return false, err
	}
	expected := m.serverCivil.Add(elapsed)
	observed := time.Date(expected.Year(), expected.Month(), expected.Day(), 0, 0, 0, 0, time.UTC).Add(time.Duration(seconds * float64(time.Second)))
	if observed.Sub(expected) >= companyHostMaxGap {
		observed = observed.Add(-24 * time.Hour)
	} else if expected.Sub(observed) >= companyHostMaxGap {
		observed = observed.Add(24 * time.Hour)
	}
	gap := target.Sub(observed)
	if gap <= -companyHostMaxGap || gap >= companyHostMaxGap {
		return false, fmt.Errorf("the server calendar cannot be corrected safely without restarting")
	}
	synced := gap > -companyHostClockTolerance && gap < companyHostClockTolerance
	if m.pending && !synced {
		if m.unsyncedSince.IsZero() {
			m.unsyncedSince = sampledAt
		}
		if sampledAt.Sub(m.unsyncedSince) >= companyHostRecoveryGrace {
			return false, fmt.Errorf("the server accepted clock commands but did not synchronize; stopping the session")
		}
	} else if synced {
		m.unsyncedSince = time.Time{}
		m.lastGood = sampledAt
	}
	m.serverCivil, m.sampledAt = observed, sampledAt
	return synced, nil
}

// A privileged native openOMSI administrator may advance the dedicated server
// clock only after BCS/company time is initially synchronized. In this explicit
// opt-in mode the server is the sole time authority for every connected player;
// restarting the host restores normal BCS/company clock on startup. Without
// this option, the existing drift recovery and company sync remain unchanged.
func companyHostClockStatus(m *companyHostMonitor, adminClockUnlocked bool, sampledAt, target time.Time, raw string) (bool, error) {
	if adminClockUnlocked {
		_, err := companyHostClock(raw)
		return err == nil, err
	}
	return m.observe(sampledAt, target, raw)
}

func ensureCompanyHostPortsFree(cfg companyHostConfig) error {
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.WebPort)))
	if err != nil {
		return fmt.Errorf("web port %d is already in use; stop the previous server first", cfg.WebPort)
	}
	defer listener.Close()
	udp, err := net.ListenPacket("udp", net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.Port)))
	if err != nil {
		return fmt.Errorf("UDP port %d is already in use; stop the previous server first", cfg.Port)
	}
	return udp.Close()
}

var errCompanyBackendPortRace = errors.New("dedicated server private port was occupied during startup")

func retryCompanyBackendStartup(ctx context.Context, output io.Writer, start func(*time.Time) error) error {
	var deadline time.Time
	for attempt := 0; ; attempt++ {
		err := start(&deadline)
		if err == nil || !errors.Is(err, errCompanyBackendPortRace) || attempt >= 2 || (!deadline.IsZero() && time.Now().After(deadline)) {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		fmt.Fprintln(output, "Uma porta interna foi ocupada durante a inicialização. Tentando outra porta automaticamente...")
	}
}

func runCompanyHost(ctx context.Context, options companyHostOptions, output io.Writer) error {
	return retryCompanyBackendStartup(ctx, output, func(deadline *time.Time) error {
		return runCompanyHostOnce(ctx, options, output, deadline)
	})
}

func runCompanyHostOnce(ctx context.Context, options companyHostOptions, output io.Writer, startupDeadline *time.Time) error {
	if strings.Contains(options.Profile, "://") {
		return fmt.Errorf("host supervision requires a local company JSON file")
	}
	if !filepath.IsAbs(options.Server) || !filepath.IsAbs(options.Root) {
		return fmt.Errorf("--server and --root require absolute paths")
	}
	for _, path := range []string{options.Server, filepath.Join(options.Root, "Omsi.exe")} {
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("required executable was not found: %s", path)
		}
	}
	compatibility, err := checkOpenOMSICompatibility(options.Server, true, false)
	if err != nil {
		return err
	}
	transfers := openOMSIBusTransfers(compatibility.Version)
	fmt.Fprintf(output, "Servidor openOMSI %s verificado. Preparando o mapa.\n", compatibility.Version)
	profile, err := loadCompanyProfile(ctx, options.Profile, ".", companyHostClient())
	if err != nil {
		return err
	}
	executable, _ := os.Executable()
	sharePath, err := companyHostSharePath(options.Profile, options.Share, profile.CompanyID, filepath.Dir(executable))
	if err != nil {
		return err
	}
	var session CompanySession
	found := false
	for _, candidate := range profile.Sessions {
		if candidate.ID == options.Session {
			session, found = candidate, true
			break
		}
	}
	if !found || profile.Clock == nil || session.Date != "company" {
		return fmt.Errorf("select a session with date = company and a configured company clock")
	}
	if err := validateCompanyClock(*profile.Clock); err != nil {
		return err
	}
	fleet, err := companyHostFleet(profile, session)
	if err != nil {
		return err
	}
	if problems := checkCompanyPackages(options.Root, profile, session); len(problems) != 0 {
		return fmt.Errorf("server content differs from the company profile: %s: %s", problems[0].Name, problems[0].Detail)
	}
	if options.Config == "" {
		options.Config = filepath.Join(filepath.Dir(options.Server), "server.cfg")
	}
	options.Config, err = filepath.Abs(options.Config)
	if err != nil {
		return err
	}
	started := time.Now()
	if startupDeadline.IsZero() {
		*startupDeadline = started.Add(startupTimeout)
	} else if started.After(*startupDeadline) {
		return fmt.Errorf("o servidor não concluiu a inicialização dentro de %s", startupTimeout)
	}
	civil, err := companyNow(*profile.Clock, started)
	if err != nil {
		return err
	}
	cfg, created, err := loadCompanyHostConfig(options.Config, profile, session, fleet, civil)
	if err != nil {
		return err
	}
	if created {
		fmt.Fprintf(output, "Configuração inicial criada automaticamente: %s\n", options.Config)
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return err
	}
	password := hex.EncodeToString(secret)
	if options.AdminPassword != "" {
		password = options.AdminPassword
	}
	if len(password) < 12 || len(password) > 128 {
		return fmt.Errorf("invalid native admin password")
	}
	models, catalog, mask, err := companyGatewayFleet(options.Root, fleet, password[:min(24, len(password))])
	if err != nil {
		return err
	}
	gateway, err := newCompanyGatewayMode(ctx, cfg, session, models, catalog, mask, compatibility.ManagedPorts)
	if err != nil {
		return err
	}
	defer gateway.Close()
	gateway.filesEnabled.Store(transfers)
	gateway.adminClockAllowed.Store(options.AllowAdminTime)
	gateway.adminPassword = password
	f, err := os.CreateTemp(filepath.Dir(options.Config), "company-host-*.cfg")
	if err != nil {
		return fmt.Errorf("cannot create the private host configuration: %w", err)
	}
	privateConfig := f.Name()
	defer os.Remove(privateConfig)
	_, writeErr := f.Write(companyGatewayConfig(renderCompanyHostConfig(cfg, session, fleet, civil, password, options), gateway.backendPort, gateway.backendWebPort, models, transfers))
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	contentDir, err := os.MkdirTemp("", "openomsi-company-host-content-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(contentDir)
	parentEnvironment := os.Environ()
	childEnvironment := companyHostEnvironment(parentEnvironment, contentDir, transfers)
	portRecord := filepath.Join(contentDir, "managed-ports.txt")
	if compatibility.ManagedPorts {
		childEnvironment = append(childEnvironment, "BBS_MANAGED_PORTS_FILE="+portRecord)
	}
	if options.MaxPeople != 0 {
		profile, err := prepareCompanyHostPopulation(parentEnvironment, options.Config, options.MaxPeople)
		if err != nil {
			return err
		}
		childEnvironment = companyHostPopulationEnvironment(childEnvironment, profile)
		fmt.Fprintf(output, "Shared population: session %s, limit %d people, native settings %s\n", session.ID, options.MaxPeople, filepath.Join(profile, ".openomsi", "settings.cfg"))
	}
	serverExecutable := options.Server
	if runtime.GOOS == "windows" {
		serverExecutable, err = isolatedCompanyHostExecutable(options.Server)
		if err != nil {
			return err
		}
		fmt.Fprintf(output, "Dedicated server isolated from BBS game shutdown: %s\n", serverExecutable)
	}
	if compatibility.ManagedPorts {
		_, managedP18 := identifyP18Executable(serverExecutable)
        managed := managedP18
        if compatibility.Version == p20GameVersion {
            managed = verifiedP20Executable(serverExecutable)
        }
        if !managed {
			return fmt.Errorf("dedicated server executable does not match the managed-port build")
		}
	}
	child := exec.Command(serverExecutable, "--root", options.Root, "--server", privateConfig)
	child.Dir = filepath.Dir(options.Server)
	child.Env = childEnvironment
	tunnelOutput := newCompanyHostTunnelOutput(output)
	output = tunnelOutput
	child.Stdout, child.Stderr = output, output
	prepareCompanyHostProcess(child)
	gateway.releaseBackend()
	if err := child.Start(); err != nil {
		return fmt.Errorf("cannot start the dedicated server: %w", err)
	}
	stopChild, err := ownCompanyHostProcess(child)
	if err != nil {
		_ = child.Process.Kill()
		_ = child.Wait()
		return fmt.Errorf("cannot supervise the dedicated server: %w", err)
	}
	finished := make(chan error, 1)
	go func() { finished <- child.Wait() }()
	childExited := false
	defer func() {
		stopChild()
		if childExited {
			return
		}
		select {
		case <-finished:
			return
		default:
		}
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
		}
	}()
	base := gateway.backendWeb
	publicBase := "http://127.0.0.1:" + strconv.Itoa(gateway.webPort)
	var tunnelFailures <-chan error
	if cfg.Tunnel {
		var stopTunnel func()
		tunnelFailures, stopTunnel = startCompanyManagedTunnel(ctx, filepath.Dir(options.Server), gateway.webPort, output)
		defer stopTunnel()
	}
	client := companyHostClient()
	defer client.CloseIdleConnections()
	publicClient := companyHostClient()
	defer publicClient.CloseIdleConnections()
	var tunnelAddress, exportedAddress string
	everExported := false
	var nextShareAttempt time.Time
	shareFailureReported := false
	monitor := companyHostMonitor{serverCivil: civil, sampledAt: started}
	deadline := *startupDeadline
	ready := false
	var statusUnavailableSince time.Time
	ticker := time.NewTicker(companyHostPollInterval)
	defer ticker.Stop()
	fmt.Fprintf(output, "Servidor da empresa %s / %s iniciando. Relógio %s %+d min.\n", profile.CompanyName, session.Name, profile.Clock.TimeZone, profile.Clock.ShiftMinutes)
	fmt.Fprintln(output, "Mantenha esta janela aberta. Aguarde a confirmação de sincronização antes de iniciar a viagem no BCS.")
	if options.AllowAdminTime {
		fmt.Fprintln(output, "Modo opcional: após a sincronização inicial, o horário é administrado pelo servidor; ajustes dos admins nativos não serão desfeitos pelo sincronizador BCS.")
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-tunnelFailures:
			if !ready {
				return err
			}
			// The native world remains available locally. Restart only the
			// tunnel, and immediately stop advertising the invalid endpoint.
			fmt.Fprintf(output, "Túnel indisponível; mantendo o servidor local: %v\n", err)
			tunnelAddress, exportedAddress = "", ""
			if options.onPublicReady != nil {
				options.onPublicReady("")
			}
			tunnelFailures = nil
		case err := <-finished:
			childExited = true
			if !ready && gateway.backendPortsOccupied() {
				return fmt.Errorf("%w: %v", errCompanyBackendPortRace, err)
			}
			if err == nil {
				return fmt.Errorf("the dedicated server stopped")
			}
			return fmt.Errorf("the dedicated server stopped unexpectedly (PID %d): %w", child.Process.Pid, err)
		case sampled := <-ticker.C:
			select {
			case address := <-tunnelOutput.urls:
				if address != tunnelAddress {
					if exportedAddress != "" && exportedAddress != address {
						exportedAddress = ""
						if options.onPublicReady != nil {
							options.onPublicReady("")
						}
					}
					tunnelAddress = address
					nextShareAttempt = time.Time{}
					shareFailureReported = false
				}
			default:
			}
			if (!ready || (cfg.Tunnel && !everExported)) && sampled.After(deadline) {
				return fmt.Errorf("o servidor não concluiu o carregamento, a sincronização e a publicação do túnel dentro de %s", startupTimeout)
			}
			if compatibility.ManagedPorts && !gateway.backendBound.Load() {
				bound, err := gateway.acceptManagedBackend(portRecord, child.Process.Pid)
				if err != nil {
					return err
				}
				if !bound {
					continue
				}
				base = gateway.backendWeb
				fmt.Fprintln(output, "Portas internas confirmadas pelo servidor nativo.")
			}
			status, err := readCompanyHostStatus(ctx, client, base)
			if err != nil {
				if ready {
					if statusUnavailableSince.IsZero() {
						statusUnavailableSince = time.Now()
					}
					if time.Since(statusUnavailableSince) >= companyHostRecoveryGrace {
						return fmt.Errorf("local server status became unavailable; stopping the session")
					}
				}
				continue
			}
			statusUnavailableSince = time.Time{}
			status, err = gateway.adaptStatus(status)
			if err != nil {
				return err
			}
			if !companyActiveWorld(status.World) {
				if ready {
					return fmt.Errorf("the dedicated server stopped publishing its active world")
				}
				continue // Gateway starts before the map and server loop are loaded.
			}
			sampled = time.Now()
			target, err := companyNow(*profile.Clock, sampled)
			if err != nil {
				return err
			}
			synced, err := companyHostClockStatus(&monitor, options.AllowAdminTime && ready, sampled, target, status.Time)
			if err != nil {
				return err
			}
			if synced && monitor.pending && !ready {
				if gateway.networkProtocol() == 20 {
					if !compatibility.ManagedPorts {
						return fmt.Errorf("protocol 20 requires the managed openOMSI server")
					}
					gateway.wg.Add(1)
					go gateway.watchAdmissions(portRecord+".peers", child.Process.Pid)
				}
				ready = true
				gateway.ready.Store(true)
				if options.onReady != nil {
					options.onReady()
				}
				fmt.Fprintf(output, "SINCRONIZADO: %s. Servidor local: %s\n", target.Format("2006-01-02 15:04:05"), publicBase)
				fmt.Fprintln(output, "Ônibus livres ativos. O servidor oficial pode ser atualizado pelo caminho escolhido no HostAgent.")
				fmt.Fprintln(output, "O sincronizador continua ativo nesta janela. No mesmo PC, o perfil local continua usando o endereço local.")
				if tunnelAddress == "" {
					fmt.Fprintln(output, "Ainda aguardando o endereço HTTPS do túnel para gerar o perfil dos outros jogadores. Se o túnel estiver desativado, este servidor fica disponível pelo endereço configurado.")
				}
			}
			if !monitor.pending || !synced {
				if err := postCompanyHostClock(ctx, client, base, password, target); err != nil {
					if !ready {
						continue // A busy simulation may not yet accept administration.
					}
					if monitor.unsyncedSince.IsZero() {
						monitor.unsyncedSince = sampled
					}
					continue // observe bounds recovery; a transient request cannot kill the child.
				}
			}
			if options.onStatus != nil {
				options.onStatus(status, ready && synced)
			}
			monitor.pending = true
			// Sharing is independent of clock supervision: a slow tunnel or an
			// unwritable export cannot stop the already running local game.
			if ready && synced && tunnelAddress != "" && tunnelAddress != exportedAddress && !sampled.Before(nextShareAttempt) {
				nextShareAttempt = sampled.Add(30 * time.Second)
				shareErr := verifyCompanyHostTunnel(ctx, publicClient, tunnelAddress, status, session, fleet)
				if shareErr == nil {
					shareErr = exportCompanyHostPlayerProfile(sharePath, profile, session.ID, tunnelAddress)
				}
				if shareErr != nil {
					if !shareFailureReported {
						fmt.Fprintf(output, "Ainda não foi possível preparar o perfil para os outros jogadores: %v. O servidor local continua ativo; vou tentar novamente.\n", shareErr)
						shareFailureReported = true
					}
				} else {
					exportedAddress = tunnelAddress
					everExported = true
					if options.onPublicReady != nil {
						options.onPublicReady(tunnelAddress)
					}
					fmt.Fprintf(output, "PERFIL PARA OS JOGADORES: %s\n", sharePath)
					if profile.DirectoryURL == "" {
						fmt.Fprintln(output, "O endereço do túnel mudou. Use o agente com um diretório online para atualizar os jogadores automaticamente.")
					}
				}
			}
		}
	}
}
