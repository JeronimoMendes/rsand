package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"

	execstream "github.com/JeronimoMendes/rsand/internal/stream"
	"github.com/JeronimoMendes/rsand/protocol"
)

// ExecBackend runs literal argv in a running Sandbox owned by owner, as the
// Sandbox user in /workspace, without a terminal or Session. A completed
// command returns its exit status, even on nonzero exit. The backend must
// finish writing output before returning and stop streaming if ctx is canceled.
type ExecBackend interface {
	ExecSandbox(ctx context.Context, owner, sandbox string, command []string, stdio ExecIO) (int, error)
}

type ExecIO struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

func (d *Daemon) exec(ctx context.Context, owner string, log *slog.Logger, bridge stream, req protocol.Request) {
	var p protocol.ExecParams
	err := decode(req.Params, &p)
	var code int
	if err == nil {
		code, err = d.runExec(ctx, owner, bridge, p)
	}
	resp := protocol.Response{JSONRPC: protocol.JSONRPCVersion, ID: req.ID}
	if err != nil {
		pe, ok := errors.AsType[*protocol.Error](err)
		if !ok {
			log.Error("exec failed", "sandbox", p.Sandbox, "err", err)
			pe = &protocol.Error{Code: protocol.CodeInternalError, Message: "internal Server error"}
		}
		resp.Error = pe
	} else {
		resp.Result, _ = json.Marshal(protocol.ExecResult{ExitCode: code})
	}
	_ = json.NewEncoder(bridge).Encode(resp)
}

func (d *Daemon) runExec(ctx context.Context, owner string, bridge stream, p protocol.ExecParams) (int, error) {
	if !validName.MatchString(p.Sandbox) || len(p.Command) == 0 || p.Command[0] == "" {
		return 0, &protocol.Error{Code: protocol.CodeInvalidParams, Message: "exec needs a Sandbox name and command"}
	}
	backend, ok := d.backend.(ExecBackend)
	if !ok {
		return 0, protocol.NewError(protocol.ErrUnsupported, "this Server doesn't support exec")
	}
	stop := context.AfterFunc(ctx, func() { _ = bridge.Close() })
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	in, input := io.Pipe()
	defer func() { _ = in.Close() }()
	go func() {
		err := execstream.ReadExecInput(bridge, input)
		cancel()
		_ = input.CloseWithError(err)
	}()
	stdout, stderr := execstream.ExecOutput(bridge)
	return backend.ExecSandbox(ctx, owner, p.Sandbox, p.Command, ExecIO{Stdin: in, Stdout: stdout, Stderr: stderr})
}
