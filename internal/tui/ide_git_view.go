package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/rock-lab/fedlite/internal/gitrepo"
)

func gitOneLine(text string) string {
	return oneLine(cleanMCPText(text))
}

func gitFileLabel(file gitrepo.File) string {
	name := gitOneLine(file.Path)
	if file.OldPath != "" {
		name = gitOneLine(file.OldPath) + " → " + name
	}
	return fmt.Sprintf("%c  %s", file.Status, name)
}

func gitVisibleList(count, cursor, rows int, line func(int) string) []string {
	start := max(0, cursor-rows+1)
	out := make([]string, 0, min(rows, count))
	for i := start; i < min(start+rows, count); i++ {
		out = append(out, line(i))
	}
	return out
}

func (m *Model) renderIDEGit(g *ideGit, width, height int) string {
	width, height = max(1, width), max(1, height)
	location := g.folder
	if g.repo.Root != "" {
		location = g.repo.Root
	}
	title := m.sty.HeaderTitle.Render(TruncateANSI(uiText("git")+"  "+gitOneLine(location), width, "…"))
	lines := []string{title}
	rows := max(0, height-5)
	footer := uiText("ide_git_navigation")
	if g.repo.Root != "" {
		names := []string{uiText("ide_git_changes"), uiText("ide_git_history"), uiText("ide_git_branches"), uiText("ide_git_remote")}
		for i, name := range names {
			names[i] = strconv.Itoa(i+1) + " " + name
			if i == int(g.tab) {
				names[i] = m.sty.PopupSelected.Render(names[i])
			}
		}
		lines = append(lines, TruncateANSI(strings.Join(names, "  "), width, "…"))
		branch := gitOneLine(g.snapshot.Branch)
		if branch == "" {
			branch = uiText("ide_git_detached")
		}
		if g.snapshot.MergeInProgress {
			branch += "  ·  " + uiText("ide_git_merge_in_progress")
		}
		lines = append(lines, TruncateANSI(m.sty.DialogHint.Render(branch), width, "…"))
	}
	var body []string
	switch {
	case g.confirm != nil:
		body = []string{g.confirm.text}
		footer = uiText("ide_git_confirm_keys")
	case g.form != nil:
		body, footer = m.renderGitForm(g.form, width)
	case g.busy:
		body = []string{uiText("ide_git_working")}
		footer = uiText("ide_git_close_keys")
	case g.repo.Root == "":
		rows = max(0, height-3)
		if g.message == "" {
			body = []string{uiText("ide_git_no_repo")}
			footer = uiText("ide_git_init_keys")
		} else {
			footer = uiText("ide_git_close_keys")
		}
	case g.detail != nil:
		body, footer = m.renderGitDetail(g.detail, width, rows)
	default:
		body, footer = m.renderGitTab(g, rows)
	}
	for i := 0; i < rows; i++ {
		if i < len(body) {
			lines = append(lines, TruncateANSI(body[i], width, "…"))
		} else {
			lines = append(lines, "")
		}
	}
	status := g.message
	if g.alert != "" {
		status = g.alert
	}
	if height > len(lines) {
		lines = append(lines, m.sty.DialogHint.Render(TruncateANSI(gitOneLine(status), width, "…")))
	}
	if height > len(lines) {
		lines = append(lines, m.sty.DialogHint.Render(m.rollLine("ide.git.keys", footer, width, false)))
	}
	return strings.Join(lines[:min(height, len(lines))], "\n")
}

func (m *Model) gitListLine(selected bool, text string) string {
	if selected {
		return m.sty.PopupSelected.Render("› " + text)
	}
	return "  " + text
}

