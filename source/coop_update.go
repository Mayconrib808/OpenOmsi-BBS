package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type coopDistributionPart struct {
	SHA256 string
	Size   int64
}

type coopDistribution struct {
	FullPaths bool // Signed cumulative bundles may also carry the managed dynamic host.
	SHA256    string
	Size      int64
	Prefix    string
	Parts     []coopDistributionPart
	Files     map[string]string
}

// These are the same bounded budgets enforced by the cumulative packager.
const coopMaxArchiveBytes = 512 << 20
const coopMaxMemberBytes = 256 << 20
const coopMaxExpandedBytes = 1024 << 20

// Only the authenticated cumulative P18 bundle includes four generations
// of sidecars plus the Windows graphics runtime. Keep older limits unchanged.
func (spec coopDistribution) budgets() (int64, uint64, int) {
    // P20 adds one separate native server and two companions; P18 remains byte-for-byte.
    if spec.FullPaths && spec.Prefix == "Bridge-2.2.3.6.1/" {
        return 768 << 20, 2048 << 20, 48
    }
	if spec.FullPaths && (spec.Prefix == "Bridge-2.2.3.4/" || spec.Prefix == "Bridge-2.2.3.4-hotfix.1/" || spec.Prefix == "Bridge-2.2.3.4-hotfix.2/" || spec.Prefix == "Bridge-2.2.3.5/" || spec.Prefix == "Bridge-2.2.3.5.1/" || spec.Prefix == "Bridge-2.2.3.6/") {
		return 640 << 20, 1536 << 20, 40
	}
	return coopMaxArchiveBytes, coopMaxExpandedBytes, 32
}

func coopDigestValid(value string) bool {
	b, err := hex.DecodeString(value)
	return err == nil && len(b) == sha256.Size && value == strings.ToLower(value)
}

func coopPayloadFileAllowed(name string) bool {
	_, ok := bundledCoopDistribution.Files[name]
	return ok
}

func verifyCoopPayloadFile(name string, data []byte) bool {
	expected, ok := bundledCoopDistribution.Files[name]
	return ok && fmt.Sprintf("%x", sha256.Sum256(data)) == expected
}

func existingCoopBundle(dir string, spec coopDistribution) bool {
	return existingCoopBundleContext(context.Background(), dir, spec)
}

func coopSourceFile(dir, name string, fullPaths bool) (string, bool) {
	if (!fullPaths && !strings.HasPrefix(name, bundledCoopFolder+"/")) || name == ".." || name == "." || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") || strings.Contains(name, "\\") || strings.Contains(name, ":") || filepath.ToSlash(filepath.Clean(filepath.FromSlash(name))) != name {
		return "", false
	}
	path := filepath.Join(dir, filepath.FromSlash(name))
	for parent := filepath.Dir(path); parent != filepath.Clean(dir); parent = filepath.Dir(parent) {
		info, err := os.Lstat(parent)
		if filepath.Dir(parent) == parent || err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", false
		}
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return path, true
}

func existingCoopBundleContext(ctx context.Context, dir string, spec coopDistribution) bool {
	for name, digest := range spec.Files {
		path, ok := coopSourceFile(dir, name, spec.FullPaths)
		if !ok { return false }
		file, err := os.Open(path)
		if err != nil {
			return false
		}
		h := sha256.New()
		_, err = io.Copy(h, &coopContextReader{ctx, file})
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			return false
		}
		actual := fmt.Sprintf("%x", h.Sum(nil))
		if actual != digest && !approvedPassengerVoiceV2Digest(name, actual) {
			// A V2 voice patch is a recognized optional asset, not an
			// incomplete game. Do not redownload the entire 300 MiB bundle.
			return false
		}
	}
	return len(spec.Files) > 0
}

func readCoopDistribution(data []byte, spec coopDistribution) (map[string][]byte, error) {
	maxArchive, _, _ := spec.budgets()
	if spec.Size > maxArchive || int64(len(data)) != spec.Size || fmt.Sprintf("%x", sha256.Sum256(data)) != spec.SHA256 {
		return nil, fmt.Errorf("a transferência do Cooperativo não passou na verificação SHA-256")
	}
	return readVerifiedCoopArchive(bytes.NewReader(data), spec)
}

