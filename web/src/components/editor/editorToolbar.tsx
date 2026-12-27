import { type Icon, Link as LinkIcon } from '@phosphor-icons/react';
import type { Editor } from '@tiptap/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Separator } from '@/components/ui/separator';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { formatShortcut } from '@/lib/shortcuts';
import { cn, sanitizeUrl } from '@/lib/utils';

export const TOOLBAR_ACTIVE_CLASS =
  'bg-violet/[0.1] text-violet hover:bg-violet/[0.14] hover:text-violet';

interface ToolbarButtonProps {
  label: string;
  shortcut?: string;
  icon: Icon;
  onClick: () => void;
  /** Set for toggle buttons; leave undefined for one-shot actions. */
  isActive?: boolean;
  disabled?: boolean;
}

export function ToolbarButton({
  label,
  shortcut,
  icon: ButtonIcon,
  onClick,
  isActive,
  disabled,
}: ToolbarButtonProps) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          onClick={onClick}
          disabled={disabled}
          aria-label={label}
          aria-pressed={isActive}
          className={cn(
            'text-muted-foreground hover:text-foreground',
            isActive && TOOLBAR_ACTIVE_CLASS,
          )}
        >
          <ButtonIcon />
        </Button>
      </TooltipTrigger>
      <TooltipContent side="bottom" sideOffset={4}>
        {label}
        {shortcut && (
          <span className="ml-2 text-background/60">
            {formatShortcut(shortcut)}
          </span>
        )}
      </TooltipContent>
    </Tooltip>
  );
}

export function ToolbarSeparator() {
  return <Separator orientation="vertical" className="mx-1 h-5 shrink-0" />;
}

/** The link toggle and the dialog that asks for its address. */
export function LinkButton({
  editor,
  active,
  toUrl = sanitizeUrl,
}: {
  editor: Editor;
  /** Whether the cursor is in a link. */
  active: boolean;
  /** Turns what was typed into the address to use, or null to refuse it. */
  toUrl?: (input: string) => string | null;
}) {
  const { t } = useTranslation(['content', 'common']);
  const [open, setOpen] = useState(false);
  const [linkUrl, setLinkUrl] = useState('');

  const openDialog = () => {
    const currentHref = editor.getAttributes('link').href;
    setLinkUrl(typeof currentHref === 'string' ? currentHref : '');
    setOpen(true);
  };

  const applyLink = () => {
    const safeUrl = toUrl(linkUrl);
    if (!safeUrl) {
      if (!linkUrl.trim() && active) {
        editor.chain().focus().extendMarkRange('link').unsetLink().run();
      }
    } else if (editor.state.selection.empty && !active) {
      // Nothing is selected to wrap, so insert the URL itself as link text.
      editor
        .chain()
        .focus()
        .insertContent({
          type: 'text',
          text: safeUrl,
          marks: [{ type: 'link', attrs: { href: safeUrl } }],
        })
        .run();
    } else {
      editor
        .chain()
        .focus()
        .extendMarkRange('link')
        .setLink({ href: safeUrl })
        .run();
    }
    setLinkUrl('');
    setOpen(false);
  };

  const removeLink = () => {
    editor.chain().focus().extendMarkRange('link').unsetLink().run();
    setLinkUrl('');
    setOpen(false);
  };

  return (
    <>
      <ToolbarButton
        label={active ? t('richText.editLink') : t('richText.link')}
        icon={LinkIcon}
        onClick={openDialog}
        isActive={active}
      />
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <form
            onSubmit={(event) => {
              event.preventDefault();
              applyLink();
            }}
          >
            <DialogHeader>
              <DialogTitle>
                {active ? t('richText.editLink') : t('richText.insertLink')}
              </DialogTitle>
            </DialogHeader>
            <div className="space-y-4 py-4">
              <div className="space-y-2">
                <Label htmlFor="link-url">{t('richText.url')}</Label>
                <Input
                  id="link-url"
                  placeholder="https://example.com"
                  value={linkUrl}
                  onChange={(e) => setLinkUrl(e.target.value)}
                  autoFocus
                />
              </div>
            </div>
            <DialogFooter>
              {active && (
                <Button
                  type="button"
                  variant="ghost"
                  className="text-muted-foreground hover:text-foreground sm:mr-auto"
                  onClick={removeLink}
                >
                  {t('richText.removeLink')}
                </Button>
              )}
              <Button
                type="button"
                variant="outline"
                onClick={() => setOpen(false)}
              >
                {t('common:actions.cancel')}
              </Button>
              <Button type="submit">
                {active ? t('richText.update') : t('richText.insert')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
