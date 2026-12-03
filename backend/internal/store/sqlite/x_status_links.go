package sqlite

import (
	"context"
	"errors"
)

// xStatusLinks fills, for a page of pooled statuses, the own posts that quote
// each and that reply to each (newest first, at most five) and the own
// accounts that reposted it, first sighting first. One scan of the posts'
// quotes serves the whole page.
func (s *Store) xStatusLinks(ctx context.Context, items []AdminXStatus) error {
	if len(items) == 0 {
		return nil
	}
	index := make(map[string]*AdminXStatus, len(items))
	ids := make([]string, 0, len(items))
	for i := range items {
		index[items[i].ID] = &items[i]
		ids = append(ids, items[i].ID)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT quoted, id FROM (
		SELECT json_extract(quote_json,'$.id') AS quoted, id,
			ROW_NUMBER() OVER (PARTITION BY json_extract(quote_json,'$.id') ORDER BY julianday(published_at) DESC,id) AS n
		FROM posts WHERE source='x' AND promoted_at IS NULL AND deleted_at IS NULL AND json_valid(quote_json)
			AND json_extract(quote_json,'$.id') IN (`+placeholders(len(ids))+`))
		WHERE n<=5 ORDER BY quoted,n`, idArgs(ids)...)
	if err != nil {
		return dbErr(err)
	}
	for rows.Next() {
		var quoted, id string
		if err = rows.Scan(&quoted, &id); err != nil {
			rows.Close()
			return dbErr(err)
		}
		if item := index[quoted]; item != nil {
			item.QuotedBy = append(item.QuotedBy, id)
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return dbErr(err)
	}
	rows, err = s.db.QueryContext(ctx, `SELECT parent, id FROM (
		SELECT reply_to_status_id AS parent, id,
			ROW_NUMBER() OVER (PARTITION BY reply_to_status_id ORDER BY julianday(published_at) DESC,id) AS n
		FROM posts WHERE source='x' AND promoted_at IS NULL AND deleted_at IS NULL
			AND reply_to_status_id IN (`+placeholders(len(ids))+`))
		WHERE n<=5 ORDER BY parent,n`, idArgs(ids)...)
	if err != nil {
		return dbErr(err)
	}
	for rows.Next() {
		var parent, id string
		if err = rows.Scan(&parent, &id); err != nil {
			rows.Close()
			return dbErr(err)
		}
		if item := index[parent]; item != nil {
			item.RepliedBy = append(item.RepliedBy, id)
		}
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return dbErr(err)
	}
	rows, err = s.db.QueryContext(ctx, `SELECT status_id, account_handle FROM x_reposts
		WHERE status_id IN (`+placeholders(len(ids))+`) ORDER BY status_id, julianday(first_seen_at), account_handle`, idArgs(ids)...)
	if err != nil {
		return dbErr(err)
	}
	for rows.Next() {
		var status, account string
		if err = rows.Scan(&status, &account); err != nil {
			rows.Close()
			return dbErr(err)
		}
		if item := index[status]; item != nil {
			item.RepostedBy = append(item.RepostedBy, account)
		}
	}
	return dbErr(errors.Join(rows.Err(), rows.Close()))
}
