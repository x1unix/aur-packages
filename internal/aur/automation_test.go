package aur

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-github/v93/github"
)

func TestUpstreamVersions(t *testing.T) {
	client := testRegistry(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.EscapedPath() {
		case "/@scope%2Fdemo/latest":
			fmt.Fprint(w, `{"version":"3.4.5"}`)
		case "/repos/owner/release/releases/latest":
			fmt.Fprint(w, `{"tag_name":"v1.2.3"}`)
		case "/repos/owner/tags/tags":
			if req.URL.Query().Get("page") != "2" {
				w.Header().Set("Link", `<https://api.github.com/repos/owner/tags/tags?per_page=100&page=2>; rel="next"`)
				json.NewEncoder(w).Encode([]map[string]string{{"name": "release-20261115"}, {"name": "release-20261216-rc.1"}})
			} else {
				fmt.Fprint(w, `[{"name":"release-20261215"},{"name":"release-20261015"}]`)
			}
		default:
			http.NotFound(w, req)
		}
	})

	tests := []struct {
		name string
		cfg  upstreamSource
		want string
	}{
		{"npm", npmSource{Package: "@scope/demo"}, "3.4.5"},
		{"release", gitHubReleaseSource{Repository: "owner/release"}, "1.2.3"},
		{"tags", gitHubTagSource{
			Repository: "owner/tags", TagPattern: `^release-([0-9]{8})$`,
		}, "20261215"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "tags" {
				requireCommands(t, "vercmp")
			}
			got, err := tt.cfg.latest(t.Context(), client)
			if err != nil || got != tt.want {
				t.Fatalf("latest = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestUpdatePackageRegeneratesArchitectureChecksums(t *testing.T) {
	requireCommands(t, "makepkg", "updpkgsums", "vercmp")
	if os.Geteuid() == 0 {
		t.Skip("makepkg requires a non-root user")
	}
	t.Chdir(t.TempDir())
	dir := "packages/demo"
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir+"/source.json", `{"aur_package":"demo","github_release":{"repository":"owner/demo"}}`)
	writeFile(t, dir+"/PKGBUILD", `pkgname=demo
pkgver='1.2.0' # Upstream version
pkgrel=7
pkgdesc="Test package"
arch=('x86_64' 'aarch64')
source_x86_64=("demo-${pkgver}-x86_64.tar.gz")
source_aarch64=("demo-${pkgver}-aarch64.tar.gz")
sha256sums_x86_64=('SKIP')
sha256sums_aarch64=('SKIP')
package() { :; }
`)
	for _, arch := range []string{"x86_64", "aarch64"} {
		writeFile(t, dir+"/demo-1.10.0-"+arch+".tar.gz", arch)
	}

	client := testRegistry(t, func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v1.10.0"}`)
	})
	updated, err := updatePackage(t.Context(), client, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if updated == nil || updated.Name != "demo" || updated.OldVersion != "1.2.0" || updated.NewVersion != "1.10.0" {
		t.Fatalf("updatePackage = %+v; want demo 1.2.0 -> 1.10.0", updated)
	}
	info, err := os.ReadFile(dir + "/.SRCINFO")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pkgver", "pkgrel", "sha256sums_x86_64", "sha256sums_aarch64"} {
		want := map[string]string{
			"pkgver": "1.10.0", "pkgrel": "1",
			"sha256sums_x86_64":  fmt.Sprintf("%x", sha256.Sum256([]byte("x86_64"))),
			"sha256sums_aarch64": fmt.Sprintf("%x", sha256.Sum256([]byte("aarch64"))),
		}[key]
		if got := metadataField(info, key); got != want {
			t.Errorf("%s = %q; want %q", key, got, want)
		}
	}
}

func TestPublishPackagePreservesAURFilesAndRetries(t *testing.T) {
	requireCommands(t, "git")
	t.Setenv("GIT_AUTHOR_NAME", "Test Maintainer")
	t.Setenv("GIT_AUTHOR_EMAIL", "maintainer@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test Maintainer")
	t.Setenv("GIT_COMMITTER_EMAIL", "maintainer@example.com")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Chdir(t.TempDir())
	git(t, "init", "--initial-branch=main")
	git(t, "init", "--bare", "--initial-branch=master", "aur.git")

	const dir = "packages/demo"
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir+"/source.json", "{}")
	writeFile(t, dir+"/PKGBUILD", "pkgver=1\n")
	writeFile(t, dir+"/.SRCINFO", "pkgbase = demo\n\tpkgver = 1\n\tpkgrel = 1\n")
	writeFile(t, dir+"/old.patch", "old")
	git(t, "add", dir)
	git(t, "commit", "-m", "seed GitHub")
	before := strings.TrimSpace(git(t, "rev-parse", "HEAD"))

	git(t, "clone", "aur.git", "seed")
	writeFile(t, "seed/Makefile", "extra AUR file")
	writeFile(t, "seed/old.patch", "old")
	git(t, "-C", "seed", "add", ".")
	git(t, "-C", "seed", "commit", "-m", "seed AUR")
	git(t, "-C", "seed", "push", "origin", "master")

	writeFile(t, dir+"/PKGBUILD", "pkgver=2\n")
	writeFile(t, dir+"/.SRCINFO", "pkgbase = demo\n\tpkgver = 2\n\tpkgrel = 1\n")
	git(t, "rm", dir+"/old.patch")
	git(t, "add", dir)
	git(t, "commit", "-m", "update demo")
	after := strings.TrimSpace(git(t, "rev-parse", "HEAD"))
	names, err := changedPackages(t.Context(), before, after)
	if err != nil || len(names) == 0 || names[0] != "demo" {
		t.Fatalf("changedPackages = %v, %v", names, err)
	}
	if err := publishPackage(t.Context(), dir, "demo", "aur.git", before); err != nil {
		t.Fatal(err)
	}
	const want = ".SRCINFO\nMakefile\nPKGBUILD\n"
	if got := git(t, "--git-dir=aur.git", "ls-tree", "--name-only", "master"); got != want {
		t.Fatalf("AUR files = %q; want %q", got, want)
	}
	if got := git(t, "--git-dir=aur.git", "show", "master:PKGBUILD"); got != "pkgver=2\n" {
		t.Fatalf("AUR PKGBUILD = %q", got)
	}
	tip := git(t, "--git-dir=aur.git", "rev-parse", "master")
	if err := publishPackage(t.Context(), dir, "demo", "aur.git", before); err != nil {
		t.Fatal(err)
	}
	if got := git(t, "--git-dir=aur.git", "rev-parse", "master"); got != tip {
		t.Fatalf("retry changed AUR head from %s to %s", tip, got)
	}
}

