// Package huawei supplies the Huawei command tree to cloudphotos.
package huawei

import (
	"io"

	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/cli"
	"github.com/spf13/cobra"
)

func Command(out, log io.Writer) *cobra.Command {
	cmd := cli.NewRoot(&cli.App{Out: out, Err: log})
	cmd.Args = cobra.NoArgs
	cmd.RunE = func(c *cobra.Command, args []string) error { return c.Help() }
	return cmd
}

// ExitStatus preserves authentication, partial failure and verification codes.
func ExitStatus(err error) (int, bool) { return apperr.Code(err), apperr.IsSilent(err) }
