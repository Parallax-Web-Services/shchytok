# Optional Windows compile workers

The Station browser can share LLVM optimization and object generation with trusted, operator-managed Linux x86-64 machines. Windows keeps the checkout, SDK, preprocessing, C++ module generation, dependency tracking, resources, linking, archive creation and verification. Each worker runs one matching Linux clang-cl process at a time and returns a Windows x64 COFF object. The compiler can fall back to the original local command for busy slots, unsupported flags and failed requests. No host is chosen automatically.

Only use hosts trusted to build executable code and receive proprietary inputs. LLVM bitcode can contain source literals, filenames, project identifiers and paths. An authenticated host can influence the final executable. Treat the hosts and both compiler distributions as part of the build environment. This experimental option targets the pinned Chromium revision.

## Prepare

Use Go 1.23 or newer, Windows with the Ubuntu WSL distribution and a matching Linux Chromium checkout with the pinned LLVM package installed. From this directory on Linux run the following commands.

```sh
go test ./...
go vet ./...
GOOS=windows GOARCH=amd64 go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o /tmp/worker .
GOOS=windows GOARCH=amd64 go build -trimpath -o /tmp/station-cc.exe .
sha256sum /tmp/worker /tmp/station-cc.exe ../../../src/third_party/llvm-build/Release+Asserts/bin/clang
```

The test suite includes a Windows object comparison when Chromium's Linux Clang is available. Check that the Windows and Linux clang-cl versions report the same LLVM revision. Copy the Windows wrapper to a trusted path without spaces outside the checkout. Keep that path unchanged for incremental builds.

For each approved server, check capacity and confirm it represents a distinct machine. A Nucleus inventory entry alone does not reserve CPU or memory. Use an existing authenticated SSH alias in Ubuntu with verified host keys and non-interactive access to the system service manager. The worker needs systemd with dynamic users and cgroup v2. No agent, port or permanent service is installed.

1. Create a fresh operator-owned server directory with `mktemp -d /var/tmp/station-cc-llvm.XXXXXXXX`. Each directory must be private to this build and writable only by the operator.
2. Copy the matching Linux LLVM `bin/clang` executable there as `clang-cl`. Copy `/tmp/worker` as `worker-<revision>`, where the revision is the first ten lowercase hex digits of its SHA-256. Verify both full SHA-256 values over SSH. Grant the transient user read and execute access to these two binaries and traversal of their directory. Keep inputs and credentials out of this directory.
3. Start the broker in a separate PowerShell window. Replace the example revision, SSH aliases, directory names and slot counts with the verified values. Each slot uses one low-priority CPU, at most 1450 MiB of memory and no swap. Allow additional headroom for existing services.

```powershell
D:\tools\station-cc.exe --broker 0123456789 alpha-build:/var/tmp/station-cc-llvm.abcdefgh:2 beta-build:/var/tmp/station-cc-llvm.ijklmnop:1
```

The broker uses a local user-restricted named pipe and one SSH connection per slot. SSH launches an ephemeral unprivileged service with a read-only compiler mount, private working directory and no network access. Messages carry compressed LLVM bitcode and a restricted list of code-generation flags. Each compilation has a 90-second worker timeout. Each service has a 12-hour limit. Restart the broker if necessary.

## Compare, then build

From a Windows compiler environment, use a small, representative source file before enabling workers on a new toolchain. The verification command always keeps the native object. Look for `identical` in the broker log for each slot. A local fallback or a successful compiler exit alone does not prove parity.

```powershell
D:\tools\station-cc.exe --verify D:\px\src\third_party\llvm-build\Release+Asserts\bin\clang-cl.exe /c probe.cc /Foprobe.obj /O2 /Brepro /TP
```

Use a fresh Windows output tree or one configured with the same wrapper. Run from the repository root. Adjust the job count to leave room for the local frontends and linker. On a disconnected broker every job can run locally.

```powershell
.\parallax\tools\build_windows.ps1 -CompilerWrapper D:\tools\station-cc.exe -Jobs 12
```

The broker reports completed and fallback counts per slot. The regular Station package test still needs to run after compilation. For release use, validate the exact toolchain and flags, compare representative objects and test the finished browser. A sample match cannot guarantee equivalence for all translation units.

Stop the broker after the build. Verify its transient units have exited before removing just the two staged executables and the now-empty directory on each host. Keep the local wrapper available for builds that refer to it, even when all compilation runs locally.
