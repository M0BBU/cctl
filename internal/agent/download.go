package agent

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// httpGet performs a GET request and returns the response body on 200 OK.
func httpGet(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return resp.Body, nil
}

// fetchChecksum downloads a .sha256 or .sha256sum file and returns the hex
// digest for filename. It handles both bare-hash files (dl.k8s.io) and
// single- or multi-line sha256sum files ("<hash>  <filename>").
func fetchChecksum(ctx context.Context, client *http.Client, url, filename string) (string, error) {
	body, err := httpGet(ctx, client, url)
	if err != nil {
		return "", err
	}
	defer body.Close()

	data, err := io.ReadAll(io.LimitReader(body, 64<<10))
	if err != nil {
		return "", err
	}
	return parseChecksum(string(data), filename)
}

func parseChecksum(content, filename string) (string, error) {
	var lines []string
	for _, line := range strings.Split(content, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 1 {
		fields := strings.Fields(lines[0])
		if len(fields) == 1 {
			return fields[0], nil
		}
		if filename == "" && len(fields) >= 2 {
			return fields[0], nil
		}
	}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name == filename {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("checksum for %q not found", filename)
}

// downloadFile atomically downloads url to dst, verifying its SHA-256 digest
// matches wantSHA256. Writing via a temp file + rename avoids ETXTBSY when
// replacing a running binary.
func downloadFile(ctx context.Context, client *http.Client, url, wantSHA256, dst string, perm fs.FileMode) error {
	body, err := httpGet(ctx, client, url)
	if err != nil {
		return err
	}
	defer body.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), body); err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, wantSHA256) {
		return fmt.Errorf("checksum mismatch for %s: got %s, want %s", url, got, wantSHA256)
	}
	if err := tmp.Chmod(perm); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// extractTarGz extracts regular files from a .tar.gz / .tgz archive into
// dstDir. If stripPrefix is non-empty, only entries under stripPrefix are
// extracted with that prefix removed (e.g. "bin/").
func extractTarGz(archivePath, dstDir, stripPrefix string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("gzip %s: %w", archivePath, err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("tar %s: %w", archivePath, err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}

		rel := strings.TrimPrefix(hdr.Name, "./")
		if stripPrefix != "" {
			if !strings.HasPrefix(rel, stripPrefix) {
				continue
			}
			rel = strings.TrimPrefix(rel, stripPrefix)
		}
		rel = filepath.Clean(rel)
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("tar %s: unsafe path %q", archivePath, hdr.Name)
		}

		dst := filepath.Join(dstDir, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := writeFileFromReader(dst, tr, hdr.FileInfo().Mode().Perm()); err != nil {
			return err
		}
	}
}

func writeFileFromReader(dst string, r io.Reader, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	if _, err := io.Copy(tmp, r); err != nil {
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
