package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Compatibility fallback for packages using the old Omsi.exe interception.
// Native packages are identified from the BCS selection before this is called.
func registeredBridgeUpdateTarget(r registryAPI) (string, Config, error) {
	var found string
	var config Config
	for _, view := range []int{64, 32} {
		value, err := r.Read(view, ifeoBridge, "Debugger")
		if err != nil {
			return "", config, err
		}
		if !value.Present {
			continue
		}
		command := value.text()
		if len(command) < 2 || command[0] != '"' || command[len(command)-1] != '"' {
			return "", config, fmt.Errorf("registro da Bridge inválido")
		}
		executable := command[1 : len(command)-1]
		if !filepath.IsAbs(executable) || !strings.EqualFold(filepath.Base(executable), "OpenOMSI_BCS_Bridge.exe") || !strings.EqualFold(filepath.Base(filepath.Dir(executable)), "app") {
			return "", config, fmt.Errorf("o registro pertence a outro programa; nada foi alterado")
		}
		dir := filepath.Dir(filepath.Dir(executable))
		if found != "" && !samePath(found, dir) {
			return "", config, fmt.Errorf("há registros de instalações diferentes da Bridge; nada foi alterado")
		}
		if !fileExists(configPath(dir)) {
			return "", config, fmt.Errorf("a instalação registrada da Bridge está incompleta")
		}
		c := readConfig(configPath(dir))
		original, err := r.Read(view, ifeoBridge, "FilterFullPath")
		if err != nil {
			return "", config, err
		}
		if !filepath.IsAbs(c.Root) || !samePath(original.text(), filepath.Join(c.Root, "Omsi.exe")) {
			return "", config, fmt.Errorf("a pasta salva não corresponde à instalação registrada; nada foi alterado")
		}
		found, config = dir, c
	}
	if found == "" {
		return "", config, fmt.Errorf("não encontrei a pasta da Bridge nas configurações do BCS. Abra o Setup da instalação que deseja atualizar e confira os caminhos")
	}
	return found, config, nil
}

func bridgeUpdateBinaryAllowed(name string) bool {
	switch name {
	case "Setup.exe", "HostAgent.exe", "CompanyHost.exe", "PeDePeAdapter/openomsi.exe", "app/OpenOMSI_BCS_Bridge.exe", "app/compat/Omsi.exe", "app/compat/omsi-plugin-host32.exe":
		return true
	}
	return false
}

func readAutomaticBridgePayload(data []byte) (map[string][]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, f := range z.File {
		if !bridgeUpdateBinaryAllowed(f.Name) || out[f.Name] != nil || f.UncompressedSize64 > 16<<20 {
			return nil, fmt.Errorf("componente inesperado no atualizador")
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return nil, err
		}
		if len(b) < 2 || string(b[:2]) != "MZ" {
			return nil, fmt.Errorf("executável de atualização inválido")
		}
		out[f.Name] = b
	}
	if len(out["Setup.exe"]) == 0 || len(out["PeDePeAdapter/openomsi.exe"]) == 0 {
		return nil, fmt.Errorf("atualizador incompleto")
	}
	return out, nil
}

