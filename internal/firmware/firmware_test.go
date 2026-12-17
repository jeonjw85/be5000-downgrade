package firmware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestBuildsPinned(t *testing.T) {
	b := Builds["break"]
	if b.Version != "1.0.91" || b.Filename != "miwifi_rd18_firmware_05f43_1.0.91.bin" || b.Size != 30152712 || b.SHA256 != "27968aaa3efa56e7a90a6ef7da7a51f392f612d49b1948d5de20a9304f3e417b" {
		t.Fatalf("bad break build: %+v", b)
	}
	if len(b.URLs) != 2 || b.URLs[0] != "https://bigota.miwifi.com/xiaoqiang/rom/rd18/"+b.Filename || b.URLs[1] != "https://cdn.cnbj1.fds.api.mi-img.com/xiaoqiang/rom/rd18/"+b.Filename {
		t.Fatalf("bad break URLs: %v", b.URLs)
	}
	tg := Builds["target"]
	if tg.Version != "1.0.53" || tg.Filename != "miwifi_rd18_firmware_6c571_1.0.53.bin" || tg.Size != 31069192 || tg.SHA256 != "cdc567abd5b9d4ff10adb02ee9592575640e5607135a4588f05e7bdc2cab17d0" {
		t.Fatalf("bad target build: %+v", tg)
	}
}

func testBuild(payload []byte, urls ...string) Build {
	sum := sha256.Sum256(payload)
	return Build{Role: "target", Version: "test", Filename: "test.bin", Size: int64(len(payload)), SHA256: hex.EncodeToString(sum[:]), URLs: urls}
}

func TestVerifyFile(t *testing.T) {
	payload := []byte("hello firmware")
	b := testBuild(payload)
	dir := t.TempDir()
	p := filepath.Join(dir, "fw.bin")
	if err := os.WriteFile(p, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFile(p, b); err != nil {
		t.Fatalf("valid file: %v", err)
	}
	if err := os.WriteFile(p, []byte("hello firmwarX"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFile(p, b); err == nil {
		t.Fatal("hash mismatch accepted")
	}
	if err := os.WriteFile(p, []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFile(p, b); err == nil {
		t.Fatal("size mismatch accepted")
	}
}

func TestEnsureDownloadsAndCaches(t *testing.T) {
	payload := []byte("firmware-bytes")
	var hits atomic.Int32
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer failing.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write(payload)
	}))
	defer good.Close()
	b := testBuild(payload, failing.URL, good.URL)
	cache := t.TempDir()
	got, err := Ensure(context.Background(), b, "", cache, good.Client())
	if err != nil {
		t.Fatal(err)
	}
	if got != b.CachePath(cache) {
		t.Fatalf("path = %q", got)
	}
	if err := VerifyFile(got, b); err != nil {
		t.Fatal(err)
	}
	if parts, _ := filepath.Glob(filepath.Join(cache, "*.part")); len(parts) != 0 {
		t.Fatalf("leftover part files: %v", parts)
	}
	before := hits.Load()
	if _, err := Ensure(context.Background(), b, "", cache, good.Client()); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != before {
		t.Fatalf("cache hit performed HTTP requests: %d -> %d", before, hits.Load())
	}
}

func TestEnsureFailureLeavesNoCache(t *testing.T) {
	payload := []byte("firmware-bytes")
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("tampered"))
	}))
	defer bad.Close()
	b := testBuild(payload, bad.URL, bad.URL)
	cache := t.TempDir()
	if _, err := Ensure(context.Background(), b, "", cache, bad.Client()); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(b.CachePath(cache)); !os.IsNotExist(err) {
		t.Fatalf("final cache file exists after failure: %v", err)
	}
	if parts, _ := filepath.Glob(filepath.Join(cache, "*")); len(parts) != 0 {
		t.Fatalf("cache dir not clean: %v", parts)
	}
}

func TestEnsureRejectsWrongLocalFile(t *testing.T) {
	payload := []byte("firmware-bytes")
	b := testBuild(payload)
	local := filepath.Join(t.TempDir(), "local.bin")
	original := []byte("wrong")
	if err := os.WriteFile(local, original, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(context.Background(), b, local, t.TempDir(), nil); err == nil {
		t.Fatal("expected error")
	}
	got, _ := os.ReadFile(local)
	if string(got) != string(original) {
		t.Fatalf("local file was modified: %q", got)
	}
}

func TestEnsureDownloadsTruncatedBodyFails(t *testing.T) {
	payload := []byte("firmware-bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "999")
		w.Write(payload[:4])
	}))
	defer srv.Close()
	b := testBuild(payload, srv.URL)
	cache := t.TempDir()
	if _, err := Ensure(context.Background(), b, "", cache, srv.Client()); err == nil {
		t.Fatal("expected error for truncated body")
	}
	entries, _ := os.ReadDir(cache)
	if len(entries) != 0 {
		t.Fatalf("cache dir not clean: %v", entries)
	}
}

func TestCacheDir(t *testing.T) {
	lookup := func(name string) (*user.User, error) { return &user.User{HomeDir: "/Users/alice"}, nil }
	cacheFn := func() (string, error) { return "/Users/alice/Library/Caches", nil }
	got, err := CacheDir("darwin", 501, "", lookup, cacheFn)
	if err != nil || got != "/Users/alice/Library/Caches/be5000-downgrade" {
		t.Fatalf("normal user cache dir = %q, %v", got, err)
	}
	got, err = CacheDir("darwin", 0, "alice", lookup, cacheFn)
	if err != nil || got != "/Users/alice/Library/Caches/be5000-downgrade" {
		t.Fatalf("sudo cache dir = %q, %v", got, err)
	}
	lookupErr := func(name string) (*user.User, error) { return nil, io.ErrUnexpectedEOF }
	if _, err := CacheDir("darwin", 0, "missing", lookupErr, cacheFn); err == nil || !strings.Contains(err.Error(), "SUDO_USER") {
		t.Fatalf("expected SUDO_USER error, got %v", err)
	}
}
