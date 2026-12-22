package tui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/rock-lab/fedlite/internal/selfupdate"
)

type updateJob struct {
	progress selfupdate.Progress
	started  time.Time
}
type updateResult struct {
	tag string
	err error
}

func (m *Model) startUpdate() tea.Cmd {
	if m.pendingVersion != "" {
		return m.showToast(toastInfo, fmt.Sprintf(uiText("migration_done"), m.pendingVersion))
	}
	if m.appUpdate != nil {
		return m.showToast(toastInfo, uiText("update_already_in_progress"))
	}
	job := &updateJob{started: time.Now()}
	m.appUpdate = job
	iphone := IsIPhoneMode()
	return func() tea.Msg {
		if path, _ := exec.LookPath("federaide"); path != "" {
			return updateResult{err: os.ErrExist}
		}
		dest, err := selfupdate.Executable()
		if err != nil {
			return updateResult{err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		tag, err := selfupdate.InstallLatest(ctx, http.DefaultClient, dest, iphone, &job.progress)
		return updateResult{tag, err}
	}
}

func (m *Model) finishUpdate(result updateResult) tea.Cmd {
	job := m.appUpdate
	m.appUpdate = nil
	if errors.Is(result.err, os.ErrExist) {
		return m.showToast(toastError, uiText("migration_conflict"))
	}
	if result.err != nil {
		return m.showToast(toastError, uiText("update_failed")+result.err.Error())
	}
	if result.tag == "" {
		return m.showToast(toastWarn, uiText("migration_unavailable"))
	}
	m.pendingVersion = result.tag
	m.retireFedlite = job.progress.Retire
	message := fmt.Sprintf(uiText("migration_done"), result.tag)
	m.appendLog(uiText("update"), message)
	return m.showToast(toastSuccess, message)
}
