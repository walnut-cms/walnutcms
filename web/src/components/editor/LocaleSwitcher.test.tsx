import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { EntryTranslation, SiteLocale } from '@/lib/api';
import { LocaleSwitcher } from './LocaleSwitcher';

const locales: SiteLocale[] = [
  { code: 'en', name: 'English', is_default: true },
  { code: 'fr', name: 'French', is_default: false, fallback_code: 'en' },
  { code: 'de', name: 'German', is_default: false },
];

const translations: EntryTranslation[] = [
  { entry_id: 'entry-en', locale: 'en', stage_key: 'published' },
  {
    entry_id: 'entry-fr',
    locale: 'fr',
    stage_key: 'published',
    shared_fields_stale: true,
  },
];

function renderSwitcher(
  props: Partial<Parameters<typeof LocaleSwitcher>[0]> = {},
) {
  return render(
    <LocaleSwitcher
      locales={locales}
      currentLocale="en"
      translations={translations}
      sourceLocale="en"
      onOpenTranslation={vi.fn()}
      onAddTranslation={vi.fn()}
      aiAvailable
      {...props}
    />,
  );
}

describe('LocaleSwitcher', () => {
  it('opens an existing translation and flags out-of-date shared fields', async () => {
    const user = userEvent.setup();
    const onOpenTranslation = vi.fn();
    renderSwitcher({ onOpenTranslation });

    await user.click(screen.getByRole('button', { name: 'Language: English' }));
    const french = await screen.findByRole('menuitem', { name: /French/ });
    expect(french).toHaveTextContent('Shared fields out of date');

    await user.click(french);
    expect(onOpenTranslation).toHaveBeenCalledWith('entry-fr');
  });

  // Submenus are driven by keyboard here: jsdom has no layout, so moving the
  // pointer into a submenu reads as leaving it.
  it('starts a missing translation as a copy or with AI', async () => {
    const user = userEvent.setup();
    const onAddTranslation = vi.fn();
    renderSwitcher({ onAddTranslation });

    await user.click(screen.getByRole('button', { name: 'Language: English' }));
    (await screen.findByRole('menuitem', { name: /Add German/ })).focus();
    await user.keyboard('{ArrowRight}');
    expect(
      await screen.findByRole('menuitem', { name: 'Copy from English' }),
    ).toHaveFocus();
    await user.keyboard('{ArrowDown}');
    expect(
      screen.getByRole('menuitem', { name: 'Translate from English with AI' }),
    ).toHaveFocus();
    await user.keyboard('{Enter}');

    expect(onAddTranslation).toHaveBeenCalledWith('de', 'ai');
  });

  it('offers only a copy when the AI plugin is not available', async () => {
    const user = userEvent.setup();
    const onAddTranslation = vi.fn();
    renderSwitcher({ onAddTranslation, aiAvailable: false });

    await user.click(screen.getByRole('button', { name: 'Language: English' }));
    (await screen.findByRole('menuitem', { name: /Add German/ })).focus();
    await user.keyboard('{ArrowRight}');
    expect(
      await screen.findByRole('menuitem', { name: 'Copy from English' }),
    ).toHaveFocus();
    expect(
      screen.queryByRole('menuitem', { name: /with AI/ }),
    ).not.toBeInTheDocument();
    await user.keyboard('{Enter}');

    expect(onAddTranslation).toHaveBeenCalledWith('de', 'copy');
  });

  it('shows an archived translation as archived, not as its old stage', async () => {
    const user = userEvent.setup();
    renderSwitcher({
      translations: [
        translations[0],
        { ...translations[1], is_archived: true },
      ],
    });

    await user.click(screen.getByRole('button', { name: 'Language: English' }));

    const french = await screen.findByRole('menuitem', { name: /French/ });
    expect(french).toHaveTextContent('Archived');
    expect(french).not.toHaveTextContent('Published');
  });

  it('lets a new entry choose its language instead', async () => {
    const user = userEvent.setup();
    const onChooseNewLocale = vi.fn();
    renderSwitcher({ translations: [], onChooseNewLocale });

    await user.click(screen.getByRole('button', { name: 'Language: English' }));
    expect(await screen.findByText('Write this entry in')).toBeInTheDocument();
    await user.click(screen.getByRole('menuitem', { name: /German/ }));

    expect(onChooseNewLocale).toHaveBeenCalledWith('de');
  });
});
