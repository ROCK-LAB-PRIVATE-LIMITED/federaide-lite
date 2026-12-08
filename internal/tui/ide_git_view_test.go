package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/rock-lab/fedlite/internal/config"
	"github.com/rock-lab/fedlite/internal/gitrepo"
)

func TestGitSelectedFilenameScrolls(t *testing.T) {
	const width = 34
	m := Model{animation: config.AnimationSettings{StepMS: 50, IPhoneStepMS: 50, RepeatDelayMS: 1000}}
	file := gitrepo.File{Path: "界-abcdefghijklmnopqrstuvwxyz-filename.txt", Status: 'M', Staged: true}

	before := ansi.Strip(m.renderGitChange(file, true, true, width))
	idle := ansi.Strip(m.renderGitChange(file, false, false, width))
	m.rollNow = m.rollNow.Add(3 * m.rollInterval())
	after := ansi.Strip(m.renderGitChange(file, true, true, width))
	const prefix = "› ■  Staged  Changed  "
	if !strings.HasPrefix(before, prefix+"界-") || !strings.HasPrefix(after, prefix+"a") || ansi.StringWidth(after) != width {
		t.Fatalf("expected the path to scroll with its badges in place, got %q then %q", before, after)
	}
	if next := ansi.Strip(m.renderGitChange(file, false, false, width)); next != idle {
		t.Fatalf("unselected filename moved from %q to %q", idle, next)
	}
	if next := ansi.Strip(m.renderGitChange(gitrepo.File{Path: "another-long-filename-abcdefghijklmnopqrstuvwxyz.txt", Status: 'M', Staged: true}, true, true, width)); !strings.HasPrefix(next, prefix+"another") {
		t.Fatalf("newly selected filename did not start at its first column: %q", next)
	}

	detail := &ideGitDetail{files: []gitrepo.File{file}, picking: true, pickerCursor: 1}
	first, _ := m.renderGitDetail(detail, width, 5)
	m.rollNow = m.rollNow.Add(3 * m.rollInterval())
	second, _ := m.renderGitDetail(detail, width, 5)
	if first[1] == second[1] || !strings.Contains(ansi.Strip(second[1]), "M  a") || ansi.StringWidth(second[1]) > width {
		t.Fatalf("expected the selected diff filename to scroll within its row, got %q then %q", first[1], second[1])
	}
}
