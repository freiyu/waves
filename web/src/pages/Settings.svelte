<script lang="ts">
  import { toast } from 'svelte-sonner';
  import { app } from '../lib/app.svelte';
  import { resource } from '../lib/resource.svelte';
  import { ago, bytes } from '../lib/format';
  import { ApiError } from '../api/client';
  import type { Settings } from '../api/models';
  import PageHead from '../lib/PageHead.svelte';
  import Panel from '../lib/Panel.svelte';
  import Note from '../lib/Note.svelte';
  import Btn from '../lib/Btn.svelte';
  import View from '../lib/View.svelte';
  import StepUpDialog from '../lib/StepUpDialog.svelte';
  import LanPanel from '../lib/LanPanel.svelte';
  import Table from '../lib/Table.svelte';
  import type { Column } from '../lib/table';
  import type { SessionEntry } from '../api/models';
  import Confirm from '../lib/Confirm.svelte';
  import { visible } from '../lib/text';

  const a = app();
  const res = resource(() => a.api.settings());
  type Key = 'heartbeat_interval_s' | 'log_retention_days' | 'elevation_window_min' | 'max_concurrent' | 'waiting_max_h';
  let draft = $state<Partial<Record<Key, number>>>({});
  let error = $state('');
  let locked = $state<null | { key: 'elevation_window_min' | 'max_concurrent' | 'waiting_max_h'; label: string; value: number }>(null);

  const val = (s: Settings, k: Key) => draft[k] ?? s[k];

  const NAME: Record<Key, string> = { heartbeat_interval_s: 'Heartbeat interval', log_retention_days: 'Log retention', elevation_window_min: 'Elevation window', max_concurrent: 'Concurrent executions', waiting_max_h: 'Longest wait' };
  async function save(k: Key) {
    error = '';
    try {
      res.set(await a.api.patchSettings({ [k]: draft[k] }));
      delete draft[k];
      toast.success(`${NAME[k]} saved`);
    } catch (x) {
      error = x instanceof ApiError ? `${x.message} ${x.nextStep}` : String(x);
    }
  }
  // Browsers that are signed in: this one, and any phone that paired over the network.
  const sessions = resource(() => a.api.sessions());
  let signing = $state<SessionEntry | null>(null);
  async function signOutOf(e: SessionEntry) {
    if (e.current) {
      signing = null;
      await a.signOut(); // ends this session and shows the signed-out page
      return;
    }
    await a.api.revokeSession(e.ref);
    signing = null;
    toast.success(`${visible(e.device)} signed out`);
    await sessions.reload();
  }
  const sessionCols: Column<SessionEntry>[] = [
    { key: 'device', label: 'Browser', sort: (r) => r.device, text: (r) => visible(r.device) + (r.current ? ' (this one)' : '') },
    { key: 'via', label: 'Came in', text: (r) => (r.via === 'lan' ? 'Over the network' : 'On this computer') },
    { key: 'seen', label: 'Last active', sort: (r) => r.last_seen_at ?? r.created_at, text: (r) => (r.last_seen_at ? ago(r.last_seen_at) : '—') },
    { key: 'since', label: 'Signed in', sort: (r) => r.created_at, text: (r) => ago(r.created_at) },
    { key: 'act', label: '', cell: signCell },
  ];
  let backing = $state(false);
  async function doBackup() {
    backing = true;
    try {
      const b = await a.api.backup();
      toast.success(`Backup written, ${bytes(b.bytes)}`);
      await res.reload();
    } catch (x) {
      toast.error(x instanceof ApiError ? x.message : String(x));
    } finally {
      backing = false;
    }
  }
</script>

