<script lang="ts">
  import { t } from '$lib/i18n';
  import SettingsCard from '$lib/components/SettingsCard.svelte';
  import Toggle from '$lib/components/Toggle.svelte';
  import { isWallKiosk, setWallKiosk, isWallLowPower, setWallLowPower } from '$lib/wall-mode.svelte';

  // Per-browser preferences (localStorage), not NVR config: one screen can be
  // a wall while another browser stays a normal window.
  let kiosk = $state(isWallKiosk());
  let lowPower = $state(isWallLowPower());

  function toggleKiosk(v: boolean) {
    kiosk = v;
    setWallKiosk(v);
  }

  function toggleLowPower(v: boolean) {
    lowPower = v;
    setWallLowPower(v);
  }
</script>

<SettingsCard title={t('settings.wall.title')} subtitle={t('settings.wall.subtitle')}>
  <div class="flex items-center justify-between gap-4">
    <div>
      <span class="text-sm font-medium th-text-primary">{t('settings.wall.kiosk')}</span>
      <p class="text-xs th-text-tertiary mt-0.5">{t('settings.wall.kioskHint')}</p>
    </div>
    <Toggle checked={kiosk} onChange={toggleKiosk} label={t('settings.wall.kiosk')} />
  </div>

  <div class="pt-4 mt-4 border-t th-border">
    <div class="flex items-center justify-between gap-4">
      <div>
        <span class="text-sm font-medium th-text-primary">{t('settings.wall.lowPower')}</span>
        <p class="text-xs th-text-tertiary mt-0.5">{t('settings.wall.lowPowerHint')}</p>
      </div>
      <Toggle checked={lowPower} onChange={toggleLowPower} label={t('settings.wall.lowPower')} />
    </div>
  </div>

  <p class="text-xs th-text-tertiary mt-4">{t('settings.wall.scopeHint')}</p>
</SettingsCard>
