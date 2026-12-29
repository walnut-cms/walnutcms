import {
  BracketsCurly,
  ListBullets,
  ListNumbers,
  TextB,
  TextItalic,
} from '@phosphor-icons/react';
import Placeholder from '@tiptap/extension-placeholder';
import { Plugin } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import {
  type Editor,
  EditorContent,
  Extension,
  useEditor,
  useEditorState,
} from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import { useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { LinkButton, ToolbarButton } from '@/components/editor/editorToolbar';
import { Button } from '@/components/ui/button';
import type { FormField } from '@/lib/api';
import { ANSWER_TOKEN, ANSWER_TOKEN_CLASS, toEmailLink } from './formEmail';
import { InsertAnswerMenu } from './InsertAnswerMenu';

/** Marks each `{field_key}` in the text, without changing the document. */
const AnswerTokens = Extension.create({
  name: 'answerTokens',
  addProseMirrorPlugins() {
    return [
      new Plugin({
        props: {
          decorations({ doc }) {
            const tokens: Decoration[] = [];
            doc.descendants((node, position) => {
              for (const match of node.text?.matchAll(ANSWER_TOKEN) ?? []) {
                const start = position + match.index;
                tokens.push(
                  Decoration.inline(start, start + match[0].length, {
                    class: ANSWER_TOKEN_CLASS,
                  }),
                );
              }
            });
            return DecorationSet.create(doc, tokens);
          },
        },
      }),
    ];
  },
});

const isDocument = (value: Record<string, unknown>) => value.type === 'doc';

/**
 * Writes the text of an email. It offers only what every mail app shows the
 * same way, and what the server accepts: paragraphs, lists, bold, italic and
 * links. An empty text is reported as an empty object.
 */
export function EmailBodyEditor({
  id,
  label,
  value,
  onChange,
  fields,
  placeholder = '',
  invalid = false,
  describedBy,
}: {
  id: string;
  label: string;
  value: Record<string, unknown>;
  onChange: (value: Record<string, unknown>) => void;
  fields: FormField[];
  placeholder?: string;
  invalid?: boolean;
  describedBy?: string;
}) {
  const lastEmitted = useRef(value);
  const editor = useEditor({
    extensions: [
      StarterKit.configure({
        blockquote: false,
        code: false,
        codeBlock: false,
        heading: false,
        horizontalRule: false,
        strike: false,
        trailingNode: false,
        underline: false,
        link: { openOnClick: false, defaultProtocol: 'https' },
      }),
      Placeholder.configure({ placeholder }),
      AnswerTokens,
    ],
    content: isDocument(value) ? value : '',
    onUpdate: ({ editor, transaction }) => {
      if (!transaction.docChanged) return;
      const next = editor.getText().trim() ? editor.getJSON() : {};
      lastEmitted.current = next;
      onChange(next);
    },
  });

  useEffect(() => {
    editor?.setOptions({
      editorProps: {
        attributes: {
          id,
          'aria-label': label,
          role: 'textbox',
          'aria-multiline': 'true',
          class: 'email-body px-4 py-3 text-sm focus:outline-none',
          ...(invalid && { 'aria-invalid': 'true' }),
          ...(describedBy && { 'aria-describedby': describedBy }),
        },
      },
    });
  }, [editor, id, label, invalid, describedBy]);

  useEffect(() => {
    // Text that did not come from typing here, such as an AI translation.
    if (!editor || value === lastEmitted.current) return;
    const changed =
      JSON.stringify(value) !== JSON.stringify(lastEmitted.current);
    lastEmitted.current = value;
    if (!changed) return;
    editor.commands.setContent(isDocument(value) ? value : '', {
      emitUpdate: false,
    });
  }, [editor, value]);

  return (
    <div
      className={
        invalid
          ? 'rounded-lg border border-destructive bg-card dark:bg-surface-raised'
          : 'rounded-lg border border-border-strong bg-card shadow-xs transition-[border-color,box-shadow] focus-within:border-brand focus-within:ring-[3px] focus-within:ring-brand/15 dark:bg-surface-raised'
      }
    >
      {editor && <EmailBodyToolbar editor={editor} fields={fields} />}
      <EditorContent editor={editor} />
    </div>
  );
}

function EmailBodyToolbar({
  editor,
  fields,
}: {
  editor: Editor;
  fields: FormField[];
}) {
  const { t } = useTranslation(['forms', 'content']);
  const active = useEditorState({
    editor,
    selector: ({ editor: current }) => ({
      bold: current.isActive('bold'),
      italic: current.isActive('italic'),
      link: current.isActive('link'),
      bulletList: current.isActive('bulletList'),
      orderedList: current.isActive('orderedList'),
    }),
  });
  return (
    <div
      role="toolbar"
      aria-label={t('content:richText.formatting')}
      className="flex flex-wrap items-center gap-0.5 border-b border-border px-1.5 py-1"
    >
      <ToolbarButton
        label={t('content:richText.bold')}
        shortcut="Mod+B"
        icon={TextB}
        onClick={() => editor.chain().focus().toggleBold().run()}
        isActive={active.bold}
      />
      <ToolbarButton
        label={t('content:richText.italic')}
        shortcut="Mod+I"
        icon={TextItalic}
        onClick={() => editor.chain().focus().toggleItalic().run()}
        isActive={active.italic}
      />
      <LinkButton editor={editor} active={active.link} toUrl={toEmailLink} />
      <ToolbarButton
        label={t('content:richText.bulletList')}
        shortcut="Mod+Shift+8"
        icon={ListBullets}
        onClick={() => editor.chain().focus().toggleBulletList().run()}
        isActive={active.bulletList}
      />
      <ToolbarButton
        label={t('content:richText.numberedList')}
        shortcut="Mod+Shift+7"
        icon={ListNumbers}
        onClick={() => editor.chain().focus().toggleOrderedList().run()}
        isActive={active.orderedList}
      />
      <InsertAnswerMenu
        fields={fields}
        onInsert={(token) => editor.commands.insertContent(token)}
        onClosed={() => editor.commands.focus()}
      >
        <Button
          type="button"
          variant="ghost"
          size="xs"
          className="ml-auto text-muted-foreground hover:text-foreground"
        >
          <BracketsCurly />
          {t('emails.insertAnswer')}
        </Button>
      </InsertAnswerMenu>
    </div>
  );
}
