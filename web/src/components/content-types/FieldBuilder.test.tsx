import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { removeOnSaveNote, useConfirmDelete } from '@/hooks/useConfirmDelete';
import { i18n } from '@/i18n';
import type { ContentField } from '@/lib/api';
import { withDraftKey } from '@/lib/draftKey';
import { renderWithProviders } from '@/test/render';
import {
  FieldBuilderProvider,
  FieldList,
  useFieldBuilderState,
} from './FieldBuilder';

/** Hosts a field list and exposes the fields it would save. */
function Harness({
  initial,
  readOnly = false,
}: {
  initial: ContentField[];
  readOnly?: boolean;
}) {
  const [fields, setFields] = useState(initial);
  const builder = useFieldBuilderState();
  const { confirmDelete, dialog } = useConfirmDelete();
  return (
    <>
      <FieldBuilderProvider
        value={{
          isOpen: builder.isOpen,
          toggle: builder.toggle,
          open: (key) => builder.setOpen([key], true),
          followsLabel: builder.followsLabel,
          setFollowsLabel: builder.setFollowsLabel,
          isSaved: () => false,
          errors: {},
          titleFieldKey: 'title',
          canShare: () => false,
          contentTypes: [
            { key: 'article', name: 'Article' },
            { key: 'author', name: 'Author' },
          ],
          readOnly,
          confirmRemoval: (subject, isBlank) =>
            isBlank
              ? Promise.resolve(true)
              : confirmDelete({
                  title: i18n.t('confirm.removeTitle', { subject }),
                  description: removeOnSaveNote(),
                  confirmLabel: i18n.t('actions.remove'),
                }),
        }}
      >
        <FieldList fields={fields} onChange={setFields} />
      </FieldBuilderProvider>
      {dialog}
      <output data-testid="fields">{JSON.stringify(fields)}</output>
    </>
  );
}

function savedFields(): ContentField[] {
  return JSON.parse(screen.getByTestId('fields').textContent || '[]');
}

function savedField(): ContentField {
  return savedFields()[0];
}

const textField = (patch: Partial<ContentField> = {}): ContentField =>
  withDraftKey({ key: 'sku', label: 'SKU', type: 'text', ...patch });

async function openRow(
  user: ReturnType<typeof userEvent.setup>,
  label: string,
) {
  await user.click(
    screen.getByRole('button', { name: new RegExp(`^${label}`) }),
  );
}

describe('FieldList', () => {
  it('fills a new field key from its label until the key is typed', async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness initial={[]} />);

    await user.click(screen.getByRole('button', { name: 'Add field' }));
    await user.type(screen.getByLabelText('Label'), 'Hero image');
    expect(screen.getByLabelText('Key')).toHaveValue('hero_image');

    await user.clear(screen.getByLabelText('Key'));
    await user.type(screen.getByLabelText('Key'), 'cover');
    await user.type(screen.getByLabelText('Label'), 's');
    expect(savedField()).toMatchObject({ label: 'Hero images', key: 'cover' });
  });

  it('keeps the key of a saved field when its label changes', async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness initial={[textField()]} />);

    await openRow(user, 'SKU');
    await user.type(screen.getByLabelText('Label'), ' code');

    expect(savedField()).toMatchObject({ label: 'SKU code', key: 'sku' });
  });

  it('moves and duplicates fields from the row menu', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <Harness
        initial={[
          textField(),
          withDraftKey({ key: 'price', label: 'Price', type: 'number' }),
        ]}
      />,
    );

    await user.click(screen.getByRole('button', { name: 'Actions for Price' }));
    await user.click(screen.getByRole('menuitem', { name: 'Move up' }));
    expect(savedFields().map((field) => field.key)).toEqual(['price', 'sku']);

    await user.click(screen.getByRole('button', { name: 'Actions for SKU' }));
    await user.click(screen.getByRole('menuitem', { name: 'Duplicate' }));
    expect(savedFields().map((field) => field.key)).toEqual([
      'price',
      'sku',
      'sku_2',
    ]);
    expect(savedFields()[2].label).toBe('SKU copy');
  });

  it('limits a reference to the content types that are checked', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <Harness
        initial={[
          withDraftKey({
            key: 'author',
            label: 'Author',
            type: 'reference',
          }) as ContentField,
        ]}
      />,
    );

    await openRow(user, 'Author');
    await user.click(screen.getByRole('checkbox', { name: 'Author' }));
    expect(savedField().allowed_types).toEqual(['author']);
  });

  it('leaves block lists out of the types a block field can take', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <Harness
        initial={[
          withDraftKey({
            key: 'body',
            label: 'Body',
            type: 'block_list',
            blocks: [
              withDraftKey({
                key: 'quote',
                label: 'Quote',
                fields: [],
              }),
            ],
          }) as ContentField,
        ]}
      />,
    );

    await openRow(user, 'Body');
    await user.click(
      screen.getByRole('button', { name: 'Add field to block' }),
    );
    const typePickers = screen.getAllByRole('combobox', { name: 'Type' });
    await user.click(typePickers[typePickers.length - 1]);
    expect(screen.queryByRole('option', { name: 'Blocks' })).toBeNull();
    expect(screen.getByRole('option', { name: 'Text' })).toBeInTheDocument();
  });

  it('shows saved settings without editing controls when read-only', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <Harness initial={[textField({ max_length: 12 })]} readOnly />,
    );

    expect(screen.queryByRole('button', { name: 'Add field' })).toBeNull();
    await openRow(user, 'SKU');
    expect(screen.getByLabelText('Label')).toBeDisabled();
    expect(screen.getByLabelText('Max length')).toHaveValue(12);
  });
});

