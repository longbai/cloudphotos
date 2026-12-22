package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// A factory creates a fresh command and output streams for each library.
// Providers never share a database connection, flag set or result buffer.
type commandFactory func(io.Writer, io.Writer) *cobra.Command

func parallelQuery(out, log io.Writer, providers map[string]commandFactory) *cobra.Command {
	cmd := &cobra.Command{Use: "query", Short: "Query selected libraries independently in parallel", Args: cobra.NoArgs}
	f := cmd.Flags()
	names := f.StringSlice("providers", nil, "Comma-separated libraries to query, e.g. huawei,oppo")
	asJSON := f.Bool("json", false, "Group JSON results by provider")
	f.String("address", "", "Exact place or country")
	f.String("place", "", "Place name substring")
	f.String("from", "", "Inclusive start date (YYYY-MM-DD)")
	f.String("before", "", "Exclusive end date (YYYY-MM-DD)")
	f.Bool("only-photos", false, "Photos only")
	f.Bool("only-movies", false, "Videos only")
	f.Bool("count", false, "Count matches per library")
	f.Int("limit", 0, "Maximum matches per library")
	cmd.MarkFlagsMutuallyExclusive("only-photos", "only-movies")
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		if len(*names) == 0 {
			return apperr.Usagef("specify --providers, for example --providers huawei,oppo")
		}
		seen := map[string]bool{}
		for _, name := range *names {
			if providers[name] == nil || seen[name] {
				return apperr.Usagef("unknown or repeated provider %q", name)
			}
			seen[name] = true
		}
		args := []string{"query"}
		f.Visit(func(flag *pflag.Flag) {
			if flag.Name != "providers" {
				args = append(args, "--"+flag.Name+"="+flag.Value.String())
			}
		})
		type result struct {
			data, log bytes.Buffer
			err       error
		}
		results := make([]result, len(*names))
		var wg sync.WaitGroup
		for i, name := range *names {
			wg.Go(func() {
				r := &results[i]
				c := providers[name](&r.data, &r.log)
				c.SilenceUsage, c.SilenceErrors = true, true
				c.SetArgs(append([]string(nil), args...))
				r.err = c.ExecuteContext(cmd.Context())
			})
		}
		wg.Wait()
		data := map[string]json.RawMessage{}
		failed := 0
		for i, name := range *names {
			r := &results[i]
			if r.log.Len() > 0 {
				fmt.Fprintf(log, "[%s] %s", name, r.log.String())
			}
			if r.err != nil {
				failed++
				fmt.Fprintf(log, "[%s] %v\n", name, r.err)
				continue
			}
			if *asJSON {
				data[name] = r.data.Bytes()
			} else {
				if _, err := fmt.Fprintf(out, "[%s]\n%s\n", name, strings.TrimSpace(r.data.String())); err != nil {
					return err
				}
			}
		}
		if *asJSON {
			if err := json.NewEncoder(out).Encode(data); err != nil {
				return err
			}
		}
		if failed > 0 {
			return apperr.SilentErr(apperr.Partial)
		}
		return nil
	}
	return cmd
}
