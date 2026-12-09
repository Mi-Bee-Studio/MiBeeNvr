/**
 * Svelte action: move the node to `document.body` while it is mounted.
 *
 * `position: fixed` is only viewport-relative when no ancestor has a
 * transform/filter. Cards lift on hover (`.card:hover { transform }`), which
 * turns a fixed tooltip inside them into an absolutely positioned box placed
 * at viewport coordinates *within the card* — it can extend the document,
 * shift the scroll position and make the pointer leave the hovered element,
 * so the tooltip flickers and the page oscillates. Portalling avoids that.
 */
export function portal(node: HTMLElement) {
  document.body.appendChild(node);
  return {
    destroy() {
      node.remove();
    },
  };
}