describe('FieldList rules', () => {
  it('keeps rules collapsed until asked and edits text constraints', async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness initial={[textField()]} />);
    await openRow(user, 'SKU');

    expect(screen.queryByLabelText('Max length')).not.toBeInTheDocument();
    await user.click(
      screen.getByRole('button', { name: 'Validation and default' }),
    );

    fireEvent.change(screen.getByLabelText('Help text'), {
      target: { value: 'Printed on the label' },
    });
    fireEvent.change(screen.getByLabelText('Min length'), {
      target: { value: '3' },
    });
    fireEvent.change(screen.getByLabelText('Max length'), {
      target: { value: '12' },
    });
    fireEvent.change(screen.getByLabelText('Pattern (regular expression)'), {
      target: { value: '^[A-Z0-9-]+$' },
    });
    fireEvent.change(screen.getByLabelText('Default value'), {
      target: { value: 'SKU-1' },
    });

    expect(savedField()).toMatchObject({
      help_text: 'Printed on the label',
      min_length: 3,
      max_length: 12,
      pattern: '^[A-Z0-9-]+$',
      default_value: 'SKU-1',
    });

    fireEvent.change(screen.getByLabelText('Max length'), {
      target: { value: '' },
    });
    expect(savedField()).not.toHaveProperty('max_length');
  });

  it('opens with existing rules and offers number bounds for number fields', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <Harness
        initial={[
          withDraftKey({
            key: 'rating',
            label: 'Rating',
            type: 'number',
            min: 1,
            max: 5,
          }),
        ]}
      />,
    );
    await openRow(user, 'Rating');

    expect(screen.getByLabelText('Min value')).toHaveValue(1);
    expect(screen.getByLabelText('Max value')).toHaveValue(5);
    expect(screen.queryByLabelText('Max length')).not.toBeInTheDocument();
  });

  it('drops type-specific rules when the type changes but keeps help text', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <Harness
        initial={[
          textField({
            help_text: 'Printed on the label',
            max_length: 12,
            pattern: '^[A-Z]+$',
            default_value: 'ABC',
          }),
        ]}
      />,
    );
    await openRow(user, 'SKU');

    await user.click(screen.getByRole('combobox', { name: 'Type' }));
    await user.click(screen.getByRole('option', { name: 'Number' }));

    const field = savedField();
    expect(field.type).toBe('number');
    expect(field.help_text).toBe('Printed on the label');
    expect(field).not.toHaveProperty('max_length');
    expect(field).not.toHaveProperty('pattern');
    expect(field).not.toHaveProperty('default_value');
  });

  it('clears a single default when the field becomes a list', async () => {
    const user = userEvent.setup();
    renderWithProviders(
      <Harness initial={[textField({ default_value: 'ABC' })]} />,
    );
    await openRow(user, 'SKU');

    await user.click(screen.getByRole('switch', { name: 'Multiple values' }));

    expect(savedField()).toMatchObject({ multiple: true });
    expect(savedField()).not.toHaveProperty('default_value');
    expect(screen.queryByLabelText('Default value')).not.toBeInTheDocument();
  });

  it('keeps length rules whole numbers', async () => {
    const user = userEvent.setup();
    renderWithProviders(<Harness initial={[textField()]} />);
    await openRow(user, 'SKU');
    await user.click(
      screen.getByRole('button', { name: 'Validation and default' }),
    );

    fireEvent.change(screen.getByLabelText('Min length'), {
      target: { value: '2.5' },
    });

    expect(savedField()).toMatchObject({ min_length: 2 });
  });

  it('keeps a select default pointing at an existing option', async () => {
    const user = userEvent.setup();
    const selectField = withDraftKey({
      key: 'status',
      label: 'Status',
      type: 'select',
      default_value: 'draft',
      options: [
        withDraftKey({ label: 'Draft', value: 'draft' }),
        withDraftKey({ label: 'Live', value: 'live' }),
      ],
    }) as ContentField;
    renderWithProviders(<Harness initial={[selectField]} />);
    await openRow(user, 'Status');

    fireEvent.change(screen.getByLabelText('Option 1 value'), {
      target: { value: 'pending' },
    });
    expect(savedField()).toMatchObject({ default_value: 'pending' });

    fireEvent.click(
      screen.getAllByRole('button', { name: 'Remove option' })[0],
    );
    // A filled-in option is removed only after confirming.
    const confirmation = await screen.findByRole('alertdialog', {
      name: 'Remove the option “Draft”?',
    });
    expect(savedField().options).toHaveLength(2);
    fireEvent.click(
      within(confirmation).getByRole('button', { name: 'Remove' }),
    );
    await waitFor(() => expect(savedField().options).toHaveLength(1));
    expect(savedField()).not.toHaveProperty('default_value');
  });
});