func requireCommands(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s is unavailable", name)
		}
	}
}

func writeFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.FromSlash(path), []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, args ...string) string {
	t.Helper()
	output, err := command(t.Context(), "", nil, "git", args...)
	if err != nil {
		t.Fatal(err)
	}
	return string(output)
}

type testTransport func(*http.Request) (*http.Response, error)

func (transport testTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func testRegistry(t *testing.T, handler http.HandlerFunc) registryClient {
	client := &http.Client{Transport: testTransport(func(req *http.Request) (*http.Response, error) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		return recorder.Result(), nil
	})}
	t.Helper()
	githubClient, err := github.NewClient(github.WithHTTPClient(client))
	if err != nil {
		t.Fatal(err)
	}
	return registryClient{
		http:   client,
		github: githubClient,
		npm:    "https://npm.test",
	}
}

func TestAURURL(t *testing.T) {
	t.Setenv("AUR_GIT_URL_TEMPLATE", "")
	if got, err := aurURL("demo"); err != nil || got != "ssh://aur@aur.archlinux.org/demo.git" {
		t.Fatalf("default aurURL = %q, %v", got, err)
	}
	t.Setenv("AUR_GIT_URL_TEMPLATE", "/tmp/remotes/%s.git")
	if got, err := aurURL("demo"); err != nil || got != "/tmp/remotes/demo.git" {
		t.Fatalf("overridden aurURL = %q, %v", got, err)
	}
	t.Setenv("AUR_GIT_URL_TEMPLATE", "/tmp/remotes")
	if _, err := aurURL("demo"); err == nil {
		t.Fatal("aurURL accepted a template with no placeholder")
	}
}

func TestSourceRequiresExactlyOneUpstream(t *testing.T) {
	for _, cfg := range []source{
		{},
		{NPM: &npmSource{}, GitHubTag: &gitHubTagSource{}},
	} {
		if _, err := cfg.upstream(); err == nil {
			t.Fatalf("accepted source with zero or multiple upstreams: %+v", cfg)
		}
	}
}

func TestRecipeVersionPreservesSurroundingShell(t *testing.T) {
	const build = "pkgrel=9 # package release\n" +
		"pkgver=\"20261215\" # upstream release\n" +
		"package() { cat <<'EOF'\npkgver=999\nEOF\n}\n"
	fields, err := parseRecipeVersion(build)
	if err != nil {
		t.Fatal(err)
	}
	if fields.version.value != "20261215" {
		t.Fatalf("pkgver = %q", fields.version.value)
	}
	want := strings.ReplaceAll(strings.ReplaceAll(build, "pkgrel=9", "pkgrel=1"), "20261215", "20270101")
	if got := fields.replace(build, "20270101"); got != want {
		t.Fatalf("edited build = %q; want %q", got, want)
	}
}

func TestRecipeVersionRejectsDynamicAndDuplicateAssignments(t *testing.T) {
	for _, build := range []string{
		"pkgver=$(git describe)\npkgrel=1\n",
		"pkgver=1\npkgver=2\npkgrel=1\n",
		"pkgver=1\npkgrel+=(2)\n",
	} {
		if _, err := parseRecipeVersion(build); err == nil {
			t.Errorf("accepted %q", build)
		}
	}
}

func TestFormatPRBody(t *testing.T) {
	const header = "Updates package versions, source checksums, and AUR metadata for new upstream releases.\n"
	got, err := formatPRBody(nil)
	if err != nil || got != header {
		t.Fatalf("empty formatPRBody = %q, %v; want %q", got, err, header)
	}
	got, err = formatPRBody([]packageUpdate{
		{Name: "codex-acp", OldVersion: "2.15.0", NewVersion: "2.16.0"},
		{Name: "redis-cli", OldVersion: "8.6.2", NewVersion: "8.12.2"},
	})
	want := header + "\n- `codex-acp`: `2.15.0` -> `2.16.0`\n- `redis-cli`: `8.6.2` -> `8.12.2`\n"
	if err != nil || got != want {
		t.Fatalf("formatPRBody = %q, %v; want %q", got, err, want)
	}
}
