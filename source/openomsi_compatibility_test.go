package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func compatibleOpenOMSIHelp(dedicated, multiplayer bool) string {
	var help strings.Builder
	help.WriteString("openOMSI\nUsage: openomsi [OPTIONS]\nOptions:\n")
	for _, flag := range requiredOpenOMSIFlags(dedicated, multiplayer) {
		help.WriteString("      " + flag + " <VALUE>\n          Description mentions --other-option\n")
	}
	return help.String()
}

func TestOpenOMSIOptionsCheckedByUseRatherThanRelease(t *testing.T) {
	for _, dedicated := range []bool{false, true} {
		for _, multiplayer := range []bool{false, true} {
			help := compatibleOpenOMSIHelp(dedicated, multiplayer)
			if err := validateOpenOMSIHelp(help, dedicated, multiplayer); err != nil {
				t.Fatal(err)
			}
			for _, flag := range requiredOpenOMSIFlags(dedicated, multiplayer) {
				// Merely mentioning an option in prose must not count as a CLI
				// option declaration, nor may --root-old count as --root.
				missing := strings.Replace(help, "      "+flag+" <VALUE>", "      "+flag+"-old <VALUE>\n          Missing option was "+flag, 1)
				if err := validateOpenOMSIHelp(missing, dedicated, multiplayer); err == nil || !strings.Contains(err.Error(), flag) {
					t.Fatalf("missing %s was accepted: %v", flag, err)
				}
			}
		}
	}
	if err := validateOpenOMSIHelp(compatibleOpenOMSIHelp(false, false), false, true); err == nil {
		t.Fatal("single-player CLI incorrectly passed the company multiplayer check")
	}
}

func TestOpenOMSIPluginHostMarkerAcrossReadBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "openomsi.exe")
	// Split the marker across the streamed read boundary, like a large PE.
	data := append(bytes.Repeat([]byte{'x'}, (32<<10)-5), []byte("OMSI_PLUGIN_HOST32")...)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if found, err := openOMSIPluginHostOverride(path); err != nil || !found {
		t.Fatal("plugin host support was missed at a read boundary", found, err)
	}
	if err := os.WriteFile(path, []byte("OMSI_PLUGIN_HOST64"), 0600); err != nil {
		t.Fatal(err)
	}
	if found, err := openOMSIPluginHostOverride(path); err != nil || found {
		t.Fatal("unsupported plugin host override was accepted", found, err)
	}
}

func TestOpenOMSIProbeOutputIsBounded(t *testing.T) {
	var output openOMSIProbeOutput
	if n, err := output.Write(bytes.Repeat([]byte{'x'}, 128<<10)); n != 128<<10 || err != nil {
		t.Fatal(n, err)
	}
	if n, err := output.Write([]byte("x")); n != 0 || err == nil || !output.tooLarge || output.Len() != 128<<10 {
		t.Fatal("oversized executable output was not bounded", n, err, output.Len())
	}
}

func TestCompanyProfilesKeepReleaseHintWithoutRestrictingPlayers(t *testing.T) {
	_, profile, _, _ := companyFixture(t)
	for _, version := range []string{"0.2.0", "0.2.11", "0.2.42", "1.0.0-beta.1"} {
		profile.OpenOMSIVersion = version
		if err := validateCompanyProfile(profile); err != nil {
			t.Fatalf("valid descriptive release %s rejected: %v", version, err)
		}
	}
	profile.Protocol = 7
	if err := validateCompanyProfile(profile); err != nil {
		t.Fatal("protocol-7 profile rejected", err)
	}
	profile.Protocol = 8
	if err := validateCompanyProfile(profile); err == nil {
		t.Fatal("an unsupported company protocol was accepted")
	}
	profile.Protocol = multiplayerProtocol
	profile.OpenOMSIVersion = "anything"
	if err := validateCompanyProfile(profile); err == nil {
		t.Fatal("malformed descriptive version was accepted")
	}
}

func TestOfficialCLIVersionWithStartupLog(t *testing.T) {
	output := "[2026-10-07T09:03:54Z INFO  openomsi_game] openOMSI 0.2.0, build 538ad31 2026-10-05 23:39\nopenomsi 0.2.0\n"
	got, err := parseOpenOMSIVersionOutput(output)
	if err != nil || got != "0.2.0" {
		t.Fatal(got, err)
	}
	got, err = parseOpenOMSIVersionOutput("openomsi 0.2.11\r\n")
	if err != nil || got != "0.2.11" {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"", "[INFO] openOMSI 0.2.0, build 538ad31", "openomsi bogus", "openomsi 0.2.0\nopenomsi 0.2.11", "openomsi 0.2.0\x1b"} {
		if _, err := parseOpenOMSIVersionOutput(bad); err == nil {
			t.Fatal("invalid metadata accepted", bad)
		}
	}
}

