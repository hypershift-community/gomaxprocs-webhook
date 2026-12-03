package main

import (
	"context"

	"github.com/hypershift-community/gomaxprocs-webhook/cmd"
)

func main() {
	ctx := context.Background()
	cmd.Execute(ctx)
}
