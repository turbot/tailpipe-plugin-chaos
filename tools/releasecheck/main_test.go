package main

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPinnedToolchain(t *testing.T) {
	t.Run("a toolchain line is the pin", func(t *testing.T) {
		got, err := PinnedToolchain([]byte("module m\n\ngo 1.26.0\n\ntoolchain go1.26.12\n"))
		if err != nil || got != "go1.26.12" {
			t.Fatalf("got %q, %v; want go1.26.12", got, err)
		}
	})
	t.Run("the go line alone pins nothing", func(t *testing.T) {
		_, err := PinnedToolchain([]byte("module m\n\ngo 1.26.0\n"))
		if err == nil || !strings.Contains(err.Error(), "no toolchain line") {
			t.Fatalf("want a no-toolchain-line error, got %v", err)
		}
	})
	t.Run("this repo's go.mod pins one", func(t *testing.T) {
		data, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := PinnedToolchain(data); err != nil {
			t.Fatalf("go.mod must keep its toolchain line: %v", err)
		}
	})
}

func TestCheckGoreleaser(t *testing.T) {
	const good = `builds:
  - id: tailpipe
    env:
      - CGO_ENABLED=0
      - GOTOOLCHAIN=go1.26.12
    goos: [linux, darwin]
`
	t.Run("cgo off and the pinned toolchain pass", func(t *testing.T) {
		if problems := CheckGoreleaser([]byte(good), "go1.26.12"); len(problems) != 0 {
			t.Fatalf("want none, got %v", problems)
		}
	})
	t.Run("cgo not off fails", func(t *testing.T) {
		cfg := strings.Replace(good, "CGO_ENABLED=0", "CGO_ENABLED=1", 1)
		wantProblem(t, CheckGoreleaser([]byte(cfg), "go1.26.12"), "CGO_ENABLED=0")
	})
	t.Run("no cgo setting fails", func(t *testing.T) {
		cfg := strings.Replace(good, "      - CGO_ENABLED=0\n", "", 1)
		wantProblem(t, CheckGoreleaser([]byte(cfg), "go1.26.12"), "CGO_ENABLED=0")
	})
	t.Run("another toolchain than the pin fails", func(t *testing.T) {
		wantProblem(t, CheckGoreleaser([]byte(good), "go1.26.13"), "GOTOOLCHAIN=go1.26.13")
	})
	t.Run("no toolchain setting fails", func(t *testing.T) {
		cfg := strings.Replace(good, "      - GOTOOLCHAIN=go1.26.12\n", "", 1)
		wantProblem(t, CheckGoreleaser([]byte(cfg), "go1.26.12"), "GOTOOLCHAIN=go1.26.12")
	})
	t.Run("a config with no linux build fails", func(t *testing.T) {
		cfg := strings.Replace(good, "[linux, darwin]", "[darwin]", 1)
		wantProblem(t, CheckGoreleaser([]byte(cfg), "go1.26.12"), "no build makes a linux binary")
	})
	t.Run("this repo's release config agrees with go.mod", func(t *testing.T) {
		goMod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
		if err != nil {
			t.Fatal(err)
		}
		pinned, err := PinnedToolchain(goMod)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := os.ReadFile(filepath.Join("..", "..", ".goreleaser.yml"))
		if err != nil {
			t.Fatal(err)
		}
		if problems := CheckGoreleaser(cfg, pinned); len(problems) != 0 {
			t.Fatalf(".goreleaser.yml disagrees with go.mod's toolchain line: %v", problems)
		}
	})
}

