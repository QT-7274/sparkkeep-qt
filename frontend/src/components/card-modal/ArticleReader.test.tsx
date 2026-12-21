import { describe, it, expect } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { LocaleProvider } from '../../i18n';
import { ArticleReader } from './ArticleReader';

function renderWithLocale(ui: React.ReactElement) {
  return render(<LocaleProvider>{ui}</LocaleProvider>);
}

describe('ArticleReader', () => {
  it('sets referrerpolicy=no-referrer on images, wraps tables for horizontal scroll, and opens lightbox on image click', () => {
    const html = `
      <h2>Section</h2>
      <p>Hello world</p>
      <table><tr><th>Col A</th><th>Col B</th></tr><tr><td>1</td><td>2</td></tr></table>
      <img src="https://cdn.example.com/photo.jpg" alt="Demo Photo" />
    `;
    const { container } = renderWithLocale(
      <ArticleReader
        html={html}
        title="Test Article"
        sourceUrl="https://example.com/post"
        truncated={false}
      />
    );

    const img = container.querySelector('.article-reader-content img');
    expect(img).not.toBeNull();
    expect(img?.getAttribute('referrerpolicy')).toBe('no-referrer');

    const tableWrap = container.querySelector('.article-table-wrap table');
    expect(tableWrap).not.toBeNull();

    // Click image opens lightbox
    fireEvent.click(img!);
    const lightboxImg = container.querySelector('.article-lightbox img');
    expect(lightboxImg).not.toBeNull();
    expect(lightboxImg?.getAttribute('src')).toBe('https://cdn.example.com/photo.jpg');
    expect(lightboxImg?.getAttribute('referrerpolicy')).toBe('no-referrer');

    // Close lightbox via close button
    const closeBtn = container.querySelector('.article-lightbox-close');
    expect(closeBtn).not.toBeNull();
    fireEvent.click(closeBtn!);
    expect(container.querySelector('.article-lightbox')).toBeNull();
  });

  it('shows truncation banner with source link when truncated=true', () => {
    renderWithLocale(
      <ArticleReader
        html="<p>Short excerpt</p>"
        title="Long Article"
        sourceUrl="https://example.com/long"
        truncated={true}
      />
    );

    const banner = screen.getByRole('status');
    expect(banner).toBeTruthy();
    const links = screen.getAllByRole('link');
    expect(links.some((a) => a.getAttribute('href') === 'https://example.com/long')).toBe(true);
  });
});
