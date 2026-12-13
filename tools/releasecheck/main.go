// Command releasecheck fails when a release binary is not what this plugin promises: a statically
// linked Linux executable, built with cgo off, by the Go version go.mod's toolchain line pins.
//
// Usage: releasecheck [-gomod go.mod] <binary>...
//
// CI builds the release binaries the way a release does (goreleaser) and runs this on each one, so a
// change that would make a release binary dynamic, or built by another Go version, fails before it
// merges.
package main

import (
	"debug/buildinfo"
	"debug/elf"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime/debug"

	"golang.org/x/mod/modfile"
)

func main() {
	goMod := flag.String("gomod", "go.mod", "the go.mod whose toolchain line is the pinned Go version")
	flag.Parse()

	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "releasecheck: no binary given")
		os.Exit(2)
	}

	data, err := os.ReadFile(*goMod)
	if err != nil {
		fmt.Fprintln(os.Stderr, "releasecheck:", err)
		os.Exit(2)
	}
	pinned, err := PinnedToolchain(data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "releasecheck: %s: %v\n", *goMod, err)
		os.Exit(1)
	}

	failed := false
	for _, path := range flag.Args() {
		problems := CheckBinary(path, pinned)
		if len(problems) == 0 {
			fmt.Printf("ok   %s: static, cgo off, %s\n", path, pinned)
			continue
		}
		failed = true
		for _, p := range problems {
			fmt.Printf("FAIL %s: %s\n", path, p)
		}
	}
	if failed {
		os.Exit(1)
	}
}

// PinnedToolchain returns the Go version the go.mod pins with its toolchain line, such as "go1.26.12".
// A go.mod with no toolchain line pins nothing: the build would take the go line's version, or the
// newer one a runner happens to have, so that is an error.
func PinnedToolchain(goMod []byte) (string, error) {
	f, err := modfile.Parse("go.mod", goMod, nil)
	if err != nil {
		return "", err
	}
	if f.Toolchain == nil || f.Toolchain.Name == "" {
		return "", errors.New("no toolchain line: pin the Go version with `go mod edit -toolchain=go<version>`")
	}
	return f.Toolchain.Name, nil
}

// CheckBinary returns what is wrong with one release binary, empty when it is as promised.
func CheckBinary(path, pinned string) []string {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return []string{fmt.Sprintf("not a Go binary: %v", err)}
	}

	var problems []string
	if info.GoVersion != pinned {
		problems = append(problems, fmt.Sprintf("built with %s, but go.mod pins %s", info.GoVersion, pinned))
	}
	if cgo := setting(info.Settings, "CGO_ENABLED"); cgo != "0" {
		problems = append(problems, fmt.Sprintf("built with CGO_ENABLED=%q, want 0", cgo))
	}

	f, err := elf.Open(path)
	if err != nil {
		return append(problems, fmt.Sprintf("not a Linux (ELF) binary: %v", err))
	}
	defer f.Close()
	return append(problems, dynamicLinking(f)...)
}

// dynamicLinking returns why an ELF file is not statically linked, empty when it is.
func dynamicLinking(f *elf.File) []string {
	var problems []string
	for _, p := range f.Progs {
		if p.Type == elf.PT_INTERP {
			problems = append(problems, "asks for a dynamic loader (PT_INTERP): it is dynamically linked")
			break
		}
	}
	// A binary can have shared-library dependencies without a loader entry in a stripped or
	// hand-made file, so read them as well. An error means there is no dynamic section: static.
	if libs, err := f.ImportedLibraries(); err == nil && len(libs) > 0 {
		problems = append(problems, fmt.Sprintf("needs shared libraries %v", libs))
	}
	return problems
}

func setting(settings []debug.BuildSetting, key string) string {
	for _, s := range settings {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}
