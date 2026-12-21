-- Cubox-style clipped article snapshot, truncation flag, and normalized URL index.
ALTER TABLE captures ADD COLUMN article_html TEXT NOT NULL DEFAULT '';
ALTER TABLE captures ADD COLUMN article_truncated INTEGER NOT NULL DEFAULT 0;
ALTER TABLE captures ADD COLUMN normalized_url TEXT NOT NULL DEFAULT '';

DROP INDEX IF EXISTS idx_captures_source;
CREATE INDEX idx_captures_source ON captures(source_url) WHERE source_url <> '';
CREATE INDEX idx_captures_normalized_url ON captures(normalized_url) WHERE normalized_url <> '';
