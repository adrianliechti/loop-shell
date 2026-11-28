# loop-shell

Run Debian Bash on macOS, Linux, or Windows with an ARM64 or x86-64 processor. The Go executable boots an ARM64 Debian guest using the shared `go-unkernel` runtime. Your host home is mounted read-write at `/home/user`. Files you create, edit, rename, or delete there change immediately on the host.

## Build and run

Use Go 1.26 or later. The build fetches the pinned `github.com/adrianliechti/go-unkernel` module.

```sh
go build -trimpath -ldflags=-s ./cmd/loop-shell
./loop-shell
```

On Windows, run `.\loop-shell.exe` from PowerShell. The executable contains both the kernel and the read-only Debian filesystem. You can copy it to another machine with the same OS and CPU and start Bash offline on the first launch. The guest reads Debian directly from the executable.

Run `sudo apt update` before looking up or installing new packages in a fresh guest. The bundled image starts with empty APT package lists and disables APT's generated binary caches. Package lists fetched with `apt update` are kept on the writable guest disk.

If you launch from inside your host home, Bash opens in the matching directory. For example, starting in `C:\Users\Adrian\src` on Windows opens `/home/user/src`. Starting elsewhere opens `/home/user`. Bash runs as Debian's `user` account with passwordless `sudo`. Type `exit` or press Ctrl-D to close the session.

## Embed in a Go CLI

Import `github.com/adrianliechti/loop-shell/cli` to add a shell subcommand with the same flags and terminal behavior as the standalone executable. After your CLI has consumed the subcommand name, pass the remaining arguments to `Run`.

```go
import (
    "context"

    "github.com/adrianliechti/loop-shell/cli"
)

func runShell(ctx context.Context, args []string) (int, error) {
    return (cli.Command{Name: "mytool shell"}).Run(ctx, args)
}
```

For example, `mytool shell` opens Bash and `mytool shell -c 'exit 7'` returns exit code 7 with a nil error. The caller handles signals, errors, and process exit. The kernel and Debian image are linked into the calling binary.

The standalone executable runs quietly. To do the same in an embedding CLI, call `cli.QuietLogs()` once in your application's `main`. This discards output from the process-wide standard Logrus logger, including the Windows startup warning about `/etc/resolv.conf`. Bash output and errors returned by `Run` still reach the caller.

To run a specific command or capture output, import the root package and call `loopshell.Run` directly.

```go
import (
    "bytes"
    "context"

    "github.com/adrianliechti/loop-shell"
)

func debianVersion(ctx context.Context) (string, int, error) {
    var out bytes.Buffer
    code, err := loopshell.Run(ctx, loopshell.Config{Stdout: &out}, "cat", "/etc/debian_version")
    return out.String(), code, err
}
```

`Config.HomeDir` selects the host share, `Config.Dir` sets the Linux working directory, and `Config.StateDir` selects a persistent disk directory for your application. Pass `os.Stdin`, `os.Stdout`, and `os.Stderr` for an interactive session. The command adapter supplies these by default.

## Commands and storage

```sh
./loop-shell -- uname -m
./loop-shell -c 'printf "%s\n" "$HOME" "$PWD"'
printf 'hello\n' | ./loop-shell -- tr a-z A-Z
./loop-shell --cd /tmp
./loop-shell --home .
```

Use `--home DIR` to mount a specific host directory as the guest home. Terminal sessions support Bash history, job control, and window resizing. Piped commands preserve stdin, stdout, stderr, and the guest exit code.

The home mount uses 9P on the guest's private network and accesses files with the host account's permissions. Directory listings skip entries whose metadata the host denies, including protected Windows profile junctions such as `Application Data`. Filename case and available permission bits follow the host filesystem.

Debian files outside the mounted home and temporary filesystems persist on a 4 GiB sparse disk at `~/.loop/data.ext4` (`%USERPROFILE%\.loop\data.ext4` on Windows). One session can use a given disk at a time. On upgrade, the first launch moves the old default disk there if the new location has no disk.

| Setting | Purpose |
| --- | --- |
| `LOOP_SHELL_HOME` | Override the default `.loop` directory in your user profile for the writable guest disk and session state. |
| `UNKERNEL_DISTRO` | Use an existing compatible `debian.erofs`. |
| `UNKERNEL_KERNEL` | Override the embedded kernel bundle. |
| `UNKERNEL_DIR` | Use a built upstream unkernel checkout for the kernel and Debian image. |

## Tests

`go test ./...` checks that the embedded kernel matches the pinned `go-unkernel` bundle and verifies the cleaned Debian image against its release manifest. It boots the image to test the live home mount, streamed commands, and persistence across two boots. On macOS and Linux this also tests interactive Bash in a real pseudoterminal. Use `go test -short ./...` to skip the guest boots.

## Rebuild the bundled assets

Download the original `debian.erofs` from the upstream release named in the pinned Go module's `bundle/release.txt`. Run the following as root on Linux with `erofs-utils` 1.8.6 and `gzip` installed. The script verifies the upstream image checksum, removes APT lists and caches and stale package-manager files, then rebuilds the image and compresses the matching kernel.

```sh
go mod download github.com/adrianliechti/go-unkernel
module=$(go list -m -f '{{.Dir}}' github.com/adrianliechti/go-unkernel)
sh assets/rebuild.sh "$module" /path/to/upstream/debian.erofs assets
go test ./...
```
