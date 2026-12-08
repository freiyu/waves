<script lang="ts">
  // The one place that words and runs "Retry" for a stopped execution. Waves never does this on its own.
  import { toast } from 'svelte-sonner';
  import { app } from './app.svelte';
  import Confirm from './Confirm.svelte';

  // `task` means the id is the task's, for a blocked task with no open execution; otherwise it is the id of the stopped execution.
  let { target, oncancel, ondone }: { target: { id: string; title: string; code: string; task?: boolean }; oncancel: () => void; ondone: () => void } = $props();
  const a = app();
</script>

<Confirm
  title="Retry task {target.code}?"
  confirm="Retry"
  kind="warn"
  {oncancel}
  onconfirm={async () => {
    if (target.task) await a.api.x.retryTask(target.id);
    else await a.api.resolve(target.id, 'retry_fresh');
    toast.success(`Task ${target.code} is Ready`, { description: target.title });
    ondone();
  }}
>
  <p>The task goes back to Ready for a harness to claim. Files the agent already wrote stay as they are. The earlier execution stays in the log. Waves never reruns a task on its own.</p>
</Confirm>
