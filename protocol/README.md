# Exec stream

`hello` advertises the optional `exec` capability. The exec stream takes a
Sandbox name and command argv. The Server checks ownership and running status
and runs the command as the Sandbox user in `/workspace`, with no PTY or
Session. The stream carries binary stdin through EOF, separate binary stdout
and stderr, then an exit status. Nonzero command exit is not a protocol error.
There are no Backend identifiers or connection details in the request or result.

Over SSH, the client runs `ssh -T … rsand-server exec <sandbox> -- <cmd> [args...]`
and uses SSH's stdin, stdout, stderr and exit status directly. SSH also uses
status 255 for transport failures; check stderr for transport diagnostics.

## Reference Server's Unix socket

The SSH bridge sends a newline-delimited JSON-RPC `exec` request with `sandbox`
and `command` (argv). The bridge sends `exec.stdin` notifications and the
daemon sends `exec.stdout` and `exec.stderr` notifications, each with a base64
byte chunk in `params`. A null `exec.stdin` payload marks stdin EOF without
ending the stream. After all output the daemon answers the request with
`{"exit_code": n}` or a JSON-RPC error. This framing is internal to the
reference Server, not part of the SSH transport.
