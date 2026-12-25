import { act, render } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { useUnsavedChangesGuard } from './useUnsavedChangesGuard';

function GuardHarness() {
  const { dialog } = useUnsavedChangesGuard({ isDirty: true });
  return dialog;
}

describe('useUnsavedChangesGuard', () => {
  it('bypasses only the popstate caused by confirmed back navigation', () => {
    const confirm = vi.mocked(window.confirm).mockReturnValue(true);
    const back = vi
      .spyOn(window.history, 'back')
      .mockImplementation(() => undefined);

    render(
      <MemoryRouter>
        <GuardHarness />
      </MemoryRouter>,
    );

    act(() => window.dispatchEvent(new PopStateEvent('popstate')));

    expect(confirm).toHaveBeenCalledTimes(1);
    expect(back).toHaveBeenCalledTimes(1);

    act(() => window.dispatchEvent(new PopStateEvent('popstate')));

    expect(confirm).toHaveBeenCalledTimes(1);
    expect(back).toHaveBeenCalledTimes(1);

    act(() => window.dispatchEvent(new PopStateEvent('popstate')));

    expect(confirm).toHaveBeenCalledTimes(2);
    expect(back).toHaveBeenCalledTimes(2);
  });
});
