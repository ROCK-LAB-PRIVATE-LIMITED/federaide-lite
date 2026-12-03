/*
 * FEDERaiDE-Lite is a TUI agent harness that runs (almost) everywhere.
 * Copyright (C) 2026-2027  ROCK LAB PRIVATE LIMITED
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU Affero General Public License as published
 * by the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU Affero General Public License for more details.
 *
 * You should have received a copy of the GNU Affero General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package teamgit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rock-lab/fedlight/internal/config"
	"github.com/rock-lab/fedlight/internal/debuglog"
	"github.com/rock-lab/fedlight/internal/gitauth"
	"github.com/rock-lab/fedlight/internal/store"
)

var commitMu sync.Mutex

const defaultGitignore = `# 1. Ignore all files and folders in the root by default
/*
/.*

# 2. Whitelist .gitignore and allowed root files
!.gitignore
!/known_mcp_tools.json
!/session_names.json
!/team_settings.json
!/README.md

# 3. Whitelist only the 3 permitted root folders
!/agents/
!/sessions/
!/nomem_sessions/

# 4. Inside permitted folders, ignore all files by default
agents/**
sessions/**
nomem_sessions/**

# 5. Allow directory traversal into subdirectories
!agents/**/
!sessions/**/
!nomem_sessions/**/

# 6. Exclusively allow .json and .md files at any depth
!agents/**/*.json
!agents/**/*.md
!sessions/**/*.json
!sessions/**/*.md
!nomem_sessions/**/*.json
!nomem_sessions/**/*.md

