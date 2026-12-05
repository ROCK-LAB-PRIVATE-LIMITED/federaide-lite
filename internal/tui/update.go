package tui

import (
	"context"
	"net/http"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/rock-lab/fedlite"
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
		return m.showToast(toastInfo, "FED-LITE "+m.pendingVersion+" will start on the next run.")
	}
	if m.appUpdate != nil {
		return m.showToast(toastInfo, "Update already in progress")
	}
	job := &updateJob{started: time.Now()}
	m.appUpdate = job
	iphone := IsIPhoneMode()
	return func() tea.Msg {
		dest, err := os.Executable()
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
	m.appUpdate = nil
	if result.err != nil {
		return m.showToast(toastError, "Update failed: "+result.err.Error())
	}
	message := "FED-LITE " + fedlite.Version() + " is up to date."
	if result.tag != "" {
		m.pendingVersion = result.tag
		message = "FED-LITE " + result.tag + " is installed and will start on the next run."
	}
	m.appendLog("Update", message)
	return m.showToast(toastSuccess, message)
}
