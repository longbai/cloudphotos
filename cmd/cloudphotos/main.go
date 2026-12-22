// Command cloudphotos provides one entry point for Apple, Baidu, Huawei, OPPO and Xiaomi libraries.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	apple "github.com/longbai/cloudphotos/apple/cli"
	"github.com/longbai/cloudphotos/baidu"
	"github.com/longbai/cloudphotos/huawei"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/oppo"
	"github.com/longbai/cloudphotos/xiaomi"
	"github.com/spf13/cobra"
)

func command(out, log io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use: "cloudphotos", Version: "0.3.0", Short: "Search, preview and export Apple, Baidu, Huawei, OPPO and Xiaomi photos",
		Example:      "  cloudphotos apple query --place Beijing --only-photos --limit 12 --json\n  cloudphotos huawei thumb --place Beijing --only-photos --limit 12 --json\n  cloudphotos apple export DEST --id ID --original-only --download-missing",
		SilenceUsage: true, SilenceErrors: true,
	}
	root.SetOut(out)
	root.SetErr(log)
	providers := map[string]commandFactory{"apple": appleCommand, "baidu": baidu.Command, "huawei": huawei.Command, "oppo": oppo.Command, "xiaomi": xiaomi.Command}
	for _, name := range []string{"apple", "baidu", "huawei", "oppo", "xiaomi"} {
		root.AddCommand(providers[name](out, log))
	}
	root.AddCommand(parallelQuery(out, log, providers), &cobra.Command{Use: "version", Short: "Print the cloudphotos version", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		_, err := fmt.Fprintln(out, "cloudphotos", root.Version)
		return err
	}})
	return root
}

func appleCommand(out, log io.Writer) *cobra.Command {
	a := &cobra.Command{
		Use: "apple [command] [flags]", Short: "Read Apple Photos and download iCloud resources",
		DisableFlagParsing: true,
		RunE:               func(cmd *cobra.Command, args []string) error { return apple.Run(args, out, log) },
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveDefault
			}
			return strings.Fields(apple.Commands), cobra.ShellCompDirectiveNoFileComp
		},
	}
	a.SetHelpFunc(func(cmd *cobra.Command, args []string) { _ = apple.Run([]string{"--help"}, out, log) })
	return a
}

func run(ctx context.Context, args []string, out, log io.Writer) int {
	cmd := command(out, log)
	cmd.SetArgs(args)
	leaf, err := cmd.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	code, silent := apperr.Code(err), apperr.IsSilent(err)
	if !silent {
		fmt.Fprintln(log, "cloudphotos:", err)
	}
	if leaf == cmd {
		return 2
	}
	return code
}

func main() {
	ctx := context.Background()
	if len(os.Args) > 1 && (os.Args[1] == "baidu" || os.Args[1] == "huawei" || os.Args[1] == "oppo" || os.Args[1] == "xiaomi" || os.Args[1] == "query") {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
	}
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}
