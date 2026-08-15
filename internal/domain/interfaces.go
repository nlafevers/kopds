package domain

import "context"

// BookRepository defines the interface for book data access.
type BookRepository interface {
	GetByID(ctx context.Context, id int64) (*Book, error)
	Search(ctx context.Context, query string, limit, offset int) ([]Book, int, error)
	ListRecent(ctx context.Context, limit, offset int) ([]Book, int, error)
	ListByAuthor(ctx context.Context, authorID int64, limit, offset int) ([]Book, int, error)
	ListBySeries(ctx context.Context, seriesID int64, limit, offset int) ([]Book, int, error)
	ListAuthors(ctx context.Context, limit, offset int) ([]AuthorWithCount, int, error)
	ListSeries(ctx context.Context, limit, offset int) ([]SeriesWithCount, int, error)
	ListTags(ctx context.Context, limit, offset int) ([]TagWithCount, int, error)
	ListByTag(ctx context.Context, tagID int64, limit, offset int) ([]Book, int, error)
	Upsert(ctx context.Context, book *Book) error
	PruneMissingCalibreIDs(ctx context.Context, keepIDs []int64) (int64, error)
	GetSyncState(ctx context.Context, key string) (string, error)
	SetSyncState(ctx context.Context, key, value string) error
	EnforceStorageCap(ctx context.Context, path string, capMB int) (bool, error)
	// ResetSyncState clears the sync bookkeeping so the next Sync re-reads the
	// entire Calibre library rather than only books changed since the last run.
	ResetSyncState(ctx context.Context) error
	// PurgeIndex empties the derived index tables (books and everything that
	// cascades or hangs off them) while leaving the users table intact. It is
	// used to recover from a corrupted index before a full re-sync.
	PurgeIndex(ctx context.Context) error
	// Vacuum reclaims disk space left by large deletions. It must run outside a
	// transaction.
	Vacuum(ctx context.Context) error
}

// UserRepository defines the interface for user data access.
type UserRepository interface {
	GetByUsername(ctx context.Context, username string) (*User, error)
	CreateUserIfNotExists(ctx context.Context, user *User) error
	DeleteUser(ctx context.Context, username string) error
	UpdatePassword(ctx context.Context, username, password string) error
}

// Indexer defines the interface for the background synchronization engine.
type Indexer interface {
	Sync(ctx context.Context) error
}
