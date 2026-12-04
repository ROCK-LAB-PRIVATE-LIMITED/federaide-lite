package tools

import (
	"errors"
	"sync"

	gopty "github.com/aymanbagabas/go-pty"
)

// InteractivePTY owns a single child and its terminal. The caller drains
// output before closing the terminal so the child's last writes stay visible.
type InteractivePTY struct {
	gopty.Pty
	cmd       *gopty.Cmd
	closeOnce sync.Once
	stopOnce  sync.Once
}

func StartInteractivePTY(args, env []string, dir, teamDir string, width, height int) (*InteractivePTY, error) {
	if len(args) == 0 {
		return nil, errors.New("no command to run")
	}
	terminal, err := gopty.New()
	if err != nil {
		return nil, err
	}
	if err := terminal.Resize(width, height); err != nil {
		_ = terminal.Close()
		return nil, err
	}
	cmd := terminal.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(buildTerminalEnv(teamDir), "TERM=vt100", "PYTHONUNBUFFERED=1")
	cmd.Env = append(cmd.Env, env...)
	if err := cmd.Start(); err != nil {
		_ = terminal.Close()
		return nil, err
	}
	if unix, ok := terminal.(gopty.UnixPty); ok {
		_ = unix.Slave().Close()
	}
	return &InteractivePTY{Pty: terminal, cmd: cmd}, nil
}

func (p *InteractivePTY) Wait() error {
	return p.cmd.Wait()
}

func (p *InteractivePTY) Close() error {
	var err error
	p.closeOnce.Do(func() { err = p.Pty.Close() })
	return err
}

func (p *InteractivePTY) Stop() {
	p.stopOnce.Do(func() {
		pid := p.cmd.Process.Pid
		if unix, ok := p.Pty.(gopty.UnixPty); ok {
			_ = unix.Control(func(fd uintptr) { stopPTYForeground(fd, pid) })
		}
		killPIDTree(pid)
	})
}
