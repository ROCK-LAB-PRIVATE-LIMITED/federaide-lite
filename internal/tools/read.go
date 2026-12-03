package tools

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func ReadPath(ctx context.Context, workspaceDir, targetPath string, startLine, endLine, startPage, endPage int, logFn func(string)) string {
	rawPath := strings.TrimSpace(targetPath)
	if rawPath == "" {
		rawPath = "."
	}

	safePath, dispPath, err := GetSafePath(workspaceDir, rawPath)
	if err != nil {
		return fmt.Sprintf("Error reading '%s': %v", rawPath, err)
	}
	info, err := os.Stat(safePath)
	if err != nil {
		return fmt.Sprintf("Error reading '%s': %v", rawPath, err)
	}

	lowMem := lowMemoryPDF.Load()
	slashDisp := filepath.ToSlash(dispPath)

	if !info.IsDir() {
		ext := strings.ToLower(filepath.Ext(safePath))
		if ampersandImageExts[ext] {
			if logFn != nil {
				logFn("Reading image: " + slashDisp)
			}
			return fmt.Sprintf("Image '%s' (%.1f KB):\n[Attached Image: %s]", slashDisp, float64(info.Size())/1024.0, safePath)
		}

		if ext == ".pdf" {
			if logFn != nil {
				logFn("Reading PDF '" + slashDisp + "'...")
			}
			pages, pErr := renderPDFToPNGs(ctx, safePath, 0, func(page, total int) {
				if logFn != nil && total > 1 && (page == 1 || page%5 == 0 || page == total) {
					logFn(fmt.Sprintf("Rendering PDF '%s': page %d/%d...", slashDisp, page, total))
				}
			})
			if pErr != nil {
				return fmt.Sprintf("Error reading PDF '%s': %v", slashDisp, pErr)
			}
			totalPages := len(pages)
			if totalPages == 0 {
				return fmt.Sprintf("Error reading PDF '%s': PDF contains no pages.", slashDisp)
			}

			sPage := startPage
			if sPage < 1 {
				sPage = 1
			}
			if sPage > totalPages {
				return fmt.Sprintf("Error reading PDF '%s': start_page %d exceeds total pages (%d).", slashDisp, sPage, totalPages)
			}
			maxPerCall := 20
			if lowMem {
				maxPerCall = 6
			}
			ePage := endPage
			if ePage <= 0 {
				ePage = sPage + maxPerCall - 1
			}
			if ePage > totalPages {
				ePage = totalPages
			}
			if ePage < sPage {
				ePage = sPage
			}
			if lowMem && ePage-sPage+1 > 10 {
				ePage = sPage + 9
			}

			var sb strings.Builder
			sb.WriteString(fmt.Sprintf("PDF '%s' (pages %d-%d of %d rendered as PNG):\n", slashDisp, sPage, ePage, totalPages))
			for idx := sPage - 1; idx < ePage; idx++ {
				sb.WriteString(fmt.Sprintf("[Attached Image: %s]\n", pages[idx]))
			}
			if ePage < totalPages {
				sb.WriteString(fmt.Sprintf("\n(Showing pages %d-%d of %d. Call read(path=%q, start_page=%d, end_page=%d) for more pages.)",
					sPage, ePage, totalPages, slashDisp, ePage+1, minInt(totalPages, ePage+maxPerCall)))
			}
			return strings.TrimRight(sb.String(), "\n")
		}

		maxFileBytes := int64(2 * 1024 * 1024)
		if lowMem {
			maxFileBytes = 512 * 1024
		}
		if info.Size() > maxFileBytes && startLine <= 0 && endLine <= 0 {
			// Read head slice cleanly without loading huge files into RAM
			f, fErr := os.Open(safePath)
			if fErr != nil {
				return fmt.Sprintf("Error reading '%s': %v", slashDisp, fErr)
			}
			buf := make([]byte, maxFileBytes)
			n, rErr := f.Read(buf)
			_ = f.Close()
			if rErr != nil && n == 0 {
				return fmt.Sprintf("Error reading '%s': %v", slashDisp, rErr)
			}
			buf = buf[:n]
			if bytes.IndexByte(buf, 0) != -1 || !utf8.Valid(buf) {
				return fmt.Sprintf("Error reading '%s': binary or non-UTF8 file (only UTF-8 text, images, and PDFs are supported).", slashDisp)
			}
			lines := strings.Split(strings.ReplaceAll(string(buf), "\r\n", "\n"), "\n")
			if logFn != nil {
				logFn(fmt.Sprintf("Read '%s' (first %d lines, truncated from %.1f KB)", slashDisp, len(lines), float64(info.Size())/1024.0))
			}
			return fmt.Sprintf("--- %s (first %d lines; file is %.1f KB, truncated) ---\n%s",
				slashDisp, len(lines), float64(info.Size())/1024.0, FormatNumberedLines(lines, 1, len(lines)))
		}

		rawBytes, rErr := os.ReadFile(safePath)
		if rErr != nil {
			return fmt.Sprintf("Error reading '%s': %v", slashDisp, rErr)
		}
		if bytes.IndexByte(rawBytes, 0) != -1 || !utf8.Valid(rawBytes) {
			return fmt.Sprintf("Error reading '%s': binary or non-UTF8 file (only UTF-8 text, images, and PDFs are supported).", slashDisp)
		}

		allLines := strings.Split(strings.ReplaceAll(string(rawBytes), "\r\n", "\n"), "\n")
		totalLines := len(allLines)
		sLine := startLine
		if sLine < 1 {
			sLine = 1
		}
		if sLine > totalLines {
			return fmt.Sprintf("Error reading '%s': start_line %d exceeds total lines (%d).", slashDisp, sLine, totalLines)
		}

		maxLines := 3000
		if lowMem {
			maxLines = 1500
		}
		eLine := endLine
		if eLine <= 0 {
			eLine = sLine + maxLines - 1
		}
		if eLine > totalLines {
			eLine = totalLines
		}
		if eLine < sLine {
			eLine = sLine
		}

		slice := allLines[sLine-1 : eLine]
		numbered := FormatNumberedLines(slice, sLine, totalLines)
		if logFn != nil {
			logFn(fmt.Sprintf("Read '%s' (lines %d-%d of %d)", slashDisp, sLine, eLine, totalLines))
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("--- %s (lines %d-%d of %d) ---\n%s", slashDisp, sLine, eLine, totalLines, numbered))
		if eLine < totalLines {
			sb.WriteString(fmt.Sprintf("\n\n... (%d more lines — call read(path=%q, start_line=%d, end_line=%d) to continue)",
				totalLines-eLine, slashDisp, eLine+1, minInt(totalLines, eLine+maxLines)))
		}
		return sb.String()
	}

	// Directory: mirror &folder (attach UTF-8 text files + list images/PDFs) with iPhone-safe byte cap
	maxTotalBytes := 300 * 1024
	if lowMem {
		maxTotalBytes = 120 * 1024
	}
	usedBytes := 0
	var chunks []string
	var mediaNotes []string
	var skippedMore []string
	seen := map[string]bool{}

	_ = filepath.WalkDir(safePath, func(p string, d fs.DirEntry, wErr error) error {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if wErr != nil {
			return nil
		}
		if d.IsDir() {
			if p != safePath && ampersandIgnoreDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		resolved := filepath.Clean(p)
		if realP, rErr := filepath.EvalSymlinks(p); rErr == nil {
			resolved = realP
		}
		if seen[resolved] {
			return nil
		}
		seen[resolved] = true

		relHeader, rErr := filepath.Rel(safePath, p)
		if rErr != nil {
			relHeader = filepath.Base(p)
		}
		relSlash := filepath.ToSlash(relHeader)
		ext := strings.ToLower(filepath.Ext(p))
		if ampersandImageExts[ext] || ext == ".pdf" {
			mediaNotes = append(mediaNotes, relSlash)
			return nil
		}

		fInfo, sErr := d.Info()
		if sErr != nil || fInfo.Size() > int64(maxTotalBytes) {
			skippedMore = append(skippedMore, relSlash)
			return nil
		}
		rawBytes, rErr := os.ReadFile(p)
		if rErr != nil || bytes.IndexByte(rawBytes, 0) != -1 || !utf8.Valid(rawBytes) {
			return nil
		}
		if usedBytes+len(rawBytes) > maxTotalBytes {
			skippedMore = append(skippedMore, relSlash)
			return nil
		}
		usedBytes += len(rawBytes)
		chunks = append(chunks, fmt.Sprintf("--- %s ---\n%s", relSlash, string(rawBytes)))
		return nil
	})

	if logFn != nil {
		logFn(fmt.Sprintf("Read directory '%s' (%d text file(s), %d media file(s))", slashDisp, len(chunks), len(mediaNotes)))
	}
	var out strings.Builder
	out.WriteString(fmt.Sprintf("Directory '%s':\n", slashDisp))
	if len(mediaNotes) > 0 {
		out.WriteString(fmt.Sprintf("Media/PDF files (call read on individual paths to inspect): %s\n\n", strings.Join(mediaNotes, ", ")))
	}
	if len(chunks) > 0 {
		out.WriteString(strings.Join(chunks, "\n\n"))
	} else if len(mediaNotes) == 0 && len(skippedMore) == 0 {
		out.WriteString("(No readable UTF-8 text, image, or PDF files found.)")
	}
	if len(skippedMore) > 0 {
		out.WriteString(fmt.Sprintf("\n\n(Skipped %d additional/large text file(s) due to size cap — call read on individual paths: %s)",
			len(skippedMore), strings.Join(skippedMore, ", ")))
	}
	return strings.TrimSpace(out.String())
}
