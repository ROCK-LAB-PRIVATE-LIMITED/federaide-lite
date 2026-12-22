package selfupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

var locateExecutable = executableFinder()

// Executable returns the path of Fedlite's installed binary.
func Executable() (string, error) {
	return locateExecutable()
}

func executableFinder() func() (string, error) {
	if runtime.GOOS == "android" {
		path, err := os.Executable()
		if err == nil && isAndroidLinker(path) {
			// Capture the launch path before the TUI switches to the agent's workspace.
			launched, err := androidExecutable(os.Args[0])
			return func() (string, error) { return launched, err }
		}
	}
	// Keep the launch directory when fedlite is a symlink on PATH.
	launched, err := exec.LookPath(os.Args[0])
	if err != nil || filepath.Base(launched) != "fedlite" {
		return os.Executable
	}
	path, err := filepath.Abs(launched)
	if err != nil {
		return os.Executable
	}
	exe, err := os.Executable()
	if err != nil {
		return os.Executable
	}
	a, ea := os.Stat(path)
	b, eb := os.Stat(exe)
	if ea != nil || eb != nil || !os.SameFile(a, b) {
		return os.Executable
	}
	return func() (string, error) { return path, nil }
}

func isAndroidLinker(path string) bool {
	switch filepath.Dir(path) {
	case "/system/bin", "/apex/com.android.runtime/bin":
		name := filepath.Base(path)
		return name == "linker" || name == "linker64"
	}
	return false
}

func androidExecutable(argv0 string) (string, error) {
	// Termux can launch apps through the Android linker. In that case
	// /proc/self/exe identifies the linker, while argv[0] identifies Fedlite.
	launched, err := exec.LookPath(argv0)
	if err != nil {
		return "", err
	}
	launched, err = filepath.EvalSymlinks(launched)
	if err != nil {
		return "", err
	}
	launched, err = filepath.Abs(launched)
	if err != nil {
		return "", err
	}
	if isAndroidLinker(launched) {
		return "", os.ErrInvalid
	}
	return launched, nil
}
