package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func managedDataDir(packageDir string) string {
	if root := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(root) {
		return filepath.Join(root, "OpenOmsi-BBS")
	}
	if root, err := os.UserConfigDir(); err == nil && filepath.IsAbs(root) {
		return filepath.Join(root, "OpenOmsi-BBS")
	}
	return filepath.Join(packageDir, "user-settings")
}

func managedCompanyCacheDir(packageDir string) string {
	return filepath.Join(managedDataDir(packageDir), "Companies")
}

func installationConfigPath(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil { abs = filepath.Clean(dir) }
	if runtime.GOOS == "windows" { abs = strings.ToLower(abs) }
	key := sha256.Sum256([]byte(filepath.ToSlash(abs)))
	return filepath.Join(managedDataDir(dir), "installations", fmt.Sprintf("%x.ini", key))
}

func readInstalledConfig(packageDir string) Config {
	c, _ := readInstalledConfigChecked(packageDir)
	return c
}

func readInstalledConfigChecked(dir string) (Config, error) {
	return readInstallationSettings(dir, true)
}

func readInstallationSettings(dir string, allowMigration bool) (Config, error) {
	// Keep migration to a freshly extracted package. Once an installation
	// has its own settings, never borrow another copy's profile on damage.
	local := defaultConfig()
	for i, path := range []string{configPath(dir), installationConfigPath(dir), filepath.Join(managedDataDir(dir), "bridge.ini")} {
		if i == 2 && !allowMigration {
			break
		}
		c, err := readConfigChecked(path)
		if os.IsNotExist(err) { continue }
		if err != nil { return local, fmt.Errorf("%s: %w", path, err) }
		if c.Root != "" && c.OpenOMSI != "" { return c, nil }
		if i == 0 {
			local = c
			if c.Root != "" || c.OpenOMSI != "" || c.Language != "" { return c, nil }
		}
		if i == 1 { return local, fmt.Errorf("incomplete installation settings in %s", path) }
	}
	return local, nil
}

func writeManagedFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".openomsi-bbs-*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func saveInstalledConfig(dir string, c Config) error {
	_, err := beginConfigSave(dir, c)
	return err
}

// The elevated helper reads bridge.ini. Stage it with the cache copies and
// allow the caller to undo the whole save if UAC or activation fails.
func beginConfigSave(dir string, c Config) (func() error, error) {
	type change struct {
		path string
		before, after []byte
		existed bool
	}
	var changes []change
	stage := func(path string, data []byte) error {
		old, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) { return err }
		if err == nil && bytes.Equal(old, data) { return nil }
		changes = append(changes, change{path, old, data, err == nil})
		return nil
	}
	local := configPath(dir)
	if old, err := os.ReadFile(local); err == nil {
		if err = stage(local+".backup", old); err != nil { return nil, err }
	} else if !os.IsNotExist(err) { return nil, err }
	data := encodeConfig(c)
	for _, p := range []string{local, installationConfigPath(dir), filepath.Join(managedDataDir(dir), "bridge.ini")} {
		if err := stage(p, data); err != nil { return nil, err }
	}
	applied := 0
	undo := func() error {
		var result error
		for applied > 0 {
			applied--
			x := changes[applied]
			current, err := os.ReadFile(x.path)
			if err == nil && !bytes.Equal(current, x.after) {
				err = fmt.Errorf("settings changed during activation: %s", x.path)
			}
			if err == nil {
				if x.existed {
					err = writeManagedFileAtomic(x.path, x.before)
				} else {
					err = os.Remove(x.path)
				}
			}
			result = errors.Join(result, err)
		}
		return result
	}
	for _, x := range changes {
		if err := writeManagedFileAtomic(x.path, x.after); err != nil {
			return nil, errors.Join(err, undo())
		}
		applied++
	}
	return undo, nil
}

func saveManagedProfile(packageDir string, p CompanyProfile) (string, error) {
	if err := validateCompanyProfile(p); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(managedCompanyCacheDir(packageDir), p.CompanyID+".json")
	if err = writeManagedFileAtomic(path, append(data, '\n')); err != nil {
		return "", err
	}
	return path, nil
}

// Import once into user settings. An administrator's local source remains a
// refresh source while available; the imported copy survives moving the ZIP.
func enrollCompany(ctx context.Context, packageDir, source, player string, c Config) (Config, *CompanyProfile, error) {
	source = strings.Trim(strings.TrimSpace(source), "\"")
	player = strings.TrimSpace(player)
	if !companyText(player, 32) || strings.Contains(player, "|") {
		return c, nil, fmt.Errorf("use um nome de 1 a 32 caracteres, sem | ou caracteres de controle")
	}
	if !strings.Contains(source, "://") && !filepath.IsAbs(source) {
		source = filepath.Join(packageDir, source)
	}
	p, err := loadCompanyProfile(ctx, source, packageDir, companyHTTPClient())
	if err != nil && !strings.Contains(source, "://") && os.IsNotExist(err) && c.CompanyID != "" && (source == c.CompanyProfileSource || source == c.CompanyProfile) {
		p, err = loadInstalledCompanyProfile(ctx, c, packageDir, companyHTTPClient())
	}
	if err != nil {
		return c, nil, err
	}
	if p.DirectoryURL != "" {
		p, err = refreshCompanyDirectoryProfile(ctx, companyHTTPClient(), p)
		if err != nil {
			return c, nil, err
		}
		source = strings.TrimRight(p.DirectoryURL, "/") + "/profile"
	}
	internal, err := saveManagedProfile(packageDir, p)
	if err != nil {
		return c, nil, err
	}
	c.Multiplayer, c.CompanyID, c.PlayerName = true, p.CompanyID, player
	c.CompanyProfile, c.CompanyProfileSource = internal, source
	return c, &p, nil
}

// Keep company identity pinned. The cache never invents hashes or adopts the
// player's installed files; every loaded administrator profile is validated.
func loadInstalledCompanyProfile(ctx context.Context, c Config, packageDir string, client *http.Client) (CompanyProfile, error) {
	source := c.CompanyProfileSource
	if source == "" {
		source = c.CompanyProfile
	}
	p, err := loadCompanyProfile(ctx, source, packageDir, client)
	if err != nil && !strings.Contains(source, "://") && os.IsNotExist(err) && companyIDPattern.MatchString(c.CompanyID) {
		p, err = loadCompanyProfile(ctx, filepath.Join(managedCompanyCacheDir(packageDir), c.CompanyID+".json"), packageDir, client)
	}
	if err != nil {
		return p, err
	}
	if p.CompanyID != c.CompanyID {
		return p, fmt.Errorf("o perfil mudou de empresa; selecione o novo perfil no menu")
	}
	if p.DirectoryURL != "" {
		if strings.Contains(source, "/rooms/") && strings.HasSuffix(source, "/profile") && source != companyDirectoryProfileLink(p) {
			return p, fmt.Errorf("o diretório mudou de endereço; confira o perfil da empresa")
		}
		if source != companyDirectoryProfileLink(p) {
			p, err = refreshCompanyDirectoryProfile(ctx, client, p)
			if err != nil {
				return p, err
			}
		}
	}
	_, err = saveManagedProfile(packageDir, p)
	return p, err
}

