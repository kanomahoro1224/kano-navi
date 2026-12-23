package sqlite

import "context"

// A public projection that reports the dashboard revision reads it before any
// of its content. Its queries are independent statements, so a write that
// commits during the read may reach later queries; read first, the revision
// is never newer than the content, and the worst a client sees is one extra
// reload. Read last, a revision could pair with older content and a client
// would treat that content as current.
func (s *Store) snapshotRevision(ctx context.Context) (int64, error) {
	return s.GetDashboardRevision(ctx)
}

type readStepKey struct{}

// readStep runs the callback a test put in ctx between two queries of a
// projection, so a test can commit a write at that point deterministically.
// Production contexts carry none.
func readStep(ctx context.Context) {
	if step, ok := ctx.Value(readStepKey{}).(func()); ok {
		step()
	}
}
