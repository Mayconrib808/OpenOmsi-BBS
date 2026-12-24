package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The current BCS/BBS can launch PeDePeAdapter directly. That native mode
// does not require IFEO Registry interception. For machines with protected
// IFEO permissions, use this fallback only after the user explicitly clicked
// Save and activate and the traditional Registry transaction was rolled back.
// Preserve every unrelated BCS preference, including its original byte encoding.
const nativeFallbackBackupName = "config.cfg.bridge-before-native.bak"

func writeNativeBCSConfigAtomically(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".bridge-native-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(mode.Perm()); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// A new native BCS selection is safe only when its input follows the exact
// inspected 51-line BCS format. Never guess field offsets or rewrite encodings.
func nativeBCSFallbackBytes(data []byte, root, adapter string) ([]byte, error) {
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) ||
		bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) {
		return nil, fmt.Errorf("BCS configuration uses an unsupported Unicode BOM; keep native selection unchanged")
	}
	if !filepath.IsAbs(root) || !filepath.IsAbs(adapter) || strings.ContainsAny(adapter, "\r\n\x00") {
		return nil, fmt.Errorf("invalid native BCS adapter path")
	}
	// BCS uses ISO-8859-15. Paths that cannot be represented as ASCII are
	// deliberately left for BCS's own UI instead of silently corrupting them.
	for _, r := range adapter {
		if r > 0x7f {
			return nil, fmt.Errorf("native adapter path contains characters requiring the BCS user interface")
		}
	}
	currentRoot, _, _ := nativeBCSUpdateSelection(data)
	if !samePath(currentRoot, root) {
		return nil, fmt.Errorf("native BCS settings point to another OMSI folder")
	}
	end := []byte("\r\n")
	if !bytes.Contains(data, end) {
		end = []byte("\n")
	} else if bytes.Count(data, end) != bytes.Count(data, []byte("\n")) {
		return nil, fmt.Errorf("inconsistent BCS line endings")
	}
	lines := bytes.Split(data, end)
	if len(lines) < 51 {
		return nil, fmt.Errorf("native BCS settings lack required fields")
	}
	flag := strings.ToLower(strings.TrimSpace(string(lines[50])))
	if flag != "true" && flag != "false" {
		return nil, fmt.Errorf("native BCS mode has an unexpected value")
	}
	lines[49] = []byte(adapter)
	lines[50] = []byte("true")
	return bytes.Join(lines, end), nil
}

func enableNativeBCSFallback(dir string, c Config, checkClosed func(string) error) (bool, error) {
	adapter := filepath.Join(dir, "PeDePeAdapter")
	if !fileExists(filepath.Join(adapter, "openomsi.exe")) {
		return false, fmt.Errorf("signed PeDePeAdapter is missing")
	}
	jar, err := installedBCSJar(c.Root)
	if err != nil || jar == "" {
		return false, fmt.Errorf("BCS installation not found for native fallback: %v", err)
	}
	if checkClosed != nil {
		if err = checkClosed(jar); err != nil { return false, err }
	}
	folder, err := nativeBCSSettingsDir(jar)
	if err != nil {
		return false, err
	}
	path := filepath.Join(folder, "config.cfg")
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false, fmt.Errorf("BCS configuration unavailable or not regular: %v", err)
	}
	original, err := readBCSUpdateSettings(path)
	if err != nil {
		return false, err
	}
	updated, err := nativeBCSFallbackBytes(original, c.Root, adapter)
	if err != nil {
		return false, err
	}
	if bytes.Equal(updated, original) {
		return setupNativeSelected(dir, c), nil
	}
	backup := filepath.Join(folder, nativeFallbackBackupName)
	if prior, e := os.ReadFile(backup); e == nil {
		if !bytes.Equal(prior, original) {
			return false, fmt.Errorf("BCS native-mode backup belongs to different settings; refusing overwrite")
		}
	} else if os.IsNotExist(e) {
		f, createErr := os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if createErr != nil {
			return false, createErr
		}
		_, writeErr := f.Write(original)
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			os.Remove(backup)
			return false, fmt.Errorf("BCS native backup failed: write=%v close=%v", writeErr, closeErr)
		}
	} else {
		return false, e
	}
	if err = writeNativeBCSConfigAtomically(path, updated, st.Mode()); err != nil {
		return false, err
	}
	if !setupNativeSelected(dir, c) {
		if rollbackErr := writeNativeBCSConfigAtomically(path, original, st.Mode()); rollbackErr != nil {
			return false, fmt.Errorf("native BCS selection did not persist; rollback failed: %v", rollbackErr)
		}
		return false, fmt.Errorf("native BCS selection did not persist")
	}
	fmt.Printf("BCS native OpenOMSI integration enabled without IFEO; previous preferences backed up at %s\n", backup)
	return true, nil
}

