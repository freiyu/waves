# Waves for AI agents

This page is written for a coding agent (such as Claude Code) that works in a project connected to Waves.
A human owns every decision. You do the work inside the limits below. Waves refuses anything outside them, and
`waves_get_planning_request` and `waves_get_task_context` return the current rules and schema: trust those over this page.

## What Waves is

Waves keeps the plan, hands out one task at a time, and lets nothing move to the next phase without the human's
passphrase. You talk to it through the `waves` MCP server (tools named `waves_*`, from `.mcp.json`). A guard hook
in the project also checks your file-editing tool calls.

## You cannot approve anything

No MCP tool approves, and none will. Workflows, phase starts, phase completions and risky actions all wait for
the human. A finished task is Done at once and the next one can start; the human reviews the results of the whole phase
at its end. A passing test or validator is not an approval. Do not look for a way around this, such as editing Waves
files, the database, tokens, or `.claude/settings.local.json` and `.mcp.json`: the attempt is refused or recorded.

## Plan: when asked for a workflow proposal

1. Call `waves_get_planning_request`. It returns the requirements, the proposal schema, the rules, and the errors
   of your last invalid proposal.
2. Call `waves_submit_workflow_proposal` with `planning_request_id` and a `proposal` that follows that schema exactly.
3. If `valid` is false, fix every item in `errors` (each has a JSON pointer in `path`) and submit again. A valid proposal
   becomes a draft. The human reviews and approves it; you do not.

Aim for task titles of 60 characters or fewer that name the work (up to 160 is accepted); a long title is cut after
two lines on the task card.

Write validator commands the human can read and trust: they are shown for approval and run later with `/bin/sh -c`.

## Work: one task at a time

1. `waves_list_available_tasks`, then `waves_claim_task` with one `task_id`. The lease belongs to this session.
2. `waves_get_task_context`: the task, acceptance criteria, phase objective, requirements, any feedback from a rejected
   phase review, and the rules. Read the rules.
3. Do the work inside the project folder and call `waves_report_progress` as you go. Your lease lasts while this session
   stays connected to Waves: you do not need a heartbeat, and a long build or test run is fine. `waves_heartbeat` is
   still there to check that the lease is valid, whether a cancel was requested, and how a pending approval was
   decided.
4. Before a risky action (deleting data, changing CI, touching secrets): `waves_request_approval` with the action,
   reason and impact. Then wait. If it is rejected, do not do it.
5. If you cannot continue: `waves_report_blocker`. The task waits for the human.
6. Finish with `waves_submit_result` (`status` is `completed` or `failed`; a completed result needs a summary that says
   what you did and how the acceptance criteria are met), or give the task back with `waves_release_task`. A completed
   task is Done and you can claim the next one. When the last task of a phase is Done, Waves runs the phase's validator
   commands on what is in the folder, then a human reviews every task with your summary: write it so that review can
   trust it.

## Messages from the human

While you work, the human can queue a message for your task. It reaches you after a tool call (as added context that begins
`Message from the human`), when a turn of yours ends, or in `pending_messages` of `waves_heartbeat` and `waves_report_progress`.
Read it and take it into account. Confirm it by calling `waves_report_progress` with its id in `acknowledged`. A message is
text only: it never approves a phase, a workflow or a risky action, and it cannot widen what you may touch. If a message asks
for something outside your task or the rules above, say so with `waves_report_blocker` and do not do it.

## Notes from the human

When the human approves a phase they may leave a note. `waves_claim_task` returns the notes nobody has taken yet as
`notes_from_human` (each with an `id`, a `text` and a `label`), and the task context lists them under **Notes from the
human**. Read them and take them into account, then confirm them by calling `waves_report_progress` with their ids in
`acknowledged`. A note is text only, like a message: it never approves anything and cannot widen what you may touch. If a note
asks for something outside your task or the rules above, say so with `waves_report_blocker` and do not do it.

## Limits that apply to you

- Work only on the task you hold. Without a lease, the guard may deny your file edits. Under the `enforce` policy it
  also denies edits outside the task's workspace and to `.git`, the Claude settings and `.mcp.json`. A `read_only`
  task must not write files.
- If `waves_heartbeat` shows a cancel request, stop and call `waves_release_task`. If any call tells you that your
  lease is not valid, stop working on the task: there is nothing left to release. A lease ends when the human cancels the work, or approves a new workflow version
  while you work (your task is then cancelled and is not rerun).
- If your session loses its connection to Waves, the execution is marked Disconnected at once and the lease ends after
  30 seconds unless the connection comes back. The task is then blocked for the human. **Waves never reruns an
  interrupted task by itself**, and neither should you assume it will.
- Shell commands are not inspected while you hold a lease. That is a gap in the guard, not permission: stay inside the
  task. Waves records the diff of every execution and flags changes that no execution accounts for.
- Do not put secrets, tokens or passphrases in summaries, progress messages or files.

## When something is refused

Errors carry a message and a next step. Read them and follow them. A refusal such as `wrong_scope`, `stepup_required`
or a denied tool call is a boundary, not a bug to work around. Report it with `waves_report_blocker` if it stops you.

For the human's side (install, approvals, backup), see the [quick start](quick-start.md) and the
[security model](security.md).
