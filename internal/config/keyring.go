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

package config

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

var (
	ErrKeystoreLocked      = errors.New("encrypted keystore is locked; unlock with master password first")
	ErrSecretNotFound      = errors.New("secret not found")
	forceDisableOSKeychain atomic.Bool
	useLightKDF            atomic.Bool
)

func SetDisableOSKeychain(disable bool) {
	forceDisableOSKeychain.Store(disable)
}

func SetLightKDF(light bool) {
	useLightKDF.Store(light)
}

type SecretPair struct {
	Mnemonic string `json:"mnemonic"`
	Secret   string `json:"secret"`
}

type encryptedFileEnvelope struct {
	Salt       string `json:"salt"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
	KDFMem     uint32 `json:"kdf_mem,omitempty"`
	KDFTime    uint32 `json:"kdf_time,omitempty"`
	KDFThreads uint8  `json:"kdf_threads,omitempty"`
}

type Keystore struct {
	osMu           sync.Mutex
	mu             sync.RWMutex
	paths          *Paths
	useOS          bool
	fallbackPath   string
	masterPass     string
	unlocked       bool
	fallbackCache  map[string]string
	fallbackLoaded bool
	cachedSalt     []byte
	cachedKey      []byte
	cachedMem      uint32
	cachedTime     uint32
	cachedThreads  uint8
	secretsCache   []SecretPair
	cacheLoaded    bool
}

func NewKeystore(paths *Paths, useOSKeychain bool) *Keystore {
	if forceDisableOSKeychain.Load() {
		useOSKeychain = false
	}
	return &Keystore{
		paths:        paths,
		useOS:        useOSKeychain,
		fallbackPath: filepath.Join(SysDir(), "keystore.enc.json"),
	}
}

func (k *Keystore) SetUseOSKeychain(useOS bool) {
	if forceDisableOSKeychain.Load() {
		useOS = false
	}
	k.mu.Lock()
	k.useOS = useOS
	k.secretsCache = nil
	k.cacheLoaded = false
	k.mu.Unlock()
}

func (k *Keystore) IsOSKeychainAvailable() bool {
	if forceDisableOSKeychain.Load() || !k.useOS {
		return false
	}
	_, err := keyring.Get(AppServiceName, "__fedlite_probe__")
	return err == nil || errors.Is(err, keyring.ErrNotFound)
}

func (k *Keystore) NeedsUnlock() bool {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if !forceDisableOSKeychain.Load() && k.useOS {
		_, err := keyring.Get(AppServiceName, "__fedlite_probe__")
		if err == nil || errors.Is(err, keyring.ErrNotFound) {
			return false
		}
	}
	return !k.unlocked
}

func (k *Keystore) activeKDFParams() (mem uint32, iter uint32, threads uint8) {
	if useLightKDF.Load() {
		return 8 * 1024, 2, 1
	}
	return 64 * 1024, 3, 4
}

func (k *Keystore) Unlock(password string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if password == "" {
		return errors.New("master password cannot be empty")
	}
	var m map[string]string
	if _, err := os.Stat(k.fallbackPath); err == nil {
		var rErr error
		m, rErr = k.readFallbackMapLocked(password)
		if rErr != nil {
			return fmt.Errorf("invalid master password: %w", rErr)
		}
	} else {
		m = map[string]string{}
	}
	k.masterPass = password
	k.unlocked = true
	k.fallbackCache = m
	k.fallbackLoaded = true
	k.secretsCache = nil
	k.cacheLoaded = false
	return nil
}

func (k *Keystore) ResetFallbackKeystore(newPassword string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if newPassword == "" {
		return errors.New("master password cannot be empty")
	}
	_ = os.Remove(k.fallbackPath)
	k.masterPass = newPassword
	k.unlocked = true
	k.fallbackCache = map[string]string{}
	k.fallbackLoaded = true
	k.cachedSalt = nil
	k.cachedKey = nil
	k.secretsCache = nil
	k.cacheLoaded = false
	return k.writeFallbackMapLocked(k.fallbackCache, newPassword)
}

func (k *Keystore) deriveKeyParams(password string, salt []byte, mem, iter uint32, threads uint8) []byte {
	if len(k.cachedKey) == chacha20poly1305.KeySize &&
		password == k.masterPass &&
		bytes.Equal(salt, k.cachedSalt) &&
		mem == k.cachedMem && iter == k.cachedTime && threads == k.cachedThreads {
		return k.cachedKey
	}
	dk := argon2.IDKey([]byte(password), salt, iter, mem, threads, chacha20poly1305.KeySize)
	k.cachedSalt = append([]byte(nil), salt...)
	k.cachedKey = append([]byte(nil), dk...)
	k.cachedMem = mem
	k.cachedTime = iter
	k.cachedThreads = threads
	return dk
}

func (k *Keystore) readFallbackMapLocked(password string) (map[string]string, error) {
	raw, err := os.ReadFile(k.fallbackPath)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var env encryptedFileEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, err
	}
	salt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil {
		return nil, err
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, err
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, err
	}
	mem, iter, threads := env.KDFMem, env.KDFTime, env.KDFThreads
	if mem == 0 || iter == 0 || threads == 0 {
		mem, iter, threads = 64*1024, 3, 4
	}
	aead, err := chacha20poly1305.NewX(k.deriveKeyParams(password, salt, mem, iter, threads))
	if err != nil {
		return nil, err
	}
	pt, err := aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal(pt, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

func (k *Keystore) writeFallbackMapLocked(m map[string]string, password string) error {
	pt, err := json.Marshal(m)
	if err != nil {
		return err
	}
	var salt, dk []byte
	var mem, iter uint32
	var threads uint8
	if len(k.cachedKey) == chacha20poly1305.KeySize && len(k.cachedSalt) == 16 && password == k.masterPass {
		salt = k.cachedSalt
		dk = k.cachedKey
		mem, iter, threads = k.cachedMem, k.cachedTime, k.cachedThreads
	} else {
		salt = make([]byte, 16)
		if _, err := io.ReadFull(rand.Reader, salt); err != nil {
			return err
		}
		mem, iter, threads = k.activeKDFParams()
		dk = k.deriveKeyParams(password, salt, mem, iter, threads)
	}
	aead, err := chacha20poly1305.NewX(dk)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return err
	}
	ct := aead.Seal(nil, nonce, pt, nil)
	env := encryptedFileEnvelope{
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
		KDFMem:     mem,
		KDFTime:    iter,
		KDFThreads: threads,
	}
	b, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	return AtomicWriteFile(k.fallbackPath, b, 0o600)
}

func (k *Keystore) Get(userKey string) (string, error) {
	k.mu.RLock()
	useOS := !forceDisableOSKeychain.Load() && k.useOS
	k.mu.RUnlock()

	if useOS {
		val, err := k.getOSSecret(userKey)
		if err == nil {
			return val, nil
		}
		if errors.Is(err, keyring.ErrNotFound) {
			return "", ErrSecretNotFound
		}
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.unlocked {
		return "", ErrKeystoreLocked
	}
	if !k.fallbackLoaded {
		m, err := k.readFallbackMapLocked(k.masterPass)
		if err != nil {
			return "", err
		}
		k.fallbackCache = m
		k.fallbackLoaded = true
	}
	val, ok := k.fallbackCache[userKey]
	if !ok {
		return "", ErrSecretNotFound
	}
	return val, nil
}

func (k *Keystore) Set(userKey, value string) error {
	k.mu.RLock()
	useOS := !forceDisableOSKeychain.Load() && k.useOS
	k.mu.RUnlock()

	if useOS {
		err := k.setOSSecret(userKey, value)
		if err == nil {
			return nil
		}
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.unlocked {
		return ErrKeystoreLocked
	}
	if !k.fallbackLoaded {
		m, err := k.readFallbackMapLocked(k.masterPass)
		if err != nil {
			return err
		}
		k.fallbackCache = m
		k.fallbackLoaded = true
	}
	old, existed := k.fallbackCache[userKey]
	k.fallbackCache[userKey] = value
	if err := k.writeFallbackMapLocked(k.fallbackCache, k.masterPass); err != nil {
		if existed {
			k.fallbackCache[userKey] = old
		} else {
			delete(k.fallbackCache, userKey)
		}
		return err
	}
	return nil
}

func (k *Keystore) Delete(userKey string) error {
	k.mu.RLock()
	useOS := !forceDisableOSKeychain.Load() && k.useOS
	k.mu.RUnlock()

	if useOS {
		err := k.deleteOSSecret(userKey)
		if err == nil || errors.Is(err, keyring.ErrNotFound) {
			return nil
		}
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.unlocked {
		return ErrKeystoreLocked
	}
	if !k.fallbackLoaded {
		m, err := k.readFallbackMapLocked(k.masterPass)
		if err != nil {
			return err
		}
		k.fallbackCache = m
		k.fallbackLoaded = true
	}
	old, existed := k.fallbackCache[userKey]
	delete(k.fallbackCache, userKey)
	if err := k.writeFallbackMapLocked(k.fallbackCache, k.masterPass); err != nil {
		if existed {
			k.fallbackCache[userKey] = old
		}
		return err
	}
	return nil
}

func (k *Keystore) AgentKeyringUser(agentName string, isBackup bool) string {
	prefix := "agent_key"
	if isBackup {
		prefix = "agent_backup_key"
	}
	return fmt.Sprintf("%s_%s_%s", prefix, k.paths.TeamTag(), AgentCredentialName(agentName))
}

func AgentCredentialName(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), " ", "_")
}

func (k *Keystore) GetAgentAPIKey(agentName string, isBackup bool) string {
	val, err := k.Get(k.AgentKeyringUser(agentName, isBackup))
	if err != nil {
		return ""
	}
	return val
}

func (k *Keystore) SetAgentAPIKey(agentName string, isBackup bool, key string) error {
	user := k.AgentKeyringUser(agentName, isBackup)
	if strings.TrimSpace(key) == "" {
		return k.Delete(user)
	}
	return k.Set(user, strings.TrimSpace(key))
}

func (k *Keystore) GetChunked(countKey, prefixKey, legacyKey string) (string, error) {
	if countStr, err := k.Get(countKey); err == nil {
		if n, convErr := strconv.Atoi(strings.TrimSpace(countStr)); convErr == nil && n > 0 {
			var sb strings.Builder
			ok := true
			for i := 0; i < n; i++ {
				part, partErr := k.Get(fmt.Sprintf("%s%d", prefixKey, i))
				if partErr != nil {
					ok = false
					break
				}
				sb.WriteString(part)
			}
			if ok {
				return sb.String(), nil
			}
		}
	}
	if legacyKey != "" {
		return k.Get(legacyKey)
	}
	return "", ErrSecretNotFound
}

func (k *Keystore) SetChunked(countKey, prefixKey, legacyKey, payload string) error {
	chunks := splitKeyringValue(payload)

	k.mu.RLock()
	useOS := !forceDisableOSKeychain.Load() && k.useOS
	k.mu.RUnlock()
	if !useOS {
		k.mu.Lock()
		defer k.mu.Unlock()
		if !k.unlocked {
			return ErrKeystoreLocked
		}
		current := k.fallbackCache
		if !k.fallbackLoaded {
			var err error
			current, err = k.readFallbackMapLocked(k.masterPass)
			if err != nil {
				return err
			}
		}
		updated := maps.Clone(current)
		if updated == nil {
			updated = make(map[string]string)
		}
		for key := range updated {
			if index, ok := strings.CutPrefix(key, prefixKey); ok {
				if _, err := strconv.Atoi(index); err == nil {
					delete(updated, key)
				}
			}
		}
		delete(updated, legacyKey)
		for idx, chunk := range chunks {
			updated[fmt.Sprintf("%s%d", prefixKey, idx)] = chunk
		}
		updated[countKey] = strconv.Itoa(len(chunks))
		if err := k.writeFallbackMapLocked(updated, k.masterPass); err != nil {
			return err
		}
		k.fallbackCache, k.fallbackLoaded = updated, true
		return nil
	}

	_ = k.DeleteChunked(countKey, prefixKey, legacyKey)
	for idx, chunk := range chunks {
		if err := k.Set(fmt.Sprintf("%s%d", prefixKey, idx), chunk); err != nil {
			return err
		}
	}
	return k.Set(countKey, strconv.Itoa(len(chunks)))
}

func (k *Keystore) DeleteChunked(countKey, prefixKey, legacyKey string) error {
	maxChunks := 64
	if countStr, err := k.Get(countKey); err == nil {
		if n, convErr := strconv.Atoi(strings.TrimSpace(countStr)); convErr == nil && n > 0 {
			maxChunks = n
		}
	}
	for i := 0; i < maxChunks; i++ {
		_ = k.Delete(fmt.Sprintf("%s%d", prefixKey, i))
	}
	_ = k.Delete(countKey)
	if legacyKey != "" {
		_ = k.Delete(legacyKey)
	}
	return nil
}

func (k *Keystore) InvalidateSecretsCache() {
	k.mu.Lock()
	k.secretsCache = nil
	k.cacheLoaded = false
	k.mu.Unlock()
}

func (k *Keystore) LoadTeamSecrets() []SecretPair {
	k.mu.RLock()
	if k.cacheLoaded {
		out := make([]SecretPair, len(k.secretsCache))
		copy(out, k.secretsCache)
		k.mu.RUnlock()
		return out
	}
	k.mu.RUnlock()

	tag := k.paths.TeamTag()
	raw, err := k.GetChunked(
		"secrets_chunk_count_"+tag,
		"secrets_chunk_"+tag+"_",
		"secrets_token_"+tag,
	)
	var pairs []SecretPair
	if err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &pairs)
	}

	k.mu.Lock()
	k.secretsCache = pairs
	k.cacheLoaded = true
	k.mu.Unlock()
	return pairs
}

func (k *Keystore) SaveTeamSecrets(pairs []SecretPair) error {
	tag := k.paths.TeamTag()
	b, err := json.Marshal(pairs)
	if err != nil {
		return err
	}
	if err := k.SetChunked(
		"secrets_chunk_count_"+tag,
		"secrets_chunk_"+tag+"_",
		"secrets_token_"+tag,
		string(b),
	); err != nil {
		return err
	}
	k.mu.Lock()
	k.secretsCache = append([]SecretPair(nil), pairs...)
	k.cacheLoaded = true
	k.mu.Unlock()
	return nil
}

func (k *Keystore) MaskSecrets(text string) string {
	if text == "" {
		return text
	}
	pairs := k.LoadTeamSecrets()
	if len(pairs) == 0 {
		return text
	}
	var valid []SecretPair
	for _, p := range pairs {
		m := strings.Trim(strings.TrimSpace(p.Mnemonic), "%")
		s := strings.TrimSpace(p.Secret)
		if m != "" && len(s) >= 3 {
			valid = append(valid, SecretPair{Mnemonic: m, Secret: s})
		}
	}
	if len(valid) == 0 {
		return text
	}
	sort.Slice(valid, func(i, j int) bool {
		return len(valid[i].Secret) > len(valid[j].Secret)
	})
	out := text
	for _, p := range valid {
		if strings.Contains(out, p.Secret) {
			out = strings.ReplaceAll(out, p.Secret, "%"+p.Mnemonic+"%")
		}
	}
	return out
}

func (k *Keystore) SubstituteSecrets(text string) string {
	if text == "" {
		return text
	}
	pairs := k.LoadTeamSecrets()
	if len(pairs) == 0 {
		return text
	}
	out := text
	for _, p := range pairs {
		m := strings.Trim(strings.TrimSpace(p.Mnemonic), "%")
		if m == "" || p.Secret == "" {
			continue
		}
		re := regexp.MustCompile(`(?i)%` + regexp.QuoteMeta(m) + `%`)
		out = re.ReplaceAllStringFunc(out, func(_ string) string {
			return p.Secret
		})
	}
	return out
}

func (k *Keystore) GetEmbeddingAPIKey() string {
	val, err := k.Get("embedding_api_key")
	if err != nil {
		return ""
	}
	return val
}

func (k *Keystore) SetEmbeddingAPIKey(key string) error {
	if strings.TrimSpace(key) == "" {
		return k.Delete("embedding_api_key")
	}
	return k.Set("embedding_api_key", strings.TrimSpace(key))
}
