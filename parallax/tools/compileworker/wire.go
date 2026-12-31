// A job carries LLVM bitcode for a single Windows x64 translation unit.
// The worker never receives shell commands, source paths as arguments, or
// arbitrary compiler options. Each authenticated SSH stream owns one slot.
package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"regexp"
	"strings"
)

const maxSize = 64 << 20

var badJob = errors.New("invalid compile frame")
var triple = regexp.MustCompile(`x86_64-pc-windows-msvc19\.[0-9]{1,2}(\.[0-9]{1,5})?`)
var frontendTrap = regexp.MustCompile(`^-fsanitize(-trap|-ignore-for-ubsan-feature)?=(array-bounds|return|unreachable)$`)
var bitcode = []byte{'B', 'C', 0xc0, 0xde}

func object(data []byte) bool {
	// COFF, or bigobj with the corresponding machine field.
	return len(data) > 20 && (binary.LittleEndian.Uint16(data) == 0x8664 ||
		(len(data) > 56 && binary.LittleEndian.Uint32(data) == 0xffff0000 && binary.LittleEndian.Uint16(data[6:]) == 0x8664))
}

func send(w io.Writer, b []byte) error {
	if len(b) > maxSize {
		return badJob
	}
	if err := binary.Write(w, binary.LittleEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err := w.Write(b)
	return err
}

func receive(r io.Reader) ([]byte, error) {
	var n uint32
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return nil, err
	}
	if n > maxSize {
		return nil, badJob
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

func pack(b []byte) []byte {
	var compressed bytes.Buffer
	z, _ := zlib.NewWriterLevel(&compressed, zlib.BestSpeed)
	z.Write(b)
	z.Close()
	return compressed.Bytes()
}

func unpack(b []byte) ([]byte, error) {
	z, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	result, err := io.ReadAll(io.LimitReader(z, maxSize+1))
	if len(result) > maxSize {
		return nil, badJob
	}
	return result, err
}

// Keep code generation flags. Language options, the SDK, headers, defines,
// plugins and warnings are consumed by the original Windows frontend.
func codegen(arg string) bool {
	switch arg {
	case "/clang:-O1", "/clang:-O2", "/clang:-O3", "/clang:-ffp-contract=off", "/clang:-fno-math-errno", "/clang:-fno-strict-overflow",
		"-m64", "-mllvm", "-instcombine-lower-dbg-declare=0", "-split-threshold-for-reg-with-hint=0",
		"-fno-lifetime-dse", "-fmerge-all-constants", "-ftrivial-auto-var-init=pattern",
		"/O1", "/O2", "/Ot", "/Os", "/Ob2", "/Oi", "/Oy-",
		"/Gy", "/Gw", "/GF", "/GS", "/GS-", "/guard:cf", "/guard:cf,nochecks", "/guard:ehcont", "/Brepro", "/Zc:inline",
		"/GR-", "/fp:fast", "/fp:precise", "/arch:AVX", "/arch:AVX2", "/arch:AVX512",
		"-mavx", "-mavx2", "-msse3", "-msse4.1", "-msse4.2", "-mssse3",
		"-mpclmul", "-maes", "-mfma", "-mbmi", "-mbmi2", "-mpopcnt", "-mlzcnt", "-mno-avx",
		"-fno-ident", "-fno-omit-frame-pointer", "-fomit-frame-pointer", "-ffunction-sections", "-fdata-sections",
		"-fno-strict-aliasing", "-ffp-contract=off", "-fno-math-errno", "-fno-unwind-tables", "-fno-asynchronous-unwind-tables",
		"-faddrsig", "-fno-addrsig", "-fno-delete-null-pointer-checks", "-ftrivial-auto-var-init=zero", "-fno-unique-section-names",
		"-fstack-protector-strong", "-fstack-protector", "-fno-stack-protector", "-fno-split-machine-functions":
		return true
	}
	return false
}

// Skip specialized code generation unless the exact flag is supported.
// Trapping sanitizer checks in this preset are emitted by the frontend.
func needsLocal(arg string) bool {
	if strings.HasPrefix(arg, "-fsanitize") {
		return !frontendTrap.MatchString(arg)
	}
	if strings.HasPrefix(arg, "--target=") {
		return arg != "--target=x86_64-pc-windows-msvc" && arg != "--target=x86_64-pc-windows"
	}
	for _, prefix := range []string{"@", "-m", "/arch:", "/Y", "-flto", "-fprofile", "-fembed", "/Z7", "/Zi", "-target"} {
		if strings.HasPrefix(arg, prefix) {
			return true
		}
	}
	return false
}

func plan(args []string) (front []string, back []string, output string) {
	reject := func() ([]string, []string, string) { return nil, nil, "" }
	if len(args) < 4 || args[0] != "/c" || !(strings.HasSuffix(args[1], ".cc") || strings.HasSuffix(args[1], ".cpp") || strings.HasSuffix(args[1], ".c")) {
		return reject()
	}
	repro, optimized := false, false
	for i, a := range args {
		if strings.HasPrefix(a, "/Fo") {
			if output != "" || !strings.HasSuffix(a, ".obj") {
				return reject()
			}
			output = a[3:]
			continue
		}
		if a == "/Brepro" {
			repro = true
		}
		if a == "/O2" || a == "/O1" {
			optimized = true
		}
		norm := strings.TrimPrefix(a, "/clang:")
		if norm == "-mllvm" && (i+1 == len(args) || (args[i+1] != "-instcombine-lower-dbg-declare=0" && args[i+1] != "-split-threshold-for-reg-with-hint=0")) {
			return reject()
		}
		// Chromium 159's allocation tokens are represented in the IR. Keep
		// the exact frontend options together. Never forward -Xclang to a worker.
		if a == "-fsanitize=alloc-token" {
			if i+2 >= len(args) || args[i+1] != "-Xclang" || args[i+2] != "-falloc-token-mode=typefunchashpointersplit" {
				return reject()
			}
		} else if codegen(a) {
			back = append(back, a)
		} else if codegen(norm) {
			back = append(back, norm)
		} else if needsLocal(norm) {
			return reject()
		}
		front = append(front, a)
	}
	if !optimized || !repro || output == "" {
		return reject()
	}
	return append(front, "/clang:-emit-llvm", "-Xclang", "-disable-llvm-passes"), back, output
}

func backend(flags, ir []byte) ([]string, error) {
	if !bytes.HasPrefix(ir, bitcode) || len(flags) > 2048 {
		return nil, badJob
	}
	t := triple.Find(ir)
	if len(t) == 0 {
		return nil, badJob
	}
	args := []string{"/c", "unit.bc", "/Founit.obj", "/nologo", "-Wno-unused-command-line-argument", "--target=" + string(t)}
	for _, arg := range strings.Fields(string(flags)) {
		if !codegen(arg) {
			return nil, badJob
		}
		args = append(args, arg)
	}
	return args, nil
}
