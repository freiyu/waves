<script lang="ts">
  // Messages the human queues for a running execution, and what became of each. A message is text for the agent, never an
  // approval. "Delivered" means Waves handed it over; only "Confirmed" means the agent said it took it.
    import { app } from './app.svelte';
  import { resource } from './resource.svelte';
  import { ApiError } from '../api/client';
  import { clock, plural } from './format';
  import { visible, hasHidden } from './text';
  import type { ExecutionDetail, ExecutionMessage } from '../api/models';
  import Panel from './Panel.svelte';
  import Note from './Note.svelte';
  import Btn from './Btn.svelte';

  let { e }: { e: ExecutionDetail } = $props();
  const a = app();
  const MAX = 2000;
  const RECENT = 1;
  // The states in which the service refuses a message (it mirrors the closed list in the service).
  const ENDED = ['completed', 'failed', 'cancelled', 'interrupted'];

  // Plain strings, so a reloaded execution object with the same ids does not make the loaders run again.
  const id = $derived(e.id);
  const pid = $derived(e.project_id);
  const list = resource(() => a.api.x.messages(id), ['execution.changed']);
  const guard = resource(() => a.api.guard(pid));
  let text = $state('');
  let sending = $state(false);
  let failure = $state('');
  let queuedNotice = $state('');
  let box: HTMLTextAreaElement | undefined = $state();
  let all = $state(false);

  const ended = $derived(ENDED.includes(e.state));
  const trimmed = $derived(text.trim());
  const left = $derived(MAX - [...trimmed].length); // the service counts the trimmed text
  const hidden = $derived(hasHidden(text));
  const items = $derived(list.data?.items ?? []);
  // Newest last, like a conversation. The page is mostly for the log, so older messages fold away.
  const shown = $derived(all ? items : items.slice(-RECENT));
  const queued = $derived(items.filter((m) => m.state === 'queued').length);
  const noHook = $derived(!!guard.data && !guard.data.waiting_hooks);
  const canSend = $derived(!sending && !!trimmed && left >= 0 && !hidden);
  const counterNote = $derived(left < 0 ? `${plural(-left, 'character')} too many` : left <= 100 ? `${plural(left, 'character')} left` : '');

  const LABEL: Record<ExecutionMessage['state'], string> = {
    queued: 'Queued',
    delivered: 'Delivered, not confirmed',
    acknowledged: 'Confirmed by the agent',
    expired: 'Not delivered',
  };
  const hint = (m: ExecutionMessage) =>
    m.state === 'queued' ? (noHook ? 'Waits for the agent’s next progress report.' : 'Waits for the agent’s next tool call or next stop.') : m.state === 'expired' ? 'The execution ended first.' : '';
  const sender = (m: ExecutionMessage) => (m.created_by.startsWith('session:') ? 'Dashboard' : 'Command line');

  async function send() {
    if (!canSend) return;
    sending = true;
    failure = '';
    queuedNotice = '';
    try {
      await a.api.x.sendMessage(id, trimmed);
      text = '';
      queuedNotice = 'Message queued.';
      await list.reload();
      if (!matchMedia('(pointer: coarse)').matches) box?.focus(); // on a phone this would reopen the keyboard
    } catch (x) {
      failure = x instanceof ApiError ? `${x.message} ${x.nextStep}`.trim() : String(x);
    } finally {
      sending = false;
    }
  }
</script>

{#if !ended || items.length}
  <Panel title="Message to the agent">
    <div class="pb stack msgs" data-testid="messages">
      {#if ended}
        <p class="small muted">This execution has ended, so it takes no more messages.{#if trimmed} Your unsent text was not queued.{/if}</p>
        {#if trimmed}<p class="msgtext mono small">{visible(text)}</p>{/if}
      {:else}
        <form onsubmit={(ev) => { ev.preventDefault(); void send(); }} class="stack">
          <div>
            <label class="lbl" for="msg-text">What should the agent do or know?</label>
            <textarea
              id="msg-text"
              class="field"
              rows="2"
              bind:this={box}
              bind:value={text}
              placeholder="For example: use the existing retry helper, do not add a new one."
              aria-describedby="msg-help"
              aria-keyshortcuts="Control+Enter Meta+Enter"
              onkeydown={(ev) => { if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); void send(); } }}
            ></textarea>
            <div class="flex justify-between gap-3 pt-1 small muted">
              <span id="msg-help">A message is not an approval. Phase approvals stay with you and your passphrase.</span>
              <span class="shrink-0 whitespace-nowrap" aria-hidden="true">{left < 0 ? `${plural(-left, 'character')} too many` : `${plural(left, 'character')} left`}</span>
            </div>
            <span class="sr-only" role="status">{counterNote}</span>
          </div>
          {#if hidden}
            <Note kind="warn" role="alert">The text holds hidden characters (control, direction or zero-width). They are shown below as codes like {'\\u{200B}'}. Delete them or retype the text.</Note>
            <p class="msgtext mono small">{visible(text)}</p>
          {/if}
          {#if failure}<Note kind="dng" role="alert">{failure}</Note>{/if}
          <div class="sendrow">
            <Btn kind="info" type="submit" disabled={!canSend}>{sending ? 'Sending…' : 'Send message'}</Btn>
            {#if queued}<span class="small muted">{queued} queued</span>{/if}
            <span class="small muted keyhint">Ctrl+Enter sends</span>
          </div>
          <span class="sr-only" role="status">{queuedNotice}</span>
        </form>
        {#if e.waiting_since}
          <Note kind="info"><b>The agent is waiting for instruction.</b> A message does not wake it: it arrives with the agent’s next tool call or next stop. To start it, type in the agent’s own session.</Note>
        {:else if e.state === 'disconnected'}
          <Note kind="warn">The agent is disconnected. If it reconnects, it sees the queued messages.</Note>
        {:else if e.state === 'queued' || e.state === 'starting'}
          <Note kind="neu">The agent has not started yet. Messages wait until it does.</Note>
        {:else if e.state === 'paused'}
          <Note kind="neu">This execution is paused. Messages wait until it runs again.</Note>
        {:else if e.state === 'waiting_approval'}
          <Note kind="neu">The agent waits for an approval. Messages wait until it continues.</Note>
        {/if}
        {#if guard.error}
          <Note kind="neu">Waves could not check whether this connection carries messages. {guard.error.message}</Note>
        {:else if noHook}
          <Note kind="warn"><b>This connection has no hook that carries messages.</b> The agent sees a message only when it next reports progress. Connect the project again in Harnesses to add the hook.</Note>
        {/if}
      {/if}
      {#if list.error}
        <Note kind="dng" role="alert">The message list did not load. {list.error.message} {list.error.nextStep}</Note>
      {:else if items.length}
        <ul class="msglist" aria-label="Messages sent to this execution">
          {#each shown as m (m.id)}
            <li data-state={m.state}>
              <div class="flex items-baseline justify-between gap-3"><span class="tag">{LABEL[m.state]}</span><span class="mono muted small">{sender(m)} · {clock(m.created_at)}</span></div>
              <p class="msgtext">{visible(m.text)}</p>
              {#if hint(m)}<div class="small muted">{hint(m)}</div>{/if}
            </li>
          {/each}
        </ul>
        {#if items.length > RECENT}<div><Btn sm onclick={() => (all = !all)}>{all ? 'Show latest only' : `Show ${items.length - RECENT} earlier`}</Btn></div>{/if}
      {:else if !ended && !list.loading}
        <p class="small muted">Nothing sent yet.</p>
      {/if}
    </div>
  </Panel>
{/if}
