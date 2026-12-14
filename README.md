# rsand

rsand runs coding Agents in disposable, remote Sandboxes that you can attach to from any machine.

You start an Agent on your server, detach, disconnect, and attach again later from somewhere else. The Agent keeps running in the meantime.

## Features

- **Sandbox**: an isolated environment on your server that is destroyed when it expires. It has its own Docker daemon, so `docker compose` works inside it.
- **Session**: a terminal inside a Sandbox where an Agent runs. It keeps running after you detach (`Ctrl-]`), and you can attach to it from any machine.
- **Profile**: your home directory (`~`), which persists across all your Sandboxes. Install and sign in to your Agents once, and every later Sandbox starts signed in.
- **Template**: a saved Sandbox (installed software, workspace, built images) that new Sandboxes can start from. Templates are shared with everyone on the server.
- **Fork**: a new Sandbox copied from a running one.
- **Forward**: forwards a Sandbox port, or a service published by its compose file, to `localhost`.
- **Expiry**: every Sandbox has a TTL. Use `extend` to keep it longer.

## Quickstart

On an Ubuntu or Debian server, install the Server:

```sh
curl -fsSL https://raw.githubusercontent.com/JeronimoMendes/rsand/main/install.sh | sudo sh -s -- server
```

On your local machine, install the client:

```sh
curl -fsSL https://raw.githubusercontent.com/JeronimoMendes/rsand/main/install.sh | sh
```

rsand connects over SSH, so `--server` takes any alias from your `~/.ssh/config`:

```sh
rsand create --server my-host
```

Inside your first Sandbox, install your Agent and sign in. Both go into your Profile, so you only do this once.

## Example

```console
$ rsand create --server my-host -- claude
Created brave-otter, expires in 8h0m0s.
# ...Claude Code opens. Press Ctrl-] to detach; it keeps running.

$ rsand list
NAME         STATUS   EXPIRES IN  SESSIONS              SIZE (BYTES)
brave-otter  running  7h58m0s     claude (0 attached)   812345678

$ rsand attach                      # rejoin the claude Session
$ rsand attach -- bash              # open a second Session next to it
$ rsand exec brave-otter -- pwd     # run once, without starting a Session
/workspace
$ rsand forward 3000
Forwarding localhost:3000 to port 3000 in brave-otter.

$ rsand extend --ttl 24h            # keep it longer
$ rsand save --name my-env          # save it as a Template
Saved Template my-env.
$ rsand create --template my-env -- claude
$ rsand create --from brave-otter   # Fork it

$ rsand kill brave-otter
Killed brave-otter.
```

Use `rsand exec <sandbox> -- <cmd> [args...]` for scripts or one-off commands.
It runs as the Sandbox user in `/workspace`, passes arguments literally, and
streams stdin through EOF and stdout/stderr separately. The local exit status
is the command's exit status. There is no detach or resume, and a lost SSH
connection is not a guarantee that the command stopped. Use `attach` for a
terminal and `attach --history` for Session scrollback. See the [exec protocol](protocol/README.md) for Server and transport details.

## Agent skill

Install the [rsand skill](skills/rsand/SKILL.md) so your local Agent (Claude Code, Codex, Pi…) can manage Sandboxes for you:

```sh
npx skills add JeronimoMendes/rsand
```


## Configuration (optional)

Add an `rsand.yaml` file at `~/.config/rsand/rsand.yaml`, at `~/.rsand.yaml`, or in your project directory. If more than one exists, the project's file wins.

```yaml
servers:
  my-host: { host: my-host, ttl: 8h }  # host is an ~/.ssh/config alias
default: my-host                       # so you can omit --server
template: my-env                       # this project's default Template
detach_key: ctrl-]
profile:
  push: [~/.claude/skills, ~/.claude/CLAUDE.md]  # copied by `rsand profile push`
```

## Known limitation: Agent sandboxing

Bubblewrap-based tool sandboxing, including Claude Code's Bash sandbox, doesn't work inside rsand Sandboxes. Turn it off in `~/.claude/settings.json` inside the Sandbox:

```json
{ "sandbox": { "enabled": false } }
```

The rsand Sandbox is still the isolation boundary between your Agent and the server and other users. Your Agent's commands can still read your Profile.

