package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"

	"github.com/JeronimoMendes/rsand/protocol"
)

type ProfileBackend interface {
	PushProfile(ctx context.Context, owner string, archive io.Reader) error
}

func (d *Daemon) profilePush(ctx context.Context, user string, log *slog.Logger, bridge stream, req protocol.Request) {
	resp := protocol.Response{JSONRPC: protocol.JSONRPCVersion, ID: req.ID}
	if b, ok := d.backend.(ProfileBackend); !ok {
		resp.Error = protocol.NewError(protocol.ErrUnsupported, "this Server doesn't support profile.push")
	} else if err := b.PushProfile(ctx, user, bridge); err != nil {
		if pe, ok := errors.AsType[*protocol.Error](err); ok {
			resp.Error = pe
		} else {
			log.Error("push Profile", "err", err)
			resp.Error = &protocol.Error{Code: protocol.CodeInternalError, Message: "could not write to the Profile"}
		}
	} else {
		resp.Result = json.RawMessage("{}")
	}
	_ = json.NewEncoder(bridge).Encode(resp)
}
