package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Release numbers are labels, not wire versions. The HTTP status of official
// releases can contain the workspace version (0.1.0) and a build identity.
// Compatibility is checked through the features used by this bridge and the
// server's network protocol instead of an exact release-number allowlist.
var openOMSIVersionPattern = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}(?:\.[0-9]{1,5})?(?:[-+][0-9A-Za-z][0-9A-Za-z.+-]{0,63})?(?: \([^()\r\n]{1,120}\))?$`)

func validOpenOMSIVersion(version string) bool {
	return !strings.ContainsFunc(version, unicode.IsControl) && openOMSIVersionPattern.MatchString(version)
}

type openOMSICompatibility struct {
	Version      string
	ManagedPorts bool
}

// 0.3.38 completed the native content-addressed bus viewer. Older servers keep
// the filename adapter and the recognised refusal; their wire protocol alone
// cannot distinguish this capability (0.3.34 through 0.3.38 all use protocol 14).
func openOMSIBusTransfers(version string) bool {
	base := strings.Fields(version)
	if len(base) == 0 || !validOpenOMSIVersion(version) {
		return false
	}
	numbers := strings.Split(strings.FieldsFunc(base[0], func(r rune) bool { return r == '-' || r == '+' })[0], ".")
	if len(numbers) != 3 && len(numbers) != 4 {
		return false
	}
	var v [3]int
	for i, number := range numbers[:3] {
		var err error
		v[i], err = strconv.Atoi(number)
		if err != nil {
			return false
		}
	}
	return v[0] > 0 || v[1] > 3 || (v[1] == 3 && v[2] >= 38)
}

var openOMSIHelpFlag = regexp.MustCompile(`(?m)^[ \t]+(?:-[A-Za-z], )?(--[a-z][a-z0-9-]*)(?:[ \t=]|$)`)

func requiredOpenOMSIFlags(dedicated, multiplayer bool) []string {
	if dedicated {
		return []string{"--root", "--server"}
	}
	flags := []string{"--root", "--map", "--bus", "--date", "--time", "--weather", "--schedule", "--line", "--tour", "--trip", "--auto-entry", "--no-menu", "--content-zip", "--driver", "--hof", "--paint", "--traffic", "--passengers", "--all", "--autostart"}
	if multiplayer {
		flags = append(flags, "--lan-join", "--lan-name")
	}
	return flags
}

func validateOpenOMSIHelp(help string, dedicated, multiplayer bool) error {
	found := map[string]bool{}
	for _, match := range openOMSIHelpFlag.FindAllStringSubmatch(help, -1) {
		found[match[1]] = true
	}
	var missing []string
	for _, flag := range requiredOpenOMSIFlags(dedicated, multiplayer) {
		if !found[flag] {
			missing = append(missing, flag)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("openOMSI does not expose required options: %s", strings.Join(missing, ", "))
	}
	return nil
}

// Keep stdout/stderr bounded even for a malformed executable. The CLI probe
// only asks for metadata: it never loads the user's map or starts a session.
type openOMSIProbeOutput struct {
	bytes.Buffer
	tooLarge bool
}

func (w *openOMSIProbeOutput) Write(p []byte) (int, error) {
	const limit = 128 << 10
	if w.Len()+len(p) > limit {
		w.tooLarge = true
		return 0, fmt.Errorf("openOMSI CLI output exceeds %d bytes", limit)
	}
	return w.Buffer.Write(p)
}

func cooperativeOpenOMSIBuild(executable string) bool {
	f, err := os.Open(executable)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 512<<20 {
		return false
	}
	marker := []byte("-coop.")
	buffer := make([]byte, 64<<10)
	var tail []byte
	for {
		n, readErr := f.Read(buffer)
		chunk := append(tail, buffer[:n]...)
		if bytes.Contains(chunk, marker) {
			return true
		}
		if readErr == io.EOF || readErr != nil {
			return false
		}
		keep := len(marker) - 1
		if len(chunk) < keep {
			keep = len(chunk)
		}
		tail = append(tail[:0], chunk[len(chunk)-keep:]...)
	}
}

func prepareOpenOMSICommand(cmd *exec.Cmd, executable string) {
	if !cooperativeOpenOMSIBuild(executable) {
		return
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	child := make([]string, 0, len(env)+3)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(name, "OMSI_NO_UPDATE") || strings.EqualFold(name, "OMSI_NO_GUARD") || strings.EqualFold(name, "OPENOMSI_BIN") || strings.EqualFold(name, "OMSI_LAUNCHER") {
			continue
		}
		child = append(child, entry)
	}
	cmd.Env = append(child, "OMSI_NO_UPDATE=1", "OMSI_NO_GUARD=1", "OPENOMSI_BIN="+executable)
	cmd.Dir = filepath.Dir(executable)
}

func runOpenOMSICLIProbe(executable, option string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, option)
	cmd.WaitDelay = time.Second
	cmd.Dir = filepath.Dir(executable)
	cmd.Env = os.Environ()
	// The upstream startup helper honors this flag and avoids allocating its own
	// console. It is scoped to this metadata command, never the user's settings.
	var env []string
	for _, entry := range cmd.Env {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(name, "OMSI_BACKGROUND") {
			env = append(env, entry)
		}
	}
	cmd.Env = append(env, "OMSI_BACKGROUND=1")
	prepareOpenOMSICommand(cmd, executable)
	prepareOpenOMSIProbe(cmd)
	var output openOMSIProbeOutput
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", fmt.Errorf("openOMSI %s did not finish within 8 seconds", option)
	}
	if output.tooLarge {
		return "", fmt.Errorf("openOMSI CLI output exceeds its size limit")
	}
	if err != nil {
		return "", fmt.Errorf("openOMSI %s failed: %w", option, err)
	}
	return output.String(), nil
}

func openOMSIPluginHostOverride(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	marker := []byte("OMSI_PLUGIN_HOST32")
	buffer := make([]byte, 32<<10)
	var tail []byte
	for {
		n, readErr := f.Read(buffer)
		chunk := append(tail, buffer[:n]...)
		if bytes.Contains(chunk, marker) {
			return true, nil
		}
		if readErr == io.EOF {
			return false, nil
		}
		if readErr != nil {
			return false, readErr
		}
		keep := len(marker) - 1
		if len(chunk) < keep {
			keep = len(chunk)
		}
		tail = append(tail[:0], chunk[len(chunk)-keep:]...)
	}
}

// Official builds log their startup banner before Clap prints its version.
// Select the exact metadata line; a log banner is not a CLI version response.
func parseOpenOMSIVersionOutput(output string) (string, error) {
	label := ""
	for _, line := range strings.Split(output, "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || !strings.EqualFold(name, "openomsi") {
			continue
		}
		value = strings.TrimSpace(value)
		if !validOpenOMSIVersion(value) || label != "" {
			return "", fmt.Errorf("openOMSI returned conflicting or invalid version metadata")
		}
		label = value
	}
	if label == "" {
		return "", fmt.Errorf("openOMSI did not return a valid CLI version description")
	}
	return label, nil
}

// These are the exact client and dedicated server bytes shipped in Bridge
// 2.2.3.4 Hotfix 2. CI runs the real CLI and gateway against these bytes. Startup
// reads the user profile even for --help, which can block for tens of seconds.
// Rehash on every use: never trust a filename, an mtime, or a cached path.
const p18GameVersion = "0.3.60.1-coop.18-candidate"
const p18GameSHA256 = "c7a7b803bc035d59e2dcbeb0d39dcdb37bdc4282c05d35a0c8aa16d4d609f9fb"
const p18GameSize = 116971008

// Exact candidate bytes from native Windows run 50512961577. The package
// builder verifies the same length and digest before testing or assembling.
const p18CandidateSHA256 = "17f6402a745099393a870f7dc8fb401820b3f352dd1c3f8e5f6d16b27138d138"
const p18CandidateSize = 116976640

// Exact 2.2.3.5.1 candidate, successful native Windows run 50550046690
// (d20a0284fb30d2abfd4af17bfb587d0dc5cd8841). Like the 2.2.3.5 game,
// it implements the native managed-port handshake. Keep both identities.
const p18MaintenanceSHA256 = "3a2e50f522e747925bc81332415f36f4d439bf867df0a6344ecb3a9589728af8"
const p18MaintenanceSize = 117023744

// P18 2.2.3.6, Windows build 51548256748. Size alone never verifies a client.
const p18AccessibilitySHA256 = "35f00b80cee0e85d77db8b8d977299cda113753499ef42b9253f19dd29368fff"
const p18AccessibilitySize = 117021696

const p18PreviousCandidateSHA256 = "5e22d41ae9600d39fde582e35d915a16cf507a9acb0a256dab8ab58dc3281717"
const p18PreviousCandidateSize = 116971008

func verifiedP18Executable(path string) bool {
	verified, _ := identifyP18Executable(path)
	return verified
}

// Only an exact executable that implements the managed-port record may
// select that startup path. Previous and custom builds keep their protocol.
func identifyP18Executable(path string) (verified, managedPorts bool) {
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != p18GameSize && st.Size() != p18CandidateSize && st.Size() != p18PreviousCandidateSize && st.Size() != p18MaintenanceSize && st.Size() != p18AccessibilitySize {
		return false, false
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, st.Size()+1))
	if err != nil || n != st.Size() {
		return false, false
	}
	digest := fmt.Sprintf("%x", h.Sum(nil))
	switch {
	case n == p18AccessibilitySize && digest == p18AccessibilitySHA256,
		n == p18CandidateSize && digest == p18CandidateSHA256,
		n == p18MaintenanceSize && digest == p18MaintenanceSHA256:
		return true, true
	case n == p18GameSize && digest == p18GameSHA256,
		n == p18PreviousCandidateSize && digest == p18PreviousCandidateSHA256:
		return true, false
	default:
		return false, false
	}
}

// The release pipeline supplies these pins only after the real Windows binary passes
// native tests. Empty/zero pins deliberately never establish P20 identity.
const p20GameVersion = "0.3.64-coop.20-candidate"
const p20GameSHA256 = "bb3dc8ce4d30aa6841f701054c08f5b4ea2ad2e8469a3a14b144d32557fed785"
const p20GameSize int64 = 120312832

func verifiedP20Executable(path string) bool {
    if p20GameSize <= 0 || len(p20GameSHA256) != 64 {return false}
    f, err := os.Open(path)
    if err != nil {return false}
    defer f.Close()
    st, err := f.Stat()
    if err != nil || !st.Mode().IsRegular() || st.Size() != p20GameSize {return false}
    h := sha256.New()
    n, err := io.Copy(h, io.LimitReader(f,st.Size()+1))
    return err == nil && n == p20GameSize && fmt.Sprintf("%x", h.Sum(nil)) == p20GameSHA256
}

func checkOpenOMSICompatibility(executable string, dedicated, multiplayer bool) (openOMSICompatibility, error) {
	var result openOMSICompatibility
	if !filepath.IsAbs(executable) {
		return result, fmt.Errorf("openOMSI compatibility check requires an absolute executable path")
	}
	st, err := os.Stat(executable)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 512<<20 {
		return result, fmt.Errorf("openOMSI executable is missing, invalid or too large: %s", executable)
	}
	if verifiedP20Executable(executable) {
        return openOMSICompatibility{Version:p20GameVersion, ManagedPorts:true}, nil
    }
    if verified, managedPorts := identifyP18Executable(executable); verified {
		return openOMSICompatibility{Version: p18GameVersion, ManagedPorts: managedPorts}, nil
	}
	help, err := runOpenOMSICLIProbe(executable, "--help")
	if err != nil {
		return result, err
	}
	if err := validateOpenOMSIHelp(help, dedicated, multiplayer); err != nil {
		return result, err
	}
	version, err := runOpenOMSICLIProbe(executable, "--version")
	if err != nil {
		return result, err
	}
	result.Version, err = parseOpenOMSIVersionOutput(version)
	if err != nil {
		return result, err
	}
	if !dedicated {
		available, err := openOMSIPluginHostOverride(executable)
		if err != nil {
			return result, err
		}
		if !available {
			return result, fmt.Errorf("openOMSI does not expose the OMSI_PLUGIN_HOST32 override required for the BBS plugin")
		}
	}
	return result, nil
}
