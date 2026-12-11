//go:build !windows && !darwin

package tray

import "context"

func Run(ctx context.Context, _ Options) {
	<-ctx.Done()
}

func SetStatus(_, _ string) {}
