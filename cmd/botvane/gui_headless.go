//go:build headless

package main

import (
	"context"
	"fmt"
	"io"
)

const guiUsage = ""

func guiCommand(_ context.Context, _ []string, errOut io.Writer) int {
	fmt.Fprintln(errOut, "GUI доступен в обычной сборке BotVane. Эта сборка предназначена для CLI.")
	return 2
}
