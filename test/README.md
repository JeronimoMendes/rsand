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
- Provisioning (`test/host/provision.sh`) is a stopgap until
  `rsand-server install` replaces it.
- Integration tests first deploy this tree's Server (`test/host/deploy.sh`,
  also `mise run host:deploy`): it builds the Base Image (`image/base`) on the
  Host as `rsand/base:latest`, installs `rsand-server` and `rsand-serverd`
  in `/usr/local/bin`, runs the daemon as the `rsand-serverd` systemd unit,
  adds the SSH login to the `rsand` group and creates `rsand-outsider`, an
  account outside it. Daemon logs: `ssh lima-rsand journalctl -u rsand-serverd`.
  Sandboxes are containers named `rsand-<name>`; their workspace and inner
  Docker data are under `/var/lib/rsand/sandboxes/<name>`.
- Functional tests (`test/functional`) run the daemon in-process with the
  in-memory Backend and reach it over the local-exec transport, with no SSH or
  Docker.

## CI

The `integration` job installs Sysbox on an `ubuntu-24.04` runner and runs the
same task with `RSAND_TEST_HOST=localhost`. It hasn't run yet (no remote).

If Sysbox turns out not to work on GitHub-hosted runners, the fallback is a
self-hosted runner: a small Ubuntu 24.04 VM provisioned with
`test/host/provision.sh`, labelled `sysbox`, with the job set to
`runs-on: [self-hosted, sysbox]` and limited to trusted events (push to
`main`, `workflow_dispatch`), since self-hosted runners would otherwise run
untrusted PR code.
