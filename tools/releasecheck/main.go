// Command releasecheck fails when a release binary is not what this plugin promises: a statically
// linked Linux executable, built with cgo off, by the Go version go.mod's toolchain line pins.
//
// Usage: releasecheck [-gomod go.mod] [-goreleaser .goreleaser.yml] <binary>...
//
// With no binary it checks only that .goreleaser.yml builds with cgo off and with the pinned Go
// version, which needs no build. With binaries it checks them too.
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
	"slices"

	"golang.org/x/mod/modfile"
	"gopkg.in/yaml.v3"
)

func main() {
	goMod := flag.String("gomod", "go.mod", "the go.mod whose toolchain line is the pinned Go version")
	goreleaser := flag.String("goreleaser", ".goreleaser.yml", "the release build config to check; empty to skip")
	flag.Parse()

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
	if *goreleaser != "" {
		cfg, err := os.ReadFile(*goreleaser)
		if err != nil {
			fmt.Fprintln(os.Stderr, "releasecheck:", err)
			os.Exit(2)
		}
		problems := CheckGoreleaser(cfg, pinned)
		for _, p := range problems {
			failed = true
			fmt.Printf("FAIL %s: %s\n", *goreleaser, p)
		}
		if len(problems) == 0 {
			fmt.Printf("ok   %s: cgo off, GOTOOLCHAIN=%s\n", *goreleaser, pinned)
		}
	}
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

// CheckGoreleaser returns what is wrong with the release build config: every build that makes a
// Linux binary must set CGO_ENABLED=0 and GOTOOLCHAIN to the pinned version, so the release is
// static and built by the pinned Go whatever Go the release runner has.
func CheckGoreleaser(config []byte, pinned string) []string {
	var cfg struct {
		Builds []struct {
			ID   string   `yaml:"id"`
			Env  []string `yaml:"env"`
			Goos []string `yaml:"goos"`
		} `yaml:"builds"`
	}
	if err := yaml.Unmarshal(config, &cfg); err != nil {
		return []string{fmt.Sprintf("cannot read it: %v", err)}
	}

	var problems []string
	linux := 0
	for i, b := range cfg.Builds {
		if !slices.Contains(b.Goos, "linux") {
			continue
		}
		linux++
		name := fmt.Sprintf("build %d (%s)", i+1, b.ID)
		if !slices.Contains(b.Env, "CGO_ENABLED=0") {
			problems = append(problems, name+": env must set CGO_ENABLED=0")
		}
		if !slices.Contains(b.Env, "GOTOOLCHAIN="+pinned) {
			problems = append(problems, fmt.Sprintf("%s: env must set GOTOOLCHAIN=%s, the version go.mod pins", name, pinned))
		}
	}
	if linux == 0 {
		problems = append(problems, "no build makes a linux binary")
	}
	return problems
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
	defer func() { _ = f.Close() }()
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
