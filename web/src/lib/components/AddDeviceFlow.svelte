<script lang="ts">
  import { untrack } from 'svelte';
  import { t } from '$lib/i18n';
  import type { Camera, ProtocolInfo, XiaomiDevice } from '$lib/api';
  import { ArrowLeft, CheckCircle2, PenLine, Radar, X } from 'lucide-svelte';
  import CameraForm from './CameraForm.svelte';
  import DiscoveryPanel from './DiscoveryPanel.svelte';

  interface Props {
    protocols: ProtocolInfo[];
    protocolsMap: Map<string, ProtocolInfo>;
    cameras: Camera[];
    xiaomiDeviceList?: XiaomiDevice[];
    globalTranscodingEnabled?: boolean;
    h265Available?: boolean;
    groupSuggestions?: string[];
    initialMode?: 'mode' | 'scan' | 'manual';
    onclose: () => void;
    onsaved?: () => void;
  }

  let {
    protocols,
    protocolsMap,
    cameras,
    xiaomiDeviceList = [],
    globalTranscodingEnabled = false,
    h265Available = true,
    groupSuggestions = [],
    initialMode = 'mode',
    onclose,
    onsaved,
  }: Props = $props();

  const discoverableProtocols = $derived(protocols.filter((p) => p.capabilities.discovery));
  // Initial route only: later protocol loads must not reset the wizard.
  let step = $state<'mode' | 'scan' | 'manual' | 'done'>(
    untrack(() =>
      initialMode === 'scan' && discoverableProtocols.length > 0 ? 'scan' : initialMode === 'manual' ? 'manual' : 'mode',
    ),
  );
  let selectedProtocol = $state('rtsp');
  let scanProtocol = $state(untrack(() => discoverableProtocols[0]?.id ?? ''));
  const protocolLabel = $derived(protocols.find((p) => p.id === selectedProtocol)?.label ?? selectedProtocol.toUpperCase());
  const currentStep = $derived(step === 'mode' ? 0 : step === 'done' ? 2 : 1);
  const steps = ['cameras.addFlow.step.mode', 'cameras.addFlow.step.details', 'cameras.addFlow.step.done'];

  $effect(() => {
    if (step === 'scan' && !scanProtocol && discoverableProtocols.length > 0) {
      scanProtocol = discoverableProtocols[0].id;
    }
  });

  function chooseScan(): void {
    if (discoverableProtocols.length === 0) return;
    if (!scanProtocol) scanProtocol = discoverableProtocols[0].id;
    step = 'scan';
  }

  function chooseManual(protocol: string): void {
    selectedProtocol = protocol;
    step = 'manual';
  }
</script>

