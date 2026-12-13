//go:build integration

package install_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/JeronimoMendes/rsand/internal/client"
	"github.com/JeronimoMendes/rsand/internal/testhost"
	"github.com/JeronimoMendes/rsand/protocol"
)

func TestInstallOnUbuntu2604(t *testing.T) {
	host := os.Getenv("RSAND_TEST_INSTALL_2604_HOST")
	if host == "" {
		t.Skip("set RSAND_TEST_INSTALL_2604_HOST to a disposable Ubuntu 26.04 Host with Docker and no Sysbox")
	}
	t.Setenv("RSAND_TEST_HOST", host)
	testhost.Run(t, "sudo", "sh", "-ec", `
. /etc/os-release
[ "$ID:$VERSION_ID" = ubuntu:26.04 ]
! dpkg-query -W sysbox-ce >/dev/null 2>&1 || exit 1
[ -z "$(docker ps -aq)" ]
[ ! -e /etc/docker/daemon.json ]
`)
	const local = "/etc/apparmor.d/local/fusermount3"
	const pools = `[{"base":"10.123.0.0/16","size":24}]`
	testhost.Run(t, "sudo", "sh", "-ec", `
[ ! -s "$2" ]
printf '# Host-local settings\n' >"$2"
printf '{"default-address-pools":%s}\n' "$1" >/etc/docker/daemon.json
systemctl restart docker`, "sh", pools, local)
	const sentinel = "rsand-install-sentinel"
	testhost.Run(t, "sudo", "docker", "run", "-d", "--name", sentinel, "alpine", "sleep", "3600")
	t.Cleanup(func() { testhost.Run(t, "sudo", "docker", "rm", "-f", sentinel) })

	dockerState := func() string {
		return testhost.Run(t, "sudo", "sh", "-ec", `
systemctl show docker -p MainPID --value
docker inspect --format '{{.Id}} {{.State.Running}} {{.State.StartedAt}} {{.State.Pid}}' "$1"
docker network inspect bridge --format '{{json .IPAM.Config}}'
`, "sh", sentinel)
	}
	before := dockerState()
	checkDocker := func() {
		t.Helper()
		if after := dockerState(); after != before {
			t.Fatalf("Docker state changed after install:\nbefore: %s\nafter: %s", before, after)
		}
		if got := strings.TrimSpace(testhost.Run(t, "sudo", "jq", "-c", `."default-address-pools"`, "/etc/docker/daemon.json")); got != pools {
			t.Fatalf("Docker's configured address pools = %s, want %s", got, pools)
		}
	}

	if out, err := exec.CommandContext(t.Context(), "../host/deploy.sh").CombinedOutput(); err != nil {
		t.Fatalf("install on %s: %v\n%s", host, err, out)
	}
	checkDocker()

	c, err := client.Connect(t.Context(), testhost.As(testhost.Peer))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	sandbox, err := c.CreateSandbox(t.Context(), protocol.SandboxCreateParams{}, nil)
	if err != nil || sandbox.Status != protocol.StatusRunning {
		t.Fatalf("create Sandbox after install: %+v, %v", sandbox, err)
	}
	defer func() { _ = c.KillSandbox(t.Context(), sandbox.Name) }()
	inner := testhost.Run(t, "sudo", "docker", "exec", "-u", "rsand", "rsand-"+sandbox.Name, "docker", "run", "--rm", "hello-world")
	if !strings.Contains(inner, "Hello from Docker!") {
		t.Fatalf("inner Docker did not run hello-world:\n%s", inner)
	}

	const profile = `# Host-local settings
mount fstype=@{fuse_types} options=(nosuid,nodev,rw) -> /var/lib/sysboxfs/**/,
umount /var/lib/sysboxfs/**/,
`
	checkProfile := func() {
		t.Helper()
		if got := testhost.Run(t, "sudo", "cat", local); got != profile {
			t.Fatalf("unexpected %s:\n%s", local, got)
		}
	}
	checkProfile()
	testhost.Run(t, "sudo", "rsand-server", "install")
	checkDocker()
	checkProfile()
}
