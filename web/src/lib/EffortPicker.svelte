<script lang="ts">
  import Select, { type SelectItem } from './Select.svelte';
  import { chat, setEffort } from './assistantStore.svelte';
  import type { AssistantEffort } from './api';

  // Thinking depth of this chat (Patch 4): how hard the model thinks before and
  // between tool calls. '' follows the admin's default in the assistant settings.
  const labels: Record<string, string> = { off: 'Off', low: 'Low', medium: 'Medium', high: 'High' };
  const items = $derived<SelectItem[]>([
    { value: '', label: `Thinking: default (${labels[chat.info?.thinkingEffort ?? 'medium']})` },
    { value: 'off', label: 'Thinking: off (fastest)' },
    { value: 'low', label: 'Thinking: low' },
    { value: 'medium', label: 'Thinking: medium' },
    { value: 'high', label: 'Thinking: high (slowest)' },
  ]);
  const value = $derived(chat.effort);
</script>

<div class="picker">
  <Select {items} {value} label="Thinking effort" compact onchange={(v) => setEffort(v as '' | AssistantEffort)} />
</div>

<style>
  .picker {
    min-width: min(170px, 100%);
    max-width: 100%;
  }
</style>
