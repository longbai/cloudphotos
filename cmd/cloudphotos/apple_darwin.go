//go:build darwin

package main

import (
	"io"
	"strings"

	apple2 "github.com/longbai/cloudphotos/apple2/cli"
	"github.com/spf13/cobra"
)

func registerNativeApple(providers map[string]commandFactory) {
	providers["apple2"] = apple2Command
}

func providerOrder() []string {
	return []string{"apple", "apple2", "baidu", "huawei", "oppo", "xiaomi"}
}

func apple2Command(out, log io.Writer) *cobra.Command {
	a := &cobra.Command{
		Use: "apple2 [command] [flags]", Short: "Read Apple Photos and download iCloud resources",
		DisableFlagParsing: true,
		RunE:               func(cmd *cobra.Command, args []string) error { return apple2.Run(args, out, log) },
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveDefault
			}
			return strings.Fields(apple2.Commands), cobra.ShellCompDirectiveNoFileComp
		},
	}
	a.SetHelpFunc(func(cmd *cobra.Command, args []string) { _ = apple2.Run([]string{"--help"}, out, log) })
	return a
}
