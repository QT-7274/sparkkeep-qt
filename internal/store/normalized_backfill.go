package store

import (
	"sparkkeep/internal/urlnorm"
)

// backfillNormalizedURLs fills captures.normalized_url for rows written before
// migration 0023 (or by older code paths) so normalized-URL duplicate lookup
// finds them even when source_url differs by host case, tracking params,
// trailing slash, or fragment. It is idempotent and a no-op once every row
// with a source_url has a normalized_url.
func (s *Store) backfillNormalizedURLs() error {
	rows, err := s.db.Query("SELECT id, source_url FROM captures WHERE normalized_url = '' AND source_url <> ''")
	if err != nil {
		return err
	}
	type row struct {
		id  int64
		url string
	}
	var pending []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.url); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(pending) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for _, r := range pending {
		norm := urlnorm.Normalize(r.url)
		if norm == "" {
			continue
		}
		if _, err := tx.Exec("UPDATE captures SET normalized_url = ? WHERE id = ?", norm, r.id); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}
