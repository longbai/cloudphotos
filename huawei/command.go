// Package huawei provides the Huawei Photos command.
package huawei

import (
	"io"

	"github.com/longbai/cloudphotos/huawei/internal/cli"
	gallery "github.com/longbai/cloudphotos/internal/gallery/cli"
	"github.com/spf13/cobra"
)

func Command(out, log io.Writer) *cobra.Command {
	return cli.NewRoot(&cli.App{App: gallery.App{Out: out, Err: log}})
}
