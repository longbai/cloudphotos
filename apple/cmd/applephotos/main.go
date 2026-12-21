package main

import (
	"fmt"
	"os"

	"github.com/longbai/cloudphotos/apple"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "docs" || os.Args[1] == "tutorial") {
		fmt.Print(applephotos.Manual())
		return
	}
	if err := Run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "applephotos:", err)
		os.Exit(1)
	}
}