func TestCheckBinary(t *testing.T) {
	pinned := localGoVersion(t)

	t.Run("a static linux binary built with the pinned version passes", func(t *testing.T) {
		bin := buildProgram(t, "linux", "amd64", "0")
		if problems := CheckBinary(bin, pinned); len(problems) != 0 {
			t.Fatalf("want no problems, got %v", problems)
		}
	})
	t.Run("arm64 passes too", func(t *testing.T) {
		bin := buildProgram(t, "linux", "arm64", "0")
		if problems := CheckBinary(bin, pinned); len(problems) != 0 {
			t.Fatalf("want no problems, got %v", problems)
		}
	})
	t.Run("another Go version fails", func(t *testing.T) {
		bin := buildProgram(t, "linux", "amd64", "0")
		wantProblem(t, CheckBinary(bin, "go1.0.0"), "built with "+pinned+", but go.mod pins go1.0.0")
	})
	t.Run("a cgo build fails", func(t *testing.T) {
		bin := buildProgram(t, "linux", "amd64", "1")
		wantProblem(t, CheckBinary(bin, pinned), `CGO_ENABLED="1"`)
	})
	t.Run("a binary that is not for Linux fails", func(t *testing.T) {
		bin := buildProgram(t, "windows", "amd64", "0")
		wantProblem(t, CheckBinary(bin, pinned), "not a Linux (ELF) binary")
	})
	t.Run("a file that is not a Go binary fails", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "plain")
		if err := os.WriteFile(path, []byte("not a binary"), 0o600); err != nil {
			t.Fatal(err)
		}
		wantProblem(t, CheckBinary(path, pinned), "not a Go binary")
	})
	t.Run("a missing file fails", func(t *testing.T) {
		wantProblem(t, CheckBinary(filepath.Join(t.TempDir(), "none"), pinned), "not a Go binary")
	})
}

func TestDynamicLinking(t *testing.T) {
	t.Run("an ELF file with no loader entry is static", func(t *testing.T) {
		if problems := dynamicLinking(syntheticELF(t, elf.PT_LOAD)); len(problems) != 0 {
			t.Fatalf("want none, got %v", problems)
		}
	})
	t.Run("an ELF file that asks for a dynamic loader is dynamic", func(t *testing.T) {
		wantProblem(t, dynamicLinking(syntheticELF(t, elf.PT_INTERP)), "dynamically linked")
	})
}

func wantProblem(t *testing.T, problems []string, substr string) {
	t.Helper()
	for _, p := range problems {
		if strings.Contains(p, substr) {
			return
		}
	}
	t.Fatalf("want a problem containing %q, got %v", substr, problems)
}

// localGoVersion is the version of the go command a test build uses, which is what a binary built
// here reports.
func localGoVersion(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("go", "env", "GOVERSION")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go env GOVERSION: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// buildProgram builds a tiny program, in a module of its own, for the target and cgo setting given.
func buildProgram(t *testing.T, goos, goarch, cgo string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/tiny\n\ngo 1.21\n")
	write("main.go", "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hi\") }\n")

	out := filepath.Join(dir, "tiny")
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED="+cgo,
		"GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build (%s/%s cgo=%s): %v\n%s", goos, goarch, cgo, err, b)
	}
	return out
}

// syntheticELF is the smallest 64-bit little-endian ELF file that has one program header of the type given.
func syntheticELF(t *testing.T, progType elf.ProgType) *elf.File {
	t.Helper()
	const ehsize, phsize = 64, 56

	var b bytes.Buffer
	ident := [16]byte{0x7f, 'E', 'L', 'F', byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), byte(elf.EV_CURRENT)}
	header := []any{
		ident,
		uint16(elf.ET_EXEC), uint16(elf.EM_X86_64), uint32(elf.EV_CURRENT),
		uint64(0),                                 // entry
		uint64(ehsize),                            // phoff
		uint64(0),                                 // shoff
		uint32(0),                                 // flags
		uint16(ehsize), uint16(phsize), uint16(1), // ehsize, phentsize, phnum
		uint16(64), uint16(0), uint16(0), // shentsize, shnum, shstrndx
	}
	prog := []any{
		uint32(progType), uint32(elf.PF_R), // type, flags
		uint64(0), uint64(0), uint64(0), // offset, vaddr, paddr
		uint64(0), uint64(0), uint64(1), // filesz, memsz, align
	}
	for _, v := range append(header, prog...) {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	f, err := elf.NewFile(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return f
}