// CI exercises both the full, original CLI contract and the content-bound
// route with the exact immutable binary downloaded from the signed channel.
func TestP18StartupContract(t *testing.T) {
	path := os.Getenv("BRIDGE_VERIFY_P18")
	if path == "" {
		t.Skip("requires the signed Windows P18 package")
	}
	if !verifiedP18Executable(path) {
		t.Fatal("unrecognized P18 package")
	}
	help, err := runOpenOMSICLIProbe(path, "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, dedicated := range []bool{true, false} {
		if err := validateOpenOMSIHelp(help, dedicated, !dedicated); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			result, err := checkOpenOMSICompatibility(path, dedicated, !dedicated)
			if err != nil || result.Version != p18GameVersion || !openOMSIBusTransfers(result.Version) {
				t.Fatal(result, err)
			}
		}
	}
	version, err := runOpenOMSICLIProbe(path, "--version")
	if err != nil {
		t.Fatal(err)
	}
	v, err := parseOpenOMSIVersionOutput(version)
	if err != nil || v != p18GameVersion {
		t.Fatal(v, err)
	}
	if ok, err := openOMSIPluginHostOverride(path); !ok || err != nil {
		t.Fatal("missing BCS plugin support", err)
	}
	t.Log("P18 server and client flags, version and BCS support confirmed")
}

func TestP18StartupWithoutExecutingGame(t *testing.T) {
	path := os.Getenv("BRIDGE_CHECK_BYTES")
	if path == "" {
		t.Skip("requires signed P18 bytes")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	game := filepath.Join(t.TempDir(), "openomsi.exe")
	// A non-executable copy on Linux makes a stray --help launch fail.
	if err := os.WriteFile(game, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, dedicated := range []bool{true, false, true} {
		r, e := checkOpenOMSICompatibility(game, dedicated, !dedicated)
		if e != nil || r.Version != p18GameVersion {
			t.Fatal(r, e)
		}
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(game, data, 0600); err != nil {
		t.Fatal(err)
	}
	if verifiedP18Executable(game) {
		t.Fatal("changed bytes recognized at same path")
	}
}

func TestP18CandidateLengthDoesNotEstablishIdentity(t *testing.T) {
	for _, size := range []int64{p18GameSize, p18PreviousCandidateSize, p18CandidateSize, p18MaintenanceSize, p18AccessibilitySize} {
		path := filepath.Join(t.TempDir(), "openomsi.exe")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(size); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if verified, managed := identifyP18Executable(path); verified || managed {
			t.Fatalf("file length %d alone must not establish native identity", size)
		}
	}
}

func TestP20StartupContract(t *testing.T) {
	path := os.Getenv("BRIDGE_VERIFY_P20")
	if path == "" {
		t.Skip("requires the signed Windows P20 package")
	}
	if !verifiedP20Executable(path) {
		t.Fatal("unrecognized P20 package")
	}
	help, err := runOpenOMSICLIProbe(path, "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, dedicated := range []bool{true, false} {
		if err := validateOpenOMSIHelp(help, dedicated, !dedicated); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			result, err := checkOpenOMSICompatibility(path, dedicated, !dedicated)
			if err != nil || result.Version != p20GameVersion || !result.ManagedPorts || !openOMSIBusTransfers(result.Version) {
				t.Fatal(result, err)
			}
		}
	}
	version, err := runOpenOMSICLIProbe(path, "--version")
	if err != nil {
		t.Fatal(err)
	}
	v, err := parseOpenOMSIVersionOutput(version)
	if err != nil || v != p20GameVersion {
		t.Fatal(v, err)
	}
	if ok, err := openOMSIPluginHostOverride(path); !ok || err != nil {
		t.Fatal("missing BCS plugin support", err)
	}
	t.Log("P20 server and client flags, version and BCS support confirmed")
}

func TestP20StartupWithoutExecutingGame(t *testing.T) {
	path := os.Getenv("BRIDGE_P20_CHECK_BYTES")
	if path == "" {
		t.Skip("requires signed P20 bytes")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	game := filepath.Join(t.TempDir(), "openomsi.exe")
	// A non-executable copy on Linux makes a stray --help launch fail.
	if err := os.WriteFile(game, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, dedicated := range []bool{true, false, true} {
		r, e := checkOpenOMSICompatibility(game, dedicated, !dedicated)
		if e != nil || r.Version != p20GameVersion || !r.ManagedPorts {
			t.Fatal(r, e)
		}
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(game, data, 0600); err != nil {
		t.Fatal(err)
	}
	if verifiedP20Executable(game) {
		t.Fatal("changed bytes recognized at same path")
	}
}

