import { act, render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { Calendar } from './calendar';

it('keeps its elements when the parent renders again', () => {
  const month = new Date(2026, 0, 1);
  const { rerender } = render(
    <Calendar mode="single" month={month} showWeekNumber />,
  );
  const day = screen.getByRole('button', { name: /January 15/ });
  act(() => day.focus());

  rerender(<Calendar mode="single" month={month} showWeekNumber />);

  expect(screen.getByRole('button', { name: /January 15/ })).toBe(day);
  expect(day).toHaveFocus();
});
