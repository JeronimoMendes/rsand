package stream

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/JeronimoMendes/rsand/protocol"
)

const (
	execStdin  = "exec.stdin"
	execStdout = "exec.stdout"
	execStderr = "exec.stderr"
	// Base64 plus the envelope fits in a default bufio.Scanner line.
	execChunk = 32 << 10
)

// BridgeExec carries stdio for one command to the daemon. A null stdin chunk
// forwards EOF without closing the connection, so a later disconnect can still
// cancel the stream. The response to the request follows all output chunks.
func BridgeExec(conn interface {
	io.ReadWriter
	CloseWrite() error
}, p protocol.ExecParams, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	params, err := json.Marshal(p)
	if err != nil {
		return 0, err
	}
	const id = "1"
	enc := json.NewEncoder(conn)
	if err := enc.Encode(protocol.Request{JSONRPC: protocol.JSONRPCVersion, ID: json.RawMessage(id), Method: protocol.StreamExec, Params: params}); err != nil {
		return 0, err
	}
	go func() {
		in := execWriter{enc: enc, mu: &sync.Mutex{}, method: execStdin}
		if _, err := io.Copy(in, stdin); err != nil || in.send(nil) != nil {
			// A fast command can exit while input is still being sent.
			// Don't discard its response by closing the read side.
			_ = conn.CloseWrite()
		}
	}()

	s := bufio.NewScanner(conn)
	for s.Scan() {
		var msg struct {
			protocol.Response
			Method string `json:"method"`
			Data   []byte `json:"params"`
		}
		if err := json.Unmarshal(s.Bytes(), &msg); err != nil {
			return 0, err
		}
		var dst io.Writer
		switch msg.Method {
		case execStdout:
			dst = stdout
		case execStderr:
			dst = stderr
		case "":
			if string(msg.ID) != id {
				return 0, errors.New("invalid exec response ID")
			}
			if msg.Error != nil {
				return 0, msg.Error
			}
			var result struct {
				ExitCode *int `json:"exit_code"`
			}
			if err := json.Unmarshal(msg.Result, &result); err != nil {
				return 0, err
			}
			if result.ExitCode == nil || *result.ExitCode < 0 || *result.ExitCode > 255 {
				return 0, errors.New("invalid exec exit status")
			}
			return *result.ExitCode, nil
		default:
			return 0, errors.New("invalid exec output message")
		}
		if _, err := dst.Write(msg.Data); err != nil {
			return 0, err
		}
	}
	if err := s.Err(); err != nil {
		return 0, err
	}
	return 0, errors.New("exec stream closed without an exit status")
}

// ReadExecInput writes stdin to dst and closes it on EOF. It keeps reading
// until the bridge disconnects (or sends invalid input).
func ReadExecInput(r io.Reader, dst *io.PipeWriter) error {
	s := bufio.NewScanner(r)
	eof := false
	for s.Scan() {
		var msg struct {
			Method string          `json:"method"`
			Data   json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(s.Bytes(), &msg); err != nil {
			return err
		}
		if eof || msg.Method != execStdin {
			return errors.New("invalid exec input message")
		}
		var data []byte
		if err := json.Unmarshal(msg.Data, &data); err != nil {
			return err
		}
		if data == nil {
			eof = true
			_ = dst.Close()
		} else if _, err := dst.Write(data); err != nil {
			return err
		}
	}
	return s.Err()
}

// ExecOutput supplies separate binary-safe output streams on one connection.
func ExecOutput(w io.Writer) (stdout, stderr io.Writer) {
	enc, mu := json.NewEncoder(w), &sync.Mutex{}
	return execWriter{enc, mu, execStdout}, execWriter{enc, mu, execStderr}
}

type execWriter struct {
	enc    *json.Encoder
	mu     *sync.Mutex
	method string
}

func (w execWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		size := min(len(p), execChunk)
		if err := w.send(p[:size]); err != nil {
			return n, err
		}
		n += size
		p = p[size:]
	}
	return n, nil
}

func (w execWriter) send(data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.enc.Encode(struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Data    []byte `json:"params"`
	}{protocol.JSONRPCVersion, w.method, data})
}
