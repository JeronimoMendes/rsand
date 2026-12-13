//go:build integration

package integration_test

import (
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestCreateRejectsImageWithoutCompose(t *testing.T) {
	const image = "rsand/test-no-compose"
	testhost.Run(t, "sh", "-ec", `printf 'FROM rsand/base:latest\nRUN dpkg -r docker-compose-plugin\n' | docker build -q -t "$1" -`, "sh", image)
	t.Cleanup(func() { testhost.Run(t, "docker", "image", "rm", image) })
	c := connectSSH(t)
	s, err := c.CreateSandbox(t.Context(), protocol.SandboxCreateParams{Image: image}, nil)
	if s.Name != "" {
		defer func() {
			if err := c.KillSandbox(t.Context(), s.Name); err != nil {
				t.Error(err)
			}
		}()
	}
	if protocol.CodeOf(err) != protocol.ErrUnsupported || !strings.Contains(err.Error(), "Compose") {
		t.Fatalf("create from an image without Compose: %v, want unsupported with an explanation", err)
	}
}
