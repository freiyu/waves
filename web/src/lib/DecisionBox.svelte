<script lang="ts">
  import { visible, hasHidden } from './text';
  // Approve and reject controls for one approval. The decision itself is made by
  // the service; this component only gathers the input and the passphrase.
  import { app } from './app.svelte';
  import type { ApprovalDetail } from '../api/models';
  import { shellData } from './shell';
  import { sendDecision, NOTE_GATES, NOTE_MAX } from './decide';
  import Btn from './Btn.svelte';
  import Note from './Note.svelte';
  import { plural } from './format';
  import StepUpDialog from './StepUpDialog.svelte';

  // `start` opens the confirmation straight away (an icon action in a table or on the Graph); `oncancel` then closes the flow.
  interface Props { approval: ApprovalDetail; overrideRequired?: boolean; ondecided: (a: ApprovalDetail) => void; start?: 'approve' | 'reject'; oncancel?: () => void }
  let { approval, overrideRequired = false, ondecided, start, oncancel }: Props = $props();
  const a = app();
  const sd = shellData();
  const blocked = $derived(sd.status.data?.audit.state === 'broken');

  // svelte-ignore state_referenced_locally
  let mode = $state<null | 'approve' | 'reject'>(start ?? null);
  let override = $state('');
  let feedback = $state('');
  let note = $state('');

  const canNote = $derived(NOTE_GATES.includes(approval.category));
  const noteTrim = $derived(note.trim());
  const noteBad = $derived(hasHidden(note) || [...noteTrim].length > NOTE_MAX);
  const gate = $derived(approval.reject_needs_stepup); // the service says whether rejecting needs the passphrase
  const covered = $derived(!!a.elevationFor(approval));
  const needPass = $derived(mode === 'approve' ? !covered : gate && !covered);
  const canApprove = $derived(approval.allowed_decisions.includes('approve') && a.state.session?.passphrase_set !== false);
  const facts = $derived([
    { label: 'Action', value: approval.action },
    { label: 'Project', value: approval.project_name },
    { label: 'Subject', value: approval.subject },
    ...approval.facts, // everything the approval carries, including what the agent wrote: the human decides on the whole of it
    { label: 'Requested by', value: approval.requested_by },
    { label: 'Impact', value: approval.impact },
    ...(approval.will_cancel?.length && mode === 'approve' ? [{ label: 'Cancels', value: `${approval.will_cancel.length} ${approval.will_cancel.length === 1 ? 'task' : 'tasks'}: ` + approval.will_cancel.map((w) => w.task_code + (w.execution_id ? ' (running)' : '')).join(', ') }] : []),
    ...(overrideRequired && mode === 'approve' ? [{ label: 'Override reason', value: override.trim() }] : []),
    ...(canNote && mode === 'approve' && noteTrim ? [{ label: 'Note for the agent', value: noteTrim }] : []),
  ]);

  async function confirm(pass: string) {
    const res = await sendDecision(a, approval, { mode: mode!, passphrase: pass, needPass, feedback, override: overrideRequired ? override : undefined, note: canNote && mode === 'approve' ? note : undefined });
    mode = null;
    override = feedback = note = '';
    ondecided(res);
  }
</script>

{#if approval.state === 'pending' && !start}
  <div class="stack">
    {#if overrideRequired}
      <div>
        <label class="lbl" for="override">Override reason (required to approve with a failed validator)</label>
        <textarea id="override" class="field" bind:value={override}></textarea>
      </div>
    {/if}
    <div class="row wrap">
      <Btn kind="pri" lock disabled={blocked || !canApprove || (overrideRequired && !override.trim())} onclick={() => (mode = 'approve')}>Approve</Btn>
      <Btn kind="dng" lock={gate && !covered} disabled={blocked || !approval.allowed_decisions.includes('reject')} onclick={() => (mode = 'reject')}>Reject with feedback</Btn>
    </div>
    <div class="muted">
      {#if blocked}Approvals are blocked until the audit chain break is acknowledged on the Activity page.
      {:else}{approval.step_up === 'every_time' ? 'Approving and rejecting ask for your passphrase, every time.' : covered ? 'Your unlocked window covers this decision.' : gate ? 'Approving and rejecting ask for your passphrase.' : 'Approving asks for your passphrase. Rejecting does not.'}{/if}
      {#if a.state.session?.passphrase_set === false} The passphrase is not set yet: run waves setup.{/if}
    </div>
  </div>
{/if}

{#if mode}
  <StepUpDialog
    title={mode === 'approve' ? `Approve ${approval.category_label}` : `Reject ${approval.category_label}`}
    kicker={needPass ? 'Approval requires your passphrase' : 'Confirm your decision'}
    {facts}
    confirm={mode === 'approve' ? 'Approve' : 'Reject'}
    done={mode === 'approve' ? 'Approved' : 'Rejected'}
    danger={mode === 'reject'}
    needPassphrase={needPass}
    nopass={covered ? undefined : 'No passphrase is needed to reject this item.'}
    incomplete={(mode === 'reject' && !feedback.trim()) || (mode === 'approve' && overrideRequired && !override.trim()) || (mode === 'approve' && canNote && noteBad)}
    onconfirm={confirm}
    oncancel={() => { mode = null; oncancel?.(); }}
  >
    {#snippet extra()}
      {#if start && mode === 'approve' && overrideRequired}
        <div><label class="lbl" for="override-q">Override reason (required: a validator failed)</label><textarea id="override-q" class="field" bind:value={override}></textarea></div>
      {/if}
      {#if mode === 'approve' && canNote}
        <div>
          <label class="lbl" for="note-q">Note for the agent (optional)</label>
          <textarea id="note-q" class="field" rows="2" bind:value={note} placeholder="For example: keep the handler small in the next phase."></textarea>
          <div class="small muted pt-1">It waits until the agent claims its next task and reaches it then. It is a note, not an approval, and it does not wake an agent that is idle.</div>
          {#if noteBad}<div class="small" role="alert">{hasHidden(note) ? 'The note holds hidden characters. Delete them or retype the text.' : `The note is ${[...noteTrim].length - NOTE_MAX} characters too long.`}</div>{/if}
        </div>
      {/if}
      {#if mode === 'reject'}
        <div><label class="lbl" for="feedback">Feedback (required)</label><textarea id="feedback" class="field" bind:value={feedback}></textarea></div>
      {/if}
      {#if approval.commands.length}
        <div class="small muted">Commands this approval fixes:</div>
        <pre class="cli">{visible(approval.commands.join('\n'))}</pre>
        {#if hasHidden(approval.commands.join('\n'))}<div class="muted">Hidden characters are shown as \u{'{'}code{'}'}. They were not typed by you; check the command before you approve.</div>{/if}
      {/if}
    {/snippet}
  </StepUpDialog>
{/if}