# 7. Strictly ignore hidden files, venvs, databases, and caches
.*
**/.*
!.gitignore
*.db*
**/venv/
**/.venv/
**/__pycache__/
`

func InitTeamGitRepo(paths *config.Paths, ks *config.Keystore, db *store.DB, onAlert func(string)) {
	teamDir := paths.TeamDir()
	_ = os.MkdirAll(teamDir, 0o755)

	giPath := filepath.Join(teamDir, ".gitignore")
	if _, err := os.Stat(giPath); os.IsNotExist(err) {
		_ = os.WriteFile(giPath, []byte(defaultGitignore), 0o644)
	}

	gitDir := filepath.Join(teamDir, ".git")
	if _, err := os.Stat(gitDir); os.IsNotExist(err) {
		runGit(teamDir, nil, "init")
		runGit(teamDir, nil, "config", "user.name", "FED-LITE")
		runGit(teamDir, nil, "config", "user.email", "harness@local")
		if db != nil {
			_ = db.FlushWAL()
		}
		runGit(teamDir, nil, "add", ".")
		runGit(teamDir, nil, "-c", "user.name=FED-LITE", "-c", "user.email=harness@local", "commit", "-m", "Initial baseline state")
	} else {
		go func() {
			defer debuglog.RecoverWorker("teamgit.initPull")
			_, _ = SyncTeamRemote(paths, ks, db, "pull", teamDir, onAlert)
		}()
	}
}

func runGit(dir string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func GetTeamGitCredentials(paths *config.Paths, ks *config.Keystore, teamDir string) (remoteURL, username, pat string) {
	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	var ts config.TeamSettings
	if teamDir == paths.TeamDir() {
		ts = paths.LoadTeamSettings()
	} else if raw, err := os.ReadFile(filepath.Join(teamDir, "team_settings.json")); err == nil {
		_ = json.Unmarshal(raw, &ts)
	}
	remoteURL = strings.TrimSpace(ts.RemoteURL)
	if remoteURL == "" {
		if _, err := os.Stat(filepath.Join(teamDir, ".git")); err == nil {
			if out, err := runGit(teamDir, nil, "remote", "get-url", "origin"); err == nil {
				remoteURL = strings.TrimSpace(out)
			}
		}
	}

	tag := teamTagForDir(teamDir)
	if ks != nil && !ks.NeedsUnlock() {
		username, _ = ks.Get("git_user_" + tag)
		pat, _ = ks.Get("git_pat_" + tag)
	}
	return remoteURL, username, pat
}

func SaveTeamGitCredentials(paths *config.Paths, ks *config.Keystore, remoteURL, username, pat, teamDir string) error {
	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	cleanURL := strings.TrimSpace(remoteURL)
	if teamDir == paths.TeamDir() {
		ts := paths.LoadTeamSettings()
		ts.RemoteURL = cleanURL
		if err := paths.SaveTeamSettings(ts); err != nil {
			return err
		}
	} else {
		ts := config.TeamSettings{Theme: "tokyo-night"}
		tsFile := filepath.Join(teamDir, "team_settings.json")
		if raw, err := os.ReadFile(tsFile); err == nil {
			_ = json.Unmarshal(raw, &ts)
		}
		ts.RemoteURL = cleanURL
		if b, err := json.MarshalIndent(ts, "", "    "); err == nil {
			_ = config.AtomicWriteFile(tsFile, b, 0o644)
		}
	}

	if _, err := os.Stat(filepath.Join(teamDir, ".git")); err == nil && cleanURL != "" {
		out, _ := runGit(teamDir, nil, "remote")
		hasOrigin := false
		for _, r := range strings.Fields(out) {
			if r == "origin" {
				hasOrigin = true
				break
			}
		}
		if hasOrigin {
			_, _ = runGit(teamDir, nil, "remote", "set-url", "origin", cleanURL)
		} else {
			_, _ = runGit(teamDir, nil, "remote", "add", "origin", cleanURL)
		}
	}

	tag := teamTagForDir(teamDir)
	if ks != nil && !ks.NeedsUnlock() {
		if strings.TrimSpace(username) != "" {
			if err := ks.Set("git_user_"+tag, strings.TrimSpace(username)); err != nil {
				return err
			}
		} else {
			_ = ks.Delete("git_user_" + tag)
		}
		if strings.TrimSpace(pat) != "" {
			if err := ks.Set("git_pat_"+tag, strings.TrimSpace(pat)); err != nil {
				return err
			}
		} else {
			_ = ks.Delete("git_pat_" + tag)
		}
	}
	return nil
}

func teamTagForDir(teamDir string) string {
	base := strings.ToLower(filepath.Base(teamDir))
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	tag := strings.TrimLeft(b.String(), "_")
	if tag == "" {
		return "default"
	}
	return tag
}

func hasUnmergedIndex(dir string) bool {
	out, err := runGit(dir, nil, "status", "--porcelain")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(out, "\n") {
		if len(line) < 2 {
			continue
		}
		code := line[:2]
		if strings.Contains(code, "U") || code == "AA" || code == "DD" {
			return true
		}
	}
	return false
}

func SyncTeamRemote(paths *config.Paths, ks *config.Keystore, db *store.DB, action, teamDir string, onAlert func(string)) (bool, string) {
	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	if _, err := os.Stat(filepath.Join(teamDir, ".git")); os.IsNotExist(err) {
		return false, "Git repository not initialized."
	}

	remoteURL, username, pat := GetTeamGitCredentials(paths, ks, teamDir)
	if remoteURL == "" {
		return false, "Remote URL not configured."
	}
	if pat == "" {
		return false, "Personal Access Token (PAT) not found in Keyring."
	}
	if hasUnmergedIndex(teamDir) {
		return false, "CONFLICT"
	}

	if db != nil {
		_ = db.FlushWAL()
	}
	if st, err := runGit(teamDir, nil, "status", "--porcelain"); err == nil && strings.TrimSpace(st) != "" && !hasUnmergedIndex(teamDir) {
		_, _ = runGit(teamDir, nil, "add", ".")
		_, _ = runGit(teamDir, nil, "-c", "user.name=FED-LITE", "-c", "user.email=harness@local", "commit", "-m", "Auto-commit before remote sync")
	}

	u, err := url.Parse(remoteURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false, fmt.Sprintf("Invalid remote URL format: %s", remoteURL)
	}
	userPart := "git"
	if strings.TrimSpace(username) != "" {
		userPart = strings.TrimSpace(username)
	}
	host := u.Host
	if atIdx := strings.LastIndex(host, "@"); atIdx != -1 {
		host = host[atIdx+1:]
	}
	u.User = url.User(userPart)
	u.Host = host
	safeURL := u.String()

	branch := "main"
	if brOut, err := runGit(teamDir, nil, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		if b := strings.TrimSpace(brOut); b != "" && b != "HEAD" {
			branch = b
		}
	}

	cleanErr := func(s string) string {
		s = strings.ReplaceAll(s, strings.TrimSpace(pat), "******")
		s = strings.ReplaceAll(s, url.QueryEscape(strings.TrimSpace(pat)), "******")
		return strings.TrimSpace(s)
	}

	var ok bool
	var msg string
	_ = gitauth.WithAskpassContext(context.Background(), pat, func() {
		if onAlert != nil {
			onAlert("SECURITY ALERT: Git PAT was probed or intercepted! Rotate your token immediately!")
		}
	}, func(env []string) error {
		switch action {
		case "pull", "auto-merge":
			if out, fErr := runGit(teamDir, env, "-c", "credential.helper=", "fetch", safeURL, branch); fErr != nil {
				ok, msg = false, cleanErr(out)
				return nil
			}
			if _, mErr := runGit(teamDir, env, "-c", "user.name=FED-LITE", "-c", "user.email=harness@local", "-c", "credential.helper=", "merge", "--no-edit", "FETCH_HEAD"); mErr == nil && !hasUnmergedIndex(teamDir) {
				ok, msg = true, "Merged successfully."
				return nil
			}
			_, _ = runGit(teamDir, env, "merge", "--abort")
			ok, msg = false, "CONFLICT"

		case "push":
			if hasUnmergedIndex(teamDir) {
				ok, msg = false, "CONFLICT"
				return nil
			}
			if _, pErr := runGit(teamDir, env, "-c", "credential.helper=", "push", safeURL, "HEAD:"+branch); pErr == nil {
				ok, msg = true, "Pushed successfully."
				return nil
			}
			ok, msg = false, "CONFLICT"

		case "force-push":
			if out, pErr := runGit(teamDir, env, "-c", "credential.helper=", "push", "--force", safeURL, "HEAD:"+branch); pErr == nil {
				ok, msg = true, "Force pushed successfully."
				return nil
			} else {
				ok, msg = false, cleanErr(out)
			}

		case "hard-reset-remote":
			if out, fErr := runGit(teamDir, env, "-c", "credential.helper=", "fetch", safeURL, branch); fErr != nil {
				ok, msg = false, cleanErr(out)
				return nil
			}
			if out, rErr := runGit(teamDir, env, "reset", "--hard", "FETCH_HEAD"); rErr == nil {
				ok, msg = true, "Reset to remote state successfully."
				return nil
			} else {
				ok, msg = false, cleanErr(out)
			}

		case "sync":
			if _, pErr := runGit(teamDir, env, "-c", "credential.helper=", "push", safeURL, "HEAD:"+branch); pErr == nil {
				ok, msg = true, "Synchronized successfully."
				return nil
			}
			if out, fErr := runGit(teamDir, env, "-c", "credential.helper=", "fetch", safeURL, branch); fErr != nil {
				ok, msg = false, cleanErr(out)
				return nil
			}
			if _, mErr := runGit(teamDir, env, "-c", "user.name=FED-LITE", "-c", "user.email=harness@local", "-c", "credential.helper=", "merge", "--no-edit", "FETCH_HEAD"); mErr == nil && !hasUnmergedIndex(teamDir) {
				if _, p2Err := runGit(teamDir, env, "-c", "credential.helper=", "push", safeURL, "HEAD:"+branch); p2Err == nil {
					ok, msg = true, "Synchronized successfully."
					return nil
				}
			}
			_, _ = runGit(teamDir, env, "merge", "--abort")
			ok, msg = false, "CONFLICT"

		default:
			ok, msg = false, "Unknown action: "+action
		}
		return nil
	})
	return ok, msg
}

func AutoCommitState(paths *config.Paths, ks *config.Keystore, db *store.DB, message string, onAlert func(string)) {
	go func() {
		defer debuglog.RecoverWorker("teamgit.autoCommit")
		commitMu.Lock()
		defer commitMu.Unlock()

		teamDir := paths.TeamDir()
		if _, err := os.Stat(filepath.Join(teamDir, ".git")); os.IsNotExist(err) {
			return
		}
		if db != nil {
			_ = db.FlushWAL()
		}
		st, err := runGit(teamDir, nil, "status", "--porcelain")
		if err != nil || strings.TrimSpace(st) == "" {
			return
		}
		if _, err := runGit(teamDir, nil, "add", "."); err != nil {
			return
		}
		if _, err := runGit(teamDir, nil, "-c", "user.name=Fedlight", "-c", "user.email=harness@local", "commit", "-m", message); err != nil {
			return
		}
		_, _ = SyncTeamRemote(paths, ks, db, "sync", teamDir, onAlert)
	}()
}

func Rollback(paths *config.Paths, ks *config.Keystore, db *store.DB, stepsOrTarget string, onAlert func(string)) (string, error) {
	teamDir := paths.TeamDir()
	if _, err := os.Stat(filepath.Join(teamDir, ".git")); os.IsNotExist(err) {
		return "", fmt.Errorf("git repository not initialized in %s", teamDir)
	}
	target := strings.TrimSpace(stepsOrTarget)
	if target == "" {
		target = "1"
	}
	isDigits := true
	for _, r := range target {
		if r < '0' || r > '9' {
			isDigits = false
			break
		}
	}
	if isDigits {
		target = "HEAD~" + target
	}

	if db != nil {
		_ = db.FlushWAL()
	}
	if out, err := runGit(teamDir, nil, "reset", "--hard", target); err != nil {
		return "", fmt.Errorf("rollback failed: %s (%v)", strings.TrimSpace(out), err)
	}
	_, _ = SyncTeamRemote(paths, ks, db, "force-push", teamDir, onAlert)
	return target, nil
}
