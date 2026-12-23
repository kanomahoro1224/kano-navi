package sqlite

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/yexca/kano-navi/backend/internal/fault"
)

func requestTranslationSQL(ownerType string) string {
	o := translationOwners[ownerType]
	return fmt.Sprintf(`INSERT INTO translation_states(owner_type, owner_id, field, status, requested, updated_at)
		SELECT '%[1]s', o.id, '%[2]s', 'never', 1, ? FROM %[3]s o WHERE %%s
		ON CONFLICT(owner_type, owner_id, field) DO UPDATE SET requested = 1, updated_at = excluded.updated_at`, ownerType, o.field, o.table)
}

// RequestTranslations queues a forced machine pass for the given owners,
// replacing their machine translations on the next translate step. Owners
// outside the machine scope are ignored.
func (s *Store) RequestTranslations(ctx context.Context, ownerType string, ids []string) (int, error) {
	if !s.Writable() {
		return 0, ErrReadOnly
	}
	o, ok := translationOwners[ownerType]
	if !ok || len(ids) == 0 || len(ids) > 200 {
		return 0, ErrTranslationInvalid
	}
	now := ISOTime(time.Now())
	query := fmt.Sprintf(requestTranslationSQL(ownerType), "o.id IN ("+placeholders(len(ids))+") AND "+o.scopeSQL("o"))
	result, err := s.db.ExecContext(ctx, query, append([]any{now}, idArgs(ids)...)...)
	if err != nil {
		return 0, dbErr(err)
	}
	n, _ := result.RowsAffected()
	return int(n), nil
}

// RequestMissingTranslations queues a machine pass for every owner of the
// type (or of both types when ownerType is empty) that lacks a usable
// translation, whatever its age; a source, which needs an owner type, keeps
// to that platform's owners (see TranslationSources). It returns the number
// queued.
func (s *Store) RequestMissingTranslations(ctx context.Context, ownerType, source string) (int, error) {
	if !s.Writable() {
		return 0, ErrReadOnly
	}
	types := []string{TranslationOwnerPost, TranslationOwnerVideo}
	if ownerType != "" {
		if _, ok := translationOwners[ownerType]; !ok {
			return 0, ErrTranslationInvalid
		}
		types = []string{ownerType}
	}
	sourceSQL, args := "", []any{}
	if source != "" {
		if ownerType == "" || !slices.Contains(TranslationSources[ownerType], source) {
			return 0, ErrTranslationInvalid
		}
		sourceSQL, args = " AND o.source=?", []any{source}
	}
	now := ISOTime(time.Now())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fault.Wrap(ErrUnavailable, "", err)
	}
	defer tx.Rollback()
	total := 0
	for _, kind := range types {
		o := translationOwners[kind]
		query := fmt.Sprintf(requestTranslationSQL(kind), o.scopeSQL("o")+" AND "+TranslationIncompleteSQL(kind, "o")+sourceSQL)
		result, err := tx.ExecContext(ctx, query, append([]any{now}, args...)...)
		if err != nil {
			return 0, dbErr(err)
		}
		n, _ := result.RowsAffected()
		total += int(n)
	}
	if err = tx.Commit(); err != nil {
		return 0, fault.Wrap(ErrUnavailable, "", err)
	}
	return total, nil
}
