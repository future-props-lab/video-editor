package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/future-props-lab/video-editor/accountmigration"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: fpl-video-account-repair <stopped-root> <original-rollback>")
		os.Exit(2)
	}
	root, err := filepath.Abs(os.Args[1])
	if err != nil {
		panic(err)
	}
	original, err := filepath.Abs(os.Args[2])
	if err != nil {
		panic(err)
	}
	if err = accountmigration.RepairTransferredMediaHistory(context.Background(), root, original); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Historical media evidence preserved outside active recovery journal")
}
