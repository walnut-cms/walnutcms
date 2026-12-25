import {
  ArrowClockwise,
  ArrowCounterClockwise,
  CaretDown,
  Code,
  DotsThree,
  type Icon,
  Image as ImageIcon,
  Link as LinkIcon,
  ListBullets,
  ListNumbers,
  Minus,
  Paragraph,
  Quotes,
  Sparkle,
  Table as TableIcon,
  TextB,
  TextH,
  TextHFive,
  TextHFour,
  TextHOne,
  TextHSix,
  TextHThree,
  TextHTwo,
  TextItalic,
  TextStrikethrough,
  TextUnderline as UnderlineIcon,
} from '@phosphor-icons/react';
import Image from '@tiptap/extension-image';
import Placeholder from '@tiptap/extension-placeholder';
import { Table } from '@tiptap/extension-table';
import { TableCell } from '@tiptap/extension-table-cell';
import { TableHeader } from '@tiptap/extension-table-header';
import { TableRow } from '@tiptap/extension-table-row';
import {
  type Editor,
  EditorContent,
  useEditor,
  useEditorState,
} from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Separator } from '@/components/ui/separator';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip';
import { countWords, formatReadingStats } from '@/lib/readingStats';
import { formatShortcut } from '@/lib/shortcuts';
import {
  EDITOR_HEADING_LEVELS,
  type EditorHeadingLevel,
} from '@/lib/tiptapConversion';
import { cn, sanitizeUrl } from '@/lib/utils';
import { MediaPickerDialog } from './dialogs';

/**
 * `boxed` frames the editor like any other form field. `canvas` is for an
 * entry's main body: the text sits on the page under the title, with no frame,
 * so writing feels like a document rather than filling in a field.
 */
export type TipTapEditorVariant = 'boxed' | 'canvas';

const VARIANT_CLASSES: Record<
  TipTapEditorVariant,
  {
    root: string;
    toolbar: string;
    content: string;
    /** The word count footer; null where the page shows the count itself. */
    stats: string | null;
    /** Show AI assist as a labelled "Ask AI" button rather than an icon. */
    labelledAI: boolean;
  }
> = {
  boxed: {
    root: 'rounded-lg border border-input bg-card transition-[border-color,box-shadow] focus-within:border-ring focus-within:ring-[3px] focus-within:ring-ring/35',
    toolbar:
      'sticky top-[var(--editor-sticky-top,0px)] rounded-t-lg border-b border-border bg-card/95 px-2 backdrop-blur-sm',
    content:
      'min-h-[420px] px-5 py-5 text-base focus:outline-none sm:px-8 sm:py-6',
    stats: 'border-t border-border px-4',
    labelledAI: false,
  },
  // editor-canvas sets the reading type scale (index.css). The page docks the
  // toolbar (see toolbarContainer), so it brings no chrome of its own.
  canvas: {
    root: '',
    toolbar: '',
    content: 'editor-canvas min-h-[420px] pt-8 pb-6 focus:outline-none',
    stats: null,
    labelledAI: true,
  },
};

interface TipTapEditorProps {
  content: Record<string, unknown>;
  onChange: (content: Record<string, unknown>) => void;
  siteId?: string;
  onImageInsert?: () => void;
  onReady?: (insertImage: (url: string) => void) => void;
  ariaLabel?: string;
  readOnly?: boolean;
  variant?: TipTapEditorVariant;
  /** Adds an AI assist button to the toolbar. Pass a stable callback. */
  onAIAssist?: () => void;
  /** Reports the word count once typing pauses. Pass a stable callback. */
  onWordCountChange?: (words: number) => void;
  /**
   * Renders the toolbar into this element, so a page can dock it apart from
   * the text. Leave undefined to show it above the text; null means the
   * element is not mounted yet, and the toolbar waits for it.
   */
  toolbarContainer?: HTMLElement | null;
}

const EMPTY_EDITOR_CONTENT = {
  type: 'doc',
  content: [
    {
      type: 'paragraph',
    },
  ],
} satisfies Record<string, unknown>;

