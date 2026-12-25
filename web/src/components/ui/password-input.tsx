import { Eye, EyeClosed } from '@phosphor-icons/react';
import { type ComponentProps, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';
import { Button } from './button';
import { Input } from './input';

type PasswordInputProps = Omit<ComponentProps<typeof Input>, 'type'> & {
  /** Field name used in the toggle's accessible name, e.g. "Show new password". */
  toggleLabel?: string;
  /** Controlled visibility, for fields that reveal together. */
  visible?: boolean;
  onVisibleChange?: (visible: boolean) => void;
};

/** Password field with a show/hide toggle. Visibility is internal unless
 * `visible` is passed. */
function PasswordInput({
  className,
  toggleLabel,
  visible: controlledVisible,
  onVisibleChange,
  ...props
}: PasswordInputProps) {
  const { t } = useTranslation();
  const [internalVisible, setInternalVisible] = useState(false);
  const visible = controlledVisible ?? internalVisible;
  const toggle = () => {
    setInternalVisible(!visible);
    onVisibleChange?.(!visible);
  };

  return (
    <div className="relative">
      <Input
        type={visible ? 'text' : 'password'}
        className={cn('pr-10', className)}
        {...props}
      />
      <Button
        type="button"
        variant="ghost"
        size="icon"
        onClick={toggle}
        aria-label={t(visible ? 'password.hide' : 'password.show', {
          field: toggleLabel ?? t('password.field'),
        })}
        className="absolute right-0 top-0 h-10 w-10 text-muted-foreground hover:text-foreground"
      >
        {visible ? (
          <EyeClosed className="h-4 w-4" />
        ) : (
          <Eye className="h-4 w-4" />
        )}
      </Button>
    </div>
  );
}

export { PasswordInput };
