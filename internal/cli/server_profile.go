package cli

import (
	"encoding/json"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/protocol"
)

func bridgeProfilePushCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "profile-push",
		Short: "Carry a tar archive from stdin to the User's Profile",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			conn, err := daemonConn()
			if err != nil {
				return err
			}
			defer func() { _ = conn.Close() }()
			req := protocol.Request{JSONRPC: protocol.JSONRPCVersion, ID: json.RawMessage("1"), Method: protocol.StreamProfilePush}
			if err := json.NewEncoder(conn).Encode(req); err != nil {
				return err
			}
			go func() {
				_, _ = io.Copy(conn, os.Stdin)
				_ = conn.CloseWrite()
			}()
			var resp protocol.Response
			if err := json.NewDecoder(conn).Decode(&resp); err != nil {
				return err
			}
			if resp.Error != nil {
				return resp.Error
			}
			return nil
		},
	}
}
