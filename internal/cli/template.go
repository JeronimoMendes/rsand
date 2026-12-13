package cli

import (
	"bufio"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/JeronimoMendes/rsand/internal/client"
)

func saveCmd(connect connectFunc) *cobra.Command {
	var name string
	var yes bool
	cmd := &cobra.Command{
		Use:   "save [sandbox] --name <name>",
		Short: "Save a Sandbox as a shared Template",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect(cmd)
			if err != nil {
				return err
			}
			defer func() { _ = c.Close() }()
			sandbox, err := chooseSandbox(cmd, c, args)
			if err != nil {
				return err
			}
			replace := yes
			if !replace {
				replace, err = confirmReplace(cmd, c, sandbox, name)
				if err != nil {
					return err
				}
			}
			t, err := c.SaveSandbox(cmd.Context(), sandbox, name, replace)
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Saved Template %s.\n", t.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name of the Template to save")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "replace your existing Template without prompting")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func confirmReplace(cmd *cobra.Command, c *client.Client, sandbox, name string) (bool, error) {
	ctx := cmd.Context()
	templates, err := c.ListTemplates(ctx)
	if err != nil {
		return false, err
	}
	for _, t := range templates {
		if t.Name != name {
			continue
		}
		s, err := c.GetSandbox(ctx, sandbox)
		if err != nil || s.Owner != t.Owner {
			return false, err
		}
		if !isTerminal(cmd.InOrStdin()) || !isTerminal(cmd.ErrOrStderr()) {
			return false, fmt.Errorf("a Template named %s already exists: pass --yes to replace it", name)
		}
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Replace Template %s? [y/N] ", name)
		line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			return true, nil
		default:
			return false, fmt.Errorf("did not replace Template %s", name)
		}
	}
	return false, nil
}

func listTemplates(cmd *cobra.Command, c *client.Client) error {
	templates, err := c.ListTemplates(cmd.Context())
	if err != nil {
		return err
	}
	if len(templates) == 0 {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No Templates.")
		return nil
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tOWNER\tSIZE (BYTES)")
	for _, t := range templates {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%d\n", t.Name, t.Owner, t.Size)
	}
	return w.Flush()
}
