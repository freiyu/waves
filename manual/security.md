# Security model

Waves is local-first. Its central rule is that **no phase starts or completes without a human**: the service
enforces it, and a few limits (below) remain on the same machine.

## What is enforced

- **Approval is enforced by the service, not by prompts.** A phase gate (start and completion), a workflow or a risky action
  moves only when the Waves service records an approval from the `human` scope. Database triggers refuse state
  changes that skip this.
- **The human scope exists only after a passphrase step-up.** Operator tokens, guard tokens, lease tokens, MCP
  and agents can never approve. Phase gates ask for the passphrase **every time**. Other approvals can use an
  unlocked window you configure (default 5 minutes; with 0, each unlock covers a single action).
- **Guessing is slow.** Wrong passphrases are delayed, with the delay doubling up to 5 minutes, and repeated
  failures raise an alert.
- **Local by default.** The service binds to `127.0.0.1`. Requests need a token or session, and Host, Origin and
  fetch-site checks apply to the dashboard. Sign-in links last 60 seconds and work once. Nothing else listens unless you
  turn on LAN access (below).
- **LAN access is off until you turn it on, and then it is narrow.** `waves lan on <your private address>` (it always asks for your
  passphrase; the Settings page also accepts an unlocked window) takes effect after `waves restart`, which interrupts running work, so
  restart when nothing runs. It adds a second listener on that one address and the same port as the dashboard (7317 unless you changed it), always over HTTPS with a
  certificate Waves makes for it (`lan-cert.pem` and `lan-key.pem` in `~/.config/waves`, mode 600). If the certificate cannot be
  made, or the address and port cannot be opened, Waves does not start; it never falls back to plain HTTP. If this computer no longer has that
  address (the network changed), Waves starts with LAN access off and says so. Only an address of this computer from the private ranges (192.168.x.x, 10.x.x.x, 172.16-31.x.x, or an IPv6 fc00::/7 address) is accepted; a public or Tailscale (100.64.x.x) address is refused. On that
  listener only a dashboard session works: operator, guard, lease and MCP tokens, `/mcp` and the guard routes are refused (and
  recorded), and only the LAN address is accepted as the Host, which closes DNS rebinding. Loopback keeps working as before.
- **Pairing a phone needs your passphrase.** `waves open --lan` always asks; **Pair phone** in the dashboard also accepts an unlocked window. Turn LAN access on and restart first, or pairing is refused. It prints a link and QR code
  that works once for 60 seconds. The phone will warn about the certificate, because Waves made it: compare the SHA-256 shown
  with the one on the computer (`waves doctor`) before you continue. A phone session is an ordinary dashboard session, valid for 12 hours: phase
  approvals always ask for your passphrase typed on that phone, other approvals follow the same rule as in any browser (an
  unlocked window covers them while it lasts), and it can cancel, retry or release work without a passphrase, as any signed-in
  browser can. If you lose the phone, press **Sign out** for it in Settings; that acts at once. Settings lists every signed-in browser with its last
  use and a **Sign out** button, and turning LAN access off (it acts at once) or changing the address signs out every browser that came in over the network.
- **Limits on the network address.** Sign-in attempts, link checks and health checks are limited to 30 a minute per address (an IPv6
  network counts as one address). The listener speaks TLS 1.3 only. A browser session works only on the address that made it. The
  certificate lasts 365 days and is made again at the next start when the address changed or fewer than 30 days remain: its fingerprint
  then changes and the phone's browser warns again, so compare it again. Turning LAN access off acts at once, although the listener stays
  open, answering only that it is off, until the next restart.
- **The certificate is trusted on first use, so pair only on a network you trust.** The phone cannot check a certificate Waves
  made itself. Someone who can intercept traffic on your network (for example by spoofing the router) could sit between the
  phone and Waves if you click through the warning without comparing the fingerprint, and would then see the sign-in code and
  anything you type, including your passphrase. If the fingerprint does not match, stop.
