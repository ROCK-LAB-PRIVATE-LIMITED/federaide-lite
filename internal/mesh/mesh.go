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

package mesh

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/gitauth"
	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

var relayMu sync.Mutex

func teamTagForDir(paths *config.Paths, teamDir string) string {
	if teamDir == "" || teamDir == paths.TeamDir() {
		return paths.TeamTag()
	}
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

func RelayLocalDir(paths *config.Paths, teamDir string) string {
	return filepath.Join(config.SysDir(), "mesh_relays", teamTagForDir(paths, teamDir))
}

func GetOrCreateSeed(paths *config.Paths, ks *config.Keystore, teamDir string) (string, error) {
	tag := teamTagForDir(paths, teamDir)
	seed, err := ks.Get("mesh_seed_" + tag)
	if err != nil || strings.TrimSpace(seed) == "" {
		seed, err = ks.Get("federation_user_seed")
	}
	if err != nil || strings.TrimSpace(seed) == "" {
		buf := make([]byte, 32)
		if _, rErr := io.ReadFull(rand.Reader, buf); rErr != nil {
			return "", rErr
		}
		seed = hex.EncodeToString(buf)
		if sErr := ks.Set("mesh_seed_"+tag, seed); sErr != nil {
			return "", sErr
		}
	}
	return strings.TrimSpace(seed), nil
}

func SetSeed(paths *config.Paths, ks *config.Keystore, seedPhrase, teamDir string) error {
	tag := teamTagForDir(paths, teamDir)
	return ks.Set("mesh_seed_"+tag, strings.TrimSpace(seedPhrase))
}

func GetRelayCredentials(paths *config.Paths, ks *config.Keystore, teamDir string) (relayURL, user, pat string) {
	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	var ts config.TeamSettings
	if teamDir == paths.TeamDir() {
		ts = paths.LoadTeamSettings()
	} else if raw, err := os.ReadFile(filepath.Join(teamDir, "team_settings.json")); err == nil {
		_ = json.Unmarshal(raw, &ts)
	}
	relayURL = strings.TrimSpace(ts.MeshRelayURL)
	if relayURL == "" {
		relayURL = strings.TrimSpace(config.LoadGlobalSettings().MeshRelayURL)
	}
	tag := teamTagForDir(paths, teamDir)
	if ks != nil && !ks.NeedsUnlock() {
		if u, err := ks.Get("mesh_relay_user_" + tag); err == nil && u != "" {
			user = u
		} else {
			user, _ = ks.Get("mesh_relay_user")
		}
		if p, err := ks.Get("mesh_relay_pat_" + tag); err == nil && p != "" {
			pat = p
		} else {
			pat, _ = ks.Get("mesh_relay_pat")
		}
	}
	return relayURL, user, pat
}

func SaveRelayCredentials(paths *config.Paths, ks *config.Keystore, relayURL, user, pat, teamDir string) error {
	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	if teamDir == paths.TeamDir() {
		ts := paths.LoadTeamSettings()
		ts.MeshRelayURL = strings.TrimSpace(relayURL)
		if err := paths.SaveTeamSettings(ts); err != nil {
			return err
		}
	} else {
		ts := config.TeamSettings{Theme: "tokyo-night"}
		tsFile := filepath.Join(teamDir, "team_settings.json")
		if raw, err := os.ReadFile(tsFile); err == nil {
			_ = json.Unmarshal(raw, &ts)
		}
		ts.MeshRelayURL = strings.TrimSpace(relayURL)
		if b, err := json.MarshalIndent(ts, "", "    "); err == nil {
			_ = config.AtomicWriteFile(tsFile, b, 0o644)
		}
	}

	tag := teamTagForDir(paths, teamDir)
	if ks != nil && !ks.NeedsUnlock() {
		if strings.TrimSpace(user) != "" {
			if err := ks.Set("mesh_relay_user_"+tag, strings.TrimSpace(user)); err != nil {
				return err
			}
		}
		if strings.TrimSpace(pat) != "" {
			if err := ks.Set("mesh_relay_pat_"+tag, strings.TrimSpace(pat)); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeriveSigningKey derives deterministic RFC 8032 Ed25519 keys via HKDF-SHA256
// matching team_mesh.py derive_keys byte-for-byte.
func DeriveSigningKey(seed string) (ed25519.PublicKey, ed25519.PrivateKey, string, error) {
	r := hkdf.New(sha256.New, []byte(seed), []byte("FEDERaiDE-Team-Mesh-Salt-v1"), []byte("team-keys"))
	keyMaterial := make([]byte, 64)
	if _, err := io.ReadFull(r, keyMaterial); err != nil {
		return nil, nil, "", err
	}
	priv := ed25519.NewKeyFromSeed(keyMaterial[:32])
	pub := priv.Public().(ed25519.PublicKey)
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, nil, "", err
	}
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	return pub, priv, pemStr, nil
}

func buildAuthURL(rawURL, user string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid relay URL: %s", rawURL)
	}
	uPart := "git"
	if strings.TrimSpace(user) != "" {
		uPart = strings.TrimSpace(user)
	}
	host := u.Host
	if idx := strings.LastIndex(host, "@"); idx != -1 {
		host = host[idx+1:]
	}
	u.User = url.User(uPart)
	u.Host = host
	return u.String(), nil
}

func runRelayGit(dir string, env []string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if env != nil {
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func SyncRelayRepo(paths *config.Paths, ks *config.Keystore, teamDir string, onAlert func(string)) bool {
	relayMu.Lock()
	defer relayMu.Unlock()
	return syncRelayRepoLocked(paths, ks, teamDir, onAlert)
}

func syncRelayRepoLocked(paths *config.Paths, ks *config.Keystore, teamDir string, onAlert func(string)) bool {
	relayURL, user, pat := GetRelayCredentials(paths, ks, teamDir)
	if relayURL == "" || pat == "" {
		return false
	}
	safeURL, err := buildAuthURL(relayURL, user)
	if err != nil {
		return false
	}
	relayDir := RelayLocalDir(paths, teamDir)

	var ok bool
	_ = gitauth.WithAskpassContext(context.Background(), pat, func() {
		if onAlert != nil {
			onAlert("SECURITY ALERT: Relay Git PAT was probed or intercepted! Rotate your token immediately!")
		}
	}, func(env []string) error {
		gitDir := filepath.Join(relayDir, ".git")
		if _, err := os.Stat(gitDir); os.IsNotExist(err) {
			_ = os.RemoveAll(relayDir)
			if err := os.MkdirAll(relayDir, 0o755); err != nil {
				return nil
			}
			if _, cErr := runRelayGit("", env, 45*time.Second, "-c", "credential.helper=", "clone", safeURL, relayDir); cErr != nil {
				return nil
			}
			_, _ = runRelayGit(relayDir, nil, 10*time.Second, "remote", "set-url", "origin", relayURL)
			_, _ = runRelayGit(relayDir, nil, 10*time.Second, "config", "user.name", "FED-LITE-Mesh")
			_, _ = runRelayGit(relayDir, nil, 10*time.Second, "config", "user.email", "mesh@local")
		} else {
			_, _ = runRelayGit(relayDir, nil, 10*time.Second, "add", "-A")
			if st, err := runRelayGit(relayDir, nil, 10*time.Second, "status", "--porcelain"); err == nil && strings.TrimSpace(st) != "" {
				_, _ = runRelayGit(relayDir, nil, 10*time.Second, "-c", "user.name=FED-LITE-Mesh", "-c", "user.email=mesh@local", "commit", "-m", "Local relay state commit")
			}
			branch := "main"
			if br, err := runRelayGit(relayDir, nil, 10*time.Second, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
				if b := strings.TrimSpace(br); b != "" && b != "HEAD" {
					branch = b
				}
			}
			_, _ = runRelayGit(relayDir, env, 30*time.Second, "-c", "credential.helper=", "fetch", safeURL, branch)
			if info, err := os.Stat(filepath.Join(relayDir, ".git", "FETCH_HEAD")); err == nil && info.Size() > 0 {
				_, _ = runRelayGit(relayDir, env, 15*time.Second, "-c", "user.name=FED-LITE-Mesh", "-c", "user.email=mesh@local", "-c", "credential.helper=", "merge", "--no-edit", "-X", "theirs", "FETCH_HEAD")
			}
		}

		giPath := filepath.Join(relayDir, ".gitignore")
		giData, _ := os.ReadFile(giPath)
		if !strings.Contains(string(giData), "*.processed") {
			f, err := os.OpenFile(giPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
			if err == nil {
				_, _ = f.WriteString("\n*.processed\n")
				_ = f.Close()
				_, _ = runRelayGit(relayDir, nil, 10*time.Second, "add", ".gitignore")
				_, _ = runRelayGit(relayDir, nil, 10*time.Second, "-c", "user.name=FED-LITE-Mesh", "-c", "user.email=mesh@local", "commit", "-m", "Ignore processed message files")
			}
		}
		ok = true
		return nil
	})
	return ok
}

func pushRelayRepoLocked(paths *config.Paths, ks *config.Keystore, teamDir string, onAlert func(string)) bool {
	relayURL, user, pat := GetRelayCredentials(paths, ks, teamDir)
	relayDir := RelayLocalDir(paths, teamDir)
	if relayURL == "" || pat == "" {
		return false
	}
	if _, err := os.Stat(relayDir); os.IsNotExist(err) {
		return false
	}
	safeURL, err := buildAuthURL(relayURL, user)
	if err != nil {
		return false
	}

	var ok bool
	_ = gitauth.WithAskpassContext(context.Background(), pat, func() {
		if onAlert != nil {
			onAlert("SECURITY ALERT: Relay Git PAT was probed or intercepted! Rotate your token immediately!")
		}
	}, func(env []string) error {
		branch := "main"
		if br, err := runRelayGit(relayDir, nil, 10*time.Second, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
			if b := strings.TrimSpace(br); b != "" && b != "HEAD" {
				branch = b
			}
		}
		_, _ = runRelayGit(relayDir, env, 30*time.Second, "-c", "credential.helper=", "fetch", safeURL, branch)
		if info, err := os.Stat(filepath.Join(relayDir, ".git", "FETCH_HEAD")); err == nil && info.Size() > 0 {
			_, _ = runRelayGit(relayDir, env, 15*time.Second, "-c", "user.name=FED-LITE-Mesh", "-c", "user.email=mesh@local", "-c", "credential.helper=", "merge", "--no-edit", "-X", "theirs", "FETCH_HEAD")
		}
		_, _ = runRelayGit(relayDir, nil, 15*time.Second, "add", ".")
		if st, err := runRelayGit(relayDir, nil, 10*time.Second, "status", "--porcelain"); err == nil && strings.TrimSpace(st) != "" {
			_, _ = runRelayGit(relayDir, nil, 15*time.Second, "-c", "user.name=FED-LITE-Mesh", "-c", "user.email=mesh@local", "commit", "-m", "Mesh State Update")
		}
		if _, pErr := runRelayGit(relayDir, env, 30*time.Second, "-c", "credential.helper=", "push", safeURL, "HEAD:"+branch); pErr == nil {
			ok = true
		}
		return nil
	})
	return ok
}

func PublishTeamManifest(paths *config.Paths, ks *config.Keystore, myTeam, readmeContent, teamDir, oldTeamName string, onAlert func(string)) bool {
	relayMu.Lock()
	defer relayMu.Unlock()

	if !syncRelayRepoLocked(paths, ks, teamDir, onAlert) {
		return false
	}
	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	if myTeam == "" {
		myTeam = paths.TeamName()
	}
	relayDir := RelayLocalDir(paths, teamDir)

	stale := map[string]bool{}
	if oldTeamName != "" && !strings.EqualFold(oldTeamName, myTeam) {
		stale[oldTeamName] = true
	}
	for sName := range stale {
		for _, sub := range []string{"teams", "messages"} {
			sp := filepath.Join(relayDir, sub, sName)
			if _, err := os.Stat(sp); err == nil {
				_ = os.RemoveAll(sp)
				_, _ = runRelayGit(relayDir, nil, 10*time.Second, "rm", "-rf", sub+"/"+sName)
			}
		}
	}

	relayTeamDir := filepath.Join(relayDir, "teams", myTeam)
	_ = os.MkdirAll(relayTeamDir, 0o755)
	_ = os.WriteFile(filepath.Join(relayTeamDir, "README.md"), []byte(readmeContent), 0o644)

	seed, err := GetOrCreateSeed(paths, ks, teamDir)
	if err != nil {
		return false
	}
	_, _, pubPEM, err := DeriveSigningKey(seed)
	if err != nil {
		return false
	}
	manifest := map[string]any{
		"team_name":  myTeam,
		"pubkey":     pubPEM,
		"updated_at": float64(time.Now().Unix()),
	}
	b, _ := json.MarshalIndent(manifest, "", "    ")
	_ = os.WriteFile(filepath.Join(relayTeamDir, "identity.json"), b, 0o644)
	return pushRelayRepoLocked(paths, ks, teamDir, onAlert)
}

func UnpublishTeam(paths *config.Paths, ks *config.Keystore, teamName, teamDir string, onAlert func(string)) bool {
	relayMu.Lock()
	defer relayMu.Unlock()
	if !syncRelayRepoLocked(paths, ks, teamDir, onAlert) {
		return false
	}
	relayDir := RelayLocalDir(paths, teamDir)
	removed := false
	for _, sub := range []string{"teams", "messages"} {
		p := filepath.Join(relayDir, sub, teamName)
		if _, err := os.Stat(p); err == nil {
			_ = os.RemoveAll(p)
			_, _ = runRelayGit(relayDir, nil, 10*time.Second, "rm", "-rf", sub+"/"+teamName)
			removed = true
		}
	}
	if removed {
		return pushRelayRepoLocked(paths, ks, teamDir, onAlert)
	}
	return true
}

func AutoPublishManifest(paths *config.Paths, ks *config.Keystore, teamDir string, onAlert func(string)) bool {
	urlStr, _, pat := GetRelayCredentials(paths, ks, teamDir)
	if urlStr == "" || pat == "" {
		return false
	}
	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	readmeBytes, _ := os.ReadFile(filepath.Join(teamDir, "README.md"))
	return PublishTeamManifest(paths, ks, paths.TeamName(), string(readmeBytes), teamDir, "", onAlert)
}

// PeerTeamNames reads the local relay roster without fetching or loading charters.
// os.ReadDir returns names in a stable order for tool schemas.
func PeerTeamNames(paths *config.Paths, teamDir string) []string {
	if url, _, _ := GetRelayCredentials(paths, nil, teamDir); url == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(RelayLocalDir(paths, teamDir), "teams"))
	if err != nil {
		return nil
	}
	var names []string
	myTeam := paths.TeamName()
	for _, ent := range entries {
		if ent.IsDir() && !strings.EqualFold(ent.Name(), myTeam) {
			names = append(names, ent.Name())
		}
	}
	return names
}

func DiscoverPeerTeams(paths *config.Paths, teamDir string) map[string]string {
	teamsDir := filepath.Join(RelayLocalDir(paths, teamDir), "teams")
	peers := map[string]string{}
	for _, tName := range PeerTeamNames(paths, teamDir) {
		charter := "No charter description provided."
		if raw, err := os.ReadFile(filepath.Join(teamsDir, tName, "README.md")); err == nil {
			if s := strings.TrimSpace(string(raw)); s != "" {
				charter = s
			}
		}
		peers[tName] = charter
	}
	return peers
}

func getPeerTeamPubkey(paths *config.Paths, teamName, teamDir string) (ed25519.PublicKey, error) {
	relayDir := RelayLocalDir(paths, teamDir)
	idPath := filepath.Join(relayDir, "teams", teamName, "identity.json")
	raw, err := os.ReadFile(idPath)
	if err != nil {
		return nil, fmt.Errorf("sender team '%s' is not registered in the channel relay", teamName)
	}
	var doc struct {
		Pubkey string `json:"pubkey"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Pubkey == "" {
		return nil, fmt.Errorf("no public key registered for team '%s'", teamName)
	}
	blk, _ := pem.Decode([]byte(doc.Pubkey))
	if blk == nil {
		return nil, fmt.Errorf("invalid PEM public key for team '%s'", teamName)
	}
	parsed, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("public key for team '%s' is not Ed25519", teamName)
	}
	return pub, nil
}

type BundleManifest struct {
	MsgID          string  `json:"msg_id"`
	Timestamp      float64 `json:"timestamp"`
	FromTeam       string  `json:"from_team"`
	TargetTeam     string  `json:"target_team"`
	Instruction    string  `json:"instruction"`
	HasAttachments bool    `json:"has_attachments"`
}

type bundleHeader struct {
	Version    string `json:"version"`
	MsgID      string `json:"msg_id"`
	FromTeam   string `json:"from_team"`
	TargetTeam string `json:"target_team"`
	Nonce      string `json:"nonce"`
	Tag        string `json:"tag"`
	Ephemeral  string `json:"ephemeral"`
	Pubkey     string `json:"pubkey"`
}

func PackageAndEncrypt(paths *config.Paths, ks *config.Keystore, instruction string, attachments []string, targetTeam, fromTeam, teamDir string) ([]byte, string, error) {
	seed, err := GetOrCreateSeed(paths, ks, teamDir)
	if err != nil {
		return nil, "", err
	}
	_, signPriv, pubPEM, err := DeriveSigningKey(seed)
	if err != nil {
		return nil, "", err
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	usedNames := map[string]bool{}
	hasFiles := false
	for _, f := range attachments {
		if strings.TrimSpace(f) == "" {
			continue
		}
		target := f
		if !filepath.IsAbs(target) {
			target = filepath.Join(paths.WorkspaceDir(), f)
		}
		info, statErr := os.Stat(target)
		if statErr != nil || info.IsDir() {
			continue
		}
		arc := filepath.Base(target)
		if rel, rErr := filepath.Rel(paths.WorkspaceDir(), target); rErr == nil && !strings.HasPrefix(rel, "..") {
			arc = filepath.ToSlash(rel)
		}
		baseArc := arc
		idx := 1
		for usedNames[arc] {
			ext := filepath.Ext(baseArc)
			arc = fmt.Sprintf("%s_%d%s", strings.TrimSuffix(baseArc, ext), idx, ext)
			idx++
		}
		usedNames[arc] = true
		w, wErr := zw.Create(arc)
		if wErr != nil {
			continue
		}
		rawFile, rErr := os.ReadFile(target)
		if rErr != nil {
			continue
		}
		if _, wErr := w.Write(rawFile); wErr == nil {
			hasFiles = true
		}
	}
	_ = zw.Close()
	rawZip := zipBuf.Bytes()
	if !hasFiles {
		rawZip = nil
	}

	msgID := fmt.Sprintf("msg_%d", time.Now().UnixMilli())
	manifest := BundleManifest{
		MsgID:          msgID,
		Timestamp:      float64(time.Now().UnixNano()) / 1e9,
		FromTeam:       fromTeam,
		TargetTeam:     targetTeam,
		Instruction:    instruction,
		HasAttachments: hasFiles,
	}
	manifestBytes, _ := json.Marshal(manifest)

	ephemeral := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, ephemeral); err != nil {
		return nil, "", err
	}
	ikm := append([]byte(seed), ephemeral...)
	sessionKey := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, []byte("session-salt"), nil), sessionKey); err != nil {
		return nil, "", err
	}

	var payload bytes.Buffer
	payload.Write(manifestBytes)
	payload.WriteString("\n---ZIP---\n")
	payload.Write(rawZip)

	aead, err := chacha20poly1305.New(sessionKey)
	if err != nil {
		return nil, "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, "", err
	}
	sealed := aead.Seal(nil, nonce, payload.Bytes(), nil)
	tagSize := aead.Overhead()
	ciphertext := sealed[:len(sealed)-tagSize]
	tag := sealed[len(sealed)-tagSize:]

	hdr := bundleHeader{
		Version:    "1.0",
		MsgID:      msgID,
		FromTeam:   fromTeam,
		TargetTeam: targetTeam,
		Nonce:      hex.EncodeToString(nonce),
		Tag:        hex.EncodeToString(tag),
		Ephemeral:  hex.EncodeToString(ephemeral),
		Pubkey:     pubPEM,
	}
	hdrBytes, _ := json.Marshal(hdr)
	sig := ed25519.Sign(signPriv, append(append([]byte(nil), hdrBytes...), ciphertext...))

	var out bytes.Buffer
	out.Write(hdrBytes)
	out.WriteString("\n---SIG---\n")
	out.Write(sig)
	out.WriteString("\n---DATA---\n")
	out.Write(ciphertext)
	return out.Bytes(), msgID, nil
}

func UnpackAndDecrypt(paths *config.Paths, ks *config.Keystore, rawBundle []byte, stageDir, teamDir string) (BundleManifest, []string, error) {
	seed, err := GetOrCreateSeed(paths, ks, teamDir)
	if err != nil {
		return BundleManifest{}, nil, err
	}
	parts := bytes.SplitN(rawBundle, []byte("\n---SIG---\n"), 2)
	if len(parts) != 2 {
		return BundleManifest{}, nil, errors.New("malformed fedmsg bundle (missing SIG)")
	}
	hdrBytes := parts[0]
	sigAndData := bytes.SplitN(parts[1], []byte("\n---DATA---\n"), 2)
	if len(sigAndData) != 2 {
		return BundleManifest{}, nil, errors.New("malformed fedmsg bundle (missing DATA)")
	}
	sig := sigAndData[0]
	ciphertext := sigAndData[1]

	var hdr bundleHeader
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return BundleManifest{}, nil, err
	}
	pub, err := getPeerTeamPubkey(paths, hdr.FromTeam, teamDir)
	if err != nil {
		return BundleManifest{}, nil, err
	}
	if !ed25519.Verify(pub, append(append([]byte(nil), hdrBytes...), ciphertext...), sig) {
		return BundleManifest{}, nil, errors.New("Ed25519 signature verification failed")
	}

	ephemeral, err := hex.DecodeString(hdr.Ephemeral)
	if err != nil {
		return BundleManifest{}, nil, err
	}
	nonce, err := hex.DecodeString(hdr.Nonce)
	if err != nil {
		return BundleManifest{}, nil, err
	}
	tag, err := hex.DecodeString(hdr.Tag)
	if err != nil {
		return BundleManifest{}, nil, err
	}

	ikm := append([]byte(seed), ephemeral...)
	sessionKey := make([]byte, 32)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, []byte("session-salt"), nil), sessionKey); err != nil {
		return BundleManifest{}, nil, err
	}

	aead, err := chacha20poly1305.New(sessionKey)
	if err != nil {
		return BundleManifest{}, nil, err
	}
	combined := append(append([]byte(nil), ciphertext...), tag...)
	decrypted, err := aead.Open(nil, nonce, combined, nil)
	if err != nil {
		return BundleManifest{}, nil, fmt.Errorf("decryption failed (check channel PSK): %w", err)
	}

	decParts := bytes.SplitN(decrypted, []byte("\n---ZIP---\n"), 2)
	if len(decParts) != 2 {
		return BundleManifest{}, nil, errors.New("malformed decrypted payload")
	}
	var manifest BundleManifest
	if err := json.Unmarshal(decParts[0], &manifest); err != nil {
		return BundleManifest{}, nil, err
	}

	var extracted []string
	rawZip := decParts[1]
	if len(rawZip) > 0 {
		outDir, _ := filepath.Abs(filepath.Join(stageDir, manifest.MsgID))
		_ = os.MkdirAll(outDir, 0o755)
		zr, zErr := zip.NewReader(bytes.NewReader(rawZip), int64(len(rawZip)))
		if zErr == nil {
			for _, f := range zr.File {
				target, _ := filepath.Abs(filepath.Join(outDir, f.Name))
				rel, rErr := filepath.Rel(outDir, target)
				if rErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					continue // skip path traversal
				}
				if f.FileInfo().IsDir() {
					_ = os.MkdirAll(target, 0o755)
					continue
				}
				_ = os.MkdirAll(filepath.Dir(target), 0o755)
				rc, oErr := f.Open()
				if oErr != nil {
					continue
				}
				wf, cErr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
				if cErr == nil {
					_, _ = io.Copy(wf, rc)
					_ = wf.Close()
					extracted = append(extracted, target)
				}
				_ = rc.Close()
			}
		}
	}
	return manifest, extracted, nil
}

func SendDispatch(paths *config.Paths, ks *config.Keystore, targetTeam, instruction string, attachments []string, teamDir string, onAlert func(string)) string {
	relayMu.Lock()
	defer relayMu.Unlock()

	if !syncRelayRepoLocked(paths, ks, teamDir, onAlert) {
		return "Error: Could not sync with relay repo. Check Relay URL/PAT via /team relay."
	}
	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	fromTeam := paths.TeamName()
	relayDir := RelayLocalDir(paths, teamDir)
	teamsDir := filepath.Join(relayDir, "teams")

	entries, _ := os.ReadDir(teamsDir)
	var validTeams []string
	matched := ""
	for _, ent := range entries {
		if ent.IsDir() {
			validTeams = append(validTeams, ent.Name())
			if strings.EqualFold(ent.Name(), strings.TrimSpace(targetTeam)) {
				matched = ent.Name()
			}
		}
	}
	if matched == "" {
		var peers []string
		for _, vt := range validTeams {
			if !strings.EqualFold(vt, fromTeam) {
				peers = append(peers, "'"+vt+"'")
			}
		}
		pStr := "None"
		if len(peers) > 0 {
			pStr = strings.Join(peers, ", ")
		}
		return fmt.Sprintf("Error: No such team '%s'. Registered peers on this channel: [%s]. Dispatch rejected.", targetTeam, pStr)
	}
	if strings.EqualFold(matched, fromTeam) {
		return fmt.Sprintf("Error: Cannot dispatch message to your own team ('%s').", fromTeam)
	}

	bundle, msgID, err := PackageAndEncrypt(paths, ks, instruction, attachments, matched, fromTeam, teamDir)
	if err != nil {
		return fmt.Sprintf("Error packaging dispatch: %v", err)
	}

	inbox := filepath.Join(relayDir, "messages", matched)
	_ = os.MkdirAll(inbox, 0o755)
	_ = os.WriteFile(filepath.Join(inbox, msgID+".fedmsg"), bundle, 0o644)
	metaBytes, _ := json.Marshal(map[string]any{
		"msg_id":      msgID,
		"from_team":   fromTeam,
		"target_team": matched,
		"ticks":       1,
		"created":     float64(time.Now().Unix()),
	})
	_ = os.WriteFile(filepath.Join(inbox, msgID+".meta.json"), metaBytes, 0o644)

	if !pushRelayRepoLocked(paths, ks, teamDir, onAlert) {
		return "Error: Failed to push dispatch package to relay repo."
	}
	return fmt.Sprintf("[Single Tick] Dispatch package '%s' stored in relay inbox for team '%s'.", msgID, matched)
}

func EmitACK(paths *config.Paths, ks *config.Keystore, msgID, forTeam, status, teamDir string, onAlert func(string)) {
	relayMu.Lock()
	defer relayMu.Unlock()
	relayDir := RelayLocalDir(paths, teamDir)
	acksDir := filepath.Join(relayDir, "acks")
	_ = os.MkdirAll(acksDir, 0o755)
	b, _ := json.Marshal(map[string]any{
		"msg_id":   msgID,
		"for_team": forTeam,
		"status":   status,
		"time":     float64(time.Now().Unix()),
	})
	_ = os.WriteFile(filepath.Join(acksDir, "ack_"+msgID+".json"), b, 0o644)
	_ = pushRelayRepoLocked(paths, ks, teamDir, onAlert)
}

func processACKsAndPurgeLocked(paths *config.Paths, ks *config.Keystore, teamDir string, onAlert func(string)) {
	relayDir := RelayLocalDir(paths, teamDir)
	if _, err := os.Stat(relayDir); os.IsNotExist(err) {
		return
	}
	acksDir := filepath.Join(relayDir, "acks")
	entries, err := os.ReadDir(acksDir)
	if err != nil {
		return
	}
	purgedAny := false
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasPrefix(name, "ack_") || !strings.HasSuffix(name, ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(acksDir, name))
		if err != nil {
			continue
		}
		var ack struct {
			MsgID  string `json:"msg_id"`
			Status string `json:"status"`
		}
		if json.Unmarshal(raw, &ack) != nil || ack.Status != "triple_tick" {
			continue
		}
		msgsRoot := filepath.Join(relayDir, "messages")
		teamSubs, _ := os.ReadDir(msgsRoot)
		for _, sub := range teamSubs {
			if !sub.IsDir() {
				continue
			}
			pkg := filepath.Join(msgsRoot, sub.Name(), ack.MsgID+".fedmsg")
			proc := pkg + ".processed"
			meta := filepath.Join(msgsRoot, sub.Name(), ack.MsgID+".meta.json")
			for _, cand := range []string{pkg, proc} {
				if _, err := os.Stat(cand); err == nil {
					_ = os.Remove(cand)
					_, _ = runRelayGit(relayDir, nil, 15*time.Second, "add", "-A")
					_, _ = runRelayGit(relayDir, nil, 15*time.Second, "commit", "-m", "Purge acknowledged message "+ack.MsgID)
					purgedAny = true
				}
			}
			if rawM, err := os.ReadFile(meta); err == nil {
				var mDoc map[string]any
				if json.Unmarshal(rawM, &mDoc) == nil && mDoc["status"] == "purged" {
					continue
				}
				b, _ := json.Marshal(map[string]any{"msg_id": ack.MsgID, "ticks": 3, "status": "purged"})
				_ = os.WriteFile(meta, b, 0o644)
			}
		}
	}
	if purgedAny {
		_ = pushRelayRepoLocked(paths, ks, teamDir, onAlert)
	}
}

type IncomingDispatch struct {
	MsgID       string
	SenderTeam  string
	Instruction string
	Attachments []string
	Remaining   int
}

func PollInbox(paths *config.Paths, ks *config.Keystore, teamDir string, onAlert func(string)) (*IncomingDispatch, error) {
	relayMu.Lock()
	if !syncRelayRepoLocked(paths, ks, teamDir, onAlert) {
		relayMu.Unlock()
		return nil, nil
	}
	processACKsAndPurgeLocked(paths, ks, teamDir, onAlert)
	relayMu.Unlock()

	if teamDir == "" {
		teamDir = paths.TeamDir()
	}
	myTeam := paths.TeamName()
	relayDir := RelayLocalDir(paths, teamDir)
	myInbox := filepath.Join(relayDir, "messages", myTeam)
	entries, err := os.ReadDir(myInbox)
	if err != nil {
		return nil, nil
	}
	var fedmsgs []string
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".fedmsg") {
			fedmsgs = append(fedmsgs, ent.Name())
		}
	}
	if len(fedmsgs) == 0 {
		return nil, nil
	}

	fpath := filepath.Join(myInbox, fedmsgs[0])
	procPath := fpath + ".processed"
	if err := os.Rename(fpath, procPath); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(procPath)
	if err != nil {
		return nil, err
	}
	stageDir := filepath.Join(teamDir, ".inbox_artifacts")
	manifest, extracted, err := UnpackAndDecrypt(paths, ks, raw, stageDir, teamDir)
	if err != nil {
		return nil, err
	}

	EmitACK(paths, ks, manifest.MsgID, manifest.FromTeam, "triple_tick", teamDir, onAlert)

	return &IncomingDispatch{
		MsgID:       manifest.MsgID,
		SenderTeam:  manifest.FromTeam,
		Instruction: manifest.Instruction,
		Attachments: extracted,
		Remaining:   len(fedmsgs) - 1,
	}, nil
}
