package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// XArchiveTranslation is a machine translation the archive holds of one of
// its posts, or of a status they reference when Status is set. SourceHash is
// the TranslationHash of the wording it was made from.
type XArchiveTranslation struct {
	ID                  string
	Status              bool
	Locale, Text        string
	SourceHash          string
	ProviderID, ModelID string
	TranslatedAt        string
}

// translations reads post_translations and referenced_tweet_translations; an
// archive without them has none. Rows not made by a model, and rows the
// board could not store, are left out.
func (r *archiveReader) translations() error {
	for _, table := range []struct {
		name, owner string
		status      bool
	}{{"post_translations", "post_id", false}, {"referenced_tweet_translations", "ref_tweet_id", true}} {
		cols, err := r.tableColumns(table.name)
		if err != nil {
			return err
		}
		if !cols["source_sha256"] {
			continue
		}
		err = r.each(fmt.Sprintf(`SELECT %[2]s, locale, text, COALESCE(origin,''), COALESCE(provider_id,''), COALESCE(model_id,''), COALESCE(source_sha256,''),
			COALESCE(translated_at,'') FROM %[1]s ORDER BY %[2]s, locale`, table.name, table.owner), func(rows *sql.Rows) error {
			t := XArchiveTranslation{Status: table.status}
			var origin string
			if err := rows.Scan(&t.ID, &t.Locale, &t.Text, &origin, &t.ProviderID, &t.ModelID, &t.SourceHash, &t.TranslatedAt); err != nil {
				return err
			}
			switch {
			case origin != TranslationOriginMachine:
				r.out.Skipped["translation not made by a model"]++
			case !validTranslationLocale(t.Locale) || strings.TrimSpace(t.Text) == "" || utf8.RuneCountInString(t.Text) > MaxTranslationRunes || t.SourceHash == "":
				r.out.Skipped["unusable translation"]++
			default:
				t.Text, t.TranslatedAt = strings.TrimSpace(t.Text), archiveTime(t.TranslatedAt)
				r.out.Translations = append(r.out.Translations, t)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// importArchiveTranslations stores each archive translation as a machine row
// of the post, or of the pooled status (and a stored post of that ID), whose
// current wording it was made from. A locale the board already has a usable
// translation of, of any origin, keeps it; an outdated machine row is
// replaced.
func importArchiveTranslations(ctx context.Context, tx *sql.Tx, translations []XArchiveTranslation, now string, out *XArchiveResult) error {
	hashes := map[string]string{}
	current := func(ownerType, id string) (string, error) {
		key := ownerType + "\x00" + id
		if hash, seen := hashes[key]; seen {
			return hash, nil
		}
		var text sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(text,'') FROM `+translationOwners[ownerType].table+` WHERE id=?`, id).Scan(&text)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		hash := ""
		if text.Valid {
			hash = TranslationHash(text.String)
		}
		hashes[key] = hash
		return hash, nil
	}
	for _, t := range translations {
		owners := []string{TranslationOwnerPost}
		if t.Status {
			owners = []string{TranslationOwnerXStatus, TranslationOwnerPost}
		}
		held, matched := false, false
		for _, ownerType := range owners {
			hash, err := current(ownerType, t.ID)
			if err != nil {
				return err
			}
			if hash == "" {
				continue
			}
			held = true
			if hash != t.SourceHash {
				continue
			}
			matched = true
			added, err := fillArchiveTranslation(ctx, tx, ownerType, t, now)
			if err != nil {
				return err
			}
			if added {
				out.TranslationsAdded++
			} else {
				out.TranslationsKept++
			}
		}
		switch {
		case !held:
			out.TranslationsOrphaned++
		case !matched:
			out.TranslationsStale++
		}
	}
	return nil
}

// fillArchiveTranslation writes the translation unless the owner's locale
// already has a usable one, and reports whether it wrote.
func fillArchiveTranslation(ctx context.Context, tx *sql.Tx, ownerType string, t XArchiveTranslation, now string) (bool, error) {
	field := translationOwners[ownerType].field
	var covered bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM translations WHERE owner_type=? AND owner_id=? AND field=? AND locale=? AND (origin<>'machine' OR source_hash=?))`,
		ownerType, t.ID, field, t.Locale, t.SourceHash).Scan(&covered); err != nil || covered {
		return false, err
	}
	stamp := t.TranslatedAt
	if stamp == "" {
		stamp = now
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO translations(owner_type, owner_id, field, locale, origin, platform, text, source_hash, provider_id, model_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'machine', '', ?, ?, ?, ?, ?, ?)
		ON CONFLICT(owner_type, owner_id, field, locale, origin, platform) DO UPDATE SET text=excluded.text, source_hash=excluded.source_hash,
			provider_id=excluded.provider_id, model_id=excluded.model_id, updated_at=excluded.updated_at`,
		ownerType, t.ID, field, t.Locale, t.Text, t.SourceHash, nullable(t.ProviderID), nullable(t.ModelID), stamp, stamp)
	return err == nil, err
}
