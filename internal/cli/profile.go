package cli

import (
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/config"
)

func profileCmd(connect connectFunc, configuration func() (config.Config, error)) *cobra.Command {
	cmd := &cobra.Command{Use: "profile", Short: "Manage your Profile"}
	cmd.AddCommand(&cobra.Command{
		Use:   "push",
		Short: "Copy paths from rsand.yaml into your Profile",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := configuration()
			if err != nil {
				return err
			}
			if len(cfg.Profile.Push) == 0 {
				return errors.New("no paths configured under profile.push in rsand.yaml")
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			archive, err := client.PrepareProfile(home, cfg.Profile.Push)
			if err != nil {
				return err
			}
			defer func() { _ = archive.Close() }()
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			return c.PushProfile(cmd.Context(), archive)
		},
	})
	return cmd
}
