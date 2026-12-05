package itest

import (
	"context"
	"net/http"
	"time"
)

func nil2() *http.Client { return &http.Client{Timeout: 10 * time.Second} }

func contextWithCancel() (context.Context, context.CancelFunc) {
	return context.WithCancel(context.Background())
}
