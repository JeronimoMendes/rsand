# Integration tests

Integration tests (build tag `integration`) run against a Linux test Host with
Docker and Sysbox, over real SSH. `mise run test` never needs the Host.

## Local: Lima VM

```sh
mise run vm:up             # create, start and provision the VM (idempotent)
ssh lima-rsand             # reach it like any Server Host
mise run test:integration  # run integration tests against it
mise run vm:down           # stop it; `mise run vm:rm` deletes it
```

- One VM, named `rsand`, is shared by every worktree. `vm:up` adds
  `Include ~/.lima/rsand/ssh.config` to the top of `~/.ssh/config`, which
  defines the `lima-rsand` alias. Without it, use
  `ssh -F ~/.lima/rsand/ssh.config lima-rsand` or `limactl shell rsand`.
- Concurrent `test:integration` runs (e.g. from parallel worktrees) take turns
  through a lock at `$TMPDIR/rsand-integration.lock`.
- `RSAND_TEST_HOST` points the tests at another SSH alias (default `lima-rsand`).
- `vm:up` and integration tests deploy this tree's Server (`test/host/deploy.sh`,
  also `mise run host:deploy`) via the one-line `install.sh server` installer,
  pointed at a locally packaged release archive. It installs Docker and Sysbox
  as needed, builds the Base Image locally for development builds,
  and enables `rsand-serverd`. Release binaries pull the version-matching Base
  Image from GHCR instead. A non-interactive install uses full copies if the data
  filesystem lacks reflinks; use `--xfs-size` on a fresh Host to select XFS.
  Install leaves `/etc/rsand/server.yaml` unset (all defaults); if you create
  it, make it root-owned with mode `0600`.
- The installer adds the SSH login to `rsand`. Deploy adds that login to
  `docker` for Host-side assertions only. It also creates `rsand-peer`
  (in `rsand` only) and `rsand-outsider` (outside `rsand`).
  Daemon logs: `ssh lima-rsand sudo journalctl -u rsand-serverd`.
  Sandboxes are containers named `rsand-<name>`; their workspace and inner
  Docker data are under `/var/lib/rsand/sandboxes/<name>`. Each has a Docker
  bridge network of the same name. Keep Docker's bridge firewall enabled;
  the daemon installs IPv4 and IPv6 INPUT and DOCKER-USER rules at startup
  for its `rsb-*` bridges. Sandboxes created by builds before network isolation need to be
  recreated to get a dedicated bridge.
- Functional tests (`test/functional`) run the daemon in-process with the
  in-memory Backend and reach it over the local-exec transport, with no SSH or
  Docker.
- `mise run test:distribution` builds local goreleaser snapshot artifacts, then
  tests the client installer against them over local HTTP. It does not publish.

## Ubuntu 26.04 installer check

Use a disposable Lima VM with `test/vm/rsand.yaml`'s settings but base
`template:ubuntu-26.04`. Install Docker (e.g. with `https://get.docker.com`),
leaving no containers, Sysbox, or `/etc/docker/daemon.json`. With its SSH alias
configured, run:

```sh
RSAND_TEST_INSTALL_2604_HOST=lima-rsand-2604 mise exec -- go test -tags integration -count=1 -v -timeout 15m ./test/install
```

The test configures Docker, installs rsand, and leaves them installed. Delete
that VM after the run. The shared `lima-rsand` VM stays on 24.04.

## CI

The `integration` job sets up SSH on an `ubuntu-24.04` runner and runs the
same task with `RSAND_TEST_HOST=localhost`, including `rsand-server install`.
It hasn't run yet (no remote).

If Sysbox turns out not to work on GitHub-hosted runners, the fallback is a
self-hosted Ubuntu 24.04 VM labelled `sysbox`, with the job set to
`runs-on: [self-hosted, sysbox]` and limited to trusted events (push to
`main`, `workflow_dispatch`), since self-hosted runners would otherwise run
untrusted PR code.
