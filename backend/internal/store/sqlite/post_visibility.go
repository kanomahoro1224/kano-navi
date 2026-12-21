package sqlite

import (
	"strings"

	xsource "github.com/yexca/kano-navi/backend/internal/source/x"
)

// A post's public visibility is computed at read time from what the
// platform says about it and what the operator decided, never stored:
//
//   - posts.deleted_at (a repost's own ID soft-deleted) removes the post
//     from every reader, and nothing overrides it;
//   - posts.shown_at, the operator's show, shows the post whatever the
//     rules below say;
//   - posts.hidden_at, the operator's hide, hides it;
//   - an own post (promoted_at IS NULL) is hidden when posts.upstream_kind
//     is reply, foreign, repost; an unknown (NULL) kind shows;
//   - an own post X still has is hidden when its kind is unlisted;
//   - an own post X no longer has (posts.upstream_deleted_at) is hidden
//     unless the operator's posts_show_deleted setting shows it, and otherwise
//     when its kind is unlisted and its wording opens with another account's
//     handle, which the export's silence and the deletion leave a reply;
//   - a promoted post is hidden when X no longer has it, whether the post
//     (posts.upstream_deleted_at) or its pooled status
//     (x_statuses.upstream_deleted_at) carries the mark, whatever the
//     posts_show_deleted setting says, and while the X status pool demotes
//     it: an operator's demote (x_statuses.manual_decision) or, without an
//     operator's decision, the rules' demotion (x_statuses.demoted_at).
//
// Synchronization, imports and reviews write only the platform columns;
// shown_at and hidden_at are the operator's alone, and at most one of them
// is set.

// XKindUnlisted is the upstream kind of an earlier import's post that an
// account export left out: not one of the account's top-level posts, its
// shape unknown until an answer tells it.
const XKindUnlisted = "unlisted"

// PostsShowDeletedSetting is the app setting that shows the posts X no
// longer has on the public pages: any value but "0" shows them, and "0" or
// none leaves them out.
const PostsShowDeletedSetting = "posts_show_deleted"

// showDeletedSQL holds while the operator shows the posts X no longer has.
// The subquery names no posts column, so a statement reads it once.
var showDeletedSQL = `COALESCE((SELECT value FROM app_settings WHERE key='` + PostsShowDeletedSetting + `'),'0')<>'0'`

// hiddenKindsSQL lists the upstream kinds that keep an own post off the
// public pages whatever X says of its status, in the order
// posts_account_instant_idx names them.
var hiddenKindsSQL = "'" + strings.Join([]string{xsource.StatusReply, xsource.StatusForeign, xsource.StatusRepost}, "','") + "'"

// postColumn names a column of the posts row aliased alias, or of the
// unaliased posts table when alias is empty.
func postColumn(alias, column string) string {
	if alias == "" {
		return column
	}
	return alias + "." + column
}

// ownPostKindShownSQL holds for an own post of the posts row aliased alias
// that the operator shows, or does not hide and whose kind does not hide.
// It reads posts columns only and is posts_account_instant_idx's term, so
// a query that applies ownPostShownSQL can read that index.
func ownPostKindShownSQL(alias string) string {
	c := func(column string) string { return postColumn(alias, column) }
	return `(` + c("shown_at") + ` IS NOT NULL OR (` + c("hidden_at") + ` IS NULL AND COALESCE(` + c("upstream_kind") + `,'') NOT IN (` + hiddenKindsSQL + `)))`
}

// leadingReplySQL holds for the posts row aliased alias when its wording
// opens with another account's handle, as a reply's did until X moved reply
// mentions out of the text: spaces and dots, an @, then a handle that is not
// the post's own account.
func leadingReplySQL(alias string) string {
	c := func(column string) string { return postColumn(alias, column) }
	text := `ltrim(` + c("text") + `,' .'||char(9,10,13,12288))`
	handle := `COALESCE(` + c("account_handle") + `,'')`
	return `(` + text + ` GLOB '[@＠][A-Za-z0-9_]*' AND NOT (lower(substr(` + text + `,2,length(` + handle + `)))=lower(` + handle + `) AND substr(` + text + `,2+length(` + handle + `),1) NOT GLOB '[A-Za-z0-9_]'))`
}

// ownPostUpstreamShownSQL holds for an own post of the posts row aliased
// alias when what X says of its status shows it: X still has it and no
// account export left it out (unlisted), or X no longer has it, the
// operator shows such posts, and it is not an unlisted post that reads as a
// reply.
func ownPostUpstreamShownSQL(alias string) string {
	c := func(column string) string { return postColumn(alias, column) }
	return `CASE WHEN ` + c("upstream_deleted_at") + ` IS NULL THEN COALESCE(` + c("upstream_kind") + `,'')<>'` + XKindUnlisted + `' ELSE ` + showDeletedSQL + ` AND NOT (COALESCE(` + c("upstream_kind") + `,'')='` + XKindUnlisted + `' AND ` + leadingReplySQL(alias) + `) END`
}

