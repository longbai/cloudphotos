//go:build darwin

package main

import (
	"io"
	"strings"

	apple "github.com/longbai/cloudphotos/apple/cli"
	"github.com/spf13/cobra"
)

func registerNativeApple(providers map[string]commandFactory) {
	providers["apple"] = appleCommand
}

func providerOrder() []string {
	return []string{"apple", "apple2", "baidu", "huawei", "oppo", "xiaomi"}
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
