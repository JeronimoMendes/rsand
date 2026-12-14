---
name: rsand
description: Manage remote rsand Sandboxes with the rsand CLI. Use when the user asks to create, list, extend, save, fork, forward ports from, run a command in, read the output of, or kill an rsand Sandbox or Template, or mentions rsand.
---

# rsand

rsand runs coding Agents in disposable, remote Sandboxes on a Server the user reaches over SSH. Each `rsand` command opens its own SSH connection, so it needs no setup beyond a working `ssh <server>`.

- **Sandbox**: an isolated environment with its own Docker daemon. It is destroyed at its Expiry or when killed.
- **Session**: a terminal inside a Sandbox that keeps running with nobody attached.
- **Profile**: the User's `~`, shared by all their Sandboxes and kept when they are destroyed.
- **Template**: a saved Sandbox that new Sandboxes start from. Every User of the Server can see and use it.
- **Fork**: a new Sandbox copied from a live one, with no Sessions.

## Running rsand without a terminal

You have no TTY, so:

- **Always name the Sandbox.** Without a name, rsand only picks one automatically when the user has exactly one, and otherwise needs a terminal picker. Get names from `rsand list`. Pass `--name` to `create` when you need a predictable name.
- **Always pass `-d` to `create`.** Without it, `create` attaches, which needs a terminal.
- **Use `rsand exec <sandbox> -- <cmd> [args...]` for one-off commands.** It runs in `/workspace` as the Sandbox user, without a Session. Pipe input or redirect from `/dev/null` if the command may read stdin. Stdout and stderr are separate, and the CLI returns the command's exit status. Use `sh -c` explicitly if you need remote shell syntax.
- **Never run `rsand attach` without `--history`.** Joining a Session or starting one (`attach -- <cmd>`, `create -- <cmd>`) needs a terminal. Give the user the exact command to run themselves, e.g. `rsand attach brave-otter -- claude`.
- **Run `rsand forward` in the background.** It blocks until stopped.

## Choosing the Server

rsand takes the Server from `--server`, then `RSAND_SERVER`, then `default:` in `rsand.yaml`, then the only configured server. If it fails with "no Server given" or "several Servers configured", ask the user which SSH alias to use. Don't guess.

## Commands

| Task | Command |
|---|---|
| List Sandboxes | `rsand list` |
| List Templates | `rsand list --templates` |
| Create a Sandbox | `rsand create -d --name <name>` |
| ...from a Template | `rsand create -d --name <name> --template <template>` |
| ...from an image | `rsand create -d --name <name> --image <image>` |
| Fork a Sandbox | `rsand create -d --name <name> --from <sandbox>` |
| Set lifetime and limits | add `--ttl 24h`, `--cpu 2` or `--memory 4g` to `create` |
| Run a foreground command without a terminal | `rsand exec <sandbox> -- <cmd> [args...]` |
| Read a Session's scrollback | `rsand attach <sandbox> --history` |
| Push back Expiry | `rsand extend <sandbox> --ttl 24h` |
| Forward a port | `rsand forward <sandbox> 3000` or `rsand forward <sandbox> 8080:3000` |
| Forward a compose service | `rsand forward <sandbox> --service web` |
| Forward every published service | `rsand forward <sandbox>` |
| Save as a Template | `rsand save <sandbox> --name <template>` |
| Destroy a Sandbox | `rsand kill <sandbox>` |
| Delete a Template | `rsand kill --template <template>` |
| Copy local files into the Profile | `rsand profile push` (paths from `profile.push` in `rsand.yaml`) |

`attach --history` fails when a Sandbox has several Sessions. Tell the user to read it from a terminal.

## Ask the user first

- **`kill`**: it deletes the Sandbox's workspace and inner Docker data, and nothing can bring them back. The Profile survives.
- **`save` and `kill --template`**: Templates are visible to every User of the Server, so saving can share what is in `/workspace`. Pass `save --yes` only when the user agreed to replace their existing Template.

## Errors

- **"not in the rsand group"**: the user must be added to the `rsand` group on the Server. If they were just added and use SSH `ControlPersist`, `ssh -O exit <server>` drops the old connection.
- **"TTL clamped to 72h"**: the Server capped the TTL. This is not a failure.
- **"this Server doesn't support X"**: the Server lacks that feature. Don't retry.