- **Waves does not decide who is on your network.** Anyone who can reach that address can open the sign-in page, but cannot
  get in without a link you made or a session. Do not forward that port to the internet. Inside WSL2 the address is usually
  not reachable from other devices at all unless Windows forwards the port or uses mirrored networking.
- **Approvals, state changes and refusals are recorded** in an append-only audit log with a hash chain: decisions,
  state transitions, refused attempts, guard denials and policy changes. It is verified at
  start, on every status request and before every approval. If a record was altered, approvals are blocked until
  you review and acknowledge it.
- **You decide once per phase, not once per task.** A task whose result the agent submits is Done at once. At the end of each
  phase you review every task with the agent's summary, the files that changed and the validator results, and approve with
  your passphrase. "Done" only means the agent said so.
- **Interrupted work is never rerun automatically**, there is no automatic merge, and a workflow changes only
  through a new version that you approve.
- **Waves stores no AI provider credentials.** The database holds only hashes of tokens and of the passphrase.
  The token files in `~/.config/waves` hold the usable tokens (mode 600), so any process of your user can read them.

## The guard hook

The Claude Code hook (see [Connecting Claude Code](claude-code.md)) denies unleased edits by the file-editing tools
under `enforce` and fails closed. New projects start in `audit`, which blocks nothing. **While a task is leased,
shell commands are not inspected**, so an agent can change files outside its workspace through the shell. The hook
lowers the chance of an agent touching files outside its task. It is **not a sandbox**.

The signal hooks installed next to it (`Stop`, `UserPromptSubmit`, `SessionEnd`) only report. They use the guard token,
never block Claude Code (they always exit 0), and can only mark a leased session as waiting or renew its lease. A waiting
task keeps its lease, workspace lock and slot, and the longest wait (Settings, **Longest wait for instruction**) needs your
passphrase to change. Anything that holds the guard token and knows a session id can do the same for that session; that is
inside what is not defended below.

**Validators run before you review.** The approved validator commands run on your machine, with `/bin/sh`, as soon as the last
task of a phase is Done, so they also run on what the agents just wrote. Read the commands when you approve the workflow, and
treat the project folder as untrusted until you have reviewed the phase.

**A lease is held by a connection.** While a Claude Code session stays connected, its lease has no deadline. A process
that hangs without closing its connection keeps its task, workspace lock and slot until you Release or cancel it. Approving a
new workflow version cancels the work still open under the old one; the approval screen lists it first, and it is never
rerun. Accepting partial work after an interruption (`Accept partial result`) needs only the operator credential, not the
passphrase; the task is then Done and shows up in the phase review with a note.

Text that an agent writes for you to decide on (validator commands, titles, risky-action text, result summaries) is
refused if it contains escape, carriage-return, text-direction or zero-width characters, and stored text is shown with
such characters spelled out, for example `\u{202E}` for a text-direction override, so what you read is what is stored.
Progress lines, release reasons and artifact names are stored the same way. A read-only task whose workspace changed, or
cannot be checked, has its result reviewed like any other.

Waves compares the hook in your project with the one it installed. A hook that is missing, switched off
(`disableAllHooks`) or edited shows as not installed in `waves doctor`, `waves guard status` and as a red notice on
the Guard tab of the project (also on the Harnesses page). That is detection after the fact, not prevention: while a task is leased an
agent can still edit the file through the shell, and nothing alerts you until you look. The check covers only the
Waves hook entry and `disableAllHooks` in `.claude/settings.local.json`. It does not look at other hooks in that
file, its `env` setting, other settings files, or `.mcp.json`. Changes to the two connection files also show in execution diffs, even if git ignores them.

## Notes on an approval

- A note is written only by your own decision on the start or completion of a phase, with the passphrase that decision asks for.
  The operator token and a session without that passphrase cannot write a note, lease, guard and MCP credentials can neither
  write nor list them, and there is no MCP tool for it. You (a signed-in browser or the operator token) can list them. A note is stored as text for the agent; nothing in Waves reads it to decide anything, and
  it does not open the next phase.
