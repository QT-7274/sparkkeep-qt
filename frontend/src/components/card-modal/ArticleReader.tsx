import React, { useEffect, useMemo, useState } from 'react';
import { AlertTriangle, BookOpen, ExternalLink, X } from 'lucide-react';
import { useLocale } from '../../i18n';
import '../../styles/article-reader.css';

export interface ArticleReaderProps {
  html: string;
  title?: string;
  sourceUrl?: string;
  truncated?: boolean;
}

function enhanceArticleHtml(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  if (typeof DOMParser !== 'undefined') {
    try {
      const parser = new DOMParser();
      const doc = parser.parseFromString(`<div id="sk-reader-root">${trimmed}</div>`, 'text/html');
      const root = doc.getElementById('sk-reader-root');
      if (root) {
        root.querySelectorAll('img').forEach((img) => {
          img.setAttribute('referrerpolicy', 'no-referrer');
          img.setAttribute('loading', 'lazy');
          img.classList.add('article-zoomable-img');
        });
        root.querySelectorAll('table').forEach((table) => {
          if (table.parentElement?.classList.contains('article-table-wrap')) return;
          const wrap = doc.createElement('div');
          wrap.className = 'article-table-wrap';
          table.parentNode?.insertBefore(wrap, table);
          wrap.appendChild(table);
        });
        return root.innerHTML;
      }
    } catch {
      // Fallback to raw sanitized HTML
    }
  }
  return trimmed;
}

/** Renders a sanitized article HTML snapshot with comfortable typography, horizontal scroll for code/tables, and click-to-zoom image lightbox. */
export const ArticleReader: React.FC<ArticleReaderProps> = ({
  html,
  title,
  sourceUrl,
  truncated = false,
}) => {
  const { t } = useLocale();
  const [lightbox, setLightbox] = useState<{ src: string; alt: string } | null>(null);

  const enhancedHtml = useMemo(() => enhanceArticleHtml(html), [html]);

  useEffect(() => {
    if (!lightbox) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setLightbox(null);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [lightbox]);

  if (!enhancedHtml) return null;

  const handleContentClick = (e: React.MouseEvent<HTMLDivElement>) => {
    const target = e.target as HTMLElement | null;
    if (target && target.tagName === 'IMG') {
      const img = target as HTMLImageElement;
      const src = img.getAttribute('src') || img.src;
      if (src) {
        e.preventDefault();
        setLightbox({ src, alt: img.getAttribute('alt') || title || '' });
      }
    }
  };

  return (
    <section className="article-reader" aria-label={t('cards.modal.originalArticle')}>
      <div className="article-reader-header">
        <div className="article-reader-header-left">
          <BookOpen size={14} strokeWidth={1.7} />
          <span>{t('cards.modal.originalArticle')}</span>
          {title ? <span className="article-reader-title-hint">{title}</span> : null}
        </div>
        {sourceUrl ? (
          <a
            className="article-reader-source"
            href={sourceUrl}
            target="_blank"
            rel="noopener noreferrer"
          >
            <ExternalLink size={12} />
            <span>{t('cards.modal.openSource')}</span>
          </a>
        ) : null}
      </div>

      {truncated ? (
        <div className="article-truncated-banner" role="status">
          <AlertTriangle size={14} />
          <span>{t('cards.modal.articleTruncatedNotice')}</span>
          {sourceUrl ? (
            <a href={sourceUrl} target="_blank" rel="noopener noreferrer">
              {t('cards.modal.openSource')}
            </a>
          ) : null}
        </div>
      ) : null}

      <div className="article-reader-body">
        <div
          className="article-reader-content"
          onClick={handleContentClick}
          dangerouslySetInnerHTML={{ __html: enhancedHtml }}
        />
      </div>

      {lightbox ? (
        <div
          className="article-lightbox"
          role="dialog"
          aria-modal="true"
          onClick={() => setLightbox(null)}
        >
          <button
            type="button"
            className="article-lightbox-close"
            aria-label={t('cards.modal.closeImageLightbox')}
            onClick={() => setLightbox(null)}
          >
            <X size={18} />
          </button>
          <img
            src={lightbox.src}
            alt={lightbox.alt}
            referrerPolicy="no-referrer"
            onClick={(e) => e.stopPropagation()}
          />
        </div>
      ) : null}
    </section>
  );
};
