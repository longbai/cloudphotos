package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Retain direct invocation for existing scripts during the deprecation period.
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
		_, err := fmt.Fprintln(out, "go install "+module+"/cmd/cloudphotos@latest")
		return err
	}
	if len(args) > 0 {
		return errors.New("usage: update [--check | --dry-run]")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := checkUpgradeTarget(exe); err != nil {
		return err
	}
	cmd := exec.Command("go", "install", module+"/cmd/cloudphotos@latest")
	cmd.Env = append(os.Environ(), "GOBIN="+filepath.Dir(exe), "CGO_ENABLED=0")
	cmd.Stdout = out
	cmd.Stderr = log
	return cmd.Run()
}

// A Go build lacks the digest embedded when signing a release with its PhotoKit bridge.
func checkUpgradeTarget(exe string) error {
	_, err := os.Lstat(filepath.Join(filepath.Dir(exe), "cloudphotos-bridge"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("update the macOS bundle from https://github.com/longbai/cloudphotos/releases/latest to keep the matching PhotoKit bridge")
}
