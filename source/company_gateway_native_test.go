package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// This matches crates/omsi-net/src/hardware_id.rs in the pinned 0.3.47
// engine. Only the 128-bit host-specific digest is sent; the machine ID
// remains private.
func p16TestHardwareID(machine, realm string) string {
	h := sha256.New()
	_, _ = h.Write([]byte("openOMSI hardware id v2\x00"))
	_, _ = h.Write([]byte(machine))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(realm))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func TestP16HardwareIDMatchesUpstream(t *testing.T) {
	got := p16TestHardwareID(strings.Repeat("a", 32), strings.Repeat("cd", 16))
	if want := "473ef2cb406242e0d63d71382512cebc"; got != want {
		t.Fatalf("P16 host-specific hardware ID differs from upstream: got %s, want %s", got, want)
	}
}

// Uses the downloaded official executable unchanged. All content below is a
// synthetic map/bus fixture, with no commercial OMSI assets or real BCS session.
func TestCompanyGatewayOfficialRuntime(t *testing.T) {
	exe := os.Getenv("OPENOMSI_GATEWAY_TEST_SERVER")
	if exe == "" {
		t.Skip("set OPENOMSI_GATEWAY_TEST_SERVER to test an official server binary")
	}
	protocol := 6
	if value := os.Getenv("OPENOMSI_GATEWAY_TEST_PROTOCOL"); value != "" {
		var err error
		protocol, err = strconv.Atoi(value)
		if err != nil || !supportedMultiplayerProtocol(protocol) {
			t.Fatal("invalid expected runtime protocol", value)
		}
	}
	compatibility, err := checkOpenOMSICompatibility(exe, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("OPENOMSI_GATEWAY_TEST_MANAGED_PORTS") == "1" && !compatibility.ManagedPorts {
		t.Fatal("candidate must own and publish its backend ports")
	}
	root := t.TempDir()
	for _, folder := range []string{"maps/Test", "maps/Grundorf", "maps/Berlin-Spandau", "Vehicles/Test", "Vehicles/MAN_SD200", "Vehicles/MAN_SD202", "Vehicles/MAN_NL_NG", "Sceneryobjects", "Splines", "Texture", "Fonts", "Humans", "Weather", "Inputs"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(folder)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string][]byte{
		"Omsi.exe": []byte("synthetic fixture"), "envir.cfg": {},
		"maps/Grundorf/global.cfg":       []byte("[name]\nSynthetic fixture\n"),
		"maps/Berlin-Spandau/global.cfg": []byte("[name]\nSynthetic fixture\n"),
		"maps/Test/global.cfg":           []byte("[name]\nBBS test\n[map]\n0\n0\ntile_0_0.map\n"),
		"maps/Test/tile_0_0.map":         []byte("[version]\n14\n"),
		"maps/Test/tile_0_0.map.terrain": make([]byte, 3721*4),
		"Vehicles/Test/standin.bus":      []byte("[friendlyname]\nBBS\nStand-in\nTest\n[mass]\n12000\n[boundingbox]\n2.5\n12\n3\n0\n0\n1.5\n"),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	port := udp.LocalAddr().(*net.UDPAddr).Port
	udp.Close()
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	webPort := tcp.Addr().(*net.TCPAddr).Port
	tcp.Close()
	dir := t.TempDir()
	session := CompanySession{ID: "test-map", Name: "BBS test", MapName: "BBS test", MapFile: "maps/Test/global.cfg", Date: "company", ServerURL: fmt.Sprintf("http://127.0.0.1:%d", webPort), ClockToleranceSec: 180}
	profile := CompanyProfile{SchemaVersion: 1, CompanyID: "runtime-test", CompanyName: "Runtime test", OpenOMSIVersion: multiplayerGameVersion, Protocol: 6, Clock: &CompanyClock{TimeZone: "Etc/UTC"}, Sessions: []CompanySession{session}}
	if protocol == 20 {
        profile.Protocol = 20
        profile.OpenOMSIVersion = "0.3.64"
    }
    mapFiles, err := snapshotCompanyFolder(root, "maps/Test")
	if err != nil {
		t.Fatal(err)
	}
	profile.Packages = []CompanyPackage{{ID: "test-content", Name: "Synthetic map", Version: "1.0", DownloadURL: "https://example.invalid/test", Folders: []string{"maps/Test"}, Files: mapFiles}}
	profile.Sessions[0].RequiredPackages = []string{"test-content"}
	profilePath := saveTestCompany(t, dir, profile)
	configPath := filepath.Join(dir, "server.cfg")
	config := fmt.Sprintf("name = Runtime test\nport = %d\nweb_port = %d\ntraffic = 0\ntimetable = 0\npassengers = 0\ntunnel = 0\n", port, webPort)
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "runtime.log")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	t.Setenv("RUST_LOG", "info")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	ready := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- runCompanyHost(ctx, companyHostOptions{Profile: profilePath, Session: session.ID, Server: exe, Root: root, Config: configPath, Share: filepath.Join(dir, "players.json"), onReady: func() { close(ready) }}, log)
	}()
	defer func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(6 * time.Second):
			t.Error("owned official server did not stop")
		}
	}()
	select {
	case <-ready:
	case err := <-finished:
		cancel()
		finished <- err
		data, _ := os.ReadFile(logPath)
		t.Fatal("official host failed", err, string(data))
	case <-ctx.Done():
		data, _ := os.ReadFile(logPath)
		t.Fatal("official host did not become ready", string(data))
	}
	if compatibility.ManagedPorts {
		data, err := os.ReadFile(logPath)
		if err != nil || !strings.Contains(string(data), "Portas internas confirmadas pelo servidor nativo.") {
			t.Fatal("native backend ports were not accepted by the actual supervisor", err)
		}
	}
	resp, err := http.Get(session.ServerURL + "/status")
	if err != nil {
		t.Fatal(err)
	}
	var status companyHostStatus
	err = json.NewDecoder(resp.Body).Decode(&status)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || !status.FreePlayerVehicles || string(status.Vehicles) != "[]" || status.Protocol != protocol || !companyActiveWorld(status.World) {
		t.Fatal("official server not freely joinable", status, err)
	}
	t.Logf("Native map ready, server protocol %d, active world and free buses", protocol)
	if protocol == 20 {
        probe := os.Getenv("OPENOMSI_GATEWAY_TEST_P20_CLIENT")
        if probe == "" { t.Fatal("real encrypted client probe required for P20") }
        cmd := exec.CommandContext(ctx, probe, strconv.Itoa(port))
        cmd.Dir = filepath.Dir(probe)
        output, err := cmd.CombinedOutput()
        if err != nil || !bytes.Contains(output, []byte("P20 connected: two drivers")) {
            data, _ := os.ReadFile(logPath)
            t.Fatalf("P20 gateway test failed: %v\n%s\n%s", err, output, data)
        }
        t.Log(string(output))
        return
    }
    clients := make([]*net.UDPConn, 2)
	hellos := make([]string, 2)
	secrets := make([]string, 2)
	ids := make([]uint32, 2)
	nativeSession := ""
	buses := []string{"Vehicles/PrivateAlice/private.bus", "Vehicles/PrivateBob/another.bus"}
	readUntil := func(c *net.UDPConn, prefix string) []byte {
		_ = c.SetReadDeadline(time.Now().Add(4 * time.Second))
		buffer := make([]byte, companyGatewayPacketLimit+1)
		for {
			n, err := c.Read(buffer)
			if err != nil {
				t.Fatal("official datagram not received", prefix, err)
			}

			text := string(buffer[:n])
			if protocol >= 16 && strings.HasPrefix(text, "REALM|") {
				realm := strings.TrimSpace(strings.TrimPrefix(text, "REALM|"))
				if len(realm) != 32 || strings.ToLower(realm) != realm {
					t.Fatal("invalid P16 realm (expected 128-bit lowercase hex)", realm)
				}
				if _, err := hex.DecodeString(realm); err != nil {
					t.Fatal("invalid P16 realm encoding", err)
				}
				// Keep the real upstream P16 handshake: hardware ID is SHA-256
				// over the v2 domain, the private machine ID and the host realm,
				// truncated to 128 bits. It is NOT a 64-character HMAC.
				id := p16TestHardwareID(strings.Repeat("a", 32), realm)
				for i, peer := range clients {
					if peer == c {
						_, _ = c.Write([]byte(hellos[i] + "|||" + id + "|wait-v1"))
					}
				}
				continue
			}
			if strings.HasPrefix(text, "REJECT|") || strings.HasPrefix(text, "BYE|") {
				t.Fatal("official server rejected a private bus", text)
			}
			if strings.HasPrefix(text, prefix) {
				return append([]byte(nil), buffer[:n]...)
			}
		}
	}
	for i := range clients {
		c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			t.Fatal(err)
		}
		clients[i] = c
		defer c.Close()
		hello := fmt.Sprintf("HELLO|%d|-|Driver%d|%s|%s|2026-10-09|13:15:00||0|%016x", protocol, i, buses[i], session.MapFile, i+1)
		hellos[i] = hello
		_, _ = c.Write([]byte(hello))
		fields := strings.Split(string(readUntil(c, "WELCOME|")), "|")
		nativeSession = fields[3]
		ids[i] = companyGatewayID(fields[2])
		if ids[i] == 0 {
			t.Fatal(fields)
		}
		welcomeFields := 12
		if protocol >= 14 {
			welcomeFields = 13
		}
		if protocol >= 7 && (len(fields) != welcomeFields || len(fields[11]) != 32) {
			t.Fatal("native rebind secret was lost", len(fields))
		}
		if protocol >= 7 {
			secrets[i] = fields[11]
		}
		if protocol >= 14 && fields[12] != fmt.Sprintf("%016x", i+1) {
			t.Fatal("native client nonce was lost", fields[12])
		}
		info := fmt.Sprintf("INFO|%d|Driver%d|%s||810|Centro|12|2.5|0|00000000|810/Tour||", ids[i], i, buses[i])
		_, _ = c.Write([]byte(info))
		state := make([]byte, 128)
		state[0], state[1] = 0xb3, byte(protocol)
		binary.LittleEndian.PutUint16(state[2:4], uint16(ids[i]))
		state[4], state[6] = 1, 1
		_, _ = c.Write(state)
	}
	info := readUntil(clients[0], fmt.Sprintf("INFO|%d|", ids[1]))
	if !strings.Contains(string(info), "|"+buses[1]+"|") {
		t.Fatal("peer did not receive original private filename", string(info))
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, _ := os.ReadFile(logPath)
		if strings.Contains(string(data), "showing a stand-in") || strings.Contains(string(data), "a box of its size stands for it") {
			t.Log("official binary loaded the map, accepted two absent private buses, kept their real filenames for peers, and instantiated its fallback")
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("official stand-in was not instantiated", string(data))
		}
		time.Sleep(100 * time.Millisecond)
	}
	if protocol >= 7 {
		// Reconnect from a new transport address after INFO settled the peer.
		// The native host must challenge it and keep the ID only after proof.
		back, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			t.Fatal(err)
		}
		defer back.Close()
		_, _ = back.Write([]byte(hellos[0]))
		challenge := strings.TrimPrefix(string(readUntil(back, "CHALLENGE|")), "CHALLENGE|")
		_, _ = back.Write([]byte(hellos[0] + "|" + challenge + "|0000000000000000"))
		_ = readUntil(back, "CHALLENGE|") // A forged proof must not receive WELCOME.
		key, err := hex.DecodeString(secrets[0])
		if err != nil {
			t.Fatal(err)
		}
		c, err := strconv.ParseUint(challenge, 16, 64)
		if err != nil {
			t.Fatal(err)
		}
		var number [8]byte
		binary.BigEndian.PutUint64(number[:], c)
		mac := hmac.New(sha256.New, key)
		_, _ = mac.Write(number[:])
		proof := hex.EncodeToString(mac.Sum(nil)[:8])
		_, _ = back.Write([]byte(hellos[0] + "|" + challenge + "|" + proof))
		fields := strings.Split(string(readUntil(back, "WELCOME|")), "|")
		welcomeFields := 12
		if protocol >= 14 {
			welcomeFields = 13
		}
		if companyGatewayID(fields[2]) != ids[0] || len(fields) != welcomeFields || fields[11] != secrets[0] {
			t.Fatal("native reconnect identity or secret changed")
		}
		t.Logf("protocol %d native challenge rejected a forged proof and accepted the correct proof through the gateway, preserving player ID and secret", protocol)
	}
	if openOMSIBusTransfers(os.Getenv("OPENOMSI_GATEWAY_TEST_VERSION")) {
		python := os.Getenv("OPENOMSI_GATEWAY_TEST_PYTHON")
		if python == "" {
			t.Fatal("native bus transfer test requires the Python runtime harness")
		}
		cmd := exec.CommandContext(ctx, python, filepath.Join("..", "scripts", "test_company_bus_transfer.py"), session.ServerURL, nativeSession)
		result, err := cmd.CombinedOutput()
		if err != nil {
			data, _ := os.ReadFile(logPath)
			t.Fatal("official encrypted bus transfer failed", err, string(result), string(data))
		}
		t.Log(strings.TrimSpace(string(result)))
	}
	if data, err := os.ReadFile(configPath); err != nil || string(data) != config {
		t.Fatal("user config changed", err, string(data))
	}
}
