<script lang="ts">
  import ErrorBoundary from '$lib/components/ErrorBoundary.svelte';
  import Thrower from './Thrower.svelte';

  let { throwTimes = 1 }: { throwTimes?: number } = $props();
</script>

<ErrorBoundary name="fixture">
  <Thrower {throwTimes} />
</ErrorBoundary>
