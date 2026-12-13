// Package stream carries the attach stream between the rsand-server bridge and
// the daemon: one JSON-RPC request and its response, then the Session's raw
// terminal output from the daemon and framed input from the bridge.
package stream

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/JeronimoMendes/rsand/protocol"
)

const MethodAttach = "attach"

// AttachParams joins Session, or starts a new one running Command (a shell
// when empty) when Session is empty. History asks for Session's scrollback
// instead of a terminal.
type AttachParams struct {
	Sandbox string   `json:"sandbox"`
	Session string   `json:"session,omitempty"`
	Command []string `json:"command,omitempty"`
	History bool     `json:"history,omitempty"`
	Term    string   `json:"term,omitempty"`
	Size    Size     `json:"size"`
}

type Size struct {
	Rows uint16 `json:"rows"`
	Cols uint16 `json:"cols"`
}

// Open sends the attach request on rw and returns the Session it reaches.
// What follows the response on r is the Session's output.
func Open(rw io.ReadWriter, p AttachParams) (protocol.Session, *bufio.Reader, error) {
	params, err := json.Marshal(p)
	if err != nil {
		return protocol.Session{}, nil, err
	}
	req := protocol.Request{JSONRPC: protocol.JSONRPCVersion, ID: json.RawMessage("1"), Method: MethodAttach, Params: params}
	if err := json.NewEncoder(rw).Encode(req); err != nil {
		return protocol.Session{}, nil, err
	}
	r := bufio.NewReader(rw)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return protocol.Session{}, nil, fmt.Errorf("attach: %w", err)
	}
	var resp protocol.Response
	if err := json.Unmarshal(line, &resp); err != nil {
		return protocol.Session{}, nil, err
	}
	if resp.Error != nil {
		return protocol.Session{}, nil, resp.Error
	}
	var s protocol.Session
	return s, r, json.Unmarshal(resp.Result, &s)
}

// Reply answers an attach request with s, or with err when it isn't nil.
func Reply(w io.Writer, id json.RawMessage, s protocol.Session, err error) error {
	resp := protocol.Response{JSONRPC: protocol.JSONRPCVersion, ID: id}
	if err != nil {
		pe, ok := errors.AsType[*protocol.Error](err)
		if !ok {
			pe = &protocol.Error{Code: protocol.CodeInternalError, Message: "internal Server error"}
		}
		resp.Error = pe
	} else if resp.Result, err = json.Marshal(s); err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(resp)
}

const (
	frameData byte = iota
	frameResize
)

// Input frames terminal input and resizes onto the stream to the daemon.
type Input struct {
	mu sync.Mutex
	w  io.Writer
}

func NewInput(w io.Writer) *Input { return &Input{w: w} }

func (in *Input) Write(p []byte) (int, error) {
	if err := in.frame(frameData, p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (in *Input) Resize(s Size) error {
	return in.frame(frameResize, binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, s.Rows), s.Cols))
}

func (in *Input) frame(kind byte, p []byte) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	hdr := binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(p)))
	if _, err := in.w.Write(append(hdr, p...)); err != nil {
		return err
	}
	return nil
}

// ReadInput reads frames written by Input, copying terminal input to data and
// passing resizes to resize, until r ends.
func ReadInput(r io.Reader, data io.Writer, resize func(Size)) error {
	var hdr [5]byte
	var size [4]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		n := binary.BigEndian.Uint32(hdr[1:])
		switch hdr[0] {
		case frameData:
			if _, err := io.CopyN(data, r, int64(n)); err != nil {
				return err
			}
		case frameResize:
			if n != uint32(len(size)) {
				return errors.New("invalid attach resize frame")
			}
			if _, err := io.ReadFull(r, size[:]); err != nil {
				return err
			}
			resize(Size{Rows: binary.BigEndian.Uint16(size[:]), Cols: binary.BigEndian.Uint16(size[2:])})
		default:
			return errors.New("invalid attach frame type")
		}
	}
}
