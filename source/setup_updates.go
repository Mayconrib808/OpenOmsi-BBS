package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Set only when packaging a release for the deployed distribution service.
// The player never receives a publication credential or the signing seed.
var bridgeUpdateOrigin = ""
var bridgeUpdateSequence = "2026101101"

const bridgeUpdatePublicKey = "5xKCV4uIoc9e0/sGeF9s9+cd5m5rwPOdyqslWqxPRrs="
const updateDownloadLimit int64 = 64 << 20

var errUpdateNotConfigured = errors.New("update distribution not configured")

type bridgeRelease struct {
	Schema    int               `json:"schema"`
	Sequence  uint64            `json:"sequence"`
	Version   string            `json:"version"`
	Notes     map[string]string `json:"notes"`
	Installer bridgeReleaseFile `json:"installer"`
}
type bridgeReleaseFile struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
type bridgeReleaseEnvelope struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

func bridgeReleaseSequence() uint64 {
	n, _ := strconv.ParseUint(bridgeUpdateSequence, 10, 64)
	return n
}

func updateOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, fmt.Errorf("invalid HTTPS distribution address")
	}
	u.Path = ""
	return u, nil
}

func decodeBridgeRelease(raw []byte, key ed25519.PublicKey, origin string) (bridgeRelease, error) {
	var release bridgeRelease
	if len(raw) > 64<<10 || len(key) != ed25519.PublicKeySize {
		return release, fmt.Errorf("invalid update response")
	}
	var envelope bridgeReleaseEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return release, fmt.Errorf("invalid signed update response")
	}
	payload, e1 := base64.StdEncoding.DecodeString(envelope.Payload)
	signature, e2 := base64.StdEncoding.DecodeString(envelope.Signature)
	if e1 != nil || e2 != nil || !ed25519.Verify(key, payload, signature) {
		return release, fmt.Errorf("update signature does not match the publisher")
	}
	if err := json.Unmarshal(payload, &release); err != nil {
		return release, fmt.Errorf("invalid update manifest")
	}
	base, err := updateOrigin(origin)
	u, e := url.Parse(release.Installer.URL)
	h, he := hex.DecodeString(release.Installer.SHA256)
	if err != nil || e != nil || release.Schema != 1 || release.Sequence == 0 ||
		len(release.Version) == 0 || len(release.Version) > 64 ||
		strings.ContainsAny(release.Version, "\r\n\x00") || release.Installer.Size < 2 ||
		release.Installer.Size > updateDownloadLimit || he != nil || len(h) != sha256.Size ||
		u.Scheme != "https" || u.Host != base.Host || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.Path != "/packages/"+release.Installer.SHA256+".exe" {
		return bridgeRelease{}, fmt.Errorf("invalid update package or address")
	}
	for lang, notes := range release.Notes {
		if lang != normalizeLanguage(lang) || len(notes) > 12000 || strings.ContainsRune(notes, 0) {
			return bridgeRelease{}, fmt.Errorf("invalid release notes")
		}
	}
	return release, nil
}

func bridgeUpdateClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(r *http.Request, previous []*http.Request) error {
		if len(previous) > 3 || len(previous) == 0 || r.URL.Scheme != "https" || r.URL.Host != previous[0].URL.Host {
			return fmt.Errorf("update redirect refused")
		}
		return nil
	}}
}

func checkBridgeRelease(ctx context.Context, client *http.Client, origin string) (*bridgeRelease, error) {
	if origin == "" {
		return nil, errUpdateNotConfigured
	}
	base, err := updateOrigin(origin)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String()+"/stable.json", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("User-Agent", "OpenOmsi-BBS-Setup/"+bridgeVersion)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("update service could not be reached")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update service returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
	if err != nil {
		return nil, fmt.Errorf("update response could not be read")
	}
	key, _ := base64.StdEncoding.DecodeString(bridgeUpdatePublicKey)
	release, err := decodeBridgeRelease(raw, key, origin)
	if err != nil {
		return nil, err
	}
	if release.Sequence <= bridgeReleaseSequence() {
		return nil, nil
	}
	return &release, nil
}