func readVerifiedCoopArchive(data io.ReaderAt, spec coopDistribution) (map[string][]byte, error) {
	files := make(map[string][]byte, len(spec.Files))
	err := visitCoopArchive(data, spec, func(name, digest string, size int64, r io.Reader) (int64, error) {
		content, err := io.ReadAll(r)
		if err == nil {
			files[name] = content
		}
		return int64(len(content)), err
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// Each member is consumed once, with a bounded reader, while its digest is
// checked against the signed inventory. Production writes to disk, not RAM.
func visitCoopArchive(data io.ReaderAt, spec coopDistribution, consume func(string, string, int64, io.Reader) (int64, error)) error {
	_, maxExpanded, _ := spec.budgets()
	archive, err := zip.NewReader(data, spec.Size)
	if err != nil {
		return err
	}
	if len(archive.File) != len(spec.Files) {
		return fmt.Errorf("pacote do Cooperativo incompleto")
	}
	seen := make(map[string]bool, len(spec.Files))
	var total uint64
	for _, entry := range archive.File {
		if !strings.HasPrefix(entry.Name, spec.Prefix) || entry.FileInfo().IsDir() || entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("caminho inválido no pacote do Cooperativo")
		}
		rel := strings.TrimPrefix(entry.Name, spec.Prefix)
		if rel == "" || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.Contains(rel, "\\") || strings.Contains(rel, ":") || strings.HasPrefix(rel, "/") || filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel))) != rel {
			return fmt.Errorf("caminho inválido no pacote do Cooperativo")
		}
		name := bundledCoopFolder + "/" + rel
		if spec.FullPaths {
			name = rel
		}
		expected, ok := spec.Files[name]
		key := strings.ToLower(name)
		total += entry.UncompressedSize64
		if !ok || seen[key] || entry.UncompressedSize64 > coopMaxMemberBytes || total > maxExpanded {
			return fmt.Errorf("arquivo inesperado no pacote do Cooperativo")
		}
		seen[key] = true
		r, err := entry.Open()
		if err != nil {
			return err
		}
		h := sha256.New()
		size := int64(entry.UncompressedSize64)
		n, err := consume(name, expected, size, io.TeeReader(io.LimitReader(r, size+1), h))
		closeErr := r.Close()
		if err != nil {
			return err
		}
		if closeErr != nil || n != size || fmt.Sprintf("%x", h.Sum(nil)) != expected {
			return fmt.Errorf("arquivo do Cooperativo corrompido: %s", name)
		}
	}
	return nil
}

