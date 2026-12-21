package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	"github.com/longbai/cloudphotos/apple/mac"
)

func watchSelection(db string, interval time.Duration, apply func(mac.Request) ([]string, error), show func([]string) error) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var last []string
	for first := true; ; first = false {
		ids, err := apply(mac.Request{Action: "inspect", Database: db})
		if err != nil {
			return err
		}
		if first || !slices.Equal(ids, last) {
			last = slices.Clone(ids)
			if err := show(ids); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func browseSelection(in io.Reader, log io.Writer, db string, apply func(mac.Request) ([]string, error), show func([]string) error) error {
	scanner := bufio.NewScanner(in)
	var ids []string
	index := 0
	for command := "r"; ; {
		switch command {
		case "r":
			var err error
			ids, err = apply(mac.Request{Action: "inspect", Database: db})
			if err != nil {
				return err
			}
			index = 0
		case "n", "":
			if len(ids) > 0 {
				index = (index + 1) % len(ids)
			}
		case "p":
			if len(ids) > 0 {
				index = (index + len(ids) - 1) % len(ids)
			}
		case "s":
			if len(ids) > 0 {
				if _, err := apply(mac.Request{Action: "show", Database: db, IDs: []string{ids[index]}}); err != nil {
					return err
				}
			}
		case "q":
			return nil
		}
		current := ids
		if len(ids) > 0 {
			current = ids[index : index+1]
		}
		if err := show(current); err != nil {
			return err
		}
		fmt.Fprintf(log, "[%d/%d] n next, p previous, r reload, s show, q quit > ", min(index+1, len(ids)), len(ids))
		if !scanner.Scan() {
			return scanner.Err()
		}
		command = strings.TrimSpace(scanner.Text())
	}
}
