import React, { useMemo, useState } from 'react';
import { BookOpen, ChevronDown, ChevronUp, ExternalLink } from 'lucide-react';
import { useLocale } from '../../i18n';

export interface ArticleReaderProps {
  html: string;
  title?: string;
  sourceUrl?: string;
  defaultOpen?: boolean;
}

/** Renders a sanitized article HTML snapshot with readable typography. */
export const ArticleReader: React.FC<ArticleReaderProps> = ({
  html,
  title,
  sourceUrl,
  defaultOpen = true,
}) => {
  const { t } = useLocale();
  const [open, setOpen] = useState(defaultOpen);

  const safeHtml = useMemo(() => html || '', [html]);
  if (!safeHtml.trim()) return null;

  return (
    <div className="article-reader">
      <button
        type="button"
        className="article-reader-toggle"
        onClick={() => setOpen((v) => !v)}
        aria-expanded={open}
      >
        <span className="article-reader-toggle-left">
          <BookOpen size={14} />
          <span>{t('cards.modal.originalArticle')}</span>
          {title ? <span className="article-reader-title-hint">{title}</span> : null}
        </span>
        {open ? <ChevronUp size={14} /> : <ChevronDown size={14} />}
      </button>

      {open && (
        <div className="article-reader-body">
          {sourceUrl && (
            <a
              className="article-reader-source"
              href={sourceUrl}
              target="_blank"
              rel="noreferrer"
            >
              <span>{t('cards.modal.openSource')}</span>
              <ExternalLink size={11} />
            </a>
          )}
          <div
            className="article-reader-content"
            // HTML is sanitized on the server before storage/serve.
            dangerouslySetInnerHTML={{ __html: safeHtml }}
          />
        </div>
      )}
    </div>
  );
};
