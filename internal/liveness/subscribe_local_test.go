package liveness

import (
	"context"
	"io"
)

func Subscribe(root string, opts subscribeOptions, w io.Writer, stop <-chan struct{}) error {
	ctx, cancel := context.WithCancel(context.Background())
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	err := subscribeContext(ctx, root, opts, w, nil)
	stopped := ctx.Err() != nil
	cancel()
	<-joined
	if stopped && err == context.Canceled {
		return nil
	}
	return err
}
