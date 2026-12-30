package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

func compile(flags, data []byte) []byte {
	ir, err := unpack(data)
	if err != nil {
		return nil
	}
	args, err := backend(flags, ir)
	if err != nil {
		return nil
	}
	dir, err := os.MkdirTemp("", "unit-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	if os.WriteFile(dir+"/unit.bc", ir, 0600) != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/opt/pxcompile/clang-cl", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "TMPDIR=" + dir}
	if cmd.Run() != nil {
		return nil
	}
	b, err := os.ReadFile(dir + "/unit.obj")
	if err != nil || !object(b) || len(b) > maxSize {
		return nil
	}
	return pack(b)
}
func serve() error {
	if os.Geteuid() == 0 {
		return fmt.Errorf("refusing root worker")
	}
	if err := send(os.Stdout, []byte("station-llvm-1")); err != nil {
		return err
	}
	for {
		flags, err := receive(os.Stdin)
		if err != nil {
			return err
		}
		ir, err := receive(os.Stdin)
		if err != nil {
			return err
		}
		if err := send(os.Stdout, compile(flags, ir)); err != nil {
			return err
		}
	}
}
func main() {
	if err := serve(); err != nil && err != io.EOF {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
