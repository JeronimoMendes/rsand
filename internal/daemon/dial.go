package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"

	"github.com/JeronimoMendes/rsand/internal/splice"
	"github.com/JeronimoMendes/rsand/protocol"
)

type stream struct {
	io.Reader
	io.WriteCloser
}

// dial answers the dial request, then carries raw bytes between the bridge
// and the Sandbox's port.
func (d *Daemon) dial(ctx context.Context, bridge stream, req protocol.Request, user string, log *slog.Logger) {
	var p protocol.DialParams
	err := decode(req.Params, &p)
	if err == nil && (p.Port < 1 || p.Port > 65535) {
		err = &protocol.Error{Code: protocol.CodeInvalidParams, Message: "a port is between 1 and 65535"}
	}
	var remote net.Conn
	if err == nil {
		log.Info("dial", "sandbox", p.Sandbox, "port", p.Port)
		remote, err = d.backend.DialSandbox(ctx, user, p.Sandbox, p.Port)
	}
	resp := protocol.Response{JSONRPC: protocol.JSONRPCVersion, ID: req.ID, Result: json.RawMessage("{}")}
	if err != nil {
		pe, ok := errors.AsType[*protocol.Error](err)
		if !ok {
			log.Error("dial failed", "sandbox", p.Sandbox, "port", p.Port, "err", err)
			pe = &protocol.Error{Code: protocol.CodeInternalError, Message: "internal Server error"}
		}
		resp.Result, resp.Error = nil, pe
	}
	if err := json.NewEncoder(bridge).Encode(resp); err != nil || resp.Error != nil {
		if remote != nil {
			_ = remote.Close()
		}
		return
	}
	_ = splice.Splice(bridge, remote)
}
