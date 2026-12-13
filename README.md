# rsand

rsand runs coding Agents in disposable, remote Sandboxes that you can attach to from any machine.

## Setup

On the Ubuntu or Debian Host, install the Server:

```sh
curl -fsSL https://raw.githubusercontent.com/JeronimoMendes/rsand/main/install.sh | sudo sh -s -- server
```

Log out of the Host and reconnect over SSH so your login picks up membership in the `rsand` group.

On your local machine, install the client:

```sh
curl -fsSL https://raw.githubusercontent.com/JeronimoMendes/rsand/main/install.sh | sh
```

Use your SSH Host alias to connect: `rsand list --server my-host`.

## Agent sandboxing on the Docker Server

Bubblewrap-based tool sandboxing, including Claude Code's Bash sandbox, doesn't work inside rsand's Sysbox 0.7.2 Sandboxes. Ubuntu 24.04's AppArmor policy can block bubblewrap from writing its nested user namespace's UID map (`bwrap: setting up uid map: Permission denied`). Even past that check, Sysbox has separate limitations with nested bind remounts and mounting a fresh `/proc`. Don't relax the Host's AppArmor policy or install setuid bubblewrap: neither fixes Claude Code's sandbox.

Run Agents with their bubblewrap sandbox off. For Claude Code, set [`sandbox.enabled`](https://code.claude.com/docs/en/settings-reference#sandbox-enabled) to `false` in `~/.claude/settings.json` inside the Sandbox, keeping any other settings:

```json
{
  "sandbox": {
    "enabled": false
  }
}
```

The outer rsand Sandbox remains the isolation boundary from the Host and other Users. Turning off the inner sandbox removes an extra layer of filesystem and network restrictions: commands can access what the Agent can, including the User's persistent Profile.
