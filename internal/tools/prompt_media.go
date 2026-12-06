package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rock-lab/fedlite/internal/i18n"
)

func isAttachmentMedia(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".pdf" || ampersandImageExts[ext]
}

// renderPromptMedia is shared by typed & references and browser forwarding.
func renderPromptMedia(ctx context.Context, path, name string, remaining *int, logFn func(string)) string {
	lowMem := lowMemoryPDF.Load()
	if lowMem && *remaining <= 0 {
		return fmt.Sprintf("[Attachment limit reached: %s]", name)
	}
	request := pdfPageRange{}
	if lowMem {
		request.maxCount = *remaining
	}
	pdf := strings.EqualFold(filepath.Ext(path), ".pdf")
	var result renderedPDF
	var err error
	if pdf {
		if logFn != nil {
			logFn(i18n.Tf("log_rendering_pdf", "Rendering PDF '%s' to PNG...", name))
		}
		result, err = renderPDFToPNGs(ctx, path, 0, request, func(page, total int) {
			if logFn != nil && total > 1 && (page == 1 || page%5 == 0 || page == total) {
				logFn(i18n.Tf("log_rendering_pdf_page", "Rendering PDF '%s': page %d/%d...", name, page, total))
			}
		})
		if err != nil {
			if logFn != nil {
				logFn(fmt.Sprintf("Failed to render PDF %s: %v", name, err))
			}
			return ""
		}
		if logFn != nil {
			logFn(i18n.Tf("log_attached_pdf", "Attached PDF '%s' (%d of %d pages rendered as PNG)", name, len(result.paths), result.total))
		}
	} else {
		if logFn != nil {
			logFn(i18n.Tf("log_converting_image", "Converting image '%s' to PNG...", name))
		}
		request.defaultCount = 20
		result, err = renderImageToPNGs(ctx, path, request)
		if err != nil {
			message := strings.NewReplacer("[Attached Image:", "(Attached Image:", "[ImageBase64:", "(ImageBase64:").Replace(err.Error())
			return fmt.Sprintf("[Unable to attach %s: %s]", name, message)
		}
	}
	*remaining -= len(result.paths)
	var out strings.Builder
	for _, frame := range result.paths {
		fmt.Fprintf(&out, "\n[Attached Image: %s]\n", frame)
	}
	if len(result.paths) < result.total {
		if pdf {
			fmt.Fprintf(&out, "(Attached the first %d of %d pages. Use read on %q to inspect later pages.)", len(result.paths), result.total, name)
		} else {
			fmt.Fprintf(&out, "(Attached the first %d of %d GIF frames. Use read on %q with start_page=%d for more frames.)", len(result.paths), result.total, name, len(result.paths)+1)
		}
	}
	return out.String()
}