func (m *Model) renderGitTab(g *ideGit, rows int) ([]string, string) {
	snap := g.snapshot
	cursor := g.cursor[g.tab]
	switch g.tab {
	case gitChanges:
		files := g.changeFiles()
		stagedCount := len(snap.Files) - len(files)
		workingCount := len(files)
		if g.staged {
			stagedCount, workingCount = workingCount, stagedCount
		}
		caption := uiText("ide_git_unstaged")
		footer := uiText("ide_git_worktree_keys")
		if g.staged {
			caption = uiText("ide_git_staged")
			footer = uiText("ide_git_index_keys")
		}
		body := []string{m.sty.ToolName.Render(fmt.Sprintf(uiText("ide_git_status_counts"), caption, workingCount, stagedCount))}
		if snap.FilesTruncated {
			body = append(body, uiText("ide_git_file_list_truncated"))
		}
		if len(files) == 0 {
			body = append(body, uiText("ide_git_no_changes"))
		}
		body = append(body, gitVisibleList(len(files), cursor, max(0, rows-len(body)), func(i int) string {
			mark := "□ "
			if g.marks[files[i]] {
				mark = "■ "
			}
			return m.gitListLine(i == cursor, mark+gitFileLabel(files[i]))
		})...)
		return body, footer
	case gitHistory:
		body := []string{m.sty.ToolName.Render(fmt.Sprintf(uiText("ide_git_history_page"), g.page+1))}
		if len(snap.Commits) == 0 {
			body = append(body, uiText("ide_git_no_commits"))
		}
		body = append(body, gitVisibleList(len(snap.Commits), cursor, max(0, rows-len(body)), func(i int) string {
			c := snap.Commits[i]
			return m.gitListLine(i == cursor, gitOneLine(strings.TrimSpace(c.ShortID+"  "+c.Date+"  "+c.Tags+"  "+c.Subject)))
		})...)
		return body, uiText("ide_git_history_keys")
	case gitBranches:
		body := gitVisibleList(len(snap.Branches), cursor, rows, func(i int) string {
			b := snap.Branches[i]
			name := gitOneLine(b.Name)
			if b.Current {
				name += "  " + uiText("ide_git_current")
			}
			return m.gitListLine(i == cursor, name)
		})
		if len(body) == 0 {
			body = []string{uiText("ide_git_no_branches")}
		}
		return body, uiText("ide_git_branch_keys")
	case gitRemote:
		remote, counts := snap.Remote, uiText("ide_git_remote_unfetched")
		if remote == "" {
			remote = uiText("ide_git_remote_unset")
		}
		if snap.HasRemoteCounts {
			counts = fmt.Sprintf(uiText("ide_git_remote_counts"), snap.Ahead, snap.Behind)
		}
		body := []string{gitOneLine(remote), counts}
		labels := []string{uiText("ide_git_configure"), uiText("ide_git_fetch"), uiText("ide_git_pull"), uiText("ide_git_push")}
		body = append(body, gitVisibleList(len(labels), cursor, max(0, rows-len(body)), func(i int) string {
			return m.gitListLine(i == cursor, labels[i])
		})...)
		return body, uiText("ide_git_remote_keys")
	}
	return nil, ""
}

func (m *Model) renderGitForm(form *ideGitForm, width int) ([]string, string) {
	body, footer := []string{}, uiText("ide_git_form_keys")
	if form.token != nil {
		body = append(body, m.sty.ToolName.Render(uiText("ide_git_configure")))
		footer = uiText("ide_git_credentials_keys")
	}
	for i := range form.fields {
		field := &form.fields[i]
		if form.token != nil && i == 2 {
			label := field.Prompt
			if form.cursor == i {
				label = m.sty.ToolName.Render(label)
			}
			body = append(body, label+strings.Repeat("•", min(len(form.token), max(1, width-ansi.StringWidth(label)))))
			continue
		}
		field.Width = max(1, width-ansi.StringWidth(field.Prompt)-1)
		body = append(body, field.View())
	}
	if form.action == "remote" && form.clearPAT {
		body = append(body, uiText("ide_git_pat_clear"))
	} else if form.action == "remote" && form.hasPAT {
		body = append(body, uiText("ide_git_pat_keep"))
	}
	return body, footer
}

func (m *Model) renderGitDetail(d *ideGitDetail, width, rows int) ([]string, string) {
	body := make([]string, 0, rows)
	if d.commit.ID != "" {
		c := d.commit
		body = append(body, m.sty.ToolName.Render(gitOneLine(strings.TrimSpace(c.ShortID+"  "+c.Subject+"  "+c.Tags))),
			m.sty.DialogHint.Render(gitOneLine(c.Date+"  "+c.Author)))
	}
	label := uiText("ide_git_all_files")
	if d.file > 0 {
		label = gitFileLabel(d.files[d.file-1])
	}
	if d.picking {
		if d.filesLimited {
			body = append(body, uiText("ide_git_file_list_truncated"))
		}
		body = append(body, gitVisibleList(len(d.files)+1, d.pickerCursor, max(0, rows-len(body)), func(i int) string {
			name := uiText("ide_git_all_files")
			if i > 0 {
				name = gitFileLabel(d.files[i-1])
			}
			return m.gitListLine(i == d.pickerCursor, name)
		})...)
		return body, uiText("ide_git_picker_keys")
	}
	body = append(body, fmt.Sprintf(uiText("ide_git_diff_scope"), label, len(d.files)))
	if d.truncated {
		body = append(body, uiText("ide_git_diff_truncated"))
	}
	if len(d.lines) == 0 {
		body = append(body, uiText("ide_git_empty_diff"))
	}
	for i := min(d.row, max(0, len(d.lines)-1)); i < len(d.lines) && len(body) < rows; i++ {
		line := d.lines[i]
		text := ansi.Cut(cleanMCPText(strings.ReplaceAll(line, "\t", "    ")), d.column, d.column+width)
		switch {
		case strings.HasPrefix(line, "diff "), strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			text = m.sty.ToolName.Render(text)
		case strings.HasPrefix(line, "@@"):
			text = m.sty.DialogHint.Render(text)
		case strings.HasPrefix(line, "+"):
			text = lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.DiffInsertFg)).Render(text)
		case strings.HasPrefix(line, "-"):
			text = lipgloss.NewStyle().Foreground(lipgloss.Color(m.sty.Palette.DiffDeleteFg)).Render(text)
		}
		body = append(body, text)
	}
	footer := uiText("ide_git_diff_keys")
	if d.commit.ID != "" {
		footer = uiText("ide_git_commit_diff_keys")
	}
	return body, footer
}
