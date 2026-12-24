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
		return previous, fmt.Errorf(localText(c.Language, "Escolha a pasta do OMSI 2: %w", "Choose the OMSI 2 folder: %w", "Wähle den OMSI-2-Ordner: %w"), err)
	}
	if c.OpenOMSI, err = cleanInputPath(executable); err != nil {
		return previous, fmt.Errorf(localText(c.Language, "Escolha o executável do OpenOMSI: %w", "Choose the OpenOMSI executable: %w", "Wähle die OpenOMSI-Programmdatei: %w"), err)
	}
	c.OpenOMSI = resolveOpenOMSIExecutable(c.OpenOMSI)
	c.Language = normalizeLanguage(c.Language)
	c.Multiplayer = multiplayer
	c.PlayerName = strings.TrimSpace(player)
	if multiplayer && (!companyText(c.PlayerName, 32) || strings.Contains(c.PlayerName, "|")) {
		return previous, fmt.Errorf("%s", localText(c.Language, "Seu nome no multiplayer deve ter de 1 a 32 caracteres, sem | ou caracteres de controle.", "Your multiplayer name must have 1 to 32 characters, without | or control characters.", "Dein Multiplayer-Name muss 1 bis 32 Zeichen lang sein, ohne | oder Steuerzeichen."))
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
	state := localText(c.Language, "Ponte desativada. Salve e ative para iniciar suas viagens pelo BCS.", "Bridge inactive. Save and activate to start your trips from BCS/BBS.", "Bridge deaktiviert. Speichern und aktivieren, um Fahrten über BBS zu starten.")
	if active == 2 {
		state = localText(c.Language, "Ponte ativada. Abra o BCS e inicie sua viagem normalmente.", "Bridge active. Open BCS/BBS and start your trip normally.", "Bridge aktiviert. Öffne BBS und starte deine Fahrt wie gewohnt.")
	} else if active != 0 {
		state = localText(c.Language, "Ativação incompleta. Feche o jogo e use Salvar e ativar.", "Activation incomplete. Close the game and use Save and activate.", "Aktivierung unvollständig. Spiel schließen und Speichern / aktivieren wählen.")
	} else if other {
		state = localText(c.Language, "Uma versão anterior da ponte está ativada. Use Salvar e ativar para atualizar.", "An earlier bridge package is active. Use Save and activate to update.", "Ein früheres Bridge-Paket ist aktiviert. Zum Aktualisieren Speichern / aktivieren wählen.")
	}
	if c.Multiplayer {
		state += "\r\nMultiplayer: " + c.CompanyID + " / " + c.PlayerName
	} else {
		state += localText(c.Language, "\r\nMultiplayer da empresa desativado.", "\r\nCompany multiplayer disabled.", "\r\nFirmen-Multiplayer deaktiviert.")
	}
	return state, nil
}

func setupNativeSelected(dir string, c Config) bool {
	jar, err := installedBCSJar(c.Root)
	if err != nil || jar == "" {
		return false
	}
	settings, err := nativeBCSSettingsDir(jar)
	if err != nil {
		return false
	}
	data, err := readBCSUpdateSettings(filepath.Join(settings, "config.cfg"))
	if err != nil {
		return false
	}
	root, adapter, enabled := nativeBCSUpdateSelection(data)
	return enabled && samePath(root, c.Root) && samePath(adapter, filepath.Join(dir, "PeDePeAdapter"))
}

// Report the integration BCS actually uses, including next-trip preparation.
func setupCurrentState(dir string, c Config, r registryAPI) (string, error) {
	if !setupNativeSelected(dir, c) {
		return setupRegistryState(dir, c, r)
	}
	jar, err := installedBCSJar(c.Root)
	if err != nil {
		return "", err
	}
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
	state := localText(c.Language,
		"Ponte ativada via PeDePeAdapter. Abra o BCS normalmente.",
		"Bridge active via PeDePeAdapter. Open BCS normally.",
		"Bridge über PeDePeAdapter aktiviert. BBS normal öffnen.")
	if prepared {
		state = localText(c.Language,
			"Ponte ativada via PeDePeAdapter. Próxima viagem preparada. Abra o BCS normalmente.",
			"Bridge active via PeDePeAdapter. Next-trip integration ready. Open BCS normally.",
			"Bridge über PeDePeAdapter aktiviert. Nächste Fahrt vorbereitet. BBS normal öffnen.")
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
				strings.HasPrefix(part, "7zo") || strings.HasPrefix(part, "7ze") ||
				(strings.HasPrefix(part, "7z") && strings.HasSuffix(part, ".tmp")) ||
				(strings.HasPrefix(part, "temp") || strings.Contains(part, "_")) &&
					(strings.Contains(part, ".zip") || strings.Contains(part, ".rar") || strings.Contains(part, ".7z")) {
				return true
			}
		}
	}
	// Keep repair available when only part of an existing install survives.
	for _, p := range []string{appDir(dir), filepath.Join(dir, "PeDePeAdapter"),
		filepath.Join(dir, bundledCoopFolder), filepath.Join(dir, "docs", "SHA256.txt")} {
		if st, e := os.Stat(p); e == nil && (st.IsDir() || st.Mode().IsRegular() && filepath.Base(p) == "SHA256.txt") {
			return false
		}
	}
	return true
}

func setupDefaultLanguage(id uintptr) string {
	switch id & 0x3ff {
	case 7:
		return "de"
	case 9:
		return "en"
	case 10:
		return "es"
	case 12:
		return "fr"
	case 25:
		return "ru"
	default:
		return "pt"
	}
}