{#snippet number(s: Settings, k: Key, label: string, unit: string)}
  <label class="sr-only" for="set-{k}">{label}</label>
  <input id="set-{k}" type="number" class="field w-24" value={val(s, k)} oninput={(e) => { const v = e.currentTarget.value; if (v === '') delete draft[k]; else draft[k] = Number(v); }} />
  <span class="muted">{unit}</span>
  <Btn sm disabled={draft[k] === undefined || draft[k] === s[k]} onclick={() => save(k)}>Save</Btn>
{/snippet}

{#snippet signCell(r: SessionEntry)}
  <Btn sm onclick={() => (signing = r)}>{r.current ? 'Sign out here' : 'Sign out'}</Btn>
{/snippet}

<PageHead title="Settings" />
<View {res} label="settings">
  {#snippet children(s)}
    {#if error}<Note kind="dng" icon="fail" role="alert">{error}</Note>{/if}
    <Panel title="Security">
      <div class="list-row"><div class="lbl-col"><b>Approval passphrase</b><div class="small muted">Set on a terminal. {s.passphrase_set ? 'It is set.' : 'It is not set yet.'} Rotate with <span class="mono">waves auth passphrase</span>.</div></div></div>
      <div class="list-row"><div class="lbl-col"><b>Elevation window</b><div class="small muted">How long an elevation lasts. It covers locked settings and the Workflow, Result and Risky action approvals. Phase gates always ask.</div></div>
        <span class="value">{s.elevation_window_min} min</span>
        <Btn sm lock onclick={() => (locked = { key: 'elevation_window_min', label: 'Elevation window (minutes)', value: s.elevation_window_min })}>Edit with passphrase</Btn></div>
    </Panel>
    <LanPanel {s} onchange={(n) => { res.set(n); void sessions.reload(); }} />
    <Panel title="Signed-in browsers">
      <View res={sessions} label="signed-in browsers">
        {#snippet children(l)}
          <Table label="Signed-in browsers" rows={l.items} columns={sessionCols} rowKey={(r) => r.ref} initialSort={{ key: 'seen', dir: 'desc' }} />
        {/snippet}
      </View>
    </Panel>
    <Panel title="Execution">
      <div class="list-row"><div class="lbl-col"><b>Concurrent executions</b><div class="small muted">Global limit {s.max_concurrent} of hard cap {s.hard_cap}. One code-changing execution per workspace.</div></div>
        <span class="value">{s.max_concurrent}</span>
        <Btn sm lock onclick={() => (locked = { key: 'max_concurrent', label: `Concurrent executions (1 to ${s.hard_cap})`, value: s.max_concurrent })}>Edit with passphrase</Btn></div>
      <div class="list-row"><div class="lbl-col"><b>Heartbeat interval</b><div class="small muted">Only for an agent session that holds no connection to Waves: it reports every {s.heartbeat_interval_s} s, and missed beats move its execution to Disconnected. A connected session keeps its lease without it.</div></div>{@render number(s, 'heartbeat_interval_s', 'Heartbeat interval', 's')}</div>
      <div class="list-row"><div class="lbl-col"><b>Longest wait for instruction</b><div class="small muted">A harness without a connection to Waves may wait up to {s.waiting_max_h} h for your answer. After that its lease ends and the task needs your decision. A connected session waits without a limit.</div></div>
        <span class="value">{s.waiting_max_h}</span>
        <Btn sm lock onclick={() => (locked = { key: 'waiting_max_h', label: 'Longest wait (1 to 72 hours)', value: s.waiting_max_h })}>Edit with passphrase</Btn></div>
    </Panel>
    <Panel title="Data">
      <div class="list-row"><div class="lbl-col"><b>Log retention</b><div class="small muted">Execution logs are kept {s.log_retention_days} days, {s.log_max_mb} MB each. Audit records are kept.</div></div>{@render number(s, 'log_retention_days', 'Log retention', 'days')}</div>
      <div class="list-row"><div class="lbl-col"><b>Backup</b><div class="small muted">{s.last_backup_at ? `Last backup ${ago(s.last_backup_at)} · ${bytes(s.last_backup_bytes ?? 0)}` : 'No backup yet.'}</div></div><Btn disabled={backing} onclick={doBackup}>{backing ? 'Backing up…' : 'Back up now'}</Btn></div>
      <div class="list-row"><div class="lbl-col"><b>Restore</b><div class="small muted">Offline only. Stop the service, then run <span class="mono">waves restore</span> in a terminal.</div></div><span class="muted small">Not available here</span></div>
    </Panel>
    {#if signing}
      {@const e = signing}
      <Confirm title={e.current ? 'Sign out of this browser' : `Sign out ${visible(e.device)}`} confirm="Sign out" kind="dng" onconfirm={() => signOutOf(e)} oncancel={() => (signing = null)}>
        <p>{e.current ? 'You will have to sign in again with a link from the terminal: waves open.' : 'That browser loses access at once. It needs a new sign-in link to come back: waves open, or Pair phone.'}</p>
      </Confirm>
    {/if}
    {#if locked}
      {@const l = locked}
      <StepUpDialog
        title={'Change ' + l.label.split(' (')[0]!.toLowerCase()}
        kicker="Changing this needs your passphrase"
        confirm="Save"
        done="Saved"
        incomplete={!Number.isFinite(draft[l.key] ?? l.value)}
        needPassphrase={!a.elevationFor()}
        onconfirm={async (p) => {
          const key = l.key; // `l` follows `locked`, which is cleared below
          res.set(await a.runElevated(p, (secret) => a.api.patchSettings({ [key]: draft[key] ?? l.value }, secret)));
          delete draft[key];
          locked = null;
          toast.success(`${NAME[key]} saved`);
        }}
        oncancel={() => { delete draft[l.key]; locked = null; }}
      >
        {#snippet extra()}
          <div><label class="lbl" for="lk-val">{l.label}</label><input id="lk-val" class="field w-32" type="number" value={draft[l.key] ?? l.value} oninput={(e) => (draft[l.key] = e.currentTarget.value === '' ? NaN : Number(e.currentTarget.value))} /></div>
        {/snippet}
      </StepUpDialog>
    {/if}
  {/snippet}
</View>
