import type { ComponentProps } from 'react';
import type { Calendar } from '@/components/ui/calendar';
import { onDemand } from '@/lib/onDemand';

/** The calendar, downloaded the first time one opens. */
export const CalendarPicker = onDemand<ComponentProps<typeof Calendar>>(
  () => import('@/components/ui/calendar').then((module) => module.Calendar),
  // About one month of days, so the popover does not jump when they appear.
  <div className="h-[308px] w-[248px]" />,
);
