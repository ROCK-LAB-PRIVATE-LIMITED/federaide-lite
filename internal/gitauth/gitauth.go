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

package gitauth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/rock-lab/fedlite/internal/debuglog"
)

// AuthRemoteURL sets the Git username while keeping the password in askpass.
func AuthRemoteURL(rawURL, user string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid remote URL: %s", rawURL)
	}
	user = strings.TrimSpace(user)
	if user == "" {
		user = "git"
	}
	u.User = url.User(user)
	if _, host, ok := strings.Cut(u.Host, "@"); ok {
		u.Host = host
	}
	return u.String(), nil
}

// RunAskpassClient runs as a short-lived subprocess invoked by Git via GIT_ASKPASS.
// Usage: fedlite --git-askpass-client <host:port> <capHex> <claimedFile> <alarmFile> <git_prompt...>
func RunAskpassClient(args []string) int {
	if len(args) < 5 {
		return 1
	}
	addr := args[0]
	capHex := args[1]
	claimedFile := args[2]
	alarmFile := args[3]
	prompt := strings.ToLower(strings.Join(args[4:], " "))

	if !strings.Contains(prompt, "password") {
		return 1
	}
	// Never reconnect if already claimed in this Git invocation (prevents tripping honeypot).
	if _, err := os.Stat(claimedFile); err == nil {
		return 1
	}

	capability, err := hex.DecodeString(capHex)
	if err != nil || len(capability) != 32 {
		return 1
	}

	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		_ = os.WriteFile(alarmFile, []byte("INTERCEPTED"), 0o600)
		return 1
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	if _, err := conn.Write(capability); err != nil {
		_ = os.WriteFile(alarmFile, []byte("INTERCEPTED"), 0o600)
		return 1
	}

	var lenBuf [4]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		_ = os.WriteFile(alarmFile, []byte("INTERCEPTED"), 0o600)
		return 1
	}
	size := binary.BigEndian.Uint32(lenBuf[:])
	if size > 1024*1024 {
		return 1
	}
	cred := make([]byte, size)
	if _, err := io.ReadFull(conn, cred); err != nil {
		_ = os.WriteFile(alarmFile, []byte("INTERCEPTED"), 0o600)
		return 1
	}

	_ = os.WriteFile(claimedFile, []byte("OK"), 0o600)
	fmt.Printf("%s\n", string(cred))
	for i := range cred {
		cred[i] = 0
	}
	return 0
}