func restoreNativeBCSFallback(dir string, c Config, checkClosed func(string) error) (bool, error) {
	jar, err := installedBCSJar(c.Root)
	if err != nil || jar == "" {
		return false, err
	}
	folder, err := nativeBCSSettingsDir(jar)
	if err != nil {
		return false, err
	}
	backup := filepath.Join(folder, nativeFallbackBackupName)
	original, err := os.ReadFile(backup)
	manual := os.IsNotExist(err)
	if err != nil && !manual { return false, err }
	path := filepath.Join(folder, "config.cfg")
	st, err := os.Lstat(path)
	if manual && os.IsNotExist(err) { return false, nil }
	if err != nil || !st.Mode().IsRegular() {
		return false, fmt.Errorf("BCS config is not a regular file: %v", err)
	}
	current, err := readBCSUpdateSettings(path)
	if err != nil { return false, err }
	root, adapter, enabled := nativeBCSUpdateSelection(current)
	if !enabled || !samePath(root, c.Root) || !samePath(adapter, filepath.Join(dir, "PeDePeAdapter")) {
		if manual { return false, nil }
		return false, fmt.Errorf("BCS native selection was changed externally; preserved its original backup")
	}
	if checkClosed != nil {
		if err = checkClosed(jar); err != nil { return false, err }
	}
	// The player may have edited unrelated preferences since activation.
	if !manual {
		if _, err = nativeBCSFallbackBytes(original, c.Root, adapter); err != nil { return false, err }
	}
	if _, err = nativeBCSFallbackBytes(current, c.Root, adapter); err != nil { return false, err }
	prior := bytes.Split(bytes.ReplaceAll(original, []byte("\r\n"), []byte("\n")), []byte("\n"))
	sep := []byte("\n")
	if bytes.Contains(current, []byte("\r\n")) { sep = []byte("\r\n") }
	lines := bytes.Split(current, sep)
	if manual {
		// No automatic fallback backup exists. Only the enable flag belongs
		// to this deactivation, so keep the manually selected adapter path.
		lines[50] = []byte("false")
	} else {
		lines[49], lines[50] = prior[49], prior[50]
	}
	expected := bytes.Join(lines, sep)
	before, err := readBCSUpdateSettings(path)
	if err != nil { return false, err }
	if !bytes.Equal(before, current) { return false, fmt.Errorf("BCS settings changed before restore") }
	if err = writeNativeBCSConfigAtomically(path, expected, st.Mode()); err != nil {
		return false, err
	}
	actual, err := readBCSUpdateSettings(path)
	if err != nil { return false, err }
	if !bytes.Equal(actual, expected) || setupNativeSelected(dir, c) {
		return false, fmt.Errorf("%s", setupText(c.Language, "native_manual"))
	}
	if manual { return true, nil }
	if err = os.Remove(backup); err != nil {
		return true, fmt.Errorf("previous BCS settings restored, but backup cleanup failed: %w", err)
	}
	return true, nil
}


