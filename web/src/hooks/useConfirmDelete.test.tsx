import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { useConfirmDelete } from './useConfirmDelete';

function Probe() {
  const { confirmDelete, dialog } = useConfirmDelete();
  const [result, setResult] = useState('');
  return (
    <>
      <button
        type="button"
        onClick={async () =>
          setResult(
            String(await confirmDelete({ title: 'Delete Report.pdf?' })),
          )
        }
      >
        Remove
      </button>
      <output>{result}</output>
      {dialog}
    </>
  );
}

describe('useConfirmDelete', () => {
  it('asks the question and resolves true when confirmed', async () => {
    const user = userEvent.setup();
    render(<Probe />);

    await user.click(screen.getByRole('button', { name: 'Remove' }));
    expect(
      await screen.findByRole('alertdialog', { name: 'Delete Report.pdf?' }),
    ).toHaveTextContent('This cannot be undone.');
    await user.click(screen.getByRole('button', { name: 'Delete' }));

    expect(await screen.findByText('true')).toBeInTheDocument();
  });

  it('resolves false when cancelled', async () => {
    const user = userEvent.setup();
    render(<Probe />);

    await user.click(screen.getByRole('button', { name: 'Remove' }));
    await user.click(await screen.findByRole('button', { name: 'Cancel' }));

    expect(await screen.findByText('false')).toBeInTheDocument();
  });
});
