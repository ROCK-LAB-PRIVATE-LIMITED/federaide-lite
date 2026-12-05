package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	toastMinTime   = 3 * time.Second
	toastTailPause = time.Second
)

type rollTickMsg struct{}

type rollingLine struct {
	text      string
	width     int
	steps     int
	started   time.Time
	tailShown time.Time
	frame     uint64
}

// rollLine keeps a single-line label in its allotted columns. ANSI styles and
// wide graphemes are sliced together with their text.
func (m *Model) rollLine(slot, text string, width int, once bool) string {
	if width <= 0 {
		return ""
	}
	track, ok := m.rollingLines[slot]
	if !ok || track.text != text || track.width != width || track.frame+1 < m.rollFrame {
		steps := ansi.StringWidth(text) - width
		if steps <= 0 {
			delete(m.rollingLines, slot)
			return text
		}
		track = rollingLine{text: text, width: width, steps: steps, started: m.rollNow}
	}
	if m.rollingLines == nil {
		m.rollingLines = make(map[string]rollingLine)
	}
	track.frame = m.rollFrame
	elapsed := m.rollNow.Sub(track.started)
	start := time.Duration(m.animation.StartDelayMS) * time.Millisecond
	step := m.rollInterval()
	if !once {
		// Keep the final columns visible for one redraw even with no repeat pause.
		repeat := max(time.Duration(m.animation.RepeatDelayMS)*time.Millisecond, m.rollRedrawInterval())
		elapsed %= rollPassDuration(track.steps, start, step, repeat) + repeat
	}
	left := int(min(time.Duration(track.steps), max(0, elapsed-start)/step))
	if once && left == track.steps && track.tailShown.IsZero() {
		track.tailShown = m.rollNow
	}
	m.rollVisible = m.rollVisible || !once || track.tailShown.IsZero()
	m.rollingLines[slot] = track
	view := ansi.Cut(text, left, left+width)
	// A double-width glyph can straddle a cut. Preserve the layout in that frame.
	return view + strings.Repeat(" ", max(0, width-ansi.StringWidth(view)))
}

func (m *Model) rollInterval() time.Duration {
	step := m.animation.StepMS
	if iphoneMode.Load() {
		step = m.animation.IPhoneStepMS
	}
	return time.Duration(step) * time.Millisecond
}

func (m *Model) rollRedrawInterval() time.Duration {
	interval := min(m.rollInterval(), 500*time.Millisecond)
	if iphoneMode.Load() {
		return max(interval, AnimFrameInterval)
	}
	return max(interval, time.Second/60)
}

func rollPassDuration(steps int, start, step, repeat time.Duration) time.Duration {
	const longest = time.Duration(1<<63 - 1)
	// A large column delay and a long label can exceed the duration range.
	if time.Duration(steps) > (longest-start-repeat)/step {
		return longest - repeat
	}
	return start + time.Duration(steps)*step
}

func downloadFrameInterval() time.Duration {
	if iphoneMode.Load() {
		return 250 * time.Millisecond
	}
	return 120 * time.Millisecond
}

func (m *Model) ensureRollTick(probe bool) tea.Cmd {
	// The regular spinner tick already redraws all visible lines during a turn.
	if m.rollTickPending || m.animRunning || !m.sizeReady || (!probe && !m.rollVisible) {
		return nil
	}
	interval := m.rollRedrawInterval()
	if m.embeddingDownload.Model != "" {
		interval = downloadFrameInterval()
	}
	m.rollTickPending = true
	return tea.Tick(interval, func(time.Time) tea.Msg { return rollTickMsg{} })
}

type toastNotice struct {
	kind toastKind
	text string
}

func (m *Model) showToast(kind toastKind, text string) tea.Cmd {
	text = oneLine(safeChatText(text))
	if text == "" {
		return nil
	}
	notice := toastNotice{kind, text}
	if m.toastText == "" {
		return m.beginToast(notice)
	}
	if len(m.toastQueue) > 0 {
		if m.toastQueue[len(m.toastQueue)-1] == notice {
			return nil
		}
	} else if m.toastType == kind && m.toastText == text {
		return nil
	}
	m.toastQueue = append(m.toastQueue, notice)
	return nil
}

func (m *Model) beginToast(notice toastNotice) tea.Cmd {
	m.toastSeq++
	m.toastText, m.toastType = notice.text, notice.kind
	m.toastShownAt = time.Time{}
	delete(m.rollingLines, "toast")
	return toastTimer(m.toastSeq, toastMinTime)
}

func toastTimer(seq uint64, delay time.Duration) tea.Cmd {
	return tea.Tick(delay, func(time.Time) tea.Msg { return clearToastMsg{seq: seq} })
}

func (m *Model) advanceToast(seq uint64) tea.Cmd {
	if seq != m.toastSeq || m.toastText == "" {
		return nil
	}
	if m.toastShownAt.IsZero() {
		return toastTimer(seq, AnimFrameInterval)
	}
	deadline := m.toastShownAt.Add(toastMinTime)
	if track, ok := m.rollingLines["toast"]; ok {
		if track.tailShown.IsZero() {
			// Recheck while scrolling so a timing edit can take effect without
			// waiting for a timer based on the previous speed.
			return toastTimer(seq, time.Second)
		}
		if end := track.tailShown.Add(toastTailPause); end.After(deadline) {
			deadline = end
		}
	}
	if delay := time.Until(deadline); delay > 0 {
		return toastTimer(seq, delay)
	}
	m.toastText = ""
	if len(m.toastQueue) == 0 {
		return nil
	}
	next := m.toastQueue[0]
	m.toastQueue[0] = toastNotice{}
	m.toastQueue = m.toastQueue[1:]
	return m.beginToast(next)
}

