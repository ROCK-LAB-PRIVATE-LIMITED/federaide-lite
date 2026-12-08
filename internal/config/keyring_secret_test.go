package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestFallbackKeystoreKeepsEncryptedCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keystore.enc.json")
	k := &Keystore{fallbackPath: path}
	if err := k.Unlock("test passphrase"); err != nil {
		t.Fatal(err)
	}
	token := []byte("fixture-pat-with-\\-\"-unicode")
	if err := k.SetSecret("qa_git_pat", token); err != nil {
		t.Fatal(err)
	}
	cache, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cache, k.fallbackCache) || bytes.Contains(cache, []byte("fixture-pat")) {
		t.Fatal("the cache or file contains plaintext credentials")
	}
	got, err := k.GetSecret("qa_git_pat")
	if err != nil || !bytes.Equal(got, token) {
		t.Fatalf("GetSecret failed: %v", err)
	}
	clear(got)
	next, err := k.GetSecret("qa_git_pat")
	defer clear(next)
	if err != nil || !bytes.Equal(next, token) {
		t.Fatalf("clearing a caller buffer modified the stored value: %v", err)
	}
	if err := k.Unlock("wrong passphrase"); err == nil {
		t.Fatal("invalid passphrase accepted")
	}
	recovered, err := k.GetSecret("qa_git_pat")
	defer clear(recovered)
	if err != nil || !bytes.Equal(recovered, token) {
		t.Fatalf("failed unlock replaced the active key: %v", err)
	}
}
