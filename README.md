# FEDERaiDE-Lite (`fedlite`)

> A lightweight, beautiful TUI swarm harness that runs (almost) everywhere—from Linux servers and macOS, to Windows workstations, Android (Termux), and iOS (iSH).

---

## Quick Install

After running any of these commands, you can immediately launch `fedlite` from anywhere.

### Linux / macOS / Android (Termux) / iOS (iSH)

**Using `curl`:**
```bash
curl -fsSL https://raw.githubusercontent.com/ROCK-LAB-PRIVATE-LIMITED/federaide-lite/main/install-curl.sh | sh
```

**Using `wget`:**
```bash
wget -qO- https://raw.githubusercontent.com/ROCK-LAB-PRIVATE-LIMITED/federaide-lite/main/install-wget.sh | sh
```

---

### Windows (PowerShell)

Open PowerShell and run:
```powershell
irm https://raw.githubusercontent.com/ROCK-LAB-PRIVATE-LIMITED/federaide-lite/main/install.sh | iex
```

---

## Getting Started

Once installed, simply start the harness:

```bash
fedlite
```

On your first run, complete the interactive guided onboarding:
```text
/onboarding
```
or configure your first specialist agent directly:
```text
/setup Rita
```

Type `/help` anytime inside the terminal to explore all commands, shortcuts, and capabilities.

### Edit and run a file

Press **Ctrl+I** or use `/ide` to browse the workspace. Use `/ide path/to/directory`
to start in a directory or `/ide path/to/file.py` to open or create a UTF-8 text
file. In terminals that send **Ctrl+I** as **Tab**, use `/ide`.
To open the IDE directly from your shell, run `fedlite --ide [path]` or
pass an existing file as `fedlite path/to/file.py`.

In the browser, **Enter** enters a directory or opens a file and closes the
browser. **Space** expands or collapses a folder in place. **→** expands a
folder or moves to its first child. **←** collapses a folder or moves to its
parent, and **Backspace** goes up a directory. **M** toggles a recursive mark.
You can unmark individual descendants. After opening a file, **Esc** returns
to the same browser listing with its marks and expanded folders. **Esc** in
the browser returns to chat.

**Ctrl+C** copies selected files with `--- relative/path ---` headers based on
the selection's common directory. PDFs, images, and other binary files contribute
only their headers. **Ctrl+F** forwards text and supported media to the active
agent. PDFs, images, and GIF frames use the same PNG attachment pipeline as
`&file`. With no marks, both shortcuts use the highlighted item.

The editor shows line numbers and syntax highlighting, with one file open at a time.

- **Ctrl+S** saves. **Ctrl+R** saves and runs the file in an interactive shell
  in the file's directory. The shell stays open after the program exits.
- **Shift+Arrow** extends a selection. **Ctrl+A** selects the file.
  **Tab** indents selected lines, and **Shift+Tab** outdents them.
  Click to place the caret, drag to select, or **Shift+click** to extend the
  selection. Typing or pasting replaces the selection.
- **Ctrl+Z** undoes an edit. **Ctrl+Y** redoes it.
- **Ctrl+L** jumps to a line number. Enter confirms the jump and Esc cancels.
- **Ctrl+F** opens Find and Replace. **Tab** switches fields, and **Enter**
  adds a line to the active field. **Ctrl+F** or **Ctrl+N** finds the next
  match, **Ctrl+P** finds the previous one, and **Ctrl+R** replaces the match.
  **Ctrl+T** toggles Match Case and remembers the setting across restarts.
- **Ctrl+W** switches immediately between soft wrapping and hard wrapping and
  remembers the setting across restarts. Soft wrap reflows the display to fit
  the window. Hard wrap shows one row per file line and inserts a newline as
  you type past the wrap column. Pasting preserves the original line breaks.
- The mouse wheel scrolls vertically in the editor, browser, and execution
  view. **Ctrl+wheel** pans the editor horizontally in hard wrap mode.
- In the execution view, **Ctrl+C** interrupts the foreground program.
  Type `exit` to close the shell normally, or press **Ctrl+E** to stop the
  session. Once the shell closes, **Esc** returns to the editor.

Run `/runsettings [language]` in chat to edit an executable and its flags
inline. The current values are prefilled. Flags can use `{file}` for the
source path, `{file_no_ext}` for that path without its extension, and
`{output}` for a temporary build output. Settings apply to future runs.

---

## Cross-build for Android from Linux

Install Go 1.27.4 or newer and the [Android NDK](https://developer.android.com/ndk/downloads).
The release workflow uses NDK r27d (`27.3.13750724`).

```bash
export ANDROID_NDK_HOME=/path/to/android-ndk-r27d
bash build.sh android-arm64
bash build.sh android-arm
```

The outputs are `build/fedlite-android-arm64` and `build/fedlite-android-arm`
(32-bit ARMv7). Both use the Android system DNS resolver through CGO.
`bash build.sh all` builds both Android targets.

## Publishing a release

Update [VERSION](VERSION) to the next release tag, for example `v1.0.7`,
and push the change to `main`. GitHub Actions builds the seven binaries and
creates the matching Git tag and release for that commit. Release filenames
include the version, for example `fedlite-darwin-arm64-v1.0.7` for Apple
Silicon or `fedlite-v1.0.7.exe` for Windows. The installers still install
the command as `fedlite` (`fedlite.exe` on Windows).

The **Release & Publish** workflow can also be run manually for the version
in `VERSION`. Published versions are skipped.

## License

This project is licensed under the [GNU Affero General Public License v3.0](LICENSE).
