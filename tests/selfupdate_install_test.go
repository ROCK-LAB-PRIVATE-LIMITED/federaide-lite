//go:build !windows

package tests

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rock-lab/fedlite/internal/selfupdate"
)

func TestInstallOnlyReplacesVerifiedTarget(t *testing.T) {
	const tag = "v3.0.0"
	const name = "federaide-iphone-" + tag
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("new")))
	for _, tc := range []struct {
		label, version, asset, body, manifest string
		requests                              int
		success, skip                         bool
	}{
		{"existing command", tag, name, "new", digest + "  " + name, 3, false, false},
		{"verified", tag, name, "new", digest + "  " + name, 3, true, false},
		{"older", "v2.2.3", name, "", "", 1, false, true},
		{"invalid", "v3.0.0-beta", name, "", "", 1, false, false},
		{"missing platform", tag, "other", "", "", 1, false, false},
		{"wrong checksum entry", tag, name, "new", digest + "  " + name + ".bak", 2, false, false},
		{"truncated", tag, name, "ne", digest + "  " + name, 3, false, false},
		{"oversized", tag, name, "new!", digest + "  " + name, 3, false, false},
		{"corrupt", tag, name, "bad", digest + "  " + name, 3, false, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			dir := t.TempDir()
			dest, link := filepath.Join(dir, "real"), filepath.Join(dir, "fedlite")
			if err := os.WriteFile(dest, []byte("old"), 0750); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dest, link); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(dir, "federaide")
			expectedFiles := 2
			if tc.label == "existing command" {
				if err := os.WriteFile(target, []byte("python"), 0755); err != nil {
					t.Fatal(err)
				}
				expectedFiles++
			}
			calls := 0
			client := &http.Client{Transport: embeddingTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				var body string
				switch filepath.Base(r.URL.Path) {
				case "latest":
					body = fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":%q,"size":3}]}`, tc.version, tc.asset)
				case "checksums.txt":
					body = tc.manifest
				case name:
					body = tc.body
				default:
					t.Fatalf("unexpected URL %s", r.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			var progress selfupdate.Progress
			got, err := selfupdate.InstallLatest(t.Context(), client, link, true, &progress)
			if (err == nil) != (tc.success || tc.skip) || calls != tc.requests {
				t.Fatalf("calls %d, error %v", calls, err)
			}
			want, version := "old", ""
			if tc.success {
				expectedFiles++
				version = tag
				if b, e := os.ReadFile(filepath.Join(dir, "federaide")); e != nil || string(b) != "new" {
					t.Fatal(string(b), e)
				}
				if progress.Bytes.Load() != 3 || progress.Total.Load() != 3 {
					t.Error("incorrect download progress")
				}
			}
			if got != version {
				t.Errorf("returned tag %q", got)
			}
			if data, err := os.ReadFile(dest); err != nil || string(data) != want {
				t.Errorf("target %q, %v", data, err)
			}
			if info, err := os.Stat(dest); err != nil || info.Mode().Perm() != 0750 {
				t.Errorf("executable mode lost: %v %v", info, err)
			}
			if target, err := os.Readlink(link); err != nil || target != dest {
				t.Error("launcher symlink replaced")
			}
			if tc.label == "existing command" {
				if b, e := os.ReadFile(target); e != nil || string(b) != "python" || progress.Retire != nil {
					t.Fatal("existing command changed", string(b), e)
				}
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != expectedFiles {
				t.Errorf("staging residue %v %v", files, err)
			}
			if tc.success {
				if err := progress.Retire(); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(link); !os.IsNotExist(err) {
					t.Fatal("old launcher remains")
				}
				if b, err := os.ReadFile(dest); err != nil || string(b) != "old" {
					t.Fatal("symlink target changed")
				}
			}
		})
	}
}
