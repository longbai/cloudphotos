package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/longbai/cloudphotos/apple/exporter"
	"github.com/longbai/cloudphotos/apple/photos"
	"github.com/spf13/pflag"
)

const commands = "about add-locations albums batch-edit compare dbversion debug-dump diff docs dump exiftool export exportdb grep help import info inspect install keywords labels list orphans persons places preflight push-exif query repl run shared-albums shell-completion show smart-albums snap sync template theme timewarp tutorial uninstall update uuid version"

func completion(args []string, out io.Writer) error {
	shell := "bash"
	if len(args) > 0 {
		shell = args[0]
	}
	var s string
	switch shell {
	case "bash":
		s = "complete -W '" + commands + "' applephotos"
	case "zsh":
		s = "#compdef applephotos\n_arguments '1:command:(" + commands + ")' '*:file:_files'"
	case "fish":
		s = "complete -c applephotos -n __fish_use_subcommand -a '" + commands + "'"
	case "powershell":
		s = "Register-ArgumentCompleter -Native -CommandName applephotos -ScriptBlock { param($wordToComplete) '" + commands + "' -split ' ' | Where-Object { $_ -like \"$wordToComplete*\" } }"
	case "--help", "-h":
		s = "shell-completion bash|zsh|fish|powershell"
	default:
		return errors.New("unsupported shell")
	}
	_, err := fmt.Fprintln(out, s)
	return err
}
func configPath(name string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "applephotos", name), nil
}

func theme(args []string, out io.Writer) error {
	p, err := configPath("theme")
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "list" || args[0] == "--help" {
		_, err = fmt.Fprintln(out, "theme plain|dark|light")
		return err
	}
	switch args[0] {
	case "plain", "dark", "light":
	default:
		return errors.New("unknown theme")
	}
	if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(args[0]), 0600)
}
func styledHelp(s string, out io.Writer) string {
	f, ok := out.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" {
		return s
	}
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return s
	}
	p, _ := configPath("theme")
	name, _ := os.ReadFile(p)
	color := map[string]string{"dark": "96", "light": "34"}[string(name)]
	if color == "" {
		return s
	}
	return regexp.MustCompile(`--[a-z][a-z-]*`).ReplaceAllString(s, "\x1b["+color+"m$0\x1b[0m")
}

func runTool(exe string, args []string, out, log io.Writer) error {
	cmd := exec.Command(exe, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = out
	cmd.Stderr = log
	return cmd.Run()
}
func python(args []string, out, log io.Writer) error {
	op := args[0]
	args = args[1:]
	if len(args) > 0 && args[0] == "--help" {
		_, err := fmt.Fprintln(out, "Use the private Python venv: install PACKAGE, uninstall PACKAGE, run FILE [ARGS], repl")
		return err
	}
	if op != "repl" && len(args) == 0 {
		return errors.New("missing Python package or script")
	}
	home, err := configPath("venv")
	if err != nil {
		return err
	}
	exe := filepath.Join(home, "bin", "python")
	if runtime.GOOS == "windows" {
		exe = filepath.Join(home, "Scripts", "python.exe")
	}
	if _, err = os.Stat(exe); os.IsNotExist(err) {
		py := "python3"
		if _, err := exec.LookPath(py); err != nil {
			py = "python"
		}
		if err := runTool(py, []string{"-m", "venv", home}, out, log); err != nil {
			return err
		}
	}
	switch op {
	case "install", "uninstall":
		args = append([]string{"-m", "pip", op}, args...)
	case "repl":
		args = []string{"-i"}
	case "run":
		args = append([]string{"--"}, args...)
	}
	return runTool(exe, args, out, log)
}

func upgrade(args []string, out, log io.Writer) error {
	const module = "github.com/longbai/cloudphotos"
	if len(args) == 1 && args[0] == "--help" {
		_, err := fmt.Fprintln(out, "update [--check | --dry-run] (requires Go and a published module)")
		return err
	}
	if len(args) == 1 && args[0] == "--check" {
		return runTool("go", []string{"list", "-m", "-json", module + "@latest"}, out, log)
	}
	if len(args) == 1 && args[0] == "--dry-run" {
		_, err := fmt.Fprintln(out, "go install "+module+"/apple/cmd/applephotos@latest")
		return err
	}
	if len(args) > 0 {
		return errors.New("usage: update [--check | --dry-run]")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command("go", "install", module+"/apple/cmd/applephotos@latest")
	cmd.Env = append(os.Environ(), "GOBIN="+filepath.Dir(exe), "CGO_ENABLED=0")
	cmd.Stdout = out
	cmd.Stderr = log
	return cmd.Run()
}

func diagnostic(args []string, out io.Writer) error {
	f := pflag.NewFlagSet(args[0], pflag.ContinueOnError)
	lib := f.StringP("library", "l", "", "library path")
	icase := f.BoolP("ignore-case", "i", false, "ignore case")
	help := f.BoolP("help", "h", false, "show usage")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if *help {
		_, err := fmt.Fprintln(out, "snap DEST | grep REGEX | debug-dump [-l LIBRARY]")
		return err
	}
	if args[0] == "debug-dump" {
		if f.NArg() != 0 {
			return errors.New("unexpected argument")
		}
		root, path, err := photos.Resolve(*lib)
		if err != nil {
			return err
		}
		v, err := photos.Version(path)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(map[string]any{"root": root, "database": path, "schema": v, "os": runtime.GOOS, "arch": runtime.GOARCH, "go": runtime.Version()})
	}
	if f.NArg() != 1 {
		return errors.New("expected destination or regex")
	}
	if args[0] == "snap" {
		return photos.Snapshot(*lib, f.Arg(0))
	}
	pattern := f.Arg(0)
	if *icase {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return err
	}
	return photos.Grep(*lib, re, func(m photos.Match) error {
		_, err := fmt.Fprintf(out, "%s.%s\t%s\n", m.Table, m.Column, m.Value)
		return err
	})
}

func signature(pattern string) func(photos.Asset) (string, error) {
	return func(a photos.Asset) (string, error) {
		switch pattern {
		case "", "uuid":
			return strings.ToUpper(a.UUID), nil
		case "sha256":
			return photos.Fingerprint(a)
		default:
			return exporter.Render(pattern, a)
		}
	}
}
