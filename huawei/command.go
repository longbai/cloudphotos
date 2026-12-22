// Package huawei supplies the shared indexed gallery command tree to cloudphotos.
package huawei

import (
	"io"

	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/cli"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/spf13/cobra"
)

func Command(out, log io.Writer) *cobra.Command {
	return command(storage.Huawei, out, log)
}

// OPPOCommand uses the same catalog and export pipeline as Huawei.
func OPPOCommand(out, log io.Writer) *cobra.Command { return command(storage.OPPO, out, log) }

func command(provider storage.Provider, out, log io.Writer) *cobra.Command {
	cmd := cli.NewRoot(&cli.App{Provider: provider, Out: out, Err: log})
	cmd.Args = cobra.NoArgs
	cmd.RunE = func(c *cobra.Command, args []string) error { return c.Help() }
	return cmd
}

// ExitStatus preserves authentication, partial failure and verification codes.
func ExitStatus(err error) (int, bool) { return apperr.Code(err), apperr.IsSilent(err) }
