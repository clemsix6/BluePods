//go:build !js

package client

import (
	"context"

	"BluePods/internal/network"
)

// NewQUICTransport creates a transport that asks the node at nodeAddr over QUIC. It holds no
// connection: each request opens its own.
func NewQUICTransport(nodeAddr string) *Transport {
	return NewTransport(func(request []byte) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), network.AskTimeout)
		defer cancel()

		return network.Ask(ctx, nodeAddr, request)
	})
}
