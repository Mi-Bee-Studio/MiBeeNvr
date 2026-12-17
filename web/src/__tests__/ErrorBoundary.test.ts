import { render, cleanup, fireEvent } from '@testing-library/svelte';
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import BoundaryFixture from './__fixtures__/BoundaryFixture.svelte';
import { _resetRenders } from './__fixtures__/Thrower.svelte';

vi.mock('$lib/i18n', () => ({
  t: (k: string) => k,
}));

describe('ErrorBoundary (#1358)', () => {
  beforeEach(() => _resetRenders());
  afterEach(cleanup);

  it('renders children untouched when nothing throws', () => {
    const { container } = render(BoundaryFixture, { props: { throwTimes: 0 } });
    expect(container.querySelector('.healthy')).not.toBeNull();
    expect(container.querySelector('.boundary-error')).toBeNull();
  });

  it('shows a visible error card instead of a silently dead subtree', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
    const { container } = render(BoundaryFixture, { props: { throwTimes: 1 } });
    expect(container.querySelector('.boundary-error')).not.toBeNull();
    expect(container.querySelector('.boundary-error-detail')?.textContent).toContain('boom-1');
    expect(spy).toHaveBeenCalled();
    spy.mockRestore();
  });

  it('reset from the error card recovers the subtree', async () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
    // Thrower throws only on its first render overall; the boundary's reset
    // remounts it, so the second pass renders healthy.
    const { container } = render(BoundaryFixture, { props: { throwTimes: 1 } });
    expect(container.querySelector('.boundary-error')).not.toBeNull();
    const btn = container.querySelector('.boundary-error button') as HTMLElement;
    await fireEvent.click(btn);
    expect(container.querySelector('.healthy')).not.toBeNull();
    spy.mockRestore();
  });
});