// ownPostShownSQL holds for an own post (promoted_at IS NULL) of the posts
// row aliased alias that the public pages show. Its first term is
// posts_account_instant_idx's (ownPostKindShownSQL); the second adds what X
// says of the status and the operator's setting for deleted posts.
func ownPostShownSQL(alias string) string {
	return `(` + ownPostKindShownSQL(alias) + ` AND (` + postColumn(alias, "shown_at") + ` IS NOT NULL OR ` + ownPostUpstreamShownSQL(alias) + `))`
}

// postDemotedSQL holds for a promoted post of the posts row aliased alias
// that the X status pool demotes.
func postDemotedSQL(alias string) string {
	id, x := alias+".id", alias+"xd"
	if alias == "" {
		id, x = "posts.id", "pxd"
	}
	return `EXISTS (SELECT 1 FROM x_statuses ` + x + ` WHERE ` + x + `.id=` + id + ` AND (` + x + `.manual_decision='demote' OR (` + x + `.manual_decision IS NULL AND ` + x + `.demoted_at IS NOT NULL)))`
}

// postPoolGoneSQL holds for a promoted post of the posts row aliased alias
// whose pooled status X no longer has (x_statuses.upstream_deleted_at), the
// mark the reference archive import records for a related status.
func postPoolGoneSQL(alias string) string {
	id, x := alias+".id", alias+"xg"
	if alias == "" {
		id, x = "posts.id", "pxg"
	}
	return `EXISTS (SELECT 1 FROM x_statuses ` + x + ` WHERE ` + x + `.id=` + id + ` AND ` + x + `.upstream_deleted_at IS NOT NULL)`
}

// postGoneSQL holds for the posts row aliased alias (or the unaliased posts
// table) when X no longer has its status: the post carries the mark or, for
// a promoted post, its pooled status does.
func postGoneSQL(alias string) string {
	return `(` + postColumn(alias, "upstream_deleted_at") + ` IS NOT NULL OR (` + postColumn(alias, "promoted_at") + ` IS NOT NULL AND ` + postPoolGoneSQL(alias) + `))`
}

// postGoneAtSQL is when X was found no longer to have the status of the
// posts row aliased alias, as postGoneSQL reads it, or NULL.
func postGoneAtSQL(alias string) string {
	id, x := alias+".id", alias+"xa"
	if alias == "" {
		id, x = "posts.id", "pxa"
	}
	return `COALESCE(` + postColumn(alias, "upstream_deleted_at") + `,CASE WHEN ` + postColumn(alias, "promoted_at") + ` IS NOT NULL THEN (SELECT ` + x + `.upstream_deleted_at FROM x_statuses ` + x + ` WHERE ` + x + `.id=` + id + `) END)`
}

// postShownSQL holds for the posts row aliased alias (or the unaliased
// posts table) when its operator decisions and upstream state show it,
// whether or not it is soft-deleted.
func postShownSQL(alias string) string {
	c := func(column string) string { return postColumn(alias, column) }
	return `(` + c("shown_at") + ` IS NOT NULL OR (` + c("hidden_at") + ` IS NULL AND CASE WHEN ` + c("promoted_at") + ` IS NULL THEN COALESCE(` + c("upstream_kind") + `,'') NOT IN (` + hiddenKindsSQL + `) AND ` + ownPostUpstreamShownSQL(alias) + ` ELSE NOT ` + postGoneSQL(alias) + ` AND NOT ` + postDemotedSQL(alias) + ` END))`
}

// PostVisibleSQL holds for a post the public pages show: live and shown.
// Every public reader applies it, and so do extraction, translation and the
// console's queues, so a post the board leaves out is not processed either.
func PostVisibleSQL(alias string) string {
	return postColumn(alias, "deleted_at") + ` IS NULL AND ` + postShownSQL(alias)
}

// archiveReplySQL holds for the posts row aliased alias (or the unaliased
// posts table) when it is an own X reply to another account that the post
// archive lists and the machine step translates, though the other public
// readers leave it out: live and not promoted, and shown by the operator, or
// not hidden and either still on X or kept by the deleted-posts setting.
func archiveReplySQL(alias string) string {
	c := func(column string) string { return postColumn(alias, column) }
	return `(` + c("source") + `='x' AND ` + c("deleted_at") + ` IS NULL AND ` + c("promoted_at") + ` IS NULL AND ` + c("upstream_kind") + `='` + xsource.StatusReply + `' AND (` + c("shown_at") + ` IS NOT NULL OR (` + c("hidden_at") + ` IS NULL AND (` + c("upstream_deleted_at") + ` IS NULL OR ` + showDeletedSQL + `))))`
}

// ownPublicPostSQL holds for an own post of the unaliased posts table that
// the public pages show. Its terms are posts_account_instant_idx's, so a
// query that applies it reads that index.
var ownPublicPostSQL = `deleted_at IS NULL AND promoted_at IS NULL AND ` + ownPostShownSQL("")

// postUpstreamGoneSQL holds for the posts row aliased alias when X no longer
// has its status, the operator leaves such posts out, and does not show
// this one anyway.
func postUpstreamGoneSQL(alias string) string {
	return postColumn(alias, "upstream_deleted_at") + ` IS NOT NULL AND ` + postColumn(alias, "shown_at") + ` IS NULL AND NOT ` + showDeletedSQL
}