func automaticPlayerManifest(payload map[string]updateData) []byte {
	names := make([]string, 0, len(payload))
	for name := range payload {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("# Automatic Bridge update\n")
	for _, name := range names {
		fmt.Fprintf(&b, "%s  %s\n", payload[name].digest(), name)
	}
	return []byte(b.String())
}

func automaticBridgeBinaryManifest(payload map[string]updateData) []byte {
	binaries := map[string]updateData{}
	for name, data := range payload {
		if bridgeUpdateBinaryAllowed(name) {
			binaries[name] = data
		}
	}
	return automaticPlayerManifest(binaries)
}

// Preserve the host's attested binary while sharing the newly installed Setup
// checksum, so old host/player patch combinations remain valid in either order.
func updatedHostManifest(previous []byte, setup []byte) []byte {
	var lines []string
	for _, line := range strings.Split(string(previous), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if len(line) >= 67 && line[64:66] == "  " && line[66:] == "Setup.exe" {
			line = fmt.Sprintf("%x  Setup.exe", sha256.Sum256(setup))
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// Record the pre-update version before replacing the installed Setup.exe.
// Older versions can be identified by their existing changelog marker or the
// package's local host inventory. No network, registry or user data is required.
func previousBridgeChangelogVersion(dir string) string {
	if marker, err := os.ReadFile(filepath.Join(appDir(dir), "changelog-seen.txt")); err == nil {
		seen := strings.TrimSpace(string(marker))
		switch seen {
		case "2.2.2", "2.2.2-hotfix.1", "2.2.2-hotfix.2", "2.2.2-hotfix.3", "2.2.2.1", "2.2.2.1-hotfix.1", "2.2.2.1-hotfix.2", "2.2.2.2", "2.2.2.2-hotfix.1", "2.2.2.2-test.1", "2.2.2.2-test.2", "2.2.2.3-test.1", "2.2.2.3", "2.2.2.4", "2.2.2.4-hotfix.1",
			"2.2.2.4-hotfix.2", "2.2.2.4-hotfix.3", "2.2.2.4-hotfix.4", "2.2.2.4-hotfix.5",
			"2.2.3", "2.2.3-hotfix.1", "2.2.3-hotfix.2", "2.2.3.1", "2.2.3.1-hotfix.1",
			"2.2.3.1-hotfix.2", "2.2.3.2", "2.2.3.2-hotfix.1", "2.2.3.3", "2.2.3.3-hotfix.1", "2.2.3.4", "2.2.3.4-hotfix.1", "2.2.3.4-hotfix.2", "2.2.3.5", "2.2.3.5.1", "2.2.3.6", "2.2.3.6.1":
			return seen
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "docs", "HOST-PESSOAL-2.2.0.3.json")); err == nil {
		var m struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(raw, &m) == nil && len(m.Version) > 0 && len(m.Version) < 70 {
			// 2.2.2.1 shipped with the previous launcher and never displayed
			// its changelog. If no acknowledged marker exists, treat that
			// release as unseen so users still receive BOTH its notes and
			// the new Hotfix 1 when they update.
			if strings.TrimSpace(m.Version) == "2.2.2.1" {
				return "2.2.2-hotfix.3"
			}
			return strings.TrimSpace(m.Version)
		}
	}
	return "" // Older installs without a version marker show all known changes.
}

var automaticUpdateTrace func(string, string, error)

func traceAutomaticUpdate(dir, stage string) {
	if automaticUpdateTrace != nil {
		automaticUpdateTrace(dir, stage, nil)
	}
}

func memoryUpdatePayload(payload map[string][]byte) map[string]updateData {
	out := make(map[string]updateData, len(payload))
	for name, data := range payload {
		out[name] = updateData{bytes: data}
	}
	return out
}
func nextTripUpdateWarning(lang string) string {
	switch normalizeLanguage(lang) {
	case "es":
		return "Puente actualizado. No se pudo preparar el próximo viaje en BCS. Abre el instalador y pulsa Guardar y activar."
	case "fr":
		return "Pont mis à jour. Impossible de préparer le prochain trajet dans BCS. Ouvrez le programme et cliquez sur Enregistrer et activer."
	case "ru":
		return "Мост обновлён. Не удалось подготовить следующую поездку в BCS. Откройте Setup и нажмите «Сохранить и активировать»."
	}
	return localText(lang,
		"Bridge atualizada. Falha ao preparar a próxima viagem no BCS. Abra o Setup e use Salvar e ativar.",
		"Bridge updated. BCS trip preparation failed. Open Setup and use Save and activate.",
		"Bridge aktualisiert. Die nächste Fahrt konnte nicht vorbereitet werden. Im Setup Speichern und aktivieren wählen.")
}

func installAutomaticBridgeUpdate(dir string, c Config, payload map[string][]byte, checkClosed func(string) error) (bcsNextTripPreparation, error) {
	return installStagedBridgeUpdate(dir, c, memoryUpdatePayload(payload), checkClosed)
}
func installStagedBridgeUpdate(dir string, c Config, payload map[string]updateData, checkClosed func(string) error) (state bcsNextTripPreparation, err error) {
	traceAutomaticUpdate(dir, "install-validate-payload")
	fromVersion := previousBridgeChangelogVersion(dir)
	if len(payload) < 2 || payload["Setup.exe"].length() == 0 || payload["PeDePeAdapter/openomsi.exe"].length() == 0 {
		return state, fmt.Errorf("atualizador incompleto")
	}
	for name, data := range payload {
		if !bridgeUpdateBinaryAllowed(name) && (!coopPayloadFileAllowed(name) || bundledCoopDistribution.Files[name] != data.digest()) {
			return state, fmt.Errorf("componente inesperado no atualizador")
		}
	}

	files := map[string]updateData{}
	preservedVoiceV2 := map[string]bool{}
	obsolete := map[string]bool{}
	for name, data := range payload {
		// Respect the owner's approved Brazilian voice rebalance. The base
		// 2.2.2.4 signed package still ships its original WAV files; overwriting
		// a verified V2 user voice patch would regress audible speech again.
		// Recognize ONLY the eight exact known V2 SHA-256 digests: arbitrary
		// files never bypass the signed update integrity checks.
		if approvedPassengerVoiceV2File(dir, name) {
			preservedVoiceV2[name] = true
			continue
		}
		files[name] = data
	}
	// In P15, the standard app/server path must use the same authenticated
	// binary as the managed dynamic P15 server. Avoid a second 76 MB copy in
	// the downloaded ZIP: copy only AFTER the signed bundle is verified.
	if native, ok := payload[managedDynamicP15Server]; ok {
		files["app/server/openomsi.exe"] = native
		if steam, ok := payload["app/server-dinamico-p15/steam_api64.dll"]; ok {
			files["app/server/steam_api64.dll"] = steam
		}
	}
	// Only remove the exact previously shipped metallic clip when a new P18
	// binary is installed. User-modified audio is never removed.
	if payload["app/server-dinamico-p18/openomsi.exe"].length() > 0 {
		for _, base := range []string{bundledCoopFolder + "/programa/", "app/server-dinamico-p18/"} {
			name := base + "bcs-assets/PassengerVoices/pt-BR/ExitThanks_3.wav"
			if _, included := payload[name]; included {
				continue
			}
			path := filepath.Join(dir, filepath.FromSlash(name))
			if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() && st.Size() < 16<<20 {
				if digest, e := companyFileHash(path); e == nil && digest == "1436d630ecbf2660b441510a2481a1c1cb8a93f7b0d62b43b6f2389e842611" {
					files[name] = updateData{} // explicitly managed deletion, included in rollback
					obsolete[name] = true
				}
			}
		}
	}
	files["docs/PATCH-PLAYER-SHA256.txt"] = updateData{bytes: automaticBridgeBinaryManifest(payload)}
	// The cumulative installer carries the complete seven-file runtime. Its
	// own checksums are the new runtime inventory, even if an older package
	// lacked a component or its old manifest is missing/damaged. Source files,
	// documentation and user settings are not part of this binary update.
	completeRuntime := true
	for _, name := range []string{"Setup.exe", "HostAgent.exe", "CompanyHost.exe", "PeDePeAdapter/openomsi.exe", "app/OpenOMSI_BCS_Bridge.exe", "app/compat/Omsi.exe", "app/compat/omsi-plugin-host32.exe"} {
		if payload[name].length() == 0 {
			completeRuntime = false
		}
	}
	if completeRuntime {
		files["docs/SHA256.txt"] = updateData{bytes: automaticPlayerManifest(payload)}
	}
	if host, e := os.ReadFile(filepath.Join(dir, "docs", "PATCH-HOST-SHA256.txt")); e == nil {
		if completeRuntime {
			files["docs/PATCH-HOST-SHA256.txt"] = updateData{bytes: automaticBridgeBinaryManifest(payload)}
		} else {
			files["docs/PATCH-HOST-SHA256.txt"] = updateData{bytes: updatedHostManifestForData(host, payload)}
		}
	} else if !os.IsNotExist(e) {
		return state, e
	}

	// Back up and durably journal every replacement before changing the runtime.
	changes := make(map[string]updateChange, len(files))
	for name, data := range files {
		changes[name] = updateChange{data: data, remove: obsolete[name]}
	}
	tx, e := beginUpdateTransaction(dir, changes)
	if e != nil {
		return state, e
	}
	defer func() {
		if err != nil {
			if rollbackErr := tx.rollback(); rollbackErr != nil {
				err = fmt.Errorf("%w; recuperação pendente em %s: %v", err, tx.root, rollbackErr)
			}
		}
	}()
	if err = tx.apply(); err != nil {
		return state, err
	}

	// Verify exactly what this signed payload wrote. Do not require the old base
	// manifest to be pristine: missing/stale old files are the reason recovery
	// exists in the first place.
	traceAutomaticUpdate(dir, "install-verify-written-files")
	for name, expected := range payload {
		if preservedVoiceV2[name] {
			if !approvedPassengerVoiceV2File(dir, name) {
				return state, fmt.Errorf("a voz brasileira personalizada foi alterada durante a instalação: %s", name)
			}
			continue
		}
		equal, e := expected.matches(filepath.Join(dir, filepath.FromSlash(name)))
		if e != nil {
			return state, e
		}
		if !equal {
			return state, fmt.Errorf("falha ao confirmar componente atualizado: %s", name)
		}
	}

	if err = activateStagedDynamicHost(dir, payload); err != nil {
		return state, err
	}
	if err = tx.commit(); err != nil {
		return state, err
	}
	// Mark the source version only after all signed runtime files were written
	// and verified. This is an advisory changelog hint, never a trust check.
	if fromVersion != "" {
		if e := os.MkdirAll(appDir(dir), 0755); e == nil {
			_ = os.WriteFile(filepath.Join(appDir(dir), "changelog-from.txt"), []byte(fromVersion+"\n"), 0644)
		}
	}
	if fileExists(configPath(dir)) {
		actual, readErr := readConfigChecked(configPath(dir))
		if readErr != nil {
			state.Warning = nextTripUpdateWarning(c.Language) + "\r\n" + readErr.Error()
			return state, nil
		}
		c = actual
	}

	// BCS next-trip preparation is best-effort. A missing/moved/new BCS must not
	// roll back a successfully repaired Bridge. Setup can repair/reconfigure the
	// BCS integration after reopening.
	if filepath.IsAbs(c.Root) {
		if prepared, prepErr := prepareBCSNextTrip(c, checkClosed); prepErr == nil {
			state = prepared
		} else {
			state.Warning = nextTripUpdateWarning(c.Language) + "\r\n" + prepErr.Error()
			_ = os.MkdirAll(appDir(dir), 0755)
			if f, e := os.OpenFile(filepath.Join(appDir(dir), "setup-v1.1.3.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); e == nil {
				fmt.Fprintf(f, "automatic-next-trip-warning result=%v\r\n", prepErr)
				f.Close()
			}
		}
	}
	return state, nil
}

// updateData can refer to verified staged content without retaining an entire
// expanded cooperative bundle in memory.
type updateData struct {
	bytes []byte
	path  string
	size  int64
	sha   string
}

func (d updateData) length() int64 {
	if d.path != "" {
		return d.size
	}
	return int64(len(d.bytes))
}
func (d updateData) digest() string {
	if d.path != "" {
		return d.sha
	}
	return fmt.Sprintf("%x", sha256.Sum256(d.bytes))
}
func (d updateData) open() (io.ReadCloser, error) {
	if d.path != "" {
		return os.Open(d.path)
	}
	return io.NopCloser(bytes.NewReader(d.bytes)), nil
}
func (d updateData) write(path string) error {
	if d.path == "" {
		return writeSetupAtomic(path, d.bytes)
	}
	// Verify while copying to a sibling temporary file, before the atomic
	// replacement. A corrupted staging file never reaches the live pathname.
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".bridge-stage-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	r, err := d.open()
	if err != nil {
		f.Close()
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, d.size+1))
	r.Close()
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n != d.size || fmt.Sprintf("%x", h.Sum(nil)) != d.sha {
		return fmt.Errorf("staged update component changed")
	}
	return replaceSetupAtomicFile(f.Name(), path)
}
func (d updateData) matches(path string) (bool, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() {
		return false, fmt.Errorf("not a regular file: %s", path)
	}
	if st.Size() != d.length() {
		return false, nil
	}
	hash, err := companyFileHash(path)
	return hash == d.digest(), err
}
func (d updateData) hasMZ() bool {
	r, err := d.open()
	if err != nil {
		return false
	}
	defer r.Close()
	var header [2]byte
	_, err = io.ReadFull(r, header[:])
	return err == nil && string(header[:]) == "MZ"
}
func (d updateData) read(max int64) ([]byte, error) {
	if d.length() > max {
		return nil, fmt.Errorf("component too large")
	}
	r, err := d.open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max || int64(len(b)) != d.length() {
		return nil, fmt.Errorf("component length changed")
	}
	if d.path != "" && fmt.Sprintf("%x", sha256.Sum256(b)) != d.sha {
		return nil, fmt.Errorf("staged update component changed")
	}
	return b, nil
}

type updateChange struct {
	data   updateData
	remove bool
}
type updateJournalEntry struct {
	Path   string `json:"path"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}
type updateTransaction struct {
	dir, root string
	entries   []updateJournalEntry
	changes   map[string]updateChange
	committed bool
}

const (
	updateRollbackPrefix = ".bridge-rollback-"
	updateJournalLimit   = 8 << 20
	updateJournalEntries = 40000
)

// Journal entries are never absolute paths. Neither the installation nor
// rollback tree may contain a linked component or intermediate directory.
func checkedUpdatePath(root, name string) (string, error) {
	if name == "" || name == "." || strings.ContainsAny(name, "\\:\x00") ||
		strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || name == ".." ||
		filepath.ToSlash(filepath.Clean(filepath.FromSlash(name))) != name {
		return "", fmt.Errorf("invalid update path: %q", name)
	}
	path := filepath.Join(root, filepath.FromSlash(name))
	for parent := filepath.Dir(path); parent != filepath.Clean(root); parent = filepath.Dir(parent) {
		st, err := os.Lstat(parent)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("linked update directory: %s", parent)
		}
	}
	st, err := os.Lstat(path)
	if err == nil && !st.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file: %s", path)
	}
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return path, nil
}
func updateFileDigest(path string) (string, error) {
	digest, err := companyFileHash(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	return digest, err
}
func beginUpdateTransaction(dir string, changes map[string]updateChange) (*updateTransaction, error) {
	root, err := os.MkdirTemp(dir, updateRollbackPrefix)
	if err != nil {
		return nil, err
	}
	tx := &updateTransaction{dir: dir, root: root, changes: changes}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(root)
		}
	}()
	names := make([]string, 0, len(changes))
	for name := range changes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		path, err := checkedUpdatePath(dir, name)
		if err != nil {
			return nil, err
		}
		change := changes[name]
		before, err := updateFileDigest(path)
		if err != nil {
			return nil, err
		}
		after := ""
		if !change.remove {
			after = change.data.digest()
		}
		if before == after {
			continue
		}
		if before != "" {
			backup := filepath.Join(root, "old", filepath.FromSlash(name))
			if err := copyUpdateRollback(path, backup); err != nil {
				return nil, err
			}
			if digest, err := companyFileHash(backup); err != nil || digest != before {
				return nil, fmt.Errorf("backup changed while copying %s", name)
			}
		}
		tx.entries = append(tx.entries, updateJournalEntry{Path: name, Before: before, After: after})
	}
	journal, err := json.Marshal(tx.entries)
	if err != nil {
		return nil, err
	}
	if len(journal) > updateJournalLimit || len(tx.entries) > updateJournalEntries {
		return nil, fmt.Errorf("update journal exceeds recovery limits")
	}
	if err := writeSetupAtomic(filepath.Join(root, "pending.json"), journal); err != nil {
		return nil, err
	}
	ok = true
	return tx, nil
}
func (tx *updateTransaction) apply() error {
	for _, entry := range tx.entries {
		path, err := checkedUpdatePath(tx.dir, entry.Path)
		if err != nil {
			return err
		}
		current, err := updateFileDigest(path)
		if err != nil || current != entry.Before {
			return fmt.Errorf("update target changed: %s", entry.Path)
		}
		change := tx.changes[entry.Path]
		if change.remove {
			err = os.Remove(path)
		} else {
			err = change.data.write(path)
		}
		if err != nil {
			return err
		}
		if current, err = updateFileDigest(path); err != nil || current != entry.After {
			return fmt.Errorf("update verification failed: %s", entry.Path)
		}
	}
	return nil
}
func (tx *updateTransaction) commit() error {
	if err := writeSetupAtomic(filepath.Join(tx.root, "committed"), []byte("ok\n")); err != nil {
		return err
	}
	tx.committed = true
	// Rename before recursive cleanup so a crash cannot delete the journal
	// marker while leaving an apparently pending transaction behind.
	_ = finishUpdateTransaction(tx.root)
	return nil
}
func (tx *updateTransaction) rollback() error {
	if tx.committed {
		return nil
	}
	// Validate every entry and original before changing any file.
	for _, entry := range tx.entries {
		path, err := checkedUpdatePath(tx.dir, entry.Path)
		if err != nil {
			return err
		}
		digest, err := updateFileDigest(path)
		if err != nil {
			return err
		}
		if digest != entry.Before && digest != entry.After {
			return fmt.Errorf("file changed after update began: %s", entry.Path)
		}
		if entry.Before != "" {
			backup, err := checkedUpdatePath(tx.root, "old/"+entry.Path)
			if err != nil {
				return err
			}
			actual, err := companyFileHash(backup)
			if err != nil || actual != entry.Before {
				return fmt.Errorf("invalid rollback copy: %s", entry.Path)
			}
		}
	}
	for i := len(tx.entries) - 1; i >= 0; i-- {
		entry := tx.entries[i]
		path := filepath.Join(tx.dir, filepath.FromSlash(entry.Path))
		current, err := updateFileDigest(path)
		if err != nil {
			return err
		}
		if current == entry.Before {
			continue
		}
		if entry.Before == "" {
			err = os.Remove(path)
		} else {
			err = restoreUpdateRollback(filepath.Join(tx.root, "old", filepath.FromSlash(entry.Path)), path)
		}
		if err != nil {
			return err
		}
	}
	// Finish rollback before deleting its journal. If removal is interrupted,
	// the same rollback is idempotent on the next run.
	if err := writeSetupAtomic(filepath.Join(tx.root, "committed"), []byte("rolled back\n")); err != nil {
		return err
	}
	_ = finishUpdateTransaction(tx.root)
	return nil
}

func finishUpdateTransaction(root string) error {
	finished := filepath.Join(filepath.Dir(root), ".bridge-finished-"+strings.TrimPrefix(filepath.Base(root), updateRollbackPrefix))
	if err := os.Rename(root, finished); err != nil {
		return err
	}
	// Cleanup is best-effort; a finished directory can never be replayed.
	_ = os.RemoveAll(finished)
	return nil
}

func rollbackNameAllowed(name string, spec coopDistribution) bool {
	if bridgeUpdateBinaryAllowed(name) || spec.Files[name] != "" {
		return true
	}
	switch name {
	case "app/server/openomsi.exe", "app/server/steam_api64.dll", "docs/PATCH-PLAYER-SHA256.txt", "docs/PATCH-HOST-SHA256.txt", "docs/SHA256.txt",
		bundledCoopFolder + "/programa/bcs-assets/PassengerVoices/pt-BR/ExitThanks_3.wav",
		"app/server-dinamico-p18/bcs-assets/PassengerVoices/pt-BR/ExitThanks_3.wav":
		return true
	}
	return false
}

func readUpdateCompletionMarker(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// One byte beyond the longest valid marker is enough for rejection.
	return io.ReadAll(io.LimitReader(f, int64(len("rolled back\n")+1)))
}

// Called only under the installation's exclusive updater lock, before any
// bundle checks. Replaying an interrupted journal is deliberately idempotent.
func recoverPendingBridgeUpdates(dir string, spec coopDistribution) error {
	items, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, item := range items {
		if !strings.HasPrefix(item.Name(), updateRollbackPrefix) {
			continue
		}
		if !item.IsDir() || item.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("invalid rollback directory")
		}
		root := filepath.Join(dir, item.Name())
		marker, err := checkedUpdatePath(root, "committed")
		if err != nil {
			return err
		}
		if b, err := readUpdateCompletionMarker(marker); err == nil {
			if string(b) != "ok\n" && string(b) != "rolled back\n" {
				return fmt.Errorf("invalid rollback completion marker")
			}
			// The durable marker is authoritative. Antivirus or another
			// process holding the backup folder cannot undo a committed
			// transaction or prevent an unrelated later update.
			_ = finishUpdateTransaction(root)
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		journal, err := checkedUpdatePath(root, "pending.json")
		if err != nil {
			return err
		}
		f, err := os.Open(journal)
		if os.IsNotExist(err) {
			// The installer was interrupted while taking backups, before any
			// live replacement was possible.
			if err := os.RemoveAll(root); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(f, updateJournalLimit+1))
		f.Close()
		var entries []updateJournalEntry
		if err != nil || len(b) > updateJournalLimit || json.Unmarshal(b, &entries) != nil || len(entries) > updateJournalEntries {
			return fmt.Errorf("invalid pending update journal: %s", root)
		}
		seen := map[string]bool{}
		for _, entry := range entries {
			if !rollbackNameAllowed(entry.Path, spec) || seen[strings.ToLower(entry.Path)] ||
				(entry.Before != "" && !coopDigestValid(entry.Before)) || (entry.After != "" && !coopDigestValid(entry.After)) {
				return fmt.Errorf("invalid pending update entry: %s", entry.Path)
			}
			seen[strings.ToLower(entry.Path)] = true
		}
		tx := &updateTransaction{dir: dir, root: root, entries: entries}
		if err := tx.rollback(); err != nil {
			return fmt.Errorf("recovering %s: %w", root, err)
		}
	}
	return nil
}

func updatedHostManifestForPayload(previous []byte, payload map[string][]byte) []byte {
	return updatedHostManifestForData(previous, memoryUpdatePayload(payload))
}
func updatedHostManifestForData(previous []byte, payload map[string]updateData) []byte {
	var lines []string
	for _, line := range strings.Split(string(previous), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if len(line) >= 67 && line[64:66] == "  " {
			if b, ok := payload[line[66:]]; ok {
				line = fmt.Sprintf("%s  %s", b.digest(), line[66:])
			}
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// Stream old and installed files through a fixed-size hash/copy buffer. The new
// signed payload is the only complete runtime retained in memory.
func installedUpdateFileEquals(path string, expected []byte) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() != int64(len(expected)) {
		return false, nil
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, f); err != nil {
		return false, err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)) == fmt.Sprintf("%x", sha256.Sum256(expected)), nil
}
func copyUpdateRollback(source, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}
func restoreUpdateRollback(source, destination string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		return err
	}
	// Reuse the atomic replacement/retry policy without reading a large backup.
	f, err := os.CreateTemp(filepath.Dir(destination), ".bridge-restore-*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	in, err := os.Open(source)
	if err != nil {
		f.Close()
		return err
	}
	_, err = io.Copy(f, in)
	in.Close()
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replaceSetupAtomicFile(name, destination)
}

// The exact eight user-approved V2 WAV files, distributed as the optional
// Correcao_Vozes_PTBR_2.2.2.4_V2_mais_alta.zip. Keep them if present in an
// installed Bridge. This never trusts an arbitrary replacement or network
// download: a signed upgrade can still repair any other voice file.
var approvedPassengerVoiceV2Digests = map[string]string{
	"ExitThanks_1.wav": "55d24033269764c01f34f5e584b737182c041dd37f3eb1e0bfc3c008e7c184e8",
	"ExitThanks_2.wav": "2481870d31818cfc47ed64be63e40b7085199d7b296db73348d47acd683728fb",
	"ExitThanks_3.wav": "7f5c625b5c7ef05c484e382e072d536dde59846be6b8d5b5366bfbbef3d4199b",
	"MissedStop_1.wav": "814a84c321db0aea89ac85c63eda68c808464941c69e7df37d33e2a869066890",
	"MissedStop_2.wav": "69b509b818714030e34b7f3cb9083d1b459cd19ca37961c154302700f83206b4",
	"OpenDoor_1.wav":   "287ed8845e1d159e8659954bfcb5ec7c9e5488f2dcf864319d8efe266892628c",
	"OpenDoor_2.wav":   "18e1e2afe67216a7859f69350c33f2d30db29431f21dffa180a1bd5c55eb4372",
	"OpenDoor_3.wav":   "48aaf1808e202482cb8372800be8829235da7423aab82f9dd5c085d3101fb236",
}

// Recognize only the exact eight independently hashed, user-approved WAVs.
func approvedPassengerVoiceV2Digest(name, actualSHA256 string) bool {
	const prefix = "OpenOmsi Coop 0.3.41/programa/bcs-assets/PassengerVoices/pt-BR/"
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	part := strings.TrimPrefix(name, prefix)
	if strings.ContainsAny(part, "/\\") {
		return false
	}
	expected, ok := approvedPassengerVoiceV2Digests[part]
	return ok && expected == actualSHA256
}

func approvedPassengerVoiceV2File(dir, name string) bool {
	// Never hash or open unrelated executables in the updater's binary loop.
	// Check this fixed, exact package subtree before filesystem access.
	if !strings.HasPrefix(name, "OpenOmsi Coop 0.3.41/programa/bcs-assets/PassengerVoices/pt-BR/") {
		return false
	}
	path := filepath.Join(dir, filepath.FromSlash(name))
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > (512<<10) {
		return false
	}
	fileHash := sha256.New()
	if _, err := io.Copy(fileHash, file); err != nil {
		return false
	}
	return approvedPassengerVoiceV2Digest(name, fmt.Sprintf("%x", fileHash.Sum(nil)))
}

