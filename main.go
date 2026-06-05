package main

import (
	"context"
	"fmt"
	"os"
)

// main keeps process setup intentionally thin so the command behavior is
// testable through the higher-level runner without needing to fork the binary.
func main() {
	ctx := context.Background()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
