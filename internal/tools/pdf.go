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

package tools

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/go-pdfkit/reader"
	"github.com/go-pdfkit/render"
	"github.com/rock-lab/fedlight/internal/config"
	"github.com/rock-lab/fedlight/internal/debuglog"
)

var lowMemoryPDF atomic.Bool

func SetLowMemoryPDF(v bool) {
	lowMemoryPDF.Store(v)
}

func renderSinglePDFPage(doc *reader.Document, pageNum int, outPath string, options render.Options) (retErr error) {
	defer func() {
		if r := recover(); r != nil {
			retErr = fmt.Errorf("panic rendering page %d: %v", pageNum, r)
		}
	}()
	img, err := render.Page(doc, pageNum, options)
	if err != nil {
		return fmt.Errorf("render page %d: %w", pageNum, err)
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	encErr := enc.Encode(f, img.ToNRGBA())
	clsErr := f.Close()
	if encErr != nil {
		_ = os.Remove(outPath)
		return encErr
	}
	if clsErr != nil {
		_ = os.Remove(outPath)
		return clsErr
	}
	return nil
}

func RunPDFRenderWorker(args []string) int {
	if len(args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: --render-pdf <pdf> <outDir> <dpi> <maxPixels>")
		return 2
	}
	pdfPath := args[0]
	outDir := args[1]
	dpi, err := strconv.ParseFloat(args[2], 64)
	if err != nil || dpi <= 0 {
		dpi = 72
	}
	maxPixels, err := strconv.Atoi(args[3])
	if err != nil || maxPixels <= 0 {
		maxPixels = 1_200_000
	}
	data, err := os.ReadFile(pdfPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read PDF: %v\n", err)
		return 1
	}
	doc, err := reader.Open(data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open PDF: %v\n", err)
		return 1
	}
	pageCount := doc.PageCount()
	if pageCount <= 0 {
		fmt.Fprintln(os.Stderr, "PDF contains no pages")
		return 1
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir: %v\n", err)
		return 1
	}
	options := render.Options{
		DPI:       dpi,
		MaxPixels: maxPixels,
	}
	for i := 1; i <= pageCount; i++ {
		outPath := filepath.Join(outDir, fmt.Sprintf("page-%04d.png", i))
		if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
			fmt.Printf("OUT %s\n", outPath)
			continue
		}
		fmt.Printf("PAGE %d %d\n", i, pageCount)
		runtime.Gosched()
		if err := renderSinglePDFPage(doc, i, outPath, options); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		fmt.Printf("OUT %s\n", outPath)
		runtime.GC()
		runtime.Gosched()
	}
	return 0
}

func hashFilePrefix(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)[:8]), nil
}

func loadCachedPDFPages(outDir string) ([]string, bool) {
	raw, err := os.ReadFile(filepath.Join(outDir, "count.txt"))
	if err != nil {
		return nil, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || n <= 0 {
		return nil, false
	}
	paths := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		p := filepath.Join(outDir, fmt.Sprintf("page-%04d.png", i))
		info, statErr := os.Stat(p)
		if statErr != nil || info.Size() <= 0 {
			return nil, false
		}
		paths = append(paths, p)
	}
	return paths, true
}

func runPDFSubprocess(ctx context.Context, pdfPath, outDir string, dpi float64, maxPixels int, onPage func(page, total int)) ([]string, error) {
	exePath, err := os.Executable()
	if err != nil {
		exePath = os.Args[0]
	}
	cmd := exec.CommandContext(ctx, exePath, "--render-pdf", pdfPath, outDir, strconv.FormatFloat(dpi, 'f', 0, 64), strconv.Itoa(maxPixels))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var paths []string
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "PAGE ") {
			var p, tot int
			if _, sErr := fmt.Sscanf(line, "PAGE %d %d", &p, &tot); sErr == nil && onPage != nil {
				onPage(p, tot)
			}
		} else if strings.HasPrefix(line, "OUT ") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "OUT "))
			if p != "" {
				paths = append(paths, p)
			}
		}
	}
	waitErr := cmd.Wait()
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderrBuf.String())
		if msg != "" {
			return nil, fmt.Errorf("%s (%w)", msg, waitErr)
		}
		return nil, waitErr
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("PDF renderer produced no pages")
	}
	_ = os.WriteFile(filepath.Join(outDir, "count.txt"), []byte(strconv.Itoa(len(paths))), 0o644)
	return paths, nil
}

func renderPDFToPNGs(ctx context.Context, pdfPath string, dpi float64, onPage func(page, total int)) ([]string, error) {
	lowMem := lowMemoryPDF.Load()
	maxPixels := 40_000_000
	if lowMem {
		if dpi <= 0 || dpi > 110 {
			dpi = 110
		}
		maxPixels = 1_500_000
	} else if dpi <= 0 {
		dpi = 200
	}

	hashPrefix, err := hashFilePrefix(pdfPath)
	if err != nil {
		return nil, fmt.Errorf("read PDF: %w", err)
	}
	outDir := filepath.Join(config.SysDir(), "pdf_pages", fmt.Sprintf("%s_%ddpi_%dpx", hashPrefix, int(dpi), maxPixels))
	if cached, ok := loadCachedPDFPages(outDir); ok {
		debuglog.Log("pdf.cacheHit path=%s pages=%d", filepath.Base(pdfPath), len(cached))
		return cached, nil
	}

	debuglog.Log("pdf.read path=%s dpi=%.0f maxPixels=%d lowMem=%v", filepath.Base(pdfPath), dpi, maxPixels, lowMem)
	if lowMem {
		return runPDFSubprocess(ctx, pdfPath, outDir, dpi, maxPixels, onPage)
	}

	data, err := os.ReadFile(pdfPath)
	if err != nil {
		return nil, fmt.Errorf("read PDF: %w", err)
	}
	doc, err := reader.Open(data)
	if err != nil {
		return nil, fmt.Errorf("open PDF: %w", err)
	}
	pageCount := doc.PageCount()
	if pageCount <= 0 {
		return nil, fmt.Errorf("PDF contains no pages")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	options := render.Options{
		DPI:       dpi,
		MaxPixels: maxPixels,
	}
	paths := make([]string, 0, pageCount)
	for i := 1; i <= pageCount; i++ {
		if ctx != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		outPath := filepath.Join(outDir, fmt.Sprintf("page-%04d.png", i))
		if info, statErr := os.Stat(outPath); statErr == nil && info.Size() > 0 {
			paths = append(paths, outPath)
			continue
		}
		if onPage != nil {
			onPage(i, pageCount)
		}
		debuglog.Log("pdf.render page=%d/%d", i, pageCount)
		if err := renderSinglePDFPage(doc, i, outPath, options); err != nil {
			return nil, err
		}
		paths = append(paths, outPath)
	}
	_ = os.WriteFile(filepath.Join(outDir, "count.txt"), []byte(strconv.Itoa(len(paths))), 0o644)
	return paths, nil
}
