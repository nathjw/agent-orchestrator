# ao remote-host

Manage the authenticated listener on an independently running daemon. The thin
client connects to this listener even when it runs on the same host.

```sh
ao remote-host status [--show-password]
ao remote-host enable [--loopback-only]
ao remote-host disable
ao remote-host pair
ao remote-host devices
ao remote-host devices revoke <ID>
ao remote-host devices revoke --all
ao remote-host require-device-credentials on|off
```

- `enable` starts the authenticated LAN listener and prints a one-time pairing
  code. Use `--loopback-only` for a client on the same host or an externally
  managed SSH forward. Keep direct LAN connections on a trusted network.
- `status` shows the host ID and available addresses. Password output requires
  `--show-password`; omit it for routine diagnostics.
- `pair` issues a code usable once within ten minutes. Pairing creates a separate
  device token. Give the code only to the user requesting pairing; never save
  credentials in logs, documentation, or commits.
- `devices` lists paired credentials and their connection status. `revoke <ID>`
  revokes that device; `--all` revokes all devices and rotates the pairing password.
- `require-device-credentials on` rejects the shared pairing password and requires
  individual device tokens.
- `disable` stops remote access while sessions continue running.

Install and update the daemon using the repository's
[operations guide](https://github.com/nathanw-io/agent-orchestrator/blob/main/docs/operations.md).
The client does not install, start, or update its daemon. Pair hosts explicitly;
there is no Cloud account or managed tunnel setup.