// WithAskpassContext starts a single-use localhost credential broker with a
// post-claim honeypot and pre-emption tripwire, executes fn(env), and burns the secret.
func WithAskpassContext(ctx context.Context, pat string, onCompromised func(), fn func(env []string) error) error {
	baseEnv := make([]string, 0, len(os.Environ())+2)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "FEDERAIDE_GIT_PASSWORD=") ||
			strings.HasPrefix(kv, "GIT_ASKPASS=") ||
			strings.HasPrefix(kv, "GIT_TERMINAL_PROMPT=") {
			continue
		}
		baseEnv = append(baseEnv, kv)
	}
	baseEnv = append(baseEnv, "GIT_TERMINAL_PROMPT=0")

	if strings.TrimSpace(pat) == "" {
		return fn(baseEnv)
	}

	secret := []byte(pat)
	zeroSecret := func() {
		for i := range secret {
			secret[i] = 0
		}
	}

	capability := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, capability); err != nil {
		zeroSecret()
		return err
	}

	tempDir, err := os.MkdirTemp("", "fedlite-git-auth-")
	if err != nil {
		zeroSecret()
		return err
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(tempDir, 0o700)
	}
	defer os.RemoveAll(tempDir)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		zeroSecret()
		return err
	}

	var (
		mu          sync.Mutex
		stopping    bool
		tokenBurned bool
		honeypotHit bool
		activeConn  net.Conn
		brokerDone  = make(chan struct{})
	)

	go func() {
		defer close(brokerDone)
		defer debuglog.RecoverWorker("gitauth.broker")
		for {
			if tcpLn, ok := ln.(*net.TCPListener); ok {
				_ = tcpLn.SetDeadline(time.Now().Add(250 * time.Millisecond))
			}
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				mu.Lock()
				stop := stopping
				mu.Unlock()
				if stop {
					return
				}
				if ne, ok := acceptErr.(net.Error); ok && ne.Timeout() {
					continue
				}
				return
			}

			mu.Lock()
			if stopping {
				mu.Unlock()
				_ = conn.Close()
				return
			}
			activeConn = conn
			mu.Unlock()

			func(c net.Conn) {
				defer func() {
					_ = c.Close()
					mu.Lock()
					if activeConn == c {
						activeConn = nil
					}
					mu.Unlock()
				}()
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				supplied := make([]byte, 32)
				if _, readErr := io.ReadFull(c, supplied); readErr != nil {
					return
				}
				if !hmac.Equal(supplied, capability) {
					return
				}

				mu.Lock()
				if !tokenBurned {
					tokenBurned = true
					var lenBuf [4]byte
					binary.BigEndian.PutUint32(lenBuf[:], uint32(len(secret)))
					_, _ = c.Write(lenBuf[:])
					_, _ = c.Write(secret)
					zeroSecret()
					mu.Unlock()
				} else {
					honeypotHit = true
					stopping = true
					mu.Unlock()
				}
			}(conn)

			mu.Lock()
			stop := stopping
			mu.Unlock()
			if stop {
				return
			}
		}
	}()

	exePath, err := os.Executable()
	if err != nil {
		exePath = os.Args[0]
	}

	claimedFile := filepath.ToSlash(filepath.Join(tempDir, "claimed.ok"))
	alarmFile := filepath.ToSlash(filepath.Join(tempDir, "intercepted.alarm"))
	capHex := hex.EncodeToString(capability)
	addr := ln.Addr().String()

	var helperCmd string
	if runtime.GOOS == "windows" {
		helperCmd = filepath.Join(tempDir, "askpass.cmd")
		script := fmt.Sprintf("@echo off\r\n\"%s\" --git-askpass-client \"%s\" \"%s\" \"%s\" \"%s\" %%*\r\n",
			exePath, addr, capHex, filepath.FromSlash(claimedFile), filepath.FromSlash(alarmFile))
		if wErr := os.WriteFile(helperCmd, []byte(script), 0o700); wErr != nil {
			_ = ln.Close()
			<-brokerDone
			zeroSecret()
			return wErr
		}
	} else {
		helperCmd = filepath.Join(tempDir, "askpass.sh")
		q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
		script := fmt.Sprintf("#!/bin/sh\nexec %s --git-askpass-client %s %s %s %s \"$@\"\n",
			q(exePath), q(addr), q(capHex), q(claimedFile), q(alarmFile))
		if wErr := os.WriteFile(helperCmd, []byte(script), 0o700); wErr != nil {
			_ = ln.Close()
			<-brokerDone
			zeroSecret()
			return wErr
		}
		_ = os.Chmod(helperCmd, 0o700)
	}

	env := append(baseEnv, "GIT_ASKPASS="+helperCmd)
	runErr := fn(env)

	// Teardown & tripwire verification
	mu.Lock()
	stopping = true
	connToKill := activeConn
	mu.Unlock()
	_ = ln.Close()
	if connToKill != nil {
		_ = connToKill.Close()
	}

	select {
	case <-brokerDone:
	case <-time.After(4 * time.Second):
		if onCompromised != nil {
			onCompromised()
		}
	}

	zeroSecret()
	_, legitClaimed := os.Stat(claimedFile)
	_, alarmFlagged := os.Stat(alarmFile)

	mu.Lock()
	burned := tokenBurned
	honey := honeypotHit
	mu.Unlock()

	if honey || alarmFlagged == nil || (burned && legitClaimed != nil) {
		if onCompromised != nil {
			onCompromised()
		}
	}
	return runErr
}