- The text is checked like other agent text, shown with unsafe characters spelled out, and kept out of the audit log (the log
  holds its id and length). It is stored as plain text in the database and its backups.
- A program running as you that can write the database file directly could forge a note, as it could forge much else; this
  sits inside the boundary this page calls not defended. The agent sees the note's label, which says it is a note and not an
  approval, but it cannot prove who wrote it.

## Messages to a running task

- Only the dashboard (a signed-in browser, also a phone) and the operator token can queue a message. Lease, guard and MCP
  credentials cannot, and there is no MCP tool for it. A message has no connection to approvals: it is stored as text for the
  agent, nothing in Waves reads it, and a phase, workflow or risky action still moves only with your passphrase.
- Text goes through the same check as other agent text (no control, direction or zero-width characters), is shown with such
  characters spelled out, and is limited in length and number. The audit log records every message sent (its id and length, never its text) and, up to 30 a
  minute per execution, its delivery and confirmation; the message list on the execution page is the authoritative state.
  Message text is stored as plain text in the database and its backups, like task text. "Confirmed by the agent" is the agent's
  own claim: it proves nothing about who read the message or whether the model acted on it.
- A signed-in browser does not ask for the passphrase again to send a message, as it does not to cancel or retry work. Anyone
  who holds your open dashboard session (a phone left unlocked included) can therefore steer a running agent, which acts with
  your permissions. Sign out browsers you no longer use under **Signed-in browsers** in Settings.
- An agent cannot tell who wrote a message. The text names the dashboard or the command line, but the same process
  that holds the operator token, or the guard token, can queue or take messages, so treat it as a hint, never as proof.

## Not defended

**A process running as your user with unrestricted file or `ptrace` access can
tamper with Waves directly**. It can replace the `waves` binary (the guard hook is that binary; `waves update --from`
does the same with a file of its choosing), edit the database, read process memory, read the token files, or log
keystrokes, including the passphrase. The audit chain can detect some of that after the fact; Waves does not
prevent it.

Also: whoever can run `waves` as your user in a terminal can reset the passphrase without knowing the old one
(`waves auth passphrase --reset`). An agent with shell access can open a pseudo-terminal, so it counts. The reset is not
prevented. It is recorded in the audit log with the scope `local_offline` (never as a human action), the record
names the audit head it replaced the checkpoints at, and **Passphrase was reset** stays under Needs attention
until you acknowledge it on the Activity page. If you did not reset it yourself, treat every approval since then as
untrusted. Acknowledging clears every open security alert (this one, repeated wrong passphrases and bypass
attempts), so read them all first; the records themselves stay in the audit log.

Practical consequences:

- Do not store the approval passphrase on the machine. Type it; do not put it in files, environment variables or
  shell history.
- Agents run with your permissions. If you need stronger isolation, run the agent under a separate OS account
  or in a container or VM, and keep Waves and its folders outside the agent's reach.
- Waves does not defend against another local user with root, or against malware on your account.
- The hook that carries a message prints what the service on the configured port answers. If Waves is stopped and another local account takes that port, it can put text into the agent's context; that is the same boundary as above.
- The guard token (a file only your user can read) lets a process on your account read a queued message and mark it delivered, so the real agent never sees it. It does not let that process approve anything.

## Where secrets and data live

| Item | Location | Notes |
|---|---|---|
| Operator and guard tokens | `~/.config/waves/*.token` | mode 600; refused if group or other can read them |
| Passphrase | database | argon2id hash only |
| Database, diffs, backups | `~/.local/share/waves` | contains project names, paths and task text |
| Logs | `~/.local/state/waves` | secrets are never logged; logs can contain agent output |

Treat backups like the database. Do not commit or share them without reviewing them.
Only restore a backup you made yourself: restore needs no passphrase, and it replaces the passphrase,
approvals and audit log with the file's content. A restore is recorded as `local_offline` and listed under Needs
attention until you acknowledge it, but it is not prevented.

## Reporting a problem

Open an issue on the project's GitHub page. For a security problem, do not include tokens, the database or
logs in the report.
