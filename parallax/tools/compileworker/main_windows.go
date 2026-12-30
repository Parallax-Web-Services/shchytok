// Optional Chromium cc_wrapper. The SDK/frontend and linker run on Windows.
// A busy, disconnected or incompatible worker always falls back to clang-cl.
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const pipeName = `\\.\pipe\Parallax.Station.Compile.v1`

var serverPID = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetNamedPipeServerProcessId")

func connect() *os.File {
	f, err := os.OpenFile(pipeName, os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	// Only trust the broker launched from this same executable by our user.
	var pid uint32
	ok, _, _ := serverPID.Call(f.Fd(), uintptr(unsafe.Pointer(&pid)))
	if ok != 0 {
		p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err == nil {
			defer windows.CloseHandle(p)
			var token windows.Token
			if windows.OpenProcessToken(p, windows.TOKEN_QUERY, &token) == nil {
				defer token.Close()
				theirs, e1 := token.GetTokenUser()
				mine, e2 := windows.GetCurrentProcessToken().GetTokenUser()
				buf := make([]uint16, 32768)
				n := uint32(len(buf))
				path, e3 := os.Executable()
				if e1 == nil && e2 == nil && e3 == nil && mine.User.Sid.Equals(theirs.User.Sid) && windows.QueryFullProcessImageName(p, 0, &buf[0], &n) == nil && strings.EqualFold(path, windows.UTF16ToString(buf[:n])) {
					return f
				}
			}
		}
	}
	f.Close()
	return nil
}

func runLocal(compiler string, args []string) int {
	cmd := exec.Command(compiler, args...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = os.Stdout, os.Stderr, os.Stdin
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil {
			return cmd.ProcessState.ExitCode()
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func tryWorker(compiler string, args []string, verify bool) bool {
	front, flags, out := plan(args)
	if out == "" || !strings.EqualFold(filepath.Base(compiler), "clang-cl.exe") {
		return false
	}
	pipe := connect()
	if pipe == nil {
		return false
	}
	defer pipe.Close()
	dir, err := os.MkdirTemp("", "station-cc-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	ir := filepath.Join(dir, "unit.bc")
	cmd := exec.Command(compiler, append(front, "/Fo"+ir)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if cmd.Run() != nil {
		return false
	}
	stat, err := os.Stat(ir)
	if err != nil || stat.Size() > maxSize {
		return false
	}
	b, err := os.ReadFile(ir)
	if err != nil || !bytes.HasPrefix(b, bitcode) {
		return false
	}
	opts := []byte(strings.Join(flags, " "))
	if send(pipe, opts) != nil || send(pipe, pack(b)) != nil {
		return false
	}
	reply, err := receive(pipe)
	if err != nil {
		return false
	}
	obj, err := unpack(reply)
	if err != nil || !object(obj) {
		return false
	}
	if verify {
		if runLocal(compiler, args) != 0 {
			return false
		}
		native, err := os.ReadFile(out)
		if err != nil || !bytes.Equal(native, obj) {
			fmt.Fprintln(os.Stderr, "station-cc: different object, retaining native result")
			send(pipe, []byte("different"))
			return true
		}
		send(pipe, []byte("identical"))
		return true
	}
	if os.WriteFile(out, obj, 0644) != nil {
		return false
	}
	stdout.WriteTo(os.Stdout)
	stderr.WriteTo(os.Stderr)
	send(pipe, []byte("ok"))
	return true
}

func accept() (*os.File, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	acl, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: acl}
	sa.Length = uint32(unsafe.Sizeof(sa))
	name, _ := windows.UTF16PtrFromString(pipeName)
	h, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX, windows.PIPE_REJECT_REMOTE_CLIENTS, 32, 65536, 65536, 0, &sa)
	if err != nil {
		return nil, err
	}
	if err = windows.ConnectNamedPipe(h, nil); err != nil && err != windows.ERROR_PIPE_CONNECTED {
		windows.CloseHandle(h)
		return nil, err
	}
	return os.NewFile(uintptr(h), pipeName), nil
}

func exchange(conn *os.File, in io.Writer, out io.Reader) (string, error) {
	defer conn.Close()
	flags, err := receive(conn)
	if err != nil {
		return "frontend", nil
	}
	ir, err := receive(conn)
	if err != nil {
		return "frontend", nil
	}
	if err = send(in, flags); err != nil {
		return "", err
	}
	if err = send(in, ir); err != nil {
		return "", err
	}
	reply, err := receive(out)
	if err != nil {
		return "", err
	}
	if send(conn, reply) != nil || len(reply) == 0 {
		return "fallback", nil
	}
	result, err := receive(conn)
	if err != nil {
		return "fallback", nil
	}
	switch string(result) {
	case "identical", "different", "ok":
		return string(result), nil
	}
	return "fallback", nil
}

var slotPattern = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9.-]*):(/var/tmp/station-cc-[a-z0-9]+\.[A-Za-z0-9]+):([1-8])$`)

func slot(host, dir, digest string, id int) error {
	remote := "systemd-run --wait --pipe --collect --quiet -p DynamicUser=yes -p NoNewPrivileges=yes -p PrivateTmp=yes -p PrivateDevices=yes -p PrivateNetwork=yes -p ProtectHome=yes -p ProtectSystem=strict -p ProtectKernelTunables=yes -p ProtectKernelModules=yes -p ProtectControlGroups=yes -p RestrictNamespaces=yes -p RestrictAddressFamilies=AF_UNIX -p ProtectProc=invisible -p MemoryMax=1450M -p MemorySwapMax=0 -p CPUQuota=100% -p TasksMax=20 -p Nice=15 -p CPUWeight=5 -p IOWeight=5 -p LimitCORE=0 -p WorkingDirectory=/tmp -p RuntimeMaxSec=12h -p BindReadOnlyPaths=" + dir + ":/opt/pxcompile /usr/bin/env /opt/pxcompile/worker-" + digest
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--cd", "/tmp", "--exec", "/usr/bin/ssh", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", host, remote)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer cmd.Wait()
	defer in.Close()
	hello, err := receive(out)
	if err != nil {
		return err
	}
	if string(hello) != "station-llvm-1" {
		return badJob
	}
	label := fmt.Sprintf("%s-%d", host, id)
	log.Print(label, " ready")
	n, failed := 0, 0
	for {
		pipe, err := accept()
		if err != nil {
			return err
		}
		timer := time.AfterFunc(180*time.Second, cancel)
		result, err := exchange(pipe, in, out)
		timer.Stop()
		if err != nil {
			return err
		}
		if result == "ok" || result == "identical" {
			n++
		} else {
			failed++
		}
		if n <= 3 || n%100 == 0 || result == "different" || result == "identical" || failed > 0 && failed%100 == 0 && result != "ok" {
			log.Printf("%s %s completed=%d fallback=%d", label, result, n, failed)
		}
		if failed > 25 && failed > n {
			return fmt.Errorf("worker failure rate too high")
		}
	}
}

func main() {
	args := os.Args[1:]
	if len(args) >= 3 && args[0] == "--broker" {
		digest := args[1]
		if !regexp.MustCompile(`^[0-9a-f]{10}$`).MatchString(digest) {
			log.Fatal("invalid worker revision")
		}
		var wg sync.WaitGroup
		for _, s := range args[2:] {
			m := slotPattern.FindStringSubmatch(s)
			if m == nil {
				log.Fatal("invalid slot description")
			}
			count, _ := strconv.Atoi(m[3])
			for i := 1; i <= count; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); log.Print(m[1], " worker stopped: ", slot(m[1], m[2], digest, i)) }()
			}
		}
		wg.Wait()
		os.Exit(1)
	}
	verify := len(args) > 0 && args[0] == "--verify"
	if verify {
		args = args[1:]
	}
	if len(args) < 2 {
		log.Fatal("usage: station-cc [--verify] clang-cl.exe <args>")
	}
	if tryWorker(args[0], args[1:], verify) {
		return
	}
	if verify {
		fmt.Fprintln(os.Stderr, "station-cc: local fallback")
	}
	os.Exit(runLocal(args[0], args[1:]))
}