// Use the same Range validation for the installer and for every Coop chunk.
// A normal HTTP 200 means the server sent the entire file.
func openUpdateStream(ctx context.Context, client *http.Client, asset bridgeReleaseFile, partial string, offset int64) (*http.Response, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil { return nil, 0, err }
	req.Header.Set("User-Agent", "OpenOmsi-BBS-Updater/"+bridgeVersion)
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 { req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset)) }
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil { return nil, 0, ctx.Err() }
		return nil, 0, fmt.Errorf("update download failed: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		offset = 0 // The server ignored Range. Start clean.
	case resp.StatusCode == http.StatusPartialContent && offset > 0 &&
		resp.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", offset, asset.Size-1, asset.Size):
	default:
		resp.Body.Close()
		if offset > 0 && (resp.StatusCode == http.StatusRequestedRangeNotSatisfiable || resp.StatusCode == http.StatusPartialContent) {
			_ = os.Remove(partial)
		}
		return nil, 0, fmt.Errorf("update download has an unexpected status or range")
	}
	if resp.ContentLength >= 0 && resp.ContentLength != asset.Size-offset {
		resp.Body.Close()
		return nil, 0, fmt.Errorf("update download has an unexpected size")
	}
	return resp, offset, nil
}

func downloadBridgeRelease(ctx context.Context, client *http.Client, asset bridgeReleaseFile, directory string) (path string, err error) {
	if asset.Size < 2 || asset.Size > updateDownloadLimit {
		return "", fmt.Errorf("invalid update size")
	}
	if err = ctx.Err(); err != nil { return "", err }
	if digest, e := hex.DecodeString(asset.SHA256); e != nil || len(digest) != sha256.Size {
		return "", fmt.Errorf("invalid installer digest")
	}
	if err = os.MkdirAll(directory, 0700); err != nil { return "", err }
	path = filepath.Join(directory, "Atualizar-Bridge-"+asset.SHA256+".exe")
	if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() && st.Size() == asset.Size &&
		verifyDownloadedBridgeRelease(path, asset.SHA256) == nil {
		return path, ctx.Err()
	}
	partial := path + ".part"
	var offset int64
	if st, e := os.Lstat(partial); e == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() < asset.Size {
		offset = st.Size()
	}
	resp, offset, err := openUpdateStream(ctx, client, asset, partial, offset)
	if err != nil { return "", err }
	defer resp.Body.Close()
	f, err := os.CreateTemp(directory, ".bridge-download-*.tmp")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer func() { f.Close(); os.Remove(tmp) }()
	h := sha256.New()
	dest := io.MultiWriter(f, h)
	if offset > 0 {
		prefix, e := os.Open(partial)
		if e != nil { return "", e }
		_, e = io.CopyN(dest, prefix, offset)
		prefix.Close()
		if e != nil { return "", e }
	}
	n, err := io.Copy(dest, io.LimitReader(resp.Body, asset.Size-offset+1))
	n += offset
	if err != nil || n < asset.Size {
		if n > offset && n < asset.Size && f.Close() == nil { _ = os.Rename(tmp, partial) }
		if ctx.Err() != nil { return "", ctx.Err() }
		return "", fmt.Errorf("incomplete update download (%d/%d)", n, asset.Size)
	}
	_ = os.Remove(partial)
	if n != asset.Size || fmt.Sprintf("%x", h.Sum(nil)) != asset.SHA256 {
		return "", fmt.Errorf("update package failed its size or SHA-256 check")
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil { return "", err }
	if err = os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

func verifyDownloadedBridgeRelease(path, expected string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	magic := make([]byte, 2)
	if _, err = io.ReadFull(f, magic); err != nil || !bytes.Equal(magic, []byte("MZ")) {
		return fmt.Errorf("update executable is invalid")
	}
	h := sha256.New()
	h.Write(magic)
	if _, err = io.Copy(h, io.LimitReader(f, updateDownloadLimit)); err != nil || fmt.Sprintf("%x", h.Sum(nil)) != expected {
		return fmt.Errorf("downloaded update was modified before installation")
	}
	return nil
}

// This is a per-user Setup preference, independent of the game's configuration.
// Toggling it never requires activating the Bridge or saving an incomplete form.
func readSetupAutomaticUpdates(packageDir string) bool {
	raw, err := os.ReadFile(filepath.Join(managedDataDir(packageDir), "setup-updates.json"))
	if err != nil || len(raw) > 4096 {
		return true
	}
	var p struct {
		Automatic *bool `json:"automatic_check"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Automatic == nil {
		return true
	}
	return *p.Automatic
}
func saveSetupAutomaticUpdates(packageDir string, enabled bool) error {
	raw, err := json.Marshal(struct {
		Automatic bool `json:"automatic_check"`
	}{enabled})
	if err != nil {
		return err
	}
	return writeManagedFileAtomic(filepath.Join(managedDataDir(packageDir), "setup-updates.json"), append(raw, '\n'))
}

