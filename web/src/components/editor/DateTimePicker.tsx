import { CalendarBlank } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { CalendarPicker } from '@/components/ui/calendar-picker';
import { Label } from '@/components/ui/label';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { formatLongDateTime } from '@/lib/format';
import {
  scheduleTimePart,
  withScheduleDate,
  withScheduleTime,
} from '@/lib/scheduleTime';
import { cn } from '@/lib/utils';

const HOURS = Array.from({ length: 24 }, (_, i) =>
  i.toString().padStart(2, '0'),
);
const MINUTES = Array.from({ length: 60 }, (_, i) =>
  i.toString().padStart(2, '0'),
);

/** Picks a day and a time, kept as a UTC instant and shown in local time. */
export function DateTimePicker({
  id,
  value,
  onChange,
  disabled,
  placeholder,
  describedBy,
  latest,
}: {
  id?: string;
  /** UTC ISO instant, or '' for none. */
  value: string;
  onChange: (value: string) => void;
  disabled: boolean;
  placeholder?: string;
  describedBy?: string;
  /** Days after this one cannot be picked. */
  latest?: Date;
}) {
  const { t } = useTranslation('content');
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          id={id}
          variant="outline"
          disabled={disabled}
          aria-describedby={describedBy}
          className={cn(
            'w-full justify-start text-left font-normal',
            !value && 'text-muted-foreground',
          )}
        >
          <CalendarBlank className="h-4 w-4" />
          {value
            ? formatLongDateTime(value)
            : (placeholder ?? t('fields.selectDateTime'))}
        </Button>
      </PopoverTrigger>
      <PopoverContent className="w-auto p-0" align="start">
        <CalendarPicker
          mode="single"
          selected={value ? new Date(value) : undefined}
          defaultMonth={value ? new Date(value) : undefined}
          disabled={latest && { after: latest }}
          onSelect={(date) =>
            onChange(date ? withScheduleDate(value, date) : '')
          }
          autoFocus
        />
        {value && (
          <div className="border-t px-3 py-3">
            <Label className="text-xs text-muted-foreground">
              {t('fields.time')}
            </Label>
            <div className="mt-1 flex items-center gap-2">
              <Select
                value={scheduleTimePart(value, 'hours')}
                onValueChange={(h) =>
                  onChange(withScheduleTime(value, 'hours', Number(h)))
                }
              >
                <SelectTrigger className="w-16">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="h-48">
                  {HOURS.map((h) => (
                    <SelectItem key={h} value={h}>
                      {h}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              <span>:</span>
              <Select
                value={scheduleTimePart(value, 'minutes')}
                onValueChange={(m) =>
                  onChange(withScheduleTime(value, 'minutes', Number(m)))
                }
              >
                <SelectTrigger className="w-16">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="h-48">
                  {MINUTES.map((m) => (
                    <SelectItem key={m} value={m}>
                      {m}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}