func stageCoopArchive(ctx context.Context, data io.ReaderAt, spec coopDistribution, stage string) (map[string]updateData, error) {
	files := make(map[string]updateData, len(spec.Files))
	err := visitCoopArchive(data, spec, func(name, digest string, size int64, r io.Reader) (int64, error) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		f, err := os.CreateTemp(stage, "member-")
		if err != nil {
			return 0, err
		}
		n, err := io.Copy(f, &coopContextReader{ctx: ctx, reader: r})
		if err == nil {
			err = f.Sync()
		}
		closeErr := f.Close()
		if err != nil {
			return n, err
		}
		if closeErr != nil {
			return n, closeErr
		}
		files[name] = updateData{path: f.Name(), size: size, sha: digest}
		return n, nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

type coopContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *coopContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// Parts stay under Workers' per-asset limit and the 2.1 Setup still receives a
// small signed EXE. Every part and the complete ZIP are pinned in that EXE.
func downloadCoopDistribution(ctx context.Context, client *http.Client, origin string, spec coopDistribution, cache string, progress func(int64, int64)) ([]byte, error) {
	var archive bytes.Buffer
	if err := downloadCoopDistributionTo(ctx, client, origin, spec, cache, &archive, 1, progress); err != nil {
		return nil, err
	}
	return archive.Bytes(), nil
}

func downloadCoopPart(ctx context.Context, client *http.Client, origin string, part coopDistributionPart, cache string) ([]byte, error) {
	if err := ctx.Err(); err != nil { return nil, err }
	path := filepath.Join(cache, part.SHA256+".bin")
	if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() && st.Size() == part.Size {
		if old, e := os.ReadFile(path); e == nil && int64(len(old)) == part.Size && fmt.Sprintf("%x", sha256.Sum256(old)) == part.SHA256 {
			return old, nil
		}
	}
	partial := path + ".part"
	var offset int64
	if st, err := os.Lstat(partial); err == nil && st.Mode().IsRegular() && st.Size() > 0 && st.Size() < part.Size {
		offset = st.Size()
	}
	asset := bridgeReleaseFile{URL: origin + "/packages/" + part.SHA256 + ".bin", SHA256: part.SHA256, Size: part.Size}
	response, offset, err := openUpdateStream(ctx, client, asset, partial, offset)
	if err != nil { return nil, err }
	defer response.Body.Close()
	var buf bytes.Buffer
	buf.Grow(int(part.Size) + 1)
	if offset > 0 {
		prefix, e := os.Open(partial)
		if e != nil { return nil, e }
		_, e = io.CopyN(&buf, prefix, offset)
		prefix.Close()
		if e != nil { return nil, e }
	}
	_, err = io.Copy(&buf, io.LimitReader(response.Body, part.Size-offset+1))
	content := buf.Bytes()
	n := int64(len(content))
	if err != nil || n < part.Size {
		if n > offset && n < part.Size { _ = writeSetupAtomic(partial, content) }
		if ctx.Err() != nil { return nil, ctx.Err() }
		if err == nil { err = io.ErrUnexpectedEOF }
		return nil, err
	}
	_ = os.Remove(partial)
	if int64(len(content)) != part.Size || fmt.Sprintf("%x", sha256.Sum256(content)) != part.SHA256 {
		return nil, fmt.Errorf("parte do Cooperativo não passou na verificação SHA-256")
	}
	if err = writeSetupAtomic(path, content); err != nil {
		return nil, err
	}
	return content, nil
}

func downloadCoopDistributionTo(ctx context.Context, client *http.Client, origin string, spec coopDistribution, cache string, out io.Writer, parallel int, progress func(int64, int64)) error {
	base, err := updateOrigin(origin)
	if err != nil {
		return err
	}
	maxArchive, _, maxParts := spec.budgets()
	if !coopDigestValid(spec.SHA256) || spec.Size < 1 || spec.Size > maxArchive || len(spec.Parts) == 0 || len(spec.Parts) > maxParts {
		return fmt.Errorf("distribuição do Cooperativo inválida")
	}
	var expected int64
	for _, part := range spec.Parts {
		if !coopDigestValid(part.SHA256) || part.Size < 1 || part.Size > 20<<20 {
			return fmt.Errorf("parte do Cooperativo inválida")
		}
		expected += part.Size
	}
	if expected != spec.Size {
		return fmt.Errorf("tamanho do Cooperativo inválido")
	}
	if err := os.MkdirAll(cache, 0700); err != nil {
		return err
	}
	hash := sha256.New()
	var done int64
	// A small batch bounds peak RAM; write verified parts in manifest order.
	for start := 0; start < len(spec.Parts); start += parallel {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + parallel
		if end > len(spec.Parts) {
			end = len(spec.Parts)
		}
		results := make([][]byte, end-start)
		errs := make([]error, end-start)
		var wg sync.WaitGroup
		// Duplicate digests are downloaded only once per batch.
		first := map[string]int{}
		for i, part := range spec.Parts[start:end] {
			if _, ok := first[part.SHA256]; ok {
				continue
			}
			first[part.SHA256] = i
			wg.Add(1)
			go func(i int, part coopDistributionPart) {
				defer wg.Done()
				results[i], errs[i] = downloadCoopPart(ctx, client, base.String(), part, cache)
			}(i, part)
		}
		wg.Wait()
		for _, part := range spec.Parts[start:end] {
			i := first[part.SHA256]
			if errs[i] != nil {
				return errs[i]
			}
			if int64(len(results[i])) != part.Size {
				return fmt.Errorf("tamanho da parte divergente")
			}
			n, e := io.MultiWriter(out, hash).Write(results[i])
			if e != nil {
				return e
			}
			done += int64(n)
			if progress != nil {
				progress(done, spec.Size)
			}
		}
	}
	if done != spec.Size || fmt.Sprintf("%x", hash.Sum(nil)) != spec.SHA256 {
		return fmt.Errorf("ZIP do Cooperativo corrompido")
	}
	return nil
}

// Keep the currently signed parts and recent resumable downloads; only remove
// older content-addressed cache files, never arbitrary files or directories.
func pruneCoopCache(cache string, spec coopDistribution) {
	keep := map[string]bool{}
	for _, part := range spec.Parts {
		keep[part.SHA256+".bin"] = true
	}
	entries, _ := os.ReadDir(cache)
	for _, entry := range entries {
		name := entry.Name()
		chunk := strings.TrimSuffix(name, ".part")
		if keep[name] || !strings.HasSuffix(chunk, ".bin") || !coopDigestValid(strings.TrimSuffix(chunk, ".bin")) {
			continue
		}
		info, e := entry.Info()
		if e == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > 30*24*time.Hour {
			_ = os.Remove(filepath.Join(cache, name))
		}
	}
}

func loadBundledCoopUpdate(ctx context.Context, dir string, progress func(int64, int64)) (map[string]updateData, func(), error) {
	if existingCoopBundleContext(ctx, dir, bundledCoopDistribution) {
		return nil, func() {}, nil
	}
	if err := ctx.Err(); err != nil { return nil, nil, err }
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, nil, err
	}
	client := bridgeUpdateClient()
	cache = filepath.Join(cache, "OpenOmsi-BBS", "Coop-0.3.41")
	if err = os.MkdirAll(cache, 0700); err != nil {
		return nil, nil, err
	}
	stage, err := os.MkdirTemp(cache, ".coop-stage-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(stage) }
	success := false
	defer func() {
		if !success {
			cleanup()
		}
	}()
	archive, err := os.CreateTemp(stage, "archive-")
	if err != nil {
		return nil, nil, err
	}
	defer archive.Close()
	if err = downloadCoopDistributionTo(ctx, client, bundledCoopOrigin, bundledCoopDistribution, cache, archive, 3, progress); err != nil {
		return nil, nil, err
	}
	if err = archive.Sync(); err != nil {
		return nil, nil, err
	}
	files, err := stageCoopArchive(ctx, archive, bundledCoopDistribution, stage)
	if err != nil {
		return nil, nil, err
	}
	archive.Close()
	_ = os.Remove(archive.Name())
	pruneCoopCache(cache, bundledCoopDistribution)
	success = true
	return files, cleanup, nil
}

// Backups contain only the compiled allowlist of managed Coop files. A stock
// updater must never replace the last verified modified build in this snapshot.
func coopBackupSpec(spec coopDistribution) coopDistribution {
	out := coopDistribution{FullPaths: true, Files: map[string]string{}}
	for name, digest := range spec.Files {
		if strings.HasPrefix(name, bundledCoopFolder+"/") {
			out.Files[name] = digest
		}
	}
	return out
}

func createCoopBackup(dir, target string, spec coopDistribution) error {
	return createCoopBackupContext(context.Background(), dir, target, spec)
}

func createCoopBackupContext(ctx context.Context, dir, target string, spec coopDistribution) (err error) {
	spec = coopBackupSpec(spec)
	if len(spec.Files) == 0 { return fmt.Errorf("empty Coop manifest") }
	if validateCoopBackup(ctx, target, spec, "", nil) == nil {
		if existingCoopBundleContext(ctx, dir, spec) { return nil }
		if ctx.Err() != nil { return ctx.Err() }
		return fmt.Errorf("a versão modificada foi alterada; restaure o Cooperativo incluído antes de criar outro backup")
	}
	// When creating or repairing a backup, check every digest during the
	// actual copy. The complete ZIP is re-read before it can replace target.
	if err := ctx.Err(); err != nil { return err }
	if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".coop-backup-*.zip")
	if err != nil {
		return err
	}
	temporary := f.Name()
	defer func() {
		f.Close()
		if err != nil {
			os.Remove(temporary)
		}
	}()
	z := zip.NewWriter(f)
	for name, digest := range spec.Files {
		var w io.Writer
		w, err = z.Create(name)
		if err != nil {
			return err
		}
		var src *os.File
		path, ok := coopSourceFile(dir, name, spec.FullPaths)
		if !ok { return fmt.Errorf("arquivo inválido no Cooperativo: %s", name) }
		src, err = os.Open(path)
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(io.MultiWriter(w, h), &coopContextReader{ctx, src})
		src.Close()
		if err != nil {
			return err
		}
		actual := fmt.Sprintf("%x", h.Sum(nil))
		if actual != digest && !approvedPassengerVoiceV2Digest(name, actual) {
			return fmt.Errorf("o arquivo mudou durante o backup: %s", name)
		}
	}
	if err = z.Close(); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	// Only replace a damaged file once the new archive also passes a full read.
	if err = validateCoopBackup(ctx, temporary, spec, "", nil); err != nil { return err }
	if err = ctx.Err(); err != nil { return err }
	return os.Rename(temporary, target)
}

func validateCoopBackup(ctx context.Context, backup string, spec coopDistribution, stage string, payload map[string]string) error {
	z, err := zip.OpenReader(backup)
	if err != nil {
		return err
	}
	defer z.Close()
	if len(spec.Files) == 0 || len(z.File) != len(spec.Files) {
		return fmt.Errorf("backup incompleto")
	}
	if payload == nil { payload = map[string]string{} }
	for i, entry := range z.File {
		digest, ok := spec.Files[entry.Name]
		if !ok || payload[entry.Name] != "" || entry.UncompressedSize64 > 512<<20 || entry.FileInfo().IsDir() || entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("arquivo inesperado no backup: %s", entry.Name)
		}
		src, e := entry.Open()
		if e != nil {
			return e
		}
		name := fmt.Sprintf("new-%d", i)
		var out io.Writer = io.Discard
		var f *os.File
		if stage != "" {
			name = filepath.Join(stage, name)
			f, e = os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil { src.Close(); return e }
			out = f
		}
		h := sha256.New()
		n, e := io.Copy(io.MultiWriter(out, h), io.LimitReader(&coopContextReader{ctx, src}, int64(entry.UncompressedSize64)+1))
		closeSrc := src.Close()
		var closeDst error
		if f != nil { closeDst = f.Close() }
		if ctx.Err() != nil { return ctx.Err() }
		if e != nil || closeSrc != nil || closeDst != nil || n != int64(entry.UncompressedSize64) {
			return fmt.Errorf("backup ilegível: %s", entry.Name)
		}
		actual := fmt.Sprintf("%x", h.Sum(nil))
		if actual != digest && !approvedPassengerVoiceV2Digest(entry.Name, actual) {
			return fmt.Errorf("backup alterado: %s", entry.Name)
		}
		payload[entry.Name] = name
	}
	return nil
}

