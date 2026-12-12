// Package splice joins two byte streams, as every hop of a dial does.
package splice

import "io"

// Splice copies between local and remote until remote has nothing more to
// send. When local stops sending, remote is half-closed if it supports it.
func Splice(local, remote io.ReadWriteCloser) error {
	go func() {
		_, _ = io.Copy(remote, local)
		if cw, ok := remote.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	_, err := io.Copy(local, remote)
	_ = local.Close()
	if cerr := remote.Close(); cerr != nil {
		return cerr
	}
	return err
}
