# Installing with the scripts

Two optional scripts install the re-psn server from a GitHub release for the current user: `scripts/install.sh` on Linux
(amd64, arm64) and `scripts/install.ps1` on Windows (amd64). They do what the
[release archives](../README.md#release-archives) section of the README says to do by hand. They download the archive and
`SHA256SUMS`, check the one against the other, and put the binary in a folder of your own. macOS is not supported: there are
no macOS builds, and the Linux script says so and stops.

> [!NOTE]
> Releases from v0.5.0 on also carry the desktop app as separate archives (`re-psn-app-vX.Y.Z-linux-amd64.tar.gz`,
> `-linux-arm64.tar.gz` and `-windows-amd64.zip`, listed in `SHA256SUMS`). The scripts install the server unless asked: add
> `--app` (Linux) or `-App` (Windows) to install the app instead. Neither works on v0.6.0 or earlier: v0.4.0 and earlier have no app archives, and the v0.5.0 and v0.6.0 app archives have no `re-psn-host`, which the scripts require.

## Contents

- [Install, step by step](#install-step-by-step)
- [Get the script, then read it](#get-the-script-then-read-it)
- [Linux](#linux)
- [Windows](#windows)
- [What the scripts never do](#what-the-scripts-never-do)
- [Tests](#tests)

## Install, step by step

Replace `vX.Y.Z` with a release from the [releases page](https://github.com/undecuple/re-psn/releases). Later sections
explain each step.

**Linux**

1. Download the script and the checksum list:

   ```sh
   curl -fsSL --proto '=https' --tlsv1.2 -O https://github.com/undecuple/re-psn/releases/download/vX.Y.Z/install.sh
   curl -fsSL --proto '=https' --tlsv1.2 -O https://github.com/undecuple/re-psn/releases/download/vX.Y.Z/SHA256SUMS
   ```

   You see nothing printed; `install.sh` and `SHA256SUMS` are now in the current folder.
2. Check the script: `sha256sum -c SHA256SUMS --ignore-missing`. It must print `install.sh: OK`. Stop if it does not.
3. Read the script: `less install.sh`. Press `q` to leave.
4. Run it: `sh install.sh`. It prints the release it found, `Checksum OK:` with a hash, `Installed` with the path of the
   binary (`~/.local/bin/re-psn` unless you gave `--dir`), and a `Start the server:` line.
5. If it says the folder is not on your `PATH`, add the `export PATH=...` line it prints to `~/.profile`, and run that line once in this terminal (or log in again).
6. Start the server with `re-psn`. It listens on TCP and UDP 36100.

If a step fails, the script prints a line that starts with `re-psn install:` and installs nothing. `sh install.sh --dry-run`
shows what a run would do without downloading or writing anything.

**Windows (PowerShell)**

1. Download the script and the checksum list:

   ```powershell
   Invoke-WebRequest -UseBasicParsing -OutFile install.ps1 https://github.com/undecuple/re-psn/releases/download/vX.Y.Z/install.ps1
   Invoke-WebRequest -UseBasicParsing -OutFile SHA256SUMS https://github.com/undecuple/re-psn/releases/download/vX.Y.Z/SHA256SUMS
   ```

   You see nothing printed; the two files are now in the current folder.
2. Check the script with the `Get-FileHash` command in the next section. It must print `True`. Stop if it does not.
3. Read the script: `notepad install.ps1`.
4. Run it: `powershell -ExecutionPolicy Bypass -File install.ps1`. It prints the release it found, `Checksum OK:` with a hash,
   `Installed` with the path of `re-psn.exe`, and a line that says how to start the server.
5. If it says the folder is not on your `PATH`, run the command it prints, or run the script again with `-AddToPath`.
6. Open a new PowerShell window and start the server with `re-psn`. It listens on TCP and UDP 36100.

## Get the script, then read it

Download the script and `SHA256SUMS` from a release, check the script's hash, read it, then run it. Do not pipe it into a
shell.

> [!NOTE]
> The scripts are release assets, listed in `SHA256SUMS`, from v0.4.0; v0.3.0 and earlier do not
> carry them. Use the versioned link below, with a release from the
> [releases page](https://github.com/undecuple/re-psn/releases) in place of `vX.Y.Z`. Every release so far is a pre-release,
> and GitHub's `releases/latest/download/...` link does not point at pre-releases, so it gives a 404.

Linux:

```sh
curl -fsSL --proto '=https' --tlsv1.2 -O https://github.com/undecuple/re-psn/releases/download/vX.Y.Z/install.sh
curl -fsSL --proto '=https' --tlsv1.2 -O https://github.com/undecuple/re-psn/releases/download/vX.Y.Z/SHA256SUMS
sha256sum -c SHA256SUMS --ignore-missing   # must print "install.sh: OK"
less install.sh
```

Windows (the third command prints `True` when the hash matches the one in `SHA256SUMS`; continue only if it does):

```powershell
Invoke-WebRequest -UseBasicParsing -OutFile install.ps1 https://github.com/undecuple/re-psn/releases/download/vX.Y.Z/install.ps1
Invoke-WebRequest -UseBasicParsing -OutFile SHA256SUMS https://github.com/undecuple/re-psn/releases/download/vX.Y.Z/SHA256SUMS
(Get-FileHash install.ps1 -Algorithm SHA256).Hash -eq (Select-String -Path SHA256SUMS -Pattern '  install\.ps1$').Line.Split(' ')[0]
notepad install.ps1
```

The release's `install.sh` and `install.ps1` are byte for byte the files in [scripts/](../scripts/) at the release's tag. The
release workflow checks that before the draft is made, and again once it is published. `SHA256SUMS` is unsigned, so a match
shows the script is the one the release lists, not who made the release: read it before running it. What the script then
downloads is checked against the same `SHA256SUMS`. From a clone, `git show vX.Y.Z:scripts/install.sh > install.sh` gives the
same file.

## Linux

```sh
sh install.sh                     # the newest release, pre-releases included, into ~/.local/bin
sh install.sh --version v0.4.0    # a pinned release (or RE_PSN_VERSION=v0.4.0)
sh install.sh --dir ~/bin         # another folder (or RE_PSN_INSTALL_DIR)
sh install.sh --appimage          # re-psn.AppImage instead of the binary (x86_64 only)
sh install.sh --app               # the desktop app (re-psn-app) instead of the server; v0.7.0 or later
sh install.sh --app --no-links    # the same, without opening re-psn:// links in the app
sh install.sh --dry-run           # print the steps; download and write nothing
```

It runs under dash, bash and BusyBox ash, and needs curl (or GNU wget), tar, gzip and one of `sha256sum`, `shasum` or `openssl`.
It reads the release list from `api.github.com` only when no version is pinned, and downloads only from
`https://github.com/undecuple/re-psn/releases/download/`, over HTTPS with TLS 1.2 or newer; GitHub redirects downloads to its own
file servers. BusyBox wget is refused, since it cannot be limited to HTTPS.

The binary goes to `~/.local/bin/re-psn` with mode 0755. It is written under a temporary name in the same folder and then
renamed over the old one, so a running server keeps its file and a failed run leaves nothing half-written.

The archive's `LICENSE`, `NOTICE.md` and `examples/` go to `~/.local/share/re-psn/vX.Y.Z/` (under `XDG_DATA_HOME` if set).
The examples are the settings file, the systemd unit and the proxy examples. An existing folder for that version is kept as it
is. When the folder is not on `PATH`, the script prints the line to add to `~/.profile`, for example:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Then `re-psn` starts the server; `re-psn -http 127.0.0.1:36101` also turns on the status page. See
[running.md](running.md) for the flags.

With `--app` the script installs `re-psn-app` (from `re-psn-app-vX.Y.Z-linux-<arch>.tar.gz`) in the same way, with the same
checks and the same folder, and copies the archive's `LICENSE`, `NOTICE.md` and `README.md` to `~/.local/share/re-psn-app/vX.Y.Z/`.
It installs the app *instead of* the server (run it twice for both), and cannot be combined with `--appimage`. If the archive also holds
`re-psn-window` (v0.8.0 and later do), it is installed beside the app and its host, and the three files are replaced, and restored if a
replacement fails, together; an older release without it leaves an installed `re-psn-window` alone and the script says so. Start the app
with `re-psn-app`: it opens in the window when `re-psn-window` is beside it (needs WebKitGTK 4.1 on Linux, see
[client-ui.md](client-ui.md#the-native-window)), and in your browser otherwise (`re-psn-app --browser` forces a browser tab). If the release has no app archive the download fails and the script says so, and an archive without `re-psn-host` stops with "the app archive has no matching re-psn-host component"; nothing is installed. `--app` installs `re-psn-app` and `re-psn-host` (and `re-psn-window` when present) together. It also writes the desktop entry
`~/.local/share/applications/re-psn.desktop`, which opens `re-psn://add` and `re-psn://join` links in the app (they only fill in its Add server form or
preselect Play); `--no-links` leaves that handler out. See [Add-server links](../app/README.md#add-server-links) and
[Join links](../app/README.md#join-links).

## Windows

```powershell
powershell -ExecutionPolicy Bypass -File install.ps1               # the newest release, into %LOCALAPPDATA%\re-psn\bin
powershell -ExecutionPolicy Bypass -File install.ps1 -Version v0.4.0
powershell -ExecutionPolicy Bypass -File install.ps1 -AddToPath    # also add that folder to the user PATH
powershell -ExecutionPolicy Bypass -File install.ps1 -App           # the desktop app (re-psn-app.exe) instead of the server
powershell -ExecutionPolicy Bypass -File install.ps1 -App -NoLinks  # the same, without opening re-psn:// links in the app
powershell -ExecutionPolicy Bypass -File install.ps1 -DryRun
```

It is written for Windows PowerShell 5.1 and PowerShell 7 (`pwsh -File install.ps1`), but it has been tested on PowerShell 7
only. It needs no administrator rights, turns on TLS 1.2, and checks the zip with `Get-FileHash` against `SHA256SUMS`. `-Dir` picks another folder. `re-psn.exe` is copied under a
temporary name and moved over the old one; a running server has to be stopped first, and the script says so. `LICENSE`,
`NOTICE.md` and `examples\` go to `%LOCALAPPDATA%\re-psn\vX.Y.Z\`. Without `-AddToPath` it changes no PATH and prints the
command that would add the folder to the user PATH. `-AddToPath` rewrites the user PATH as plain text, so an entry that used `%VARIABLE%` references loses its expansion.

With `-App` the script installs `re-psn-app.exe` (from `re-psn-app-vX.Y.Z-windows-amd64.zip`) the same way, into the same folder,
and copies `LICENSE`, `NOTICE.md` and `README.md` to `%LOCALAPPDATA%\re-psn-app\vX.Y.Z\`. It installs the app instead of the server and
needs v0.7.0 or later. If the zip also holds `re-psn-window.exe` (v0.8.0 and later do), it is installed beside the app and its host and
the three files are replaced, and restored if a replacement fails, together; an older release without it leaves an installed one alone and the
script says so. Run `re-psn-app.exe`: it opens in the window when `re-psn-window.exe` is beside it, and in your browser otherwise
(`re-psn-app --browser` forces a browser tab). `-App` also registers `re-psn://add` and `re-psn://join` links for the current user under
`HKCU\Software\Classes\re-psn`; `-NoLinks` removes that key instead. The app is not code-signed,
so Windows SmartScreen may warn about a downloaded `.exe`; the script checks the zip against `SHA256SUMS` first.

## What the scripts never do

- Use sudo or ask for administrator rights. The Linux script refuses to run as root unless `--allow-root` is given.
- Edit a shell profile, or change PATH (on Windows, only the user PATH and only with `-AddToPath`).
- Change system-wide file or link associations: the app's link handler is per user (with `--app`/`-App`, unless
  `--no-links`/`-NoLinks`).
- Install anything when the checksum does not match or `SHA256SUMS` has no line for the download.
- Download from any address other than the ones above, or run anything they download.

## Tests

`sh scripts/test-install.sh [SHELL]` runs the Linux script against a fake release, with stub `curl`, `uname` and `id` commands
and no network. It covers both CPUs, a checksum mismatch, a missing line, macOS and an unknown CPU, `--dry-run`, `--dir`, the PATH hint,
root, an existing binary replaced by a rename, the AppImage, `--app` (both CPUs, an old release without app archives, the dry run), and the `shasum` and `openssl` fallbacks.
`pwsh -NoProfile -File scripts/test-install.ps1` does the same for the Windows script, with the downloads and the user PATH
replaced by test functions.
