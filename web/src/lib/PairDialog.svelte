<script lang="ts">
  import Modal from './Modal.svelte';
  // The result of "Pair phone": a QR code, the same link as text, and the certificate fingerprint to compare on the phone.
  // The link works once and for 60 seconds. The QR and link leave the page when they end, and the dialog's state is dropped when it closes.
  import type { Pairing } from '../api/models';
  import { qrPath } from './qr';
  import { copyText } from './copy';
  import Btn from './Btn.svelte';
  import Note from './Note.svelte';

  let { pairing, oncancel }: { pairing: Pairing; oncancel: () => void } = $props();
  const qr = $derived(qrPath(pairing.qr));
  const end = $derived(new Date(pairing.expires_at).getTime());
  // Counted against the service's expiry time, so a browser clock that is off by a minute shows the wrong number.
  const remaining = () => Math.max(0, Math.ceil((end - Date.now()) / 1000));
  let left = $state(remaining());
  // A one-second local tick for the countdown. It stops when the link ends or the dialog closes.
  $effect(() => {
    const tick = () => (left = remaining());
    tick();
    const t = setInterval(() => {
      tick();
      if (left === 0) clearInterval(t);
    }, 1000);
    return () => clearInterval(t);
  });
</script>

<Modal labelledby="pair-title" {oncancel}>
  <div class="mh"><div class="small muted">One use, 60 seconds</div><h2 id="pair-title">Pair a phone</h2></div>
  <div class="mb">
    {#if left > 0}
      <div class="qrbox">
        <svg viewBox="0 0 {qr.size} {qr.size}" role="img" aria-label="QR code with the one-time sign-in link" shape-rendering="crispEdges"><rect width={qr.size} height={qr.size} fill="#fff" /><path d={qr.d} fill="#000" /></svg>
      </div>
      <p class="small">Scan it with the phone's camera. The link ends in {left} s.</p>
    {:else}
      <Note kind="warn" icon="warn" role="status">This link has ended. Close this and pair again.</Note>
    {/if}
    <dl class="kv">
      <dt>Fingerprint</dt><dd class="mono" data-testid="pair-fingerprint">{#each pairing.fingerprint.split(':') as byte, i}<span class="inline-block">{byte}{i < 31 ? ':' : ''}</span>{/each}</dd>
    </dl>
    <p class="small muted">The phone will warn that the certificate is not trusted: Waves made it for this address itself. Compare this fingerprint with the one the browser shows. If they differ, stop.</p>
    {#if left > 0}
      <div class="small"><span class="muted">Or open this on the phone:</span> <span class="mono break-all" data-testid="pair-url">{pairing.url}</span></div>
    {/if}
  </div>
  <div class="mf">
    {#if left > 0}<Btn onclick={() => copyText(pairing.url, 'Link copied')}>Copy link</Btn>{/if}
    <Btn kind="pri" onclick={oncancel}>Done</Btn>
  </div>
</Modal>
