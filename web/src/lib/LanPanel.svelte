<script lang="ts">
  // LAN access: the switch, the address, and Pair phone. Each needs a passphrase step-up (or an open elevation window).
  // Turning access off acts at once; turning it on or changing the address applies after a restart.
  // Nothing here can approve anything: a phone that signs in gets an ordinary session, and phase gates ask for the passphrase there too.
  import { toast } from 'svelte-sonner';
  import { app } from './app.svelte';
  import type { Settings, Pairing } from '../api/models';
  import Panel from './Panel.svelte';
  import Note from './Note.svelte';
  import Btn from './Btn.svelte';
  import StepUpDialog from './StepUpDialog.svelte';
  import PairDialog from './PairDialog.svelte';

  let { s, onchange }: { s: Settings; onchange: (s: Settings) => void } = $props();
  const a = app();

  let step = $state<null | 'on' | 'off' | 'address' | 'pair'>(null);
  let host = $state('');
  let device = $state('');
  let pairing = $state<Pairing | null>(null);

  const open = (k: 'on' | 'off' | 'address' | 'pair') => {
    host = s.lan_host;
    device = '';
    step = k;
  };
  const TITLE = { on: 'Turn on LAN access', off: 'Turn off LAN access', address: 'Change the LAN address', pair: 'Pair a phone' } as const;
  const CONFIRM = { on: 'Turn on', off: 'Turn off', address: 'Save', pair: 'Make link' } as const;
  // The pairing result is its own dialog, so it gets no success mark over it.
  const DONE = { on: 'Turned on', off: 'Turned off', address: 'Saved', pair: '' } as const;

  async function confirm(p: string) {
    const k = step!;
    if (k === 'pair') {
      pairing = await a.runElevated(p, (secret) => a.api.pair(secret, device.trim() || undefined));
      step = null;
      return;
    }
    const next = k === 'off' ? { lan_access: false } : k === 'address' ? { lan_host: host.trim() } : { lan_access: true, lan_host: host.trim() };
    const saved = await a.runElevated(p, (secret) => a.api.patchSettings(next, secret));
    onchange(saved);
    step = null;
    toast.success(k === 'off' ? 'LAN access is off' : saved.lan_restart_required ? 'LAN access saved. Restart Waves to apply it.' : 'LAN access saved');
  }
</script>

<Panel title="Network">
  <div class="list-row"><div class="lbl-col"><b>Listening on</b><div class="small muted"><span class="mono">{s.listen}</span> on this computer only{#if s.lan_enabled && s.lan_active && s.lan_listen}, and <span class="mono">https://{s.lan_listen}</span> on your network{/if}.</div></div></div>
  <div class="list-row"><div class="lbl-col"><b>LAN access</b><div class="small muted">Lets a phone or other device on the same network open this dashboard over HTTPS. Off by default. Agents and tokens never work over the network. Anyone on that network can reach the sign-in page; signing in needs a one-time link, and the certificate is made by Waves itself.</div></div>
    <span class="value" data-testid="lan-state">{s.lan_enabled ? (s.lan_active ? 'On' : 'On, not running') : 'Off'}</span>
    {#if s.lan_enabled}
      <Btn sm lock onclick={() => open('off')}>Turn off with passphrase</Btn>
    {:else}
      <Btn sm lock onclick={() => open('on')}>Turn on with passphrase</Btn>
    {/if}</div>
  {#if s.lan_enabled}
    <div class="list-row"><div class="lbl-col"><b>Address</b><div class="small muted">This computer's address on your network.</div></div>
      <span class="value mono" data-testid="lan-host">{s.lan_host}</span>
      <Btn sm lock onclick={() => open('address')}>Change with passphrase</Btn></div>
    <div class="list-row"><div class="lbl-col"><b>Phone pairing</b><div class="small muted">Makes a one-time link and QR code, valid for 60 seconds. The phone signs in as a browser. Phase approvals still ask for your passphrase there.</div></div>
      <Btn disabled={!s.lan_active} lock onclick={() => open('pair')}>Pair phone</Btn></div>
  {/if}
</Panel>
{#if !s.lan_enabled && s.lan_active}
  <Note kind="warn" role="status">LAN access is off. The network address refuses every request now, and closes for good after <span class="mono">waves restart</span>.</Note>
{:else if s.lan_restart_required}
  <Note kind="warn" role="status">The LAN setting is saved but not running yet. Restart Waves in a terminal to apply it: <span class="mono">waves restart</span></Note>
{:else if s.lan_enabled && !s.lan_active}
  <Note kind="warn" role="status">LAN access is on, but this computer has no network interface with {s.lan_host}, so only this computer can reach Waves. Change the address, or fix the network and run <span class="mono">waves restart</span>.</Note>
{/if}

{#if step}
  {@const k = step}
  <StepUpDialog
    title={TITLE[k]}
    kicker="Changing this needs your passphrase"
    confirm={CONFIRM[k]}
    done={DONE[k]}
    incomplete={(k === 'on' || k === 'address') && host.trim() === ''}
    needPassphrase={!a.elevationFor()}
    onconfirm={confirm}
    oncancel={() => (step = null)}
  >
    {#snippet extra()}
      {#if k === 'on' || k === 'address'}
        <div><label class="lbl" for="lan-host">Address of this computer on your network</label><input id="lan-host" class="field w-full mono" bind:value={host} placeholder="192.168.1.23" autocomplete="off" spellcheck="false" />
          <div class="small muted">Find it with <span class="mono">ip -4 addr</span>. It must be a private address (192.168.x.x, 10.x.x.x or 172.16–31.x.x). Waves will then answer on it over HTTPS with a certificate it makes itself. This takes effect after <span class="mono">waves restart</span>, and signs out any phone already paired.</div></div>
      {:else if k === 'off'}
        <p class="small">The network address stops answering at once, and every browser signed in over the network is signed out. Browsers on this computer stay signed in.</p>
      {:else}
        <div><label class="lbl" for="pair-device">Name for this phone (optional)</label><input id="pair-device" class="field w-full" bind:value={device} maxlength="60" placeholder="Pixel 8" autocomplete="off" /></div>
      {/if}
    {/snippet}
  </StepUpDialog>
{/if}
{#if pairing}
  <PairDialog {pairing} oncancel={() => (pairing = null)} />
{/if}
