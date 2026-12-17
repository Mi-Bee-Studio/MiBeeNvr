<script lang="ts" module>
  // Instance-independent render counter: the boundary's reset remounts the
  // child, so "throw only the first time" must survive a fresh instance.
  let renders = 0;
  // Tests reset this between cases (module state outlives unmount).
  export function _resetRenders(): void {
    renders = 0;
  }
</script>

<script lang="ts">
  let { throwTimes = 1 } = $props();

  const label = $derived.by(() => {
    renders += 1;
    if (renders <= throwTimes) throw new Error('boom-' + renders);
    return 'ok';
  });
</script>

<span class="healthy">{label}</span>
