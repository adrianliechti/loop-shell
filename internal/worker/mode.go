package worker

import "context"

const Argument = "--mola-worker"

type Mode int

const (
	InProcess Mode = iota
	Subprocess
	Serve
)

type modeKey struct{}

func WithMode(ctx context.Context, mode Mode) context.Context {
	return context.WithValue(ctx, modeKey{}, mode)
}

func FromContext(ctx context.Context) Mode {
	mode, _ := ctx.Value(modeKey{}).(Mode)
	return mode
}
