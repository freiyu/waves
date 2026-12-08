<script lang="ts">
  // Notes the human wrote when approving a phase, and what became of each. A note is text for the agent, never an approval.
  // "Delivered" means Waves handed it over with a claim; only "Confirmed" means the agent said it took it.
  import { app } from './app.svelte';
  import { resource } from './resource.svelte';
  import { ago, plural } from './format';
  import { visible } from './text';
  import type { ApprovalNote } from '../api/models';
  import Panel from './Panel.svelte';
  import Note from './Note.svelte';
  import Btn from './Btn.svelte';

  let { projectId }: { projectId: string } = $props();
  const a = app();
  const RECENT = 3;
  const pid = $derived(projectId);
  const list = resource(() => a.api.x.notes(pid), ['project.changed']);
  let all = $state(false);

  const items = $derived(list.data?.items ?? []);
  // Newest first: the note that still waits is the one that matters.
  const ordered = $derived([...items].reverse());
  const shown = $derived(all ? ordered : ordered.slice(0, RECENT));
  const LABEL: Record<ApprovalNote['state'], string> = {
    queued: 'Queued',
    delivered: 'Delivered, not confirmed',
    acknowledged: 'Confirmed by the agent',
    expired: 'Not delivered',
  };
  const newestQueued = $derived(ordered.find((n) => n.state === 'queued')?.id);
  const hint = (n: ApprovalNote) =>
    n.state === 'queued' ? (n.id === newestQueued ? 'Waits for the agent’s next claim. An idle agent is not woken: type in its own session.' : '') : n.state === 'delivered' ? 'Handed to the agent with a claim. It has not confirmed it.' : n.state === 'expired' ? 'The workflow was replaced first.' : '';
  const gate = (n: ApprovalNote) => (n.gate === 'start' ? 'Start' : 'Completion');
</script>

{#if items.length || list.error}
  <Panel title="Notes for the agent" cls="quiet">
    <div class="pb stack" data-testid="phase-notes">
      {#if list.error}<Note kind="dng" role="alert">The notes did not load. {list.error.message} {list.error.nextStep}</Note>{/if}
      <ul class="msglist" aria-label="Notes written when approving a phase">
        {#each shown as n (n.id)}
          <li data-state={n.state}>
            <div class="flex items-baseline justify-between gap-3"><span class="tag">{LABEL[n.state]}</span><span class="mono muted small" title={n.created_at}>{gate(n)} of {n.phase.toUpperCase()} approved · {ago(n.created_at)}</span></div>
            <p class="msgtext">{visible(n.text)}</p>
            {#if hint(n)}<div class="small muted">{hint(n)}</div>{/if}
          </li>
        {/each}
      </ul>
      {#if items.length > RECENT}<div><Btn sm onclick={() => (all = !all)}>{all ? 'Show latest only' : `Show ${plural(items.length - RECENT, 'earlier note')}`}</Btn></div>{/if}
    </div>
  </Panel>
{/if}
