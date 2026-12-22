package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/longbai/cloudphotos/apple2/exporter"
	"github.com/longbai/cloudphotos/apple2/photos"
)

// Hooks receive data through stdin, never through interpolation in a shell.
func filterProgram(program string) func(photos.Asset) (bool, error) {
	return func(a photos.Asset) (bool, error) {
		b, err := json.Marshal(a)
		if err != nil {
			return false, err
		}
		cmd := exec.Command(program)
		cmd.Stdin = bytes.NewReader(b)
		var log bytes.Buffer
		cmd.Stderr = &log
		result, err := cmd.Output()
		if err != nil {
			return false, fmt.Errorf("filter program: %w: %s", err, log.String())
		}
		switch strings.TrimSpace(string(result)) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return false, errors.New("filter must return true or false")
	}
}

func previewTemplates(in io.Reader, out, log io.Writer, root, path string, filter photos.Filter) error {
	filter.Limit = 1
	var sample *photos.Asset
	err := photos.Walk(root, path, filter, func(a photos.Asset) error { sample = &a; return nil })
	if err != nil {
		return err
	}
	if sample == nil {
		return errors.New("no matching photo")
	}
	scanner := bufio.NewScanner(in)
	for {
		if in == os.Stdin {
			fmt.Fprint(log, "template> ")
		}
		if !scanner.Scan() {
			return scanner.Err()
		}
		line := scanner.Text()
		if line == ":quit" || line == ":q" {
			return nil
		}
		result, err := exporter.Render(line, *sample)
		if err != nil {
			fmt.Fprintln(log, err)
			continue
		}
		if _, err = fmt.Fprintln(out, result); err != nil {
			return err
		}
	}
}
