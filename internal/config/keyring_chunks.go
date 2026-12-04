package config

import (
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/zalando/go-keyring"
)

const keyringChunkSize = 256
const keyringChunkMarker = "fedlite-chunks-v1:"

func splitKeyringValue(value string) []string {
	var chunks []string
	for start := 0; start < len(value); {
		end := min(start+keyringChunkSize, len(value))
		for end < len(value) && end > start && !utf8.RuneStart(value[end]) {
			end--
		}
		if end == start {
			end = min(start+keyringChunkSize, len(value))
		}
		chunks = append(chunks, value[start:end])
		start = end
	}
	return chunks
}

// The original credential remains the only entry read for short values.
// For long values it points to a complete set of chunks under a fresh ID.
type keyringChunks struct {
	id    string
	count int
}

func parseKeyringChunks(value string) keyringChunks {
	payload, ok := strings.CutPrefix(value, keyringChunkMarker)
	if !ok {
		return keyringChunks{}
	}
	id, n, ok := strings.Cut(payload, ":")
	count, err := strconv.Atoi(n)
	if !ok || len(id) < 26 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" || err != nil || count < 1 {
		return keyringChunks{}
	}
	return keyringChunks{id: id, count: count}
}

func (chunks keyringChunks) key(index int) string {
	return fmt.Sprintf("__fedlite_chunks_%s_%d", chunks.id, index)
}

func (chunks keyringChunks) remove() {
	for index := range chunks.count {
		_ = keyring.Delete(AppServiceName, chunks.key(index))
	}
}

func (k *Keystore) getOSSecret(key string) (string, error) {
	k.osMu.Lock()
	defer k.osMu.Unlock()
	value, err := keyring.Get(AppServiceName, key)
	if err != nil {
		return "", err
	}
	chunks := parseKeyringChunks(value)
	if chunks.count == 0 {
		return value, nil
	}
	var result strings.Builder
	for index := range chunks.count {
		part, err := keyring.Get(AppServiceName, chunks.key(index))
		if err != nil {
			return "", fmt.Errorf("read credential chunk %d: %v", index+1, err)
		}
		result.WriteString(part)
	}
	return result.String(), nil
}

func (k *Keystore) setOSSecret(key, value string) error {
	k.osMu.Lock()
	defer k.osMu.Unlock()
	previous, _ := keyring.Get(AppServiceName, key)
	chunks := keyringChunks{}
	if len(value) > keyringChunkSize || strings.HasPrefix(value, keyringChunkMarker) {
		chunks.id = rand.Text()
		for index, part := range splitKeyringValue(value) {
			if err := keyring.Set(AppServiceName, chunks.key(index), part); err != nil {
				chunks.remove()
				return err
			}
			chunks.count++
		}
		value = keyringChunkMarker + chunks.id + ":" + strconv.Itoa(chunks.count)
	}
	if err := keyring.Set(AppServiceName, key, value); err != nil {
		chunks.remove()
		return err
	}
	parseKeyringChunks(previous).remove()
	return nil
}

func (k *Keystore) deleteOSSecret(key string) error {
	k.osMu.Lock()
	defer k.osMu.Unlock()
	value, _ := keyring.Get(AppServiceName, key)
	if err := keyring.Delete(AppServiceName, key); err != nil {
		return err
	}
	parseKeyringChunks(value).remove()
	return nil
}
