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
irm https://raw.githubusercontent.com/ROCK-LAB-PRIVATE-LIMITED/federaide-lite/main/install.ps1 | iex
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
