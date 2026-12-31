package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReleasePlan(t *testing.T) {
	args := strings.Fields("/c ../../base/file.cc /Foobj/base/file.obj /showIncludes -I../.. -DPRIVATE_DEFINE /O2 /clang:-O2 /Oy- -m64 -msse3 /Brepro -mllvm -instcombine-lower-dbg-declare=0 -fsanitize=return -fsanitize-trap=return -fmodule-file=libcxx.pcm /Fdobj/file.pdb")
	original := slices.Clone(args)
	front, flags, out := plan(args)
	if out != "obj/base/file.obj" || !slices.Contains(front, "/showIncludes") || !slices.Contains(front, "/clang:-emit-llvm") || slices.Contains(front, args[2]) || !slices.Equal(args, original) {
		t.Fatalf("incorrect frontend: %v %q", front, out)
	}
	if got := strings.Join(flags, " "); got != "/O2 /clang:-O2 /Oy- -m64 -msse3 /Brepro -mllvm -instcombine-lower-dbg-declare=0" {
		t.Fatalf("unexpected worker flags: %v", got)
	}
	for _, a := range []string{"@flags", "-m32", "/Yuprecomp.h", "-flto", "-fsanitize=address", "-fsanitize=alloc-token", "/Zi", "/Z7", "-mllvm", "/Foother.obj", "--target=arm64-pc-windows", "/arch:unknown", "/clang:-fprofile-generate"} {
		_, _, output := plan(append(args, a))
		if output != "" {
			t.Fatalf("%s must stay local", a)
		}
	}
	for _, command := range []string{"/c x.asm /O2 /Brepro /Fox.obj", "/c x.cc /O2 /Fox.obj", "/c x.cc /Brepro /Od /Fox.obj", "/c x.cc /Brepro /O2 /Fox.pcm", "/link x.obj", ""} {
		if _, _, out := plan(strings.Fields(command)); out != "" {
			t.Fatal(command)
		}
	}
}
func TestAllocTokenMode(t *testing.T) {
	args := strings.Fields("/c unit.cc /O2 /Brepro /Founit.obj -fsanitize=alloc-token -Xclang -falloc-token-mode=other")
	if _, _, out := plan(args); out != "" {
		t.Fatal("unknown allocation mode must stay local")
	}
	args[len(args)-1] = "-falloc-token-mode=typefunchashpointersplit"
	front, back, out := plan(args)
	if out == "" || !slices.Equal(front[4:7], args[5:]) || strings.Join(back, " ") != "/O2 /Brepro" {
		t.Fatalf("unexpected allocation tracking plan: %v %v", front, back)
	}
}

func TestRestrictedWorker(t *testing.T) {
	ir := append(slices.Clone(bitcode), []byte("x86_64-pc-windows-msvc19.52.37032")...)
	for _, s := range []string{"@flags", "/Foother", "/O2 -Xclang -load", "/c file.cc", "/link", "/O2;echo", "--target=aarch64-pc-windows", "-I../..", strings.Repeat(" ", 2049)} {
		if _, err := backend([]byte(s), ir); err == nil {
			t.Fatalf("unexpected worker flag %q", s)
		}
	}
	for _, b := range [][]byte{nil, ir[4:], bitcode, append(slices.Clone(bitcode), []byte("i686-pc-windows")...)} {
		if _, err := backend([]byte("/O2"), b); err == nil {
			t.Fatal("invalid IR accepted")
		}
	}
	args, err := backend([]byte("/O2 /Brepro"), ir)
	if err != nil || !slices.Contains(args, "--target=x86_64-pc-windows-msvc19.52.37032") {
		t.Fatal(args, err)
	}
	if object(ir) || object(make([]byte, 64)) {
		t.Fatal("invalid object accepted")
	}
}
func TestFrames(t *testing.T) {
	var stream bytes.Buffer
	bits := bytes.Repeat([]byte{0, 1, 2, 3, 13, 10, 255}, 100000)
	for _, b := range [][]byte{nil, []byte("job"), pack(bits)} {
		if err := send(&stream, b); err != nil {
			t.Fatal(err)
		}
	}
	if empty, err := receive(&stream); err != nil || len(empty) != 0 {
		t.Fatal("missing fallback frame")
	}
	if label, err := receive(&stream); err != nil || string(label) != "job" {
		t.Fatal("lost framing")
	}
	packed, err := receive(&stream)
	if err != nil {
		t.Fatal(err)
	}
	got, err := unpack(packed)
	if err != nil || !bytes.Equal(bits, got) {
		t.Fatalf("round trip failed: %v", err)
	}
	if _, err := unpack(packed[:len(packed)-1]); err == nil {
		t.Fatal("truncated data accepted")
	}
	binary.Write(&stream, binary.LittleEndian, uint32(maxSize+1))
	if _, err := receive(&stream); err == nil {
		t.Fatal("oversize frame accepted")
	}
	binary.Write(&stream, binary.LittleEndian, uint32(2))
	stream.WriteByte(1)
	if _, err := receive(&stream); err != io.ErrUnexpectedEOF {
		t.Fatal("truncated frame accepted")
	}
}

func TestClangWindowsObject(t *testing.T) {
	t.Run("regular", func(t *testing.T) { checkWindowsObject(t, false) })
	t.Run("alloc-token", func(t *testing.T) { checkWindowsObject(t, true) })
}

func checkWindowsObject(t *testing.T, allocToken bool) {
	cc, err := filepath.Abs("../../../src/third_party/llvm-build/Release+Asserts/bin/clang-cl")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cc); os.IsNotExist(err) {
		t.Skip("requires the Chromium Linux clang package")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "unit.cc"), []byte("extern \"C\" int work(int x) { return x * x + 5; } int *heap(int x) { return new int(x); }"), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args []string) {
		cmd := exec.Command(cc, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	args := strings.Fields("/c unit.cc /Fonative.obj /TP /Brepro /O2 /clang:-O2 -m64 -msse3 -mllvm -split-threshold-for-reg-with-hint=0 /Gy /Gw /WX")
	if allocToken {
		args = append(args, "-fsanitize=alloc-token", "-Xclang", "-falloc-token-mode=typefunchashpointersplit")
	}
	run(args)
	if allocToken && !bytes.Contains(read("native.obj"), []byte("__alloc_token_")) {
		t.Fatal("missing allocation instrumentation")
	}
	front, flags, _ := plan(args)
	run(append(front, "/Founit.bc"))
	back, err := backend([]byte(strings.Join(flags, " ")), read("unit.bc"))
	if err != nil {
		t.Fatal(err)
	}
	run(back)
	if got := read("unit.obj"); !object(got) || !bytes.Equal(read("native.obj"), got) {
		t.Fatal("Windows object mismatch")
	}
}
