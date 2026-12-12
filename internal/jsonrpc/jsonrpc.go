// Package jsonrpc carries protocol control calls over a byte stream as
// newline-delimited JSON-RPC 2.0.
package jsonrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"

	"github.com/JeronimoMendes/rsand/protocol"
)

const maxLine = 16 << 20

func newScanner(r io.Reader) *bufio.Scanner {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), maxLine)
	return s
}

// Handler answers one call. Returning a *protocol.Error sends it as is; any
// other error is sent as an internal error.
type Handler func(ctx context.Context, method string, params json.RawMessage) (any, error)

type notifierKey struct{}

// Notify sends a notification to the peer of the call that ctx belongs to.
// Outside a call it does nothing.
func Notify(ctx context.Context, method string, params any) error {
	if n, ok := ctx.Value(notifierKey{}).(func(string, any) error); ok {
		return n(method, params)
	}
	return nil
}

type lockedEncoder struct {
	mu  sync.Mutex
	enc *json.Encoder
}

func (e *lockedEncoder) Encode(v any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.enc.Encode(v)
}

// Serve answers requests from rw until it reaches EOF or ctx is done.
func Serve(ctx context.Context, rw io.ReadWriter, h Handler) error {
	enc := &lockedEncoder{enc: json.NewEncoder(rw)}
	ctx = context.WithValue(ctx, notifierKey{}, func(method string, params any) error {
		p, err := json.Marshal(params)
		if err != nil {
			return err
		}
		return enc.Encode(protocol.Request{JSONRPC: protocol.JSONRPCVersion, Method: method, Params: p})
	})
	s := newScanner(rw)
	for s.Scan() {
		var req protocol.Request
		if err := json.Unmarshal(s.Bytes(), &req); err != nil {
			if err := enc.Encode(errorResponse(json.RawMessage("null"), &protocol.Error{Code: protocol.CodeParseError, Message: err.Error()})); err != nil {
				return err
			}
			continue
		}
		result, err := h(ctx, req.Method, req.Params)
		if req.ID == nil {
			continue
		}
		resp := protocol.Response{JSONRPC: protocol.JSONRPCVersion, ID: req.ID}
		if err == nil {
			resp.Result, err = json.Marshal(result)
		}
		if err != nil {
			resp = errorResponse(req.ID, asProtocolError(err))
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return s.Err()
}

func errorResponse(id json.RawMessage, e *protocol.Error) protocol.Response {
	return protocol.Response{JSONRPC: protocol.JSONRPCVersion, ID: id, Error: e}
}

func asProtocolError(err error) *protocol.Error {
	if pe, ok := errors.AsType[*protocol.Error](err); ok {
		return pe
	}
	return &protocol.Error{Code: protocol.CodeInternalError, Message: err.Error()}
}

// Client makes calls over one stream. It is safe for concurrent use.
type Client struct {
	rwc      io.ReadWriteCloser
	onNotify func(method string, params json.RawMessage)

	mu      sync.Mutex
	enc     *json.Encoder
	nextID  int
	pending map[string]chan protocol.Response
	err     error
	done    chan struct{}
}

// NewClient starts reading responses from rwc. onNotify, if not nil, receives
// the peer's notifications in order, on the reading goroutine.
func NewClient(rwc io.ReadWriteCloser, onNotify func(method string, params json.RawMessage)) *Client {
	c := &Client{rwc: rwc, onNotify: onNotify, enc: json.NewEncoder(rwc), pending: map[string]chan protocol.Response{}, done: make(chan struct{})}
	go c.read()
	return c
}

func (c *Client) read() {
	s := newScanner(c.rwc)
	for s.Scan() {
		var msg struct {
			protocol.Response
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(s.Bytes(), &msg); err != nil {
			continue
		}
		if msg.Method != "" {
			if c.onNotify != nil {
				c.onNotify(msg.Method, msg.Params)
			}
			continue
		}
		resp := msg.Response
		c.mu.Lock()
		ch := c.pending[string(resp.ID)]
		delete(c.pending, string(resp.ID))
		c.mu.Unlock()
		if ch != nil {
			ch <- resp
		}
	}
	c.mu.Lock()
	c.err = s.Err()
	if c.err == nil {
		c.err = errors.New("connection to the Server closed")
	}
	c.mu.Unlock()
	close(c.done)
}

// Call sends method with params and decodes the result into result.
// A Server-side error is returned as a *protocol.Error.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	req := protocol.Request{JSONRPC: protocol.JSONRPCVersion, Method: method}
	if params != nil {
		p, err := json.Marshal(params)
		if err != nil {
			return err
		}
		req.Params = p
	}
	ch := make(chan protocol.Response, 1)
	c.mu.Lock()
	c.nextID++
	req.ID = json.RawMessage(strconv.Itoa(c.nextID))
	c.pending[string(req.ID)] = ch
	err := c.enc.Encode(req)
	c.mu.Unlock()
	if err != nil {
		return fmt.Errorf("send %s: %w", method, err)
	}

	select {
	case resp := <-ch:
		if resp.Error != nil {
			return resp.Error
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(resp.Result, result)
	case <-c.done:
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) Close() error { return c.rwc.Close() }
