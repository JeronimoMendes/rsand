//go:build distribution

package distribution_test

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServerArchiveIncludesDaemon(t *testing.T) {
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	path := filepath.Join("..", "..", "dist", "rsand-server_linux_"+arch+".tar.gz")
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open server snapshot archive: %v; run goreleaser release --snapshot --clean first", err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		files[header.Name] = true
	}
	for _, name := range []string{"rsand-server", "rsand-serverd"} {
		if !files[name] {
			t.Errorf("server archive does not contain %q", name)
		}
	}
}

func TestHomebrewCaskPackagesClient(t *testing.T) {
	cask, err := os.ReadFile(filepath.Join("..", "..", "dist", "homebrew", "Casks", "rsand.rb"))
	if err != nil {
		t.Fatalf("read Homebrew cask: %v; run goreleaser release --snapshot --clean first", err)
	}
	for _, want := range []string{`cask "rsand" do`, `binary "rsand"`, "com.apple.quarantine"} {
		if !strings.Contains(string(cask), want) {
			t.Errorf("Homebrew cask does not contain %q:\n%s", want, cask)
		}
	}
}

func TestInstallerInstallsSnapshotClient(t *testing.T) {
	dist, err := filepath.Abs("../../dist")
	if err != nil {
		t.Fatal(err)
	}
	archive := fmt.Sprintf("rsand_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	for _, name := range []string{archive, "checksums.txt"} {
		if _, err := os.Stat(filepath.Join(dist, name)); err != nil {
			t.Fatalf("snapshot artifact %s: %v; run goreleaser release --snapshot --clean first", name, err)
		}
	}
	server := httptest.NewServer(http.FileServer(http.Dir(dist)))
	defer server.Close()

	dir := t.TempDir()
	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = append(os.Environ(), "RSAND_RELEASE_BASE_URL="+server.URL, "RSAND_INSTALL_DIR="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("installer: %v\n%s", err, out)
	}
	out, err := exec.Command(filepath.Join(dir, "rsand"), "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("installed rsand --version: %v\n%s", err, out)
	}
	if version := strings.TrimSpace(string(out)); !strings.HasPrefix(version, "rsand ") || version == "rsand dev" {
		t.Fatalf("installed client version = %q, want a release version", version)
	}
}
