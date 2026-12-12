package protocol

import (
	"encoding/json"
	"errors"
)

// Control calls are JSON-RPC 2.0, one JSON object per line.

const JSONRPCVersion = "2.0"

type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	// CodeServerError carries an rsand ErrorCode in Error.Data.
	CodeServerError = -32000
)

type ErrorCode string

const (
	ErrNotFound        ErrorCode = "not_found"
	ErrUnsupported     ErrorCode = "unsupported"
	ErrQuota           ErrorCode = "quota"
	ErrNameTaken       ErrorCode = "name_taken"
	ErrForbidden       ErrorCode = "forbidden"
	ErrImagePullFailed ErrorCode = "image_pull_failed"
	ErrBootFailed      ErrorCode = "boot_failed"
	ErrBusy            ErrorCode = "busy"
)

type Error struct {
	Code    int        `json:"code"`
	Message string     `json:"message"`
	Data    *ErrorData `json:"data,omitempty"`
}

type ErrorData struct {
	Code ErrorCode `json:"code"`
}

func (e *Error) Error() string { return e.Message }

func NewError(code ErrorCode, message string) *Error {
	return &Error{Code: CodeServerError, Message: message, Data: &ErrorData{Code: code}}
}

// CodeOf returns the rsand ErrorCode that err carries, or "".
func CodeOf(err error) ErrorCode {
	if e, ok := errors.AsType[*Error](err); ok && e.Data != nil {
		return e.Data.Code
	}
	return ""
}