func (m *Model) renderToastLine(width int) string {
	if m.toastText == "" {
		return ""
	}
	if m.toastShownAt.IsZero() {
		m.toastShownAt = m.rollNow
	}
	var badge string
	switch m.toastType {
	case toastSuccess:
		badge = m.sty.ToastSuccess.Render("OKAY!")
	case toastWarn:
		badge = m.sty.ToastWarn.Render("WARN")
	case toastError:
		badge = m.sty.ToastError.Render("ERROR")
	default:
		badge = m.sty.ToastInfo.Render("INFO")
	}
	if prefix := badge + " "; ansi.StringWidth(prefix) < width {
		return prefix + m.sty.HeaderMeta.Render(m.rollLine("toast", m.toastText, width-ansi.StringWidth(prefix), true))
	}
	return m.sty.HeaderMeta.Render(m.rollLine("toast", m.toastText, width, true))
}

var lineWhitespace = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

func oneLine(text string) string {
	return strings.TrimSpace(lineWhitespace.Replace(text))
}

func (m *Model) activityRows() int {
	rows := 0
	if m.toastText != "" {
		rows++
	}
	if m.embeddingDownload.Model != "" {
		rows++
	}
	return rows
}

func (m *Model) appendActivity(lines []string, width, rows int) []string {
	if rows > 0 && m.toastText != "" {
		lines = append(lines, m.renderToastLine(width))
		rows--
	}
	if rows > 0 && m.embeddingDownload.Model != "" {
		lines = append(lines, m.renderEmbeddingDownload(width))
	}
	return lines
}

func (m *Model) renderAgentStatus(width int) string {
	const hint = "ctrl+a to abort"
	status := oneLine(m.statusAnim.Render()) + "  " + m.sty.DialogHint.Render(hint)
	if ansi.StringWidth(status) <= width {
		return status
	}
	spinner := ansi.Cut(status, 0, 1)
	if width <= 2 {
		return spinner
	}
	label := m.sty.HeaderMeta.Render(oneLine(m.statusAnim.settings.Label))
	line := label + "  " + m.sty.DialogHint.Render(hint)
	return spinner + " " + m.rollLine("active-status", line, width-2, false)
}

// Reserve the status and notification rows before fitting the composer.
func (m *Model) bottomWithActivity(parts []string, width int, status string) string {
	if status == "" && m.activityRows() == 0 {
		return strings.Join(parts, "\n")
	}
	height := m.height
	if m.chatViewport == nil {
		height--
	}
	height = max(0, height)
	var leading []string
	if status != "" && height > 0 {
		leading = append(leading, status)
	}
	leading = m.appendActivity(leading, min(width, max(1, m.width)), height-len(leading))
	body := strings.Split(strings.Join(parts, "\n"), "\n")
	if limit := height - len(leading); len(body) > limit {
		body = body[len(body)-limit:]
	}
	return strings.Join(append(leading, body...), "\n")
}

func (m *Model) renderOverlayWithActivity(width, height int) string {
	count := min(m.activityRows(), max(0, height-1))
	bodyRows := height - count
	body := fitLines(m.renderActiveOverlay(width, bodyRows), width)
	body = body[:min(len(body), bodyRows)]
	return strings.Join(m.appendActivity(body, width, count), "\n")
}

func (m *Model) renderEmbeddingDownload(width int) string {
	p := m.embeddingDownload
	m.rollVisible = true
	frame := int(m.rollNow.Sub(m.downloadStarted) / downloadFrameInterval())
	spinner := m.sty.DialogTitle.Render(brailleFrames[frame%len(brailleFrames)])
	byteCount := formatDownloadBytes(p.Bytes)
	var numbers string
	percent := 0
	if p.Total > 0 {
		percent = int(min(p.Bytes, p.Total) * 100 / p.Total)
		numbers = fmt.Sprintf("%3d%%", percent)
		if width >= 70 {
			total := formatDownloadBytes(p.Total)
			numbers += fmt.Sprintf("  %*s/%s", len(total), byteCount, total)
		}
	} else if p.Bytes > 0 {
		numbers = fmt.Sprintf("%10s", byteCount)
	}

	meter := ""
	if width >= 42 {
		barWidth := min(14, width/6)
		filled := percent * barWidth / 100
		if p.Total <= 0 {
			pos := frame % barWidth
			meter = m.sty.DialogHint.Render(strings.Repeat("░", pos)) +
				m.sty.DialogTitle.Render("━") +
				m.sty.DialogHint.Render(strings.Repeat("░", barWidth-pos-1))
		} else {
			if filled > 0 {
				meter = m.sty.DialogTitle.Render(strings.Repeat("━", filled-1)) +
					m.sty.HeaderMeta.Foreground(lipgloss.Color(m.sty.Palette.Secondary)).Bold(true).Render("╸")
			}
			meter += m.sty.DialogHint.Render(strings.Repeat("░", barWidth-filled))
		}
	}
	right := meter
	if numbers != "" {
		if right != "" {
			right += "  "
		}
		right += numbers
	}
	label := fmt.Sprintf("Embedding model %d/%d · %s · %s", p.Index, p.Files, p.Model, p.File)
	available := width - ansi.StringWidth(right) - 2
	if right != "" {
		available -= 2
		right = "  " + right
	}
	if available < 4 {
		return ansi.Truncate(spinner+" "+strings.TrimSpace(numbers), width, "")
	}
	line := m.rollLine("embedding", oneLine(label), available, false)
	return spinner + " " + line + strings.Repeat(" ", max(0, available-ansi.StringWidth(line))) + right
}

func formatDownloadBytes(n int64) string {
	const mib = 1 << 20
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < mib {
		return fmt.Sprintf("%d KiB", n/1024)
	}
	return fmt.Sprintf("%d.%d MiB", n/mib, n%mib*10/mib)
}
