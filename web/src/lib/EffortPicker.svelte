<script lang="ts">
  import Segmented from './Segmented.svelte';
  import { chat, setEffort } from './assistantStore.svelte';
  import type { AssistantEffort } from './api';

  // Thinking depth of this chat (Patch 4): how hard the model thinks before and
  // between tool calls. '' follows the admin's default in the assistant settings.
  // Patch 7: a segmented switch, so the whole scale is visible in the panel.
  const labels: Record<string, string> = { off: 'Off', low: 'Low', medium: 'Medium', high: 'High' };
  const options = $derived([
    { value: '', label: 'Default', title: `Thinking: default (${labels[chat.info?.thinkingEffort ?? 'medium']})` },
    { value: 'off', label: 'Off', title: 'Thinking: off (fastest)' },
    { value: 'low', label: 'Low' },
    { value: 'medium', label: 'Medium' },
    { value: 'high', label: 'High', title: 'Thinking: high (slowest)' },
  ]);
</script>

<Segmented label="Thinking effort" value={chat.effort} {options} onchange={(v) => setEffort(v as '' | AssistantEffort)} />
