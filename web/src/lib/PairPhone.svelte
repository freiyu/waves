<script lang="ts">
  // Pair phone from the Overview: with LAN access running it asks for the passphrase and shows the QR code, the same
  // flow as Settings. Without it, it says what is missing and takes you to the Network panel. Nothing here approves anything.
  import { toast } from 'svelte-sonner';
  import { app } from './app.svelte';
  import { resource } from './resource.svelte';
  import { go } from './router.svelte';
  import type { Pairing } from '../api/models';
  import Btn from './Btn.svelte';
  import Confirm from './Confirm.svelte';
  import StepUpDialog from './StepUpDialog.svelte';
  import PairDialog from './PairDialog.svelte';

  const a = app();
  const res = resource(() => a.api.settings());
  let step = $state<'' | 'pair' | 'info'>('');
  let device = $state('');
  let pairing = $state<Pairing | null>(null);

  async function confirm(p: string) {
    pairing = await a.runElevated(p, (secret) => a.api.pair(secret, device.trim() || undefined));
    step = '';
  }
</script>

<Btn lock disabled={!res.data && !res.error} onclick={() => { device = ''; if (!res.data) { res.reload(); toast.error('Could not read the network settings', { description: 'Try again in a moment.' }); return; } step = res.data.lan_active ? 'pair' : 'info'; }}>Pair phone</Btn>

{#if step === 'pair'}
  <StepUpDialog title="Pair a phone" kicker="Needs your passphrase" confirm="Make link" done="" needPassphrase={!a.elevationFor()} onconfirm={confirm} oncancel={() => (step = '')}>
    {#snippet extra()}
      <div><label class="lbl" for="pairphone-device">Name for this phone (optional)</label><input id="pairphone-device" class="field w-full" bind:value={device} maxlength="60" placeholder="Pixel 8" autocomplete="off" /></div>
      <p class="small muted">Makes a one-time link and QR code, valid for 60 seconds. The phone signs in as a browser. Phase approvals still ask for your passphrase there.</p>
    {/snippet}
  </StepUpDialog>
{:else if step === 'info'}
  <Confirm title="LAN access is not running" confirm="Open Settings" oncancel={() => (step = '')} onconfirm={async () => { step = ''; go('/settings'); }}>
    {#if res.data?.lan_restart_required}
      <p>LAN access is saved, but Waves is not listening on the network yet. Run <span class="mono">waves restart</span> in a terminal. A restart interrupts running executions, and an interrupted task is never run again by itself. Then press Pair phone again.</p>
    {:else if res.data?.lan_enabled}
      <p>LAN access is on, but this computer has no network interface with {res.data.lan_host}. Change the address in Settings, under Network.</p>
    {:else}
      <p>A phone can reach Waves only after LAN access is on. Turn it on in Settings, under Network (it asks for your passphrase), then run <span class="mono">waves restart</span> in a terminal. Then press Pair phone again.</p>
    {/if}
  </Confirm>
{/if}
{#if pairing}
  <PairDialog {pairing} oncancel={() => (pairing = null)} />
{/if}
