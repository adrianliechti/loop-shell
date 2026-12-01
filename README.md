# mola

Mola runs Debian Bash on macOS, Linux, or Windows with an ARM64 or x86-64 processor. The Go executable boots an ARM64 Debian guest using the Roomette runtime. Your host home is mounted read-write at `/home/user`. On Windows, local drives are also mounted read-write at `/mnt/c`, `/mnt/d`, and so on. Files you create, edit, rename, or delete there change immediately on the host.

## Build and run

Use Go 1.26 or later. The build fetches the pinned `github.com/adrianliechti/roomette` module.

```sh
go build -trimpath -ldflags=-s .
./mola
```

On Windows, run `.\mola.exe` from PowerShell. The executable contains both the kernel and the read-only Debian filesystem. You can copy it to another machine with the same OS and CPU and start Bash offline on the first launch. The guest reads Debian directly from the executable.

Run `sudo apt update` before looking up or installing new packages in a fresh guest. The bundled image starts with empty APT package lists and disables APT's generated binary caches. Package lists fetched with `apt update` are kept on the writable guest disk.

If you launch from inside your host home, Bash opens in the matching directory. For example, starting in `C:\Users\Adrian\src` on Windows opens `/home/user/src`. On Windows, starting elsewhere on a local drive opens the matching drive directory, so `D:\src` opens `/mnt/d/src`. Starting anywhere else opens `/home/user`. Bash runs as Debian's `user` account with passwordless `sudo`. Type `exit` or press Ctrl-D to close the session.

## Embed in a Go CLI

Import `github.com/adrianliechti/mola/cli` to add a shell subcommand with the same flags and terminal behavior as the standalone executable. After your CLI has consumed the subcommand name, pass the remaining arguments to `Run`.

```go
import (
    "context"

    "github.com/adrianliechti/mola/cli"
)

func runShell(ctx context.Context, args []string) (int, error) {
    return (cli.Command{Name: "mytool shell"}).Run(ctx, args)
}
```

For example, `mytool shell` opens Bash and `mytool shell -c 'exit 7'` returns exit code 7 with a nil error. The caller handles signals, errors, and process exit. The kernel and Debian image are linked into the calling binary.

The standalone executable runs quietly. To do the same in an embedding CLI, call `cli.QuietLogs()` once in your application's `main`. This discards output from the process-wide standard Logrus logger, including the Windows startup warning about `/etc/resolv.conf`. Bash output and errors returned by `Run` still reach the caller.

To run a specific command or capture output, import `github.com/adrianliechti/mola/shell` and call `shell.Run` directly.

```go
import (
    "bytes"
    "context"

    "github.com/adrianliechti/mola/shell"
)

func debianVersion(ctx context.Context) (string, int, error) {
    var out bytes.Buffer
    code, err := shell.Run(ctx, shell.Config{Stdout: &out}, "cat", "/etc/debian_version")
    return out.String(), code, err
}
```

`Config.HomeDir` selects the host share, `Config.DisableDrives` leaves out the Windows drives, `Config.Dir` sets the Linux working directory, and `Config.StateDir` selects a persistent disk directory for your application. Pass `os.Stdin`, `os.Stdout`, and `os.Stderr` for an interactive session. The command adapter supplies these by default. If an embedding application starts the shared guest, that application process owns the guest. The standalone executable starts its guest in a separate background process.

## Commands and storage

```sh
./mola -- uname -m
./mola -c 'printf "%s\n" "$HOME" "$PWD"'
printf 'hello\n' | ./mola -- tr a-z A-Z
./mola --cd /tmp
./mola --home .
```

Use `--home DIR` to mount a specific host directory as the guest home. Use `--no-drives` to keep Windows drives out of `/mnt`. Terminal sessions support Bash history, job control, and window resizing. Piped commands preserve stdin, stdout, stderr, and the guest exit code.

The home and drive mounts use 9P on the guest's private network and accesses files with the host account's permissions. Directory listings skip entries whose metadata the host denies, including protected Windows profile junctions such as `Application Data`. Filename case and available permission bits follow the host filesystem. Mola mounts fixed, removable, and RAM drives that are readable when the guest boots. It skips network and optical drives. Absolute symlinks between the home and the drives are translated in both directions.

Debian files outside the mounted home and temporary filesystems persist on a 4 GiB sparse disk at `~/.mola/data.ext4` (`%USERPROFILE%\.mola\data.ext4` on Windows).

Run `mola` in two terminals to open two shells in the same Debian guest. They see each other's filesystem changes immediately, including installed packages. Closing either terminal leaves the other shell running. The guest shuts down after the last session exits and reuses the same disk on the next launch. Sessions that share a state directory use the same home mount, drive settings, and Debian image. Set `MOLA_HOME` to a different directory for a separate guest.

| Setting | Purpose |
| --- | --- |
| `MOLA_HOME` | Override the default `.mola` directory in your user profile for the writable guest disk and session state. |
| `ROOMETTE_DISTRO` | Use an existing compatible `debian.erofs`. |
| `ROOMETTE_KERNEL` | Override the embedded kernel bundle. |
| `ROOMETTE_DIR` | Load the kernel from a Roomette checkout's `bundle/roomette.wasm`. |

## Reach a host service

Inside Debian, use `host.containers.internal` to reach services listening on the host's `127.0.0.1`. For an HTTP server on host port 8080, run the following from your host shell.

```sh
./mola -- curl http://host.containers.internal:8080/
```

`host.docker.internal` is an alias for the same address. Inside Debian, `localhost` refers to the guest itself.

## Tests

`go test ./...` checks that the embedded kernel matches the pinned Roomette bundle and verifies the cleaned Debian image against `shell/assets/release.txt`. It boots the image to test the live home mount, streamed commands, concurrent shells, and persistence across two boots. On macOS and Linux this also tests interactive Bash in a real pseudoterminal. Use `go test -short ./...` to skip the guest boots.

## Rebuild the bundled assets

Download the original `debian.erofs` from the upstream unkernel release named in `shell/assets/release.txt`. Roomette pins no Debian image, so that file records the release tag and checksum. Run the following as root on Linux with `erofs-utils` 1.8.6 and `gzip` installed. The script verifies the upstream image checksum, removes APT lists and caches and stale package-manager files, then rebuilds the image and compresses the matching kernel.

```sh
go mod download github.com/adrianliechti/roomette
module=$(go list -m -f '{{.Dir}}' github.com/adrianliechti/roomette)
sh shell/assets/rebuild.sh "$module" /path/to/upstream/debian.erofs shell/assets
go test ./...
```
