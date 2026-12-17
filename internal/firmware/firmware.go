package firmware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"time"
)

type Build struct {
	Role     string
	Version  string
	Filename string
	Size     int64
	SHA256   string
	URLs     []string
}

func mirrorURLs(filename string) []string {
	return []string{
		"https://bigota.miwifi.com/xiaoqiang/rom/rd18/" + filename,
		"https://cdn.cnbj1.fds.api.mi-img.com/xiaoqiang/rom/rd18/" + filename,
	}
}

var Builds = map[string]Build{
	"break": {
		Role:     "break",
		Version:  "1.0.91",
		Filename: "miwifi_rd18_firmware_05f43_1.0.91.bin",
		Size:     30152712,
		SHA256:   "27968aaa3efa56e7a90a6ef7da7a51f392f612d49b1948d5de20a9304f3e417b",
		URLs:     mirrorURLs("miwifi_rd18_firmware_05f43_1.0.91.bin"),
	},
	"target": {
		Role:     "target",
		Version:  "1.0.53",
		Filename: "miwifi_rd18_firmware_6c571_1.0.53.bin",
		Size:     31069192,
		SHA256:   "cdc567abd5b9d4ff10adb02ee9592575640e5607135a4588f05e7bdc2cab17d0",
		URLs:     mirrorURLs("miwifi_rd18_firmware_6c571_1.0.53.bin"),
	},
}

func (b Build) CachePath(cacheDir string) string {
	return filepath.Join(cacheDir, b.Filename)
}

// VerifyFile checks the exact size and SHA-256 of path against b.
func VerifyFile(path string, b Build) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() != b.Size {
		return fmt.Errorf("size mismatch: got %d, want %d", info.Size(), b.Size)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if sum != b.SHA256 {
		return fmt.Errorf("sha256 mismatch: got %s, want %s", sum, b.SHA256)
	}
	return nil
}

// Ensure returns a verified path to the firmware. localPath (when set) is
// verified and returned as-is. Otherwise the cache is checked and, when
// missing or corrupt, the file is downloaded from the official mirrors.
func Ensure(ctx context.Context, b Build, localPath, cacheDir string, client *http.Client) (string, error) {
	if localPath != "" {
		if err := VerifyFile(localPath, b); err != nil {
			return "", fmt.Errorf("local %s firmware %q: %w", b.Role, localPath, err)
		}
		return localPath, nil
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	final := b.CachePath(cacheDir)
	if err := VerifyFile(final, b); err == nil {
		return final, nil
	} else if !os.IsNotExist(err) {
		_ = os.Remove(final)
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	var lastErr error
	for _, u := range b.URLs {
		for attempt := 0; attempt < 2; attempt++ {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if err := downloadOne(ctx, client, u, final, b); err != nil {
				lastErr = err
				continue
			}
			return final, nil
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no download URLs")
	}
	return "", fmt.Errorf("download %s firmware: %w", b.Role, lastErr)
}

func downloadOne(ctx context.Context, client *http.Client, url, final string, b Build) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	tmp, err := os.CreateTemp(filepath.Dir(final), "."+b.Filename+".*.part")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := VerifyFile(tmpName, b); err != nil {
		return err
	}
	if err := os.Rename(tmpName, final); err != nil {
		return err
	}
	ok = true
	return nil
}

// CacheDir resolves the firmware cache directory, honoring SUDO_USER when
// running under sudo so cache files stay in the invoking user's home.
func CacheDir(goos string, euid int, sudoUser string, lookupUser func(string) (*user.User, error), userCacheDir func() (string, error)) (string, error) {
	if goos == "darwin" && euid == 0 && sudoUser != "" {
		u, err := lookupUser(sudoUser)
		if err != nil {
			return "", fmt.Errorf("resolve SUDO_USER %q: %w", sudoUser, err)
		}
		return filepath.Join(u.HomeDir, "Library", "Caches", "be5000-downgrade"), nil
	}
	base, err := userCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "be5000-downgrade"), nil
}
