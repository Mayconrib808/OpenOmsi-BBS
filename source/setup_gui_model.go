package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Convert the form without replacing settings that the graphical form does not
// expose. Validation of the actual simulator files still uses validateConfig.
func setupFormConfig(previous Config, root, executable, player string, multiplayer bool) (Config, error) {
	c := previous
	var err error
	if c.Root, err = cleanInputPath(root); err != nil {
		return previous, fmt.Errorf(setupText(c.Language, "form_root"), err)
	}
	if c.OpenOMSI, err = cleanInputPath(executable); err != nil {
		return previous, fmt.Errorf(setupText(c.Language, "form_exe"), err)
	}
	c.OpenOMSI = resolveOpenOMSIExecutable(c.OpenOMSI)
	c.Language = normalizeLanguage(c.Language)
	c.Multiplayer = multiplayer
	c.PlayerName = strings.TrimSpace(player)
	if multiplayer && (!companyText(c.PlayerName, 32) || strings.Contains(c.PlayerName, "|")) {
		return previous, fmt.Errorf("%s", setupText(c.Language, "form_name"))
	}
	return c, nil
}
func setupFormProfileSource(c Config) string {
	if c.CompanyProfileSource != "" {
		return c.CompanyProfileSource
	}
	return c.CompanyProfile
}
func setupRegistryState(dir string, c Config, r registryAPI) (string, error) {
	active := 0
	other := false
	for _, view := range []int{64, 32} {
		debugger, err := r.Read(view, ifeoBridge, "Debugger")
		if err != nil {
			return "", err
		}
		filter, err := r.Read(view, ifeoParent, "UseFilter")
		if err != nil {
			return "", err
		}
		original, err := r.Read(view, ifeoBridge, "FilterFullPath")
		if err != nil {
			return "", err
		}
		n, valid := filter.number()
		if debugger.Present && debugger.text() != "\""+bridgePath(dir)+"\"" {
			other = true
		}
		if debugger.text() == "\""+bridgePath(dir)+"\"" && samePath(original.text(), filepath.Join(c.Root, "Omsi.exe")) && valid && n == 1 {
			active++
		}
	}
	state := setupText(c.Language, "state_inactive")
	if active == 2 {
		state = setupText(c.Language, "state_active")
	} else if active != 0 {
		state = setupText(c.Language, "state_incomplete")
	} else if other {
		state = setupText(c.Language, "state_older")
	}
	if c.Multiplayer {
		state += "\r\nMultiplayer: " + c.CompanyID + " / " + c.PlayerName
	} else {
		state += setupText(c.Language, "state_no_company")
	}
	return state, nil
}

func setupNativeSelected(dir string, c Config) bool {
	jar, err := selectedNativeJar(dir, c)
	return err == nil && jar != ""
}

func selectedNativeJar(dir string, c Config) (string, error) {
	if c.Root == "" { return "", nil }
	jar, err := installedBCSJar(c.Root)
	if err != nil || jar == "" {
		return "", err
	}
	settings, err := nativeBCSSettingsDir(jar)
	if err != nil {
		return "", err
	}
	data, err := readBCSUpdateSettings(filepath.Join(settings, "config.cfg"))
	if os.IsNotExist(err) { return "", nil }
	if err != nil { return "", err }
	root, adapter, enabled := nativeBCSUpdateSelection(data)
	if enabled && samePath(root, c.Root) && samePath(adapter, filepath.Join(dir, "PeDePeAdapter")) {
		return jar, nil
	}
	return "", nil
}

// Status checks the same file set as activation, but leaves hashing and
// signature checks to the installer and the activation gate.
func setupRuntimePresent(dir string, c Config) bool {
	names, coop := activationRuntimeFiles(bundledCoopDistribution.Prefix)
	if bundledCoopDistribution.FullPaths && signedCumulativePrefix(bundledCoopDistribution.Prefix) {
		names = append(names, coop...)
	}
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 { return false }
	}
	if c.Root == "" && c.OpenOMSI == "" { return true }
	return filepath.IsAbs(c.Root) && fileExists(filepath.Join(c.Root, "Omsi.exe")) &&
		filepath.IsAbs(c.OpenOMSI) && fileExists(c.OpenOMSI)
}

// Report the integration BCS actually uses, including next-trip preparation.
func setupCurrentState(dir string, c Config, r registryAPI) (string, error) {
	jar, err := selectedNativeJar(dir, c)
	if err != nil { return "", err }
	if jar == "" { return setupRegistryState(dir, c, r) }
	logger, err := bcsLoggerBytes(jar)
	if err != nil {
		if errors.Is(err, errBCSObserverUnavailable) {
			return setupNativeActivationState(c, false), nil
		}
		return "", err
	}
	prepared := bcsLoggerInstalled(logger)
	return setupNativeActivationState(c, prepared), nil
}
func setupNativeActivationState(c Config, prepared bool) string {
	state := setupText(c.Language, "state_native")
	if prepared {
		state = setupText(c.Language, "state_prepared")
	}
	if c.Multiplayer {
		state += "\r\nMultiplayer: " + c.CompanyID + " / " + c.PlayerName
	}
	return state
}

// Archive managers may unpack an entire tree behind the user's back. Only
// reject their scratch paths inside TEMP, not ordinary extracted folders.
func setupNeedsExtraction(dir, temp string) bool {
	rel, err := filepath.Rel(temp, dir)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		for _, part := range strings.Split(strings.ToLower(filepath.ToSlash(rel)), "/") {
			if strings.HasPrefix(part, "rar$ex") || strings.HasPrefix(part, "rar$di") ||
				(strings.HasPrefix(part, "7z") && (strings.HasSuffix(part, ".tmp") ||
					strings.HasPrefix(part, "7zo") && strings.HasSuffix(part, ".temp"))) ||
				(strings.HasPrefix(part, "temp") || strings.Contains(part, "_")) &&
					(strings.Contains(part, ".zip") || strings.Contains(part, ".rar") || strings.Contains(part, ".7z")) {
				return true
			}
		}
	}
	// Keep repair available when only part of an existing install survives.
	for _, p := range []string{appDir(dir), filepath.Join(dir, "PeDePeAdapter"),
		filepath.Join(dir, bundledCoopFolder), filepath.Join(dir, "docs", "SHA256.txt")} {
		if st, err := os.Stat(p); err == nil {
			if filepath.Base(p) == "SHA256.txt" {
				if st.Mode().IsRegular() { return false }
			} else if st.IsDir() { return false }
		}
	}
	return true
}
