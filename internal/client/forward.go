package client

import (
	"context"
	"net"

	"github.com/JeronimoMendes/rsand/internal/splice"
	"github.com/JeronimoMendes/rsand/internal/transport"
	"github.com/JeronimoMendes/rsand/protocol"
)

// Forward dials target for each connection ln accepts, until ln is closed.
// onError, which may be nil, gets each connection's failure.
func Forward(ctx context.Context, t transport.Transport, ln net.Listener, target protocol.DialParams, onError func(error)) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return err
		}
		go func() {
			remote, err := t.Dial(ctx, target)
			if err == nil {
				err = splice.Splice(conn, remote)
			} else {
				_ = conn.Close()
			}
			if err != nil && onError != nil {
				onError(err)
			}
		}()
	}
}
