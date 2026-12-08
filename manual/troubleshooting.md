# Troubleshooting

Start with `waves doctor`. It checks the folders and their permissions, both token files, `git`, `claude` and the
service; with the service running it also checks the audit chain and the Claude Code version. Each line says `ok`
or `FAIL` with the path or version it looked at; a stopped service also tells you to run `waves start`.

| Symptom | What to do |
|---|---|
| `waves start`: "the service did not come up" | Read `~/.local/state/waves/service.log`. The usual cause is a port already in use: set another one in `~/.config/waves/config.json` (`{"port": 7400}`). |
| The sign-in link says expired or used | Links last 60 seconds and work once. Run `waves open` for a new one. |
| `waves setup` says it needs a terminal | It asks for the passphrase, so it will not run from a pipe or a script. Run it in a normal terminal. |
| A wrong passphrase, then a wait | Waits grow after each failure, up to 5 minutes. Wait, then try again. If you forgot it, see [Backup, restore and upgrade](backup-restore.md#forgot-the-passphrase). |
| An approval asks for your passphrase again | Phase gates always ask. Other approvals ask unless an unlocked window is active. |
| The dashboard shows an audit chain warning, and approvals are blocked | A record in the audit log does not match its chain. Open Activity in the dashboard, review the record, and acknowledge the break with your passphrase, or restore a backup. Do not ignore it: it can mean the database was edited outside Waves. |
| Claude Code does not offer the Waves tools | Check that `.mcp.json` exists in the project (`waves agent connect claude-code` writes it), start `claude` from that folder and approve the `waves` server when asked. |
| `waves doctor` shows `FAIL hook <project>`, or `waves guard status` says the guard is not active | The hook in the project was removed, switched off or edited. Find out why (an execution diff shows changes to `.claude/settings.local.json`), then run `waves project switch <project>` and `waves guard <policy>` to write it back. |
| **Passphrase was reset** is listed under Needs attention | The passphrase was reset from a terminal without the old one. If that was you, open Activity, check the `passphrase.reset` record, and acknowledge it. If it was not you, treat approvals since then as untrusted and review the audit log. |
| **Database was restored from a backup** is listed under Needs attention | `waves restore` replaced the database. If that was you, open Activity, check the `db.restored` record, and acknowledge it. If it was not you, treat approvals since then as untrusted. |
| Claude Code cannot write files under `enforce` | The hook fails closed. Check `waves status` and `waves doctor`, start the service, or switch policy with `waves guard audit`. A write outside the task's workspace or to a protected file is denied on purpose. |
| A task is **Blocked** or an execution **Disconnected** or **Interrupted** | The pages show only the state. Open the Activity page for what happened. |
| A task is blocked after a crash or disconnect | Expected: Waves never reruns work by itself. Open the execution on the Executions page and choose Retry the task, Accept partial result, or Mark failed. From a terminal: `waves execution cancel <id>`, then `waves task retry <task id> "<reason>"`. |
| A rejected phase needs more work | In the phase review use **Reject with feedback**, then **Revise this phase**, pick the tasks and **Reopen** them (passphrase). |
| A task went to **recovery required** (shown as Blocked) while Claude Code was only waiting for you or running a long command | Waves 1.0.0 and 1.0.1 ended the lease of a quiet session after three minutes. Waves 1.2.0 holds the lease for as long as the session is connected, so this no longer happens to Claude Code. If you see it, the session itself ended or lost its connection: open the execution and choose Retry the task, Accept partial result or Mark failed. The reason is in the Activity page. |
| **Waiting for instruction is not active here** on the Harnesses page, or a `note` line in `waves doctor` | The project was connected before the signal hooks existed. Use **Connect again** on the Harnesses page or run `waves agent connect claude-code` again. It asks for your passphrase and keeps the guard policy. |
| An execution says **Waiting for instruction** for hours | Claude Code finished its turn and nobody answered. Reply in Claude Code, or **Release** the execution. A connected session waits without a limit and keeps its workspace lock and slot meanwhile. |
| Logs take too much space | `waves gc` applies the retention setting. Lower it in Settings. |
| `restore` or `auth passphrase --reset` says to stop the service | Run `waves stop` first. These work only offline. |

## The phone cannot open the dashboard

- Settings shows **On, not running**: the setting is saved but Waves has not restarted, or this computer no longer has that
  address. Run `waves restart` (when nothing is running: it interrupts running work), or `waves lan on <address>` with the address from `ip -4 addr`. `waves doctor` says which.
- The browser warns about the certificate: expected, Waves made it. Compare the fingerprint with `waves doctor` or the pairing
  window before you continue. If it differs, stop.
- Inside WSL2 the address is usually not reachable from the phone. Use Windows mirrored networking or forward the port, then try again.
- The link ended: it works once for 60 seconds. Pair again.
- The warning came back and the fingerprint is new: the certificate is made again at the next start when the address changed or fewer than
  30 days of its 365 remain. Compare the new fingerprint with `waves doctor`. Phones stay signed in unless the address changed.
- Sign-in says too many requests: wait a minute. The limit is 30 a minute for each address.
- The address to open is `https://<the address you set>:<the dashboard port>` (7317 unless you changed it), the same port as on this computer.

## Waves does not start after LAN access was turned on

With LAN access on, Waves does not start if its certificate cannot be written (the config folder is not writable) or if the address and port
cannot be opened (another program holds the port, or the address is not usable yet). It says which in `~/.local/state/waves/service.log` and
in the output of `waves start`. Fix that cause (free the port, fix the folder, wait until the network is up) and start again. If this
computer no longer has the address at all, Waves starts with LAN access off instead. There is no switch to turn LAN access off without a
running service.

## A message stays Queued, or the agent ignores it

- **Queued** means no hook or progress call has taken it yet. An agent that is idle, waiting for your reply, takes it only after
  its next tool call or stop, and a paused, disconnected or not yet started execution keeps it until it runs. Type in the
  agent's own session to start an idle one.
- The execution page says when the connection has no message hook (a project connected by 1.3.0). Connect again, then the
  message reaches the agent after its next tool call.
- **Delivered, not confirmed** means Waves handed it over, not that the agent read it. A model may disregard text it cannot
  verify; tell it in your prompt or `CLAUDE.md` that messages from Waves come from you.
- **Not delivered** means the execution ended before the agent took it. Messages are not carried over to a retried task.

## Still stuck

Collect `waves version`, the output of `waves doctor`, and the last lines of `~/.local/state/waves/service.log`,
remove anything private, and open an issue on the project's GitHub page.