<div class="card border th-border p-6">
  <div class="flex items-start justify-between gap-3 mb-5">
    <div>
      <h3 class="text-lg font-semibold th-text-primary">{t('cameras.addCamera')}</h3>
      <p class="mt-1 text-xs th-text-muted">{t('cameras.addFlow.subtitle')}</p>
    </div>
    <button type="button" class="btn btn-ghost p-1.5" onclick={onclose} aria-label={t('common.close')}>
      <X size={18} />
    </button>
  </div>

  <ol class="mb-6 flex flex-wrap items-center gap-2 text-xs">
    {#each steps as key, i (key)}
      <li class="flex items-center gap-2">
        <span
          class="flex h-5 w-5 items-center justify-center rounded-full text-[10px] font-semibold {i < currentStep
            ? 'bg-[var(--color-success)] text-white'
            : i === currentStep
              ? 'bg-[var(--color-primary)] text-white'
              : 'th-bg-tertiary th-text-muted'}">{i + 1}</span
        >
        <span class={i === currentStep ? 'font-medium th-text-primary' : 'th-text-muted'}>{t(key)}</span>
        {#if i < steps.length - 1}<span class="th-text-muted">›</span>{/if}
      </li>
    {/each}
  </ol>

  {#if step === 'mode'}
    <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
      {#if discoverableProtocols.length > 0}
        <button
          type="button"
          class="flex flex-col items-start gap-2 rounded-xl border th-border p-5 text-left transition-colors hover:border-[var(--color-primary)] hover:bg-[var(--color-primary)]/5"
          onclick={chooseScan}
        >
          <Radar size={22} class="th-color-primary" />
          <span class="font-medium th-text-primary">{t('discovery.scanDevices')}</span>
          <span class="text-xs th-text-muted">{t('cameras.addFlow.scanHint')}</span>
        </button>
      {/if}
      <button
        type="button"
        class="flex flex-col items-start gap-2 rounded-xl border th-border p-5 text-left transition-colors hover:border-[var(--color-primary)] hover:bg-[var(--color-primary)]/5"
        onclick={() => chooseManual('rtsp')}
      >
        <PenLine size={22} class="th-color-primary" />
        <span class="font-medium th-text-primary">{t('cameras.addManually')}</span>
        <span class="text-xs th-text-muted">{t('cameras.addFlow.manualHint')}</span>
      </button>
    </div>

    <div class="mt-6">
      <div class="text-[11px] font-semibold uppercase tracking-wider th-text-tertiary">{t('cameras.addFlow.chooseProtocol')}</div>
      <div class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
        {#each protocols as protocol (protocol.id)}
          <button
            type="button"
            class="rounded-lg border th-border px-3 py-2 text-sm font-medium th-text-secondary transition-colors hover:th-bg-hover"
            onclick={() => chooseManual(protocol.id)}
          >
            {protocol.label}
          </button>
        {/each}
      </div>
      <p class="mt-2 text-xs th-text-muted">{t('cameras.addFlow.protocolHint')}</p>
    </div>
  {:else if step === 'scan'}
    <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
      <button type="button" class="btn btn-ghost btn-sm" onclick={() => (step = 'mode')}>
        <ArrowLeft size={14} />
        {t('cameras.addFlow.back')}
      </button>
      {#if discoverableProtocols.length > 1}
        <div class="flex items-center gap-2">
          <span class="text-xs th-text-muted">{t('cameras.addFlow.scanProtocol')}</span>
          <div class="type-seg">
            {#each discoverableProtocols as protocol (protocol.id)}
              <button
                type="button"
                class="type-seg-btn {scanProtocol === protocol.id ? 'type-seg-btn--active' : ''}"
                aria-pressed={scanProtocol === protocol.id}
                onclick={() => (scanProtocol = protocol.id)}
              >
                {protocol.label}
              </button>
            {/each}
          </div>
        </div>
      {/if}
    </div>
    <DiscoveryPanel protocol={scanProtocol} {cameras} oncameraadded={() => onsaved?.()} />
  {:else if step === 'manual'}
    <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
      <button type="button" class="btn btn-ghost btn-sm" onclick={() => (step = 'mode')}>
        <ArrowLeft size={14} />
        {t('cameras.addFlow.back')}
      </button>
      <span class="text-xs th-text-muted">{t('cameras.addFlow.manualFor', { protocol: protocolLabel })}</span>
    </div>
    <CameraForm
      editingCamera={null}
      {protocols}
      {protocolsMap}
      {xiaomiDeviceList}
      {globalTranscodingEnabled}
      {h265Available}
      {groupSuggestions}
      initialProtocol={selectedProtocol}
      embedded
      onsave={() => {
        onsaved?.();
        step = 'done';
      }}
      oncancel={() => (step = 'mode')}
    />
  {:else}
    <div class="py-10 text-center">
      <CheckCircle2 size={48} class="mx-auto th-color-success" />
      <h4 class="mt-4 text-lg font-semibold th-text-primary">{t('cameras.cameraAdded')}</h4>
      <p class="mt-1 text-sm th-text-muted">{t('cameras.addFlow.doneHint')}</p>
      <div class="mt-6 flex justify-center gap-3">
        <button type="button" class="btn btn-ghost" onclick={() => (step = 'mode')}>{t('cameras.addFlow.addAnother')}</button>
        <button type="button" class="btn btn-primary" onclick={onclose}>{t('common.close')}</button>
      </div>
    </div>
  {/if}
</div>
