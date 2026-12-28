<script lang="ts">
  import { api, type AssistantStatus } from './api';
  import Select, { type SelectItem } from './Select.svelte';
  import { chat } from './assistantStore.svelte';
  import { modelPickerBlock } from './assistantPanel';
  import { t } from './i18n/index.svelte';

  // Model choice for this chat (M19E, M20J). Patch 9: the picker is always
  // visible, in the panel and on the #/assistant page. Only an admin may
  // change the model — the API gives everyone else the default and does not
  // even send them the model list — so a viewer sees the same picker
  // disabled, with the reason next to it, instead of non-clickable text
  // that looks like a missing feature. The list of models is fetched when
  // it opens and dropped when it closes (hundreds of rows, M20E).
  let groups = $state.raw<NonNullable<AssistantStatus['models']> | null>(null);
  let loading = $state(false);
  let error = $state('');

  const block = $derived(modelPickerBlock(chat.info));
  const blockHint = $derived(
    block === 'adminOnly'
      ? t('assistant.modelAdminOnly')
      : block === 'off'
        ? t('assistant.modelOff')
        : block === 'notConfigured'
          ? t('assistant.modelNotConfigured')
          : '',
  );

  const value = $derived(
    chat.pick.provider ? chat.pick.provider + '|' + chat.pick.model : chat.info?.default ? chat.info.default.provider + '|' + chat.info.default.model : '',
  );
  const items = $derived.by<SelectItem[]>(() => {
    // A viewer (or a not-yet-loaded status) shows "Provider · model" as the
    // one entry; an admin sees the bare model, the provider as its meta.
    const curLabel =
      block === ''
        ? value.split('|').slice(1).join('|') || (chat.info?.model ?? t('assistant.model'))
        : (chat.info?.model ?? t('assistant.modelLoading'));
    const cur: SelectItem = { value, label: curLabel };
    if (loading) return [cur, { value: '', label: t('assistant.modelLoadingList'), disabled: t('assistant.modelLoadingList') }];
    if (!groups)
      return error ? [cur, { value: '', label: t('assistant.modelLoadFailed'), meta: error, disabled: error }] : [cur];
    const out: SelectItem[] = groups.flatMap((g) => [
      ...(g.error ? [{ value: '', label: `${g.name}: ${t('assistant.modelLoadFailed').toLowerCase()}`, meta: g.error, disabled: g.error }] : []),
      ...g.models.map((m) => ({ value: g.id + '|' + m, label: m, meta: g.name })),
    ]);
    if (!out.length) return [cur, { value: '', label: t('assistant.modelNone'), disabled: t('assistant.modelNone') }];
    return out.some((i) => i.value === value) ? out : [cur, ...out];
  });
  const noModels = $derived(!!groups && groups.every((g) => g.models.length === 0));

  async function toggle(open: boolean) {
    if (!open) {
      groups = null;
      return;
    }
    error = '';
    loading = true;
    try {
      groups = (await api.assistantStatus(true)).models ?? [];
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  function pick(v: string) {
    const [p, ...rest] = v.split('|');
    if (p) chat.pick = { provider: p, model: rest.join('|') };
  }
</script>

<div class="picker-wrap">
  <span class="picker-label" aria-hidden="true">{t('assistant.model')}</span>
  <div class="picker" title={blockHint || undefined}>
    <Select {items} {value} label={t('assistant.model')} compact disabled={block !== ''} onchange={pick} ontoggle={toggle} />
  </div>
  {#if blockHint}<span class="meta hint">{blockHint}</span>{/if}
  {#if error || noModels || groups?.some((g) => g.error)}
    <a class="meta" href="#/assistant">{t('assistant.settings')}</a>
  {/if}
</div>

<style>
  .picker-wrap {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 4px 6px;
    min-width: 0;
  }
  .picker-label {
    font-size: 12px;
    font-weight: 500;
    color: var(--mist, inherit);
  }
  .picker {
    min-width: min(180px, 100%);
    max-width: 100%;
  }
  .hint {
    font-size: 12px;
  }
</style>
