package tests

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/llm"
	"github.com/zalando/go-keyring"
)

func TestOSKeyringChunksLongCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	keyring.MockInit()
	ks := config.NewKeystore(config.NewPaths(dir), true)
	const key = "test-credential"
	service := config.AppServiceName

	// Read and replace an existing credential stored as a single keyring entry.
	if err := keyring.Set(service, key, "old value"); err != nil {
		t.Fatal(err)
	}
	if got, err := ks.Get(key); got != "old value" || err != nil {
		t.Fatalf("read existing credential: %v", err)
	}
	value := strings.Repeat("🔑日本語", 650)
	if err := ks.Set(key, value); err != nil {
		t.Fatal(err)
	}
	chunkKeys := osCredentialParts(t, key, value)
	if got, err := ks.Get(key); got != value || err != nil {
		t.Fatalf("read chunked credential: %v", err)
	}
	if err := ks.Set(key, "short replacement"); err != nil {
		t.Fatal(err)
	}
	for _, key := range chunkKeys {
		if _, err := keyring.Get(service, key); !errors.Is(err, keyring.ErrNotFound) {
			t.Fatalf("old chunk remains after replacing credential: %v", err)
		}
	}
	if got, err := keyring.Get(service, key); err != nil || got != "short replacement" {
		t.Fatalf("short replacement was not stored directly: %v", err)
	}

	if err := ks.Set(key, value); err != nil {
		t.Fatal(err)
	}
	chunkKeys = osCredentialParts(t, key, value)
	if err := ks.Delete(key); err != nil {
		t.Fatal(err)
	}
	for _, key := range append(chunkKeys, key) {
		if _, err := keyring.Get(service, key); !errors.Is(err, keyring.ErrNotFound) {
			t.Fatalf("entry remains after deleting credential: %v", err)
		}
	}
}

func osCredentialParts(t *testing.T, key, want string) []string {
	t.Helper()
	marker, err := keyring.Get(config.AppServiceName, key)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(marker, ":")
	if len(fields) != 3 || fields[0] != "fedlite-chunks-v1" {
		t.Fatal("expected the canonical credential to point to chunks")
	}
	count, err := strconv.Atoi(fields[2])
	if err != nil || count < 2 {
		t.Fatalf("invalid chunk count: %v", err)
	}
	var keys []string
	var reconstructed strings.Builder
	for i := range count {
		chunkKey := fmt.Sprintf("__fedlite_chunks_%s_%d", fields[1], i)
		chunk, err := keyring.Get(config.AppServiceName, chunkKey)
		if err != nil || len(chunk) > 256 || !utf8.ValidString(chunk) {
			t.Fatalf("invalid keyring chunk %d (%d bytes): %v", i, len(chunk), err)
		}
		keys = append(keys, chunkKey)
		reconstructed.WriteString(chunk)
	}
	if reconstructed.String() != want {
		t.Fatal("keyring chunks did not reproduce the credential")
	}
	return keys
}

func TestOAuthTokenKeepsExplicitKeyringChunks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	keyring.MockInit()
	ks := config.NewKeystore(config.NewPaths(dir), true)
	store := llm.NewOAuthTokenStore(ks)
	want := llm.ChatGPTToken{
		AccessToken:  strings.Repeat("a", 5000),
		RefreshToken: strings.Repeat("r", 5000),
		ExpiresAt:    time.Now().UTC().Add(time.Hour).Truncate(time.Second),
	}
	if err := store.SaveToken(want); err != nil {
		t.Fatal(err)
	}
	rawCount, err := keyring.Get(config.AppServiceName, "chatgpt_token_chunk_count")
	count, countErr := strconv.Atoi(rawCount)
	if err != nil || countErr != nil || count < 2 {
		t.Fatalf("missing OAuth chunk count: %v, %v", err, countErr)
	}
	for i := range count {
		chunk, err := keyring.Get(config.AppServiceName, fmt.Sprintf("chatgpt_token_chunk_%d", i))
		if err != nil || len(chunk) == 0 || len(chunk) > 256 || strings.HasPrefix(chunk, "fedlite-chunks-v1:") {
			t.Fatalf("invalid OAuth chunk %d (%d bytes): %v", i, len(chunk), err)
		}
	}
	if got, err := store.GetToken(t.Context()); got != want || err != nil {
		t.Fatalf("OAuth token did not round-trip: %v", err)
	}
	if err := store.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetToken(t.Context()); err == nil {
		t.Fatal("OAuth token remains after clearing")
	}
}