/** How long typing must pause before the word count updates. */
const WORD_COUNT_DELAY_MS = 300;

function normalizeEditorContent(
  content: Record<string, unknown> | null | undefined,
) {
  if (!content || typeof content !== 'object' || Array.isArray(content)) {
    return EMPTY_EDITOR_CONTENT;
  }

  if (content.type === 'doc') {
    return content;
  }

  return EMPTY_EDITOR_CONTENT;
}

interface ToolbarButtonProps {
  label: string;
  shortcut?: string;
  icon: Icon;
  onClick: () => void;
  /** Set for toggle buttons; leave undefined for one-shot actions. */
  isActive?: boolean;
  disabled?: boolean;
}

function ToolbarButton({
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

function ToolbarSeparator() {
  return <Separator orientation="vertical" className="mx-1 h-5 shrink-0" />;
}

const HEADING_ICONS: Record<EditorHeadingLevel, Icon> = {
  1: TextHOne,
  2: TextHTwo,
  3: TextHThree,
  4: TextHFour,
  5: TextHFive,
  6: TextHSix,
};

/** The block at the cursor: a heading level, 0 for a paragraph, or null. */
type TextStyle = EditorHeadingLevel | 0 | null;

const TOOLBAR_ACTIVE_CLASS =
  'bg-violet/[0.1] text-violet hover:bg-violet/[0.14] hover:text-violet';

/**
 * Paragraph and every heading level in one menu, so six levels do not crowd
 * the toolbar. The trigger shows the style at the cursor.
 */
function TextStyleMenu({
  editor,
  activeStyle,
}: {
  editor: Editor;
  activeStyle: TextStyle;
}) {
  const { t } = useTranslation('content');
  const TriggerIcon = activeStyle ? HEADING_ICONS[activeStyle] : TextH;

  const applyStyle = (value: string) => {
    const level = Number(value);
    if (level === 0) {
      editor.chain().focus().setParagraph().run();
      return;
    }
    editor
      .chain()
      .focus()
      .setHeading({ level: level as EditorHeadingLevel })
      .run();
  };

  return (
    <DropdownMenu>
      <Tooltip>
        <TooltipTrigger asChild>
          <DropdownMenuTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="xs"
              aria-label={t('richText.textStyle')}
              className={cn(
                'gap-0.5 px-1.5 text-muted-foreground hover:text-foreground',
                activeStyle && TOOLBAR_ACTIVE_CLASS,
              )}
            >
              <TriggerIcon />
              <CaretDown className="size-3" />
            </Button>
          </DropdownMenuTrigger>
        </TooltipTrigger>
        <TooltipContent side="bottom" sideOffset={4}>
          {t('richText.textStyle')}
        </TooltipContent>
      </Tooltip>
      {/* Keep the cursor in the editor instead of returning focus to the
          trigger once a style is picked. */}
      <DropdownMenuContent
        align="start"
        onCloseAutoFocus={(event) => event.preventDefault()}
      >
        <DropdownMenuRadioGroup
          value={activeStyle === null ? '' : String(activeStyle)}
          onValueChange={applyStyle}
        >
          <DropdownMenuRadioItem value="0">
            <Paragraph className="text-muted-foreground" />
            {t('richText.paragraph')}
            <DropdownMenuShortcut>
              {formatShortcut('Mod+Alt+0')}
            </DropdownMenuShortcut>
          </DropdownMenuRadioItem>
          {EDITOR_HEADING_LEVELS.map((level) => {
            const LevelIcon = HEADING_ICONS[level];
            return (
              <DropdownMenuRadioItem key={level} value={String(level)}>
                <LevelIcon className="text-muted-foreground" />
                {t('richText.heading', { level })}
                <DropdownMenuShortcut>
                  {formatShortcut(`Mod+Alt+${level}`)}
                </DropdownMenuShortcut>
              </DropdownMenuRadioItem>
            );
          })}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

// Memoized: typing re-renders the editor with new content, but the toolbar
// only needs to update when its own editor state below changes.
const Toolbar = memo(function Toolbar({
  editor,
  siteId,
  onImageInsert,
  onAIAssist,
  aiAssistLabel,
  labelledAI,
  className,
}: {
  editor: Editor;
  siteId?: string;
  onImageInsert?: () => void;
  onAIAssist?: () => void;
  aiAssistLabel: string;
  labelledAI: boolean;
  className: string;
}) {
  const { t } = useTranslation(['content', 'common']);
  const [expanded, setExpanded] = useState(false);
  const [linkDialogOpen, setLinkDialogOpen] = useState(false);
  const [imageDialogOpen, setImageDialogOpen] = useState(false);
  const [tableDialogOpen, setTableDialogOpen] = useState(false);
  const [linkUrl, setLinkUrl] = useState('');
  const [imageUrl, setImageUrl] = useState('');
  const [tableRows, setTableRows] = useState(3);
  const [tableCols, setTableCols] = useState(3);

  // The editor does not re-render React on every transaction, so subscribe to
  // the formatting state explicitly. This keeps active buttons in sync with
  // the cursor position, not only with content changes.
  const state = useEditorState({
    editor,
    selector: ({ editor: current }) => ({
      bold: current.isActive('bold'),
      italic: current.isActive('italic'),
      underline: current.isActive('underline'),
      strike: current.isActive('strike'),
      code: current.isActive('code'),
      textStyle: (EDITOR_HEADING_LEVELS.find((level) =>
        current.isActive('heading', { level }),
      ) ?? (current.isActive('paragraph') ? 0 : null)) as TextStyle,
      bulletList: current.isActive('bulletList'),
      orderedList: current.isActive('orderedList'),
      blockquote: current.isActive('blockquote'),
      link: current.isActive('link'),
      canUndo: current.can().undo(),
      canRedo: current.can().redo(),
    }),
  });

  const openLinkDialog = () => {
    const currentHref = editor.getAttributes('link').href;
    setLinkUrl(typeof currentHref === 'string' ? currentHref : '');
    setLinkDialogOpen(true);
  };

  const applyLink = () => {
    const safeUrl = sanitizeUrl(linkUrl);
    if (!safeUrl) {
      if (!linkUrl.trim() && state.link) {
        editor.chain().focus().extendMarkRange('link').unsetLink().run();
      }
    } else if (editor.state.selection.empty && !state.link) {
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
    setLinkDialogOpen(false);
  };

  const removeLink = () => {
    editor.chain().focus().extendMarkRange('link').unsetLink().run();
    setLinkUrl('');
    setLinkDialogOpen(false);
  };

  const insertImageSrc = (src: string) => {
    const safeUrl = sanitizeUrl(src);
    if (safeUrl) {
      editor.chain().focus().setImage({ src: safeUrl }).run();
    }
  };

  const addImage = () => {
    insertImageSrc(imageUrl);
    setImageUrl('');
    setImageDialogOpen(false);
  };

  const addTable = () => {
    editor
      .chain()
      .focus()
      .insertTable({ rows: tableRows, cols: tableCols, withHeaderRow: true })
      .run();
    setTableDialogOpen(false);
  };

  const openImagePicker = () => {
    if (onImageInsert) {
      onImageInsert();
      return;
    }
    setImageDialogOpen(true);
  };

  return (
    <>
      <div
        role="toolbar"
        aria-label={t('richText.formatting')}
        className={cn(
          '@container z-10 flex flex-wrap items-center gap-0.5 py-1.5',
          className,
        )}
      >
        <ToolbarButton
          label={t('richText.bold')}
          shortcut="Mod+B"
          icon={TextB}
          onClick={() => editor.chain().focus().toggleBold().run()}
          isActive={state.bold}
        />
        <ToolbarButton
          label={t('richText.italic')}
          shortcut="Mod+I"
          icon={TextItalic}
          onClick={() => editor.chain().focus().toggleItalic().run()}
          isActive={state.italic}
        />
        <ToolbarButton
          label={t('richText.underline')}
          shortcut="Mod+U"
          icon={UnderlineIcon}
          onClick={() => editor.chain().focus().toggleUnderline().run()}
          isActive={state.underline}
        />
        <TextStyleMenu editor={editor} activeStyle={state.textStyle} />
        <ToolbarButton
          label={state.link ? t('richText.editLink') : t('richText.link')}
          icon={LinkIcon}
          onClick={openLinkDialog}
          isActive={state.link}
        />
        <Button
          type="button"
          size="icon-sm"
          variant="ghost"
          className="ml-auto @[41rem]:hidden"
          aria-label={t('richText.more')}
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          <DotsThree className="size-5" />
        </Button>
        <div
          className={cn(
            'w-full flex-wrap items-center gap-0.5 @[41rem]:contents',
            expanded ? 'flex' : 'hidden',
          )}
        >
          <ToolbarSeparator />
          <ToolbarButton
            label={t('richText.strikethrough')}
            shortcut="Mod+Shift+S"
            icon={TextStrikethrough}
            onClick={() => editor.chain().focus().toggleStrike().run()}
            isActive={state.strike}
          />
          <ToolbarButton
            label={t('richText.inlineCode')}
            shortcut="Mod+E"
            icon={Code}
            onClick={() => editor.chain().focus().toggleCode().run()}
            isActive={state.code}
          />

          <ToolbarSeparator />

          <ToolbarButton
            label={t('richText.bulletList')}
            shortcut="Mod+Shift+8"
            icon={ListBullets}
            onClick={() => editor.chain().focus().toggleBulletList().run()}
            isActive={state.bulletList}
          />
          <ToolbarButton
            label={t('richText.numberedList')}
            shortcut="Mod+Shift+7"
            icon={ListNumbers}
            onClick={() => editor.chain().focus().toggleOrderedList().run()}
            isActive={state.orderedList}
          />
          <ToolbarButton
            label={t('richText.quote')}
            shortcut="Mod+Shift+B"
            icon={Quotes}
            onClick={() => editor.chain().focus().toggleBlockquote().run()}
            isActive={state.blockquote}
          />
          <ToolbarButton
            label={t('richText.divider')}
            icon={Minus}
            onClick={() => editor.chain().focus().setHorizontalRule().run()}
          />

          <ToolbarSeparator />

          <ToolbarButton
            label={t('richText.image')}
            icon={ImageIcon}
            onClick={openImagePicker}
          />
          <ToolbarButton
            label={t('richText.table')}
            icon={TableIcon}
            onClick={() => setTableDialogOpen(true)}
          />

          <div className="ml-auto flex items-center gap-0.5">
            {onAIAssist && !labelledAI && (
              <>
                <ToolbarButton
                  label={aiAssistLabel}
                  icon={Sparkle}
                  onClick={onAIAssist}
                />
                <ToolbarSeparator />
              </>
            )}
            <ToolbarButton
              label={t('richText.undo')}
              shortcut="Mod+Z"
              icon={ArrowCounterClockwise}
              onClick={() => editor.chain().focus().undo().run()}
              disabled={!state.canUndo}
            />
            <ToolbarButton
              label={t('richText.redo')}
              shortcut="Mod+Shift+Z"
              icon={ArrowClockwise}
              onClick={() => editor.chain().focus().redo().run()}
              disabled={!state.canRedo}
            />
            {onAIAssist && labelledAI && (
              <>
                <ToolbarSeparator />
                {/* AI is a separate mode, so its button keeps the accent: the
                  one use of violet that is not focus or selection. */}
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={onAIAssist}
                  className="bg-violet/[0.1] text-violet hover:bg-violet/[0.14] hover:text-violet"
                >
                  <Sparkle />
                  {t('richText.askAI')}
                </Button>
              </>
            )}
          </div>
        </div>
      </div>

      <Dialog open={linkDialogOpen} onOpenChange={setLinkDialogOpen}>
        <DialogContent>
          <form
            onSubmit={(event) => {
              event.preventDefault();
              applyLink();
            }}
          >
            <DialogHeader>
              <DialogTitle>
                {state.link ? t('richText.editLink') : t('richText.insertLink')}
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
              {state.link && (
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
                onClick={() => setLinkDialogOpen(false)}
              >
                {t('common:actions.cancel')}
              </Button>
              <Button type="submit">
                {state.link ? t('richText.update') : t('richText.insert')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {imageDialogOpen && siteId ? (
        <MediaPickerDialog
          open={imageDialogOpen}
          onOpenChange={setImageDialogOpen}
          siteId={siteId}
          title={t('richText.insertImage')}
          sources={['library', 'upload', 'url']}
          allowVariantSelection
          onSelectAsset={(asset, renditionUrl) =>
            insertImageSrc(renditionUrl || asset.url)
          }
          onSelectUrl={(url) => insertImageSrc(url)}
        />
      ) : imageDialogOpen ? (
        <Dialog open={imageDialogOpen} onOpenChange={setImageDialogOpen}>
          <DialogContent>
            <DialogHeader>
              <DialogTitle>{t('richText.insertImage')}</DialogTitle>
            </DialogHeader>
            <div className="space-y-4 py-4">
              <div className="space-y-2">
                <Label htmlFor="image-url">{t('richText.imageUrl')}</Label>
                <Input
                  id="image-url"
                  placeholder="https://example.com/image.jpg"
                  value={imageUrl}
                  onChange={(e) => setImageUrl(e.target.value)}
                />
              </div>
            </div>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setImageDialogOpen(false)}
              >
                {t('common:actions.cancel')}
              </Button>
              <Button onClick={addImage}>{t('richText.insert')}</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      ) : null}

      <Dialog open={tableDialogOpen} onOpenChange={setTableDialogOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('richText.insertTable')}</DialogTitle>
          </DialogHeader>
          <div className="grid grid-cols-2 gap-4 py-4">
            <div className="space-y-2">
              <Label htmlFor="table-rows">{t('richText.rows')}</Label>
              <Input
                id="table-rows"
                type="number"
                min="1"
                value={tableRows}
                onChange={(e) => setTableRows(parseInt(e.target.value) || 1)}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="table-cols">{t('richText.columns')}</Label>
              <Input
                id="table-cols"
                type="number"
                min="1"
                value={tableCols}
                onChange={(e) => setTableCols(parseInt(e.target.value) || 1)}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setTableDialogOpen(false)}>
              {t('common:actions.cancel')}
            </Button>
            <Button onClick={addTable}>{t('richText.insertTable')}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
});

/**
 * Words in the document. Counting walks the whole document, so it runs once
 * typing pauses rather than on every keystroke, and never for selection-only
 * transactions. This keeps long articles cheap to edit.
 */
function useWordCount(editor: Editor | null): number {
  const [words, setWords] = useState(() => (editor ? editorWords(editor) : 0));

  useEffect(() => {
    if (!editor) return;
    setWords(editorWords(editor));
    let pendingCount: number | undefined;
    const handleTransaction = ({
      transaction,
    }: {
      transaction: { docChanged: boolean };
    }) => {
      if (!transaction.docChanged) return;
      window.clearTimeout(pendingCount);
      pendingCount = window.setTimeout(
        () => setWords(editorWords(editor)),
        WORD_COUNT_DELAY_MS,
      );
    };
    editor.on('transaction', handleTransaction);
    return () => {
      editor.off('transaction', handleTransaction);
      window.clearTimeout(pendingCount);
    };
  }, [editor]);

  return words;
}

function editorWords(editor: Editor) {
  const { doc } = editor.state;
  // Block separators keep words in adjacent paragraphs from merging.
  return countWords(doc.textBetween(0, doc.content.size, ' ', ' '));
}

/** Compares documents by value: the server may return keys in another order. */
function sameEditorDocument(left: unknown, right: unknown): boolean {
  const sorted = (_key: string, value: unknown) =>
    value && typeof value === 'object' && !Array.isArray(value)
      ? Object.fromEntries(
          Object.entries(value).sort(([a], [b]) =>
            a < b ? -1 : a > b ? 1 : 0,
          ),
        )
      : value;
  return JSON.stringify(left, sorted) === JSON.stringify(right, sorted);
}

export function TipTapEditor({
  content,
  onChange,
  siteId,
  onImageInsert,
  onReady,
  ariaLabel,
  readOnly = false,
  variant = 'boxed',
  onAIAssist,
  onWordCountChange,
  toolbarContainer,
}: TipTapEditorProps) {
  const { t } = useTranslation('content');
  const variantClasses = VARIANT_CLASSES[variant];
  const normalizedContent = useMemo(
    () => normalizeEditorContent(content),
    [content],
  );
  const lastEmittedContent = useRef<Record<string, unknown> | null>(null);
  const readOnlyRef = useRef(readOnly);

  useEffect(() => {
    readOnlyRef.current = readOnly;
  }, [readOnly]);

  const editor = useEditor({
    extensions: [
      StarterKit.configure({
        heading: {
          levels: [...EDITOR_HEADING_LEVELS],
        },
        link: {
          openOnClick: false,
        },
        underline: {},
      }),
      Image,
      Placeholder.configure({
        placeholder: t('richText.placeholder'),
      }),
      Table.configure({
        resizable: true,
      }),
      TableRow,
      TableHeader,
      TableCell,
    ],
    content: normalizedContent,
    editable: !readOnly,
    onUpdate: ({ editor, transaction }) => {
      // TipTap also emits update for changes that leave the document alone,
      // such as toggling editable. Only a real document change is an edit.
      if (readOnlyRef.current || !transaction.docChanged) return;
      const next = editor.getJSON();
      lastEmittedContent.current = next;
      onChange(next);
    },
    editorProps: {
      attributes: {
        'aria-label': ariaLabel || t('richText.editorLabel'),
        class: variantClasses.content,
      },
    },
  });

  useEffect(() => {
    // Toggling editable is not a user edit, so it must not emit an update.
    editor?.setEditable(!readOnly, false);
  }, [editor, readOnly]);

  const insertImage = useCallback(
    (url: string) => {
      if (editor && url) {
        editor.chain().focus().setImage({ src: url }).run();
      }
    },
    [editor],
  );

  useEffect(() => {
    if (editor && onReady) {
      onReady(insertImage);
    }
  }, [editor, onReady, insertImage]);

  useEffect(() => {
    if (editor && content !== lastEmittedContent.current) {
      const currentContent = editor.getJSON();
      if (!sameEditorDocument(currentContent, normalizedContent)) {
        // Prop hydration is not a user edit. TipTap v3 emits onUpdate from
        // setContent by default, which would incorrectly dirty the form.
        editor.commands.setContent(normalizedContent, { emitUpdate: false });
      }
    }
  }, [editor, normalizedContent, content]);

  const words = useWordCount(editor);
  useEffect(() => {
    onWordCountChange?.(words);
  }, [words, onWordCountChange]);

  const toolbar = editor && !readOnly && (
    <Toolbar
      editor={editor}
      siteId={siteId}
      onImageInsert={onImageInsert}
      onAIAssist={onAIAssist}
      aiAssistLabel={
        ariaLabel
          ? t('settings.aiAssistFor', { field: ariaLabel })
          : t('editor.aiAssist')
      }
      labelledAI={variantClasses.labelledAI}
      className={variantClasses.toolbar}
    />
  );

  return (
    // No overflow clipping here: it would break the sticky toolbar.
    <div className={variantClasses.root}>
      {toolbarContainer === undefined
        ? toolbar
        : toolbarContainer &&
          toolbar &&
          createPortal(toolbar, toolbarContainer)}
      <EditorContent editor={editor} />
      {variantClasses.stats !== null && (
        <div
          className={cn(
            'py-2 text-right text-xs text-muted-foreground tabular-nums',
            variantClasses.stats,
          )}
        >
          {formatReadingStats(words)}
        </div>
      )}
    </div>
  );
}
