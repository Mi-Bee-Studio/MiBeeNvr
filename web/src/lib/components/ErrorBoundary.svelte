<script lang="ts">
  /**
   * ErrorBoundary — <svelte:boundary> wrapper that turns a thrown render
   * error (a $derived blowing up, a bad prop transition) into a visible
   * error card instead of a silently dead subtree (#1358). `name` labels
   * the guarded region in the console report; the retry button re-renders
   * the children in place.
   */
  import type { Snippet } from 'svelte';
  import { t } from '$lib/i18n';

  let { name, children }: { name: string; children: Snippet } = $props();

  function report(err: unknown): void {
    console.error(`[${name}] render error caught by boundary:`, err);
  }
</script>

<svelte:boundary onerror={report}>
  {#snippet failed(error, reset)}
    <div class="boundary-error" role="alert">
      <p class="boundary-error-title">{t('common.renderError')}</p>
      <p class="boundary-error-detail">{error instanceof Error ? error.message : String(error)}</p>
      <button class="btn btn-primary btn-sm" onclick={() => reset()}>{t('common.retry')}</button>
    </div>
  {/snippet}
  {@render children()}
</svelte:boundary>

<style>
  .boundary-error {
    border: 1px solid var(--border, #e5e7eb);
    border-radius: 0.5rem;
    padding: 1.5rem;
    text-align: center;
  }
  .boundary-error-title {
    font-weight: 600;
    margin-bottom: 0.5rem;
  }
  .boundary-error-detail {
    font-size: 0.8rem;
    opacity: 0.7;
    word-break: break-all;
    margin-bottom: 1rem;
  }
</style>