func restoreCoopBackup(dir, backup string, spec coopDistribution) error {
	return restoreCoopBackupContext(context.Background(), dir, backup, spec)
}

func restoreCoopBackupContext(ctx context.Context, dir, backup string, spec coopDistribution) (err error) {
	spec = coopBackupSpec(spec)
	stage, err := os.MkdirTemp(dir, ".coop-restore-")
	if err != nil { return err }
	defer os.RemoveAll(stage)
	payload := map[string]string{}
	if err = validateCoopBackup(ctx, backup, spec, stage, payload); err != nil { return err }
	changes := make(map[string]updateChange, len(payload))
	for name, path := range payload {
		if ctx.Err() != nil { return ctx.Err() }
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		digest, err := companyFileHash(path)
		if err != nil {
			return err
		}
		changes[name] = updateChange{data: updateData{path: path, size: st.Size(), sha: digest}}
	}
	if ctx.Err() != nil { return ctx.Err() }
	tx, err := beginUpdateTransaction(dir, changes)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			if e := tx.rollback(); e != nil {
				err = fmt.Errorf("%w; backup preservado em %s: %v", err, tx.root, e)
			}
		}
	}()
	if err = tx.apply(); err != nil {
		return err
	}

	if !existingCoopBundle(dir, spec) {
		return fmt.Errorf("a restauração não passou na verificação final")
	}
	return tx.commit()
}

