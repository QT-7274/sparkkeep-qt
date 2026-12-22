import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { CardItem } from './CardItem';
import { CardModal } from './CardModal';
import { SwipeCard } from './triage/SwipeCard';
import { CardActionsProvider, CardActions } from '../context/CardActionsContext';
import { LocaleProvider } from '../i18n';
import { Card } from '../types';

vi.mock('../api', () => ({
  fetchCard: vi.fn().mockResolvedValue(null),
  fetchCardResearch: vi.fn().mockResolvedValue(null),
  addCardComment: vi.fn().mockResolvedValue(null),
  getErrorMessage: (e: unknown) => String(e),
  fetchCapture: vi.fn().mockResolvedValue(null),
  createCard: vi.fn().mockResolvedValue({}),
  getSettings: vi.fn().mockResolvedValue({ ok: true, settings: {} }),
  reanalyzeCard: vi.fn().mockResolvedValue({ ok: false }),
}));

const makeCard = (overrides: Partial<Card> = {}): Card => ({
  id: 501,
  title: 'Cover Test Card',
  summary: 'Summary text',
  tldr: 'TLDR text',
  status: 'inbox',
  horizon: 'short-term',
  type: 'article',
  source_url: 'https://example.com/post',
  source_note: '',
  cover_image: 'https://cdn.example.com/hero.jpg',
  tags: [],
  created_at: new Date().toISOString(),
  updated_at: new Date().toISOString(),
  ...overrides,
});

const mockActions: CardActions = {
  onSelectCard: vi.fn(),
  onStatusChange: vi.fn(),
  onResearch: vi.fn(),
  onRetry: vi.fn(),
  onUpdateCard: vi.fn(),
  showToast: vi.fn(),
};

describe('Cover Image UI', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('CardItem shows cover in comfortable mode, hides in compact mode, and collapses on error', () => {
    const card = makeCard();
    const { container, rerender } = render(
      <LocaleProvider locale="en">
        <CardActionsProvider value={mockActions}>
          <CardItem card={card} density="comfortable" />
        </CardActionsProvider>
      </LocaleProvider>
    );

    const img = container.querySelector('.card-cover-img');
    expect(img).not.toBeNull();
    expect(img?.getAttribute('src')).toBe('https://cdn.example.com/hero.jpg');
    expect(img?.getAttribute('referrerpolicy')).toBe('no-referrer');
    expect(img?.getAttribute('loading')).toBe('lazy');

    // Compact mode hides cover
    rerender(
      <LocaleProvider locale="en">
        <CardActionsProvider value={mockActions}>
          <CardItem card={card} density="compact" />
        </CardActionsProvider>
      </LocaleProvider>
    );
    expect(container.querySelector('.card-cover-wrap')).toBeNull();

    // Back to comfortable, trigger onError -> collapses container cleanly
    rerender(
      <LocaleProvider locale="en">
        <CardActionsProvider value={mockActions}>
          <CardItem card={card} density="comfortable" />
        </CardActionsProvider>
      </LocaleProvider>
    );
    const imgAgain = container.querySelector('.card-cover-img');
    expect(imgAgain).not.toBeNull();
    fireEvent.error(imgAgain!);
    expect(container.querySelector('.card-cover-wrap')).toBeNull();
  });

  it('CardModal renders cover banner, opens lightbox, validates and updates/clears cover URL', () => {
    const onUpdate = vi.fn();
    const card = makeCard();
    const { container } = render(
      <LocaleProvider locale="en">
        <CardModal
          card={card}
          onClose={vi.fn()}
          onUpdate={onUpdate}
          onResearch={vi.fn()}
          onRetry={vi.fn()}
          settings={null}
        />
      </LocaleProvider>
    );

    const img = container.querySelector('.modal-cover-img');
    expect(img).not.toBeNull();
    expect(img?.getAttribute('referrerpolicy')).toBe('no-referrer');

    // Click opens lightbox
    fireEvent.click(img!);
    expect(container.querySelector('.cover-lightbox img')?.getAttribute('src')).toBe('https://cdn.example.com/hero.jpg');

    // Close lightbox
    fireEvent.click(container.querySelector('.cover-lightbox-close')!);
    expect(container.querySelector('.cover-lightbox')).toBeNull();

    // Open editor, enter invalid URL -> shows validation error, does not call onUpdate
    fireEvent.click(screen.getByRole('button', { name: 'Edit cover' }));
    const input = container.querySelector('.modal-cover-input') as HTMLInputElement;
    expect(input).not.toBeNull();
    fireEvent.change(input, { target: { value: 'javascript:alert(1)' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(container.querySelector('.modal-cover-error')).not.toBeNull();
    expect(onUpdate).not.toHaveBeenCalled();

    // Enter valid URL -> saves via onUpdate
    fireEvent.change(input, { target: { value: 'https://cdn.example.com/new-cover.webp' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    expect(onUpdate).toHaveBeenCalledWith(501, { cover_image: 'https://cdn.example.com/new-cover.webp' });

    // Clear cover -> calls onUpdate with empty string and removes banner
    fireEvent.click(screen.getByRole('button', { name: 'Clear' }));
    expect(onUpdate).toHaveBeenCalledWith(501, { cover_image: '' });
    expect(container.querySelector('.modal-cover-wrap')).toBeNull();
  });

  it('SwipeCard shows cover banner with no-referrer and collapses on error', () => {
    const zoneRefs = { current: { 'short-term': null, 'medium-term': null, 'long-term': null } };
    const { container } = render(
      <LocaleProvider locale="en">
        <SwipeCard
          card={makeCard()}
          remainingSiblings={0}
          expanded={false}
          exit={null}
          zoneRefs={zoneRefs}
          onToggleExpand={vi.fn()}
          onOpenDetail={vi.fn()}
          onRetryAnalysis={vi.fn()}
          onRetryResearch={vi.fn()}
          onDismissSiblings={vi.fn()}
          onDragSignal={vi.fn()}
          onCommit={vi.fn()}
        />
      </LocaleProvider>
    );

    const img = container.querySelector('.deck-card-cover-img');
    expect(img).not.toBeNull();
    expect(img?.getAttribute('referrerpolicy')).toBe('no-referrer');
    fireEvent.error(img!);
    expect(container.querySelector('.deck-card-cover-wrap')).toBeNull();
  });
});
