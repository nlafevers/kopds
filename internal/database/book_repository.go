package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	"github.com/nlafevers/kopds/internal/domain"
)

type sqliteBookRepository struct {
	db  *sql.DB
	log *slog.Logger
}

var ErrSearchQueryTooLong = errors.New("search query is too long")

// NewBookRepository creates a new SQLite book repository.
func NewBookRepository(db *sql.DB, log *slog.Logger) domain.BookRepository {
	return &sqliteBookRepository{db: db, log: log}
}

func (r *sqliteBookRepository) GetByID(ctx context.Context, id int64) (*domain.Book, error) {
	r.log.Debug("getting book by id", "id", id)
	query := `
		SELECT 
			b.id, b.uuid, b.title, b.sort, b.author_sort, b.timestamp, b.pub_date, 
			b.series_index, b.last_modified, b.path, b.has_cover, b.calibre_id, b.description,
			s.id, s.name
		FROM books b
		LEFT JOIN series s ON b.series_id = s.id
		WHERE b.id = ?`

	var book domain.Book
	var seriesID sql.NullInt64
	var seriesName sql.NullString

	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&book.ID, &book.UUID, &book.Title, &book.Sort, &book.AuthorSort, &book.Timestamp, &book.PubDate,
		&book.SeriesIndex, &book.LastModified, &book.Path, &book.HasCover, &book.CalibreID, &book.Description,
		&seriesID, &seriesName,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		r.log.Error("failed to get book by id", "id", id, "error", err)
		return nil, fmt.Errorf("failed to get book: %w", err)
	}

	if seriesID.Valid {
		book.Series = &domain.Series{
			ID:   seriesID.Int64,
			Name: seriesName.String,
		}
	}

	// Fetch Authors
	authors, err := r.getAuthors(ctx, id)
	if err != nil {
		return nil, err
	}
	book.Authors = authors

	// Fetch Tags
	tags, err := r.getTags(ctx, id)
	if err != nil {
		return nil, err
	}
	book.Tags = tags

	// Fetch Formats
	formats, err := r.getFormats(ctx, id)
	if err != nil {
		return nil, err
	}
	book.Formats = formats

	return &book, nil
}

func (r *sqliteBookRepository) getAuthors(ctx context.Context, bookID int64) ([]domain.Author, error) {
	r.log.Debug("getting authors for book", "book_id", bookID)
	query := `
		SELECT a.id, a.name, a.sort
		FROM authors a
		JOIN books_authors_link bal ON a.id = bal.author_id
		WHERE bal.book_id = ?`
	rows, err := r.db.QueryContext(ctx, query, bookID)
	if err != nil {
		r.log.Error("failed to get authors for book", "book_id", bookID, "error", err)
		return nil, fmt.Errorf("failed to get authors: %w", err)
	}
	defer rows.Close()

	var authors []domain.Author
	for rows.Next() {
		var a domain.Author
		if err := rows.Scan(&a.ID, &a.Name, &a.Sort); err != nil {
			r.log.Error("failed to scan author row", "book_id", bookID, "error", err)
			return nil, err
		}
		authors = append(authors, a)
	}
	if err := rows.Err(); err != nil {
		r.log.Error("error during author row iteration", "book_id", bookID, "error", err)
		return nil, err
	}
	return authors, nil
}

func (r *sqliteBookRepository) getTags(ctx context.Context, bookID int64) ([]domain.Tag, error) {
	r.log.Debug("getting tags for book", "book_id", bookID)
	query := `
		SELECT t.id, t.name
		FROM tags t
		JOIN books_tags_link btl ON t.id = btl.tag_id
		WHERE btl.book_id = ?`
	rows, err := r.db.QueryContext(ctx, query, bookID)
	if err != nil {
		r.log.Error("failed to get tags for book", "book_id", bookID, "error", err)
		return nil, fmt.Errorf("failed to get tags: %w", err)
	}
	defer rows.Close()

	var tags []domain.Tag
	for rows.Next() {
		var t domain.Tag
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			r.log.Error("failed to scan tag row", "book_id", bookID, "error", err)
			return nil, err
		}
		tags = append(tags, t)
	}
	if err := rows.Err(); err != nil {
		r.log.Error("error during tag row iteration", "book_id", bookID, "error", err)
		return nil, err
	}
	return tags, nil
}

func (r *sqliteBookRepository) getFormats(ctx context.Context, bookID int64) ([]domain.Format, error) {
	r.log.Debug("getting formats for book", "book_id", bookID)
	query := `SELECT id, format, uncompressed_size, name FROM formats WHERE book_id = ?`
	rows, err := r.db.QueryContext(ctx, query, bookID)
	if err != nil {
		r.log.Error("failed to get formats for book", "book_id", bookID, "error", err)
		return nil, fmt.Errorf("failed to get formats: %w", err)
	}
	defer rows.Close()

	var formats []domain.Format
	for rows.Next() {
		var f domain.Format
		if err := rows.Scan(&f.ID, &f.Format, &f.UncompressedSize, &f.Name); err != nil {
			r.log.Error("failed to scan format row", "book_id", bookID, "error", err)
			return nil, err
		}
		formats = append(formats, f)
	}
	if err := rows.Err(); err != nil {
		r.log.Error("error during format row iteration", "book_id", bookID, "error", err)
		return nil, err
	}
	return formats, nil
}

func (r *sqliteBookRepository) Search(ctx context.Context, query string, limit, offset int) ([]domain.Book, int, error) {
	r.log.Debug("searching books", "query", query, "limit", limit, "offset", offset)
	ftsQuery, err := buildFTSQuery(query)
	if err != nil {
		r.log.Error("search query validation failed", "query", query, "error", err)
		return nil, 0, err
	}
	if ftsQuery == "" {
		return nil, 0, nil
	}

	countQuery := `SELECT COUNT(*) FROM books_search WHERE books_search MATCH ?`
	var total int
	err = r.db.QueryRowContext(ctx, countQuery, ftsQuery).Scan(&total)
	if err != nil {
		r.log.Error("search count failed", "query", ftsQuery, "error", err)
		return nil, 0, fmt.Errorf("search count failed: %w", err)
	}
	r.log.Debug("search result count", "total", total)

	sqlQuery := `
		SELECT b.id
		FROM books_search bs
		JOIN books b ON bs.rowid = b.id
		WHERE books_search MATCH ?
		ORDER BY rank
		LIMIT ? OFFSET ?`

	rows, err := r.db.QueryContext(ctx, sqlQuery, ftsQuery, limit, offset)
	if err != nil {
		r.log.Error("search failed", "query", ftsQuery, "error", err)
		return nil, 0, fmt.Errorf("search failed: %w", err)
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			r.log.Error("failed to scan search id", "error", err)
			return nil, 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		r.log.Error("error during search row iteration", "error", err)
		return nil, 0, fmt.Errorf("iterating rows: %w", err)
	}

	books, err := r.hydrateBooks(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	return books, total, nil
}
func buildFTSQuery(query string) (string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return "", nil
	}
	if len(query) > 200 {
		return "", ErrSearchQueryTooLong
	}

	tokens := strings.FieldsFunc(query, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	if len(tokens) == 0 {
		return "", nil
	}

	terms := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.ToLower(token)
		if token == "" {
			continue
		}
		terms = append(terms, token+"*")
	}
	return strings.Join(terms, " "), nil
}

func (r *sqliteBookRepository) ListRecent(ctx context.Context, limit, offset int) ([]domain.Book, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books").Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count books: %w", err)
	}

	query := `SELECT id FROM books ORDER BY timestamp DESC LIMIT ? OFFSET ?`
	books, err := r.listBooks(ctx, query, limit, offset)
	return books, total, err
}

func (r *sqliteBookRepository) ListByAuthor(ctx context.Context, authorID int64, limit, offset int) ([]domain.Book, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books_authors_link WHERE author_id = ?", authorID).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count author books: %w", err)
	}

	query := `
		SELECT b.id
		FROM books b
		JOIN books_authors_link bal ON b.id = bal.book_id
		WHERE bal.author_id = ?
		ORDER BY b.sort ASC
		LIMIT ? OFFSET ?`
	books, err := r.listBooks(ctx, query, authorID, limit, offset)
	return books, total, err
}

func (r *sqliteBookRepository) ListBySeries(ctx context.Context, seriesID int64, limit, offset int) ([]domain.Book, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books WHERE series_id = ?", seriesID).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count series books: %w", err)
	}

	query := `
		SELECT id 
		FROM books 
		WHERE series_id = ?
		ORDER BY series_index ASC, sort ASC
		LIMIT ? OFFSET ?`
	books, err := r.listBooks(ctx, query, seriesID, limit, offset)
	return books, total, err
}

func (r *sqliteBookRepository) ListAuthors(ctx context.Context, limit, offset int) ([]domain.AuthorWithCount, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM authors").Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count authors: %w", err)
	}

	query := `
		SELECT a.id, a.name, a.sort, COUNT(bal.book_id) as book_count
		FROM authors a
		LEFT JOIN books_authors_link bal ON a.id = bal.author_id
		GROUP BY a.id
		ORDER BY a.sort ASC
		LIMIT ? OFFSET ?`

	rows, err := r.db.QueryContext(ctx, query, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list authors: %w", err)
	}
	defer rows.Close()

	var authors []domain.AuthorWithCount
	for rows.Next() {
		var a domain.AuthorWithCount
		if err := rows.Scan(&a.ID, &a.Name, &a.Sort, &a.BookCount); err != nil {
			return nil, 0, err
		}
		authors = append(authors, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return authors, total, nil
}

func (r *sqliteBookRepository) ListSeries(ctx context.Context, limit, offset int) ([]domain.SeriesWithCount, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM series").Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count series: %w", err)
	}

	query := `
		SELECT s.id, s.name, COUNT(b.id) as book_count
		FROM series s
		LEFT JOIN books b ON s.id = b.series_id
		GROUP BY s.id
		ORDER BY s.name ASC
		LIMIT ? OFFSET ?`

	rows, err := r.db.QueryContext(ctx, query, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list series: %w", err)
	}
	defer rows.Close()

	var series []domain.SeriesWithCount
	for rows.Next() {
		var s domain.SeriesWithCount
		if err := rows.Scan(&s.ID, &s.Name, &s.BookCount); err != nil {
			return nil, 0, err
		}
		series = append(series, s)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return series, total, nil
}

func (r *sqliteBookRepository) ListTags(ctx context.Context, limit, offset int) ([]domain.TagWithCount, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM tags").Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count tags: %w", err)
	}

	query := `
		SELECT t.id, t.name, COUNT(btl.book_id) as book_count
		FROM tags t
		LEFT JOIN books_tags_link btl ON t.id = btl.tag_id
		GROUP BY t.id
		ORDER BY t.name ASC
		LIMIT ? OFFSET ?`

	rows, err := r.db.QueryContext(ctx, query, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list tags: %w", err)
	}
	defer rows.Close()

	var tags []domain.TagWithCount
	for rows.Next() {
		var t domain.TagWithCount
		if err := rows.Scan(&t.ID, &t.Name, &t.BookCount); err != nil {
			return nil, 0, err
		}
		tags = append(tags, t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return tags, total, nil
}

func (r *sqliteBookRepository) ListByTag(ctx context.Context, tagID int64, limit, offset int) ([]domain.Book, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM books_tags_link WHERE tag_id = ?", tagID).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to count tag books: %w", err)
	}

	query := `
		SELECT b.id 
		FROM books b
		JOIN books_tags_link btl ON b.id = btl.book_id
		WHERE btl.tag_id = ?
		ORDER BY b.sort ASC
		LIMIT ? OFFSET ?`
	books, err := r.listBooks(ctx, query, tagID, limit, offset)
	return books, total, err
}

func (r *sqliteBookRepository) listBooks(ctx context.Context, query string, args ...interface{}) ([]domain.Book, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to list books: %w", err)
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating rows: %w", err)
	}

	return r.hydrateBooks(ctx, ids)
}

// hydrateBooks fetches full book data (including relations) for the given
// ordered list of book IDs using batch queries instead of one query per book.
// The result slice preserves the order of ids; missing books are skipped.
func (r *sqliteBookRepository) hydrateBooks(ctx context.Context, ids []int64) ([]domain.Book, error) {
	if len(ids) == 0 {
		return []domain.Book{}, nil
	}

	// Build the IN (?,?,...) placeholder string.
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = placeholders[:len(placeholders)-1] // trim trailing comma

	// Convert []int64 to []interface{} for QueryContext variadic args.
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	// --- Fetch core book rows + series in one query ---
	bookQuery := `
		SELECT
			b.id, b.uuid, b.title, b.sort, b.author_sort, b.timestamp, b.pub_date,
			b.series_index, b.last_modified, b.path, b.has_cover, b.calibre_id, b.description,
			s.id, s.name
		FROM books b
		LEFT JOIN series s ON b.series_id = s.id
		WHERE b.id IN (` + placeholders + `)`

	bRows, err := r.db.QueryContext(ctx, bookQuery, args...)
	if err != nil {
		r.log.Error("failed to batch fetch books", "error", err)
		return nil, fmt.Errorf("failed to batch fetch books: %w", err)
	}
	defer bRows.Close()

	bookMap := make(map[int64]*domain.Book, len(ids))
	for bRows.Next() {
		var book domain.Book
		var seriesID sql.NullInt64
		var seriesName sql.NullString
		if err := bRows.Scan(
			&book.ID, &book.UUID, &book.Title, &book.Sort, &book.AuthorSort, &book.Timestamp, &book.PubDate,
			&book.SeriesIndex, &book.LastModified, &book.Path, &book.HasCover, &book.CalibreID, &book.Description,
			&seriesID, &seriesName,
		); err != nil {
			r.log.Error("failed to scan book row in batch", "error", err)
			return nil, fmt.Errorf("failed to scan book row: %w", err)
		}
		if seriesID.Valid {
			book.Series = &domain.Series{ID: seriesID.Int64, Name: seriesName.String}
		}
		b := book
		bookMap[book.ID] = &b
	}
	if err := bRows.Err(); err != nil {
		r.log.Error("error during batch book row iteration", "error", err)
		return nil, fmt.Errorf("iterating book rows: %w", err)
	}

	// --- Batch fetch authors ---
	authorQuery := `
		SELECT bal.book_id, a.id, a.name, a.sort
		FROM authors a
		JOIN books_authors_link bal ON a.id = bal.author_id
		WHERE bal.book_id IN (` + placeholders + `)`

	aRows, err := r.db.QueryContext(ctx, authorQuery, args...)
	if err != nil {
		r.log.Error("failed to batch fetch authors", "error", err)
		return nil, fmt.Errorf("failed to batch fetch authors: %w", err)
	}
	defer aRows.Close()

	for aRows.Next() {
		var bookID int64
		var a domain.Author
		if err := aRows.Scan(&bookID, &a.ID, &a.Name, &a.Sort); err != nil {
			r.log.Error("failed to scan author row in batch", "error", err)
			return nil, fmt.Errorf("failed to scan author row: %w", err)
		}
		if b, ok := bookMap[bookID]; ok {
			b.Authors = append(b.Authors, a)
		}
	}
	if err := aRows.Err(); err != nil {
		r.log.Error("error during batch author row iteration", "error", err)
		return nil, fmt.Errorf("iterating author rows: %w", err)
	}

	// --- Batch fetch tags ---
	tagQuery := `
		SELECT btl.book_id, t.id, t.name
		FROM tags t
		JOIN books_tags_link btl ON t.id = btl.tag_id
		WHERE btl.book_id IN (` + placeholders + `)`

	tRows, err := r.db.QueryContext(ctx, tagQuery, args...)
	if err != nil {
		r.log.Error("failed to batch fetch tags", "error", err)
		return nil, fmt.Errorf("failed to batch fetch tags: %w", err)
	}
	defer tRows.Close()

	for tRows.Next() {
		var bookID int64
		var t domain.Tag
		if err := tRows.Scan(&bookID, &t.ID, &t.Name); err != nil {
			r.log.Error("failed to scan tag row in batch", "error", err)
			return nil, fmt.Errorf("failed to scan tag row: %w", err)
		}
		if b, ok := bookMap[bookID]; ok {
			b.Tags = append(b.Tags, t)
		}
	}
	if err := tRows.Err(); err != nil {
		r.log.Error("error during batch tag row iteration", "error", err)
		return nil, fmt.Errorf("iterating tag rows: %w", err)
	}

	// --- Batch fetch formats ---
	formatQuery := `
		SELECT book_id, id, format, uncompressed_size, name
		FROM formats
		WHERE book_id IN (` + placeholders + `)`

	fRows, err := r.db.QueryContext(ctx, formatQuery, args...)
	if err != nil {
		r.log.Error("failed to batch fetch formats", "error", err)
		return nil, fmt.Errorf("failed to batch fetch formats: %w", err)
	}
	defer fRows.Close()

	for fRows.Next() {
		var bookID int64
		var f domain.Format
		if err := fRows.Scan(&bookID, &f.ID, &f.Format, &f.UncompressedSize, &f.Name); err != nil {
			r.log.Error("failed to scan format row in batch", "error", err)
			return nil, fmt.Errorf("failed to scan format row: %w", err)
		}
		if b, ok := bookMap[bookID]; ok {
			b.Formats = append(b.Formats, f)
		}
	}
	if err := fRows.Err(); err != nil {
		r.log.Error("error during batch format row iteration", "error", err)
		return nil, fmt.Errorf("iterating format rows: %w", err)
	}

	// Assemble results in the original ID order, skipping missing books.
	books := make([]domain.Book, 0, len(ids))
	for _, id := range ids {
		if b, ok := bookMap[id]; ok {
			books = append(books, *b)
		}
	}
	return books, nil
}

func (r *sqliteBookRepository) Upsert(ctx context.Context, book *domain.Book) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 1. Handle Series
	var seriesID sql.NullInt64
	if book.Series != nil {
		err := tx.QueryRowContext(ctx, "INSERT INTO series (name) VALUES (?) ON CONFLICT(name) DO UPDATE SET name=excluded.name RETURNING id", book.Series.Name).Scan(&seriesID)
		if err != nil {
			return fmt.Errorf("failed to upsert series: %w", err)
		}
		book.Series.ID = seriesID.Int64
	}

	// 2. Upsert Book
	query := `
		INSERT INTO books (
			uuid, title, sort, author_sort, timestamp, pub_date, series_id, series_index, 
			last_modified, path, has_cover, calibre_id, description
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(calibre_id) DO UPDATE SET
			uuid=excluded.uuid,
			title=excluded.title,
			sort=excluded.sort,
			author_sort=excluded.author_sort,
			timestamp=excluded.timestamp,
			pub_date=excluded.pub_date,
			series_id=excluded.series_id,
			series_index=excluded.series_index,
			last_modified=excluded.last_modified,
			path=excluded.path,
			has_cover=excluded.has_cover,
			description=excluded.description
		RETURNING id`

	err = tx.QueryRowContext(ctx, query,
		book.UUID, book.Title, book.Sort, book.AuthorSort, book.Timestamp, book.PubDate, seriesID, book.SeriesIndex,
		book.LastModified, book.Path, book.HasCover, book.CalibreID, book.Description,
	).Scan(&book.ID)
	if err != nil {
		return fmt.Errorf("failed to upsert book: %w", err)
	}

	// 3. Handle Authors
	// Clear existing links
	_, err = tx.ExecContext(ctx, "DELETE FROM books_authors_link WHERE book_id = ?", book.ID)
	if err != nil {
		return err
	}
	for i, author := range book.Authors {
		var authorID int64
		err := tx.QueryRowContext(ctx, "INSERT INTO authors (name, sort) VALUES (?, ?) ON CONFLICT(name) DO UPDATE SET sort=excluded.sort RETURNING id", author.Name, author.Sort).Scan(&authorID)
		if err != nil {
			return fmt.Errorf("failed to upsert author: %w", err)
		}
		book.Authors[i].ID = authorID
		_, err = tx.ExecContext(ctx, "INSERT INTO books_authors_link (book_id, author_id) VALUES (?, ?)", book.ID, authorID)
		if err != nil {
			return err
		}
	}

	// 4. Handle Tags
	// Clear existing links
	_, err = tx.ExecContext(ctx, "DELETE FROM books_tags_link WHERE book_id = ?", book.ID)
	if err != nil {
		return err
	}
	for i, tag := range book.Tags {
		var tagID int64
		err := tx.QueryRowContext(ctx, "INSERT INTO tags (name) VALUES (?) ON CONFLICT(name) DO UPDATE SET name=excluded.name RETURNING id", tag.Name).Scan(&tagID)
		if err != nil {
			return fmt.Errorf("failed to upsert tag: %w", err)
		}
		book.Tags[i].ID = tagID
		_, err = tx.ExecContext(ctx, "INSERT INTO books_tags_link (book_id, tag_id) VALUES (?, ?)", book.ID, tagID)
		if err != nil {
			return err
		}
	}

	// 5. Handle Formats
	_, err = tx.ExecContext(ctx, "DELETE FROM formats WHERE book_id = ?", book.ID)
	if err != nil {
		return err
	}
	for i, format := range book.Formats {
		var formatID int64
		err := tx.QueryRowContext(ctx, "INSERT INTO formats (book_id, format, uncompressed_size, name) VALUES (?, ?, ?, ?) RETURNING id", book.ID, format.Format, format.UncompressedSize, format.Name).Scan(&formatID)
		if err != nil {
			return fmt.Errorf("failed to insert format: %w", err)
		}
		book.Formats[i].ID = formatID
	}

	// 6. Update FTS5
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit upsert: %w", err)
	}

	return r.ReindexBook(ctx, book.ID)
}

func (r *sqliteBookRepository) ReindexBook(ctx context.Context, bookID int64) error {
	// First, remove existing entry if any
	_, err := r.db.ExecContext(ctx, "DELETE FROM books_search WHERE rowid = ?", bookID)
	if err != nil {
		return err
	}

	// Update books_search using a single INSERT SELECT
	query := `
		INSERT INTO books_search (rowid, title, series, authors, tags)
		SELECT 
			b.id, 
			b.title, 
			IFNULL(s.name, ''),
			(SELECT IFNULL(GROUP_CONCAT(a.name, ' '), '') FROM authors a JOIN books_authors_link bal ON a.id = bal.author_id WHERE bal.book_id = b.id),
			(SELECT IFNULL(GROUP_CONCAT(t.name, ' '), '') FROM tags t JOIN books_tags_link btl ON t.id = btl.tag_id WHERE btl.book_id = b.id)
		FROM books b 
		LEFT JOIN series s ON b.series_id = s.id 
		WHERE b.id = ?`

	_, err = r.db.ExecContext(ctx, query, bookID)
	if err != nil {
		return fmt.Errorf("failed to reindex book: %w", err)
	}

	return nil
}

func (r *sqliteBookRepository) PruneMissingCalibreIDs(ctx context.Context, keepIDs []int64) (int64, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, "CREATE TEMP TABLE IF NOT EXISTS sync_keep_calibre_ids (id INTEGER PRIMARY KEY)"); err != nil {
		return 0, fmt.Errorf("failed to create sync keep table: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sync_keep_calibre_ids"); err != nil {
		return 0, fmt.Errorf("failed to clear sync keep table: %w", err)
	}

	if len(keepIDs) > 0 {
		stmt, err := tx.PrepareContext(ctx, "INSERT OR IGNORE INTO sync_keep_calibre_ids (id) VALUES (?)")
		if err != nil {
			return 0, fmt.Errorf("failed to prepare sync keep insert: %w", err)
		}
		for _, id := range keepIDs {
			if _, err := stmt.ExecContext(ctx, id); err != nil {
				stmt.Close()
				return 0, fmt.Errorf("failed to insert sync keep id: %w", err)
			}
		}
		if err := stmt.Close(); err != nil {
			return 0, fmt.Errorf("failed to close sync keep insert: %w", err)
		}
	}

	result, err := tx.ExecContext(ctx, `
		DELETE FROM books
		WHERE calibre_id IS NOT NULL
		  AND calibre_id NOT IN (SELECT id FROM sync_keep_calibre_ids)`)
	if err != nil {
		return 0, fmt.Errorf("failed to prune missing books: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM books_search WHERE rowid NOT IN (SELECT id FROM books)"); err != nil {
		return 0, fmt.Errorf("failed to prune stale search rows: %w", err)
	}

	// Garbage-collect authors, tags, and series that no longer have any book
	// referencing them. Deleting a book cascades away its link rows, but the
	// authors/tags/series rows are never removed in the reverse direction, so
	// a library change leaves orphans that would otherwise be served in the
	// OPDS feed. This runs after the book/link tables are final within this
	// transaction, so it only ever removes rows with zero references.
	if _, err := tx.ExecContext(ctx, "DELETE FROM authors WHERE id NOT IN (SELECT author_id FROM books_authors_link)"); err != nil {
		return 0, fmt.Errorf("failed to prune orphaned authors: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM tags WHERE id NOT IN (SELECT tag_id FROM books_tags_link)"); err != nil {
		return 0, fmt.Errorf("failed to prune orphaned tags: %w", err)
	}
	// The `series_id IS NOT NULL` guard is required: NOT IN against a subquery
	// containing NULL yields NULL for every row, which would delete nothing.
	if _, err := tx.ExecContext(ctx, "DELETE FROM series WHERE id NOT IN (SELECT series_id FROM books WHERE series_id IS NOT NULL)"); err != nil {
		return 0, fmt.Errorf("failed to prune orphaned series: %w", err)
	}

	pruned, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("failed to read prune count: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return pruned, nil
}

func (r *sqliteBookRepository) GetSyncState(ctx context.Context, key string) (string, error) {
	var value string
	err := r.db.QueryRowContext(ctx, "SELECT value FROM sync_state WHERE key = ?", key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to get sync state: %w", err)
	}
	return value, nil
}

func (r *sqliteBookRepository) SetSyncState(ctx context.Context, key, value string) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO sync_state (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	if err != nil {
		return fmt.Errorf("failed to set sync state: %w", err)
	}
	return nil
}

func (r *sqliteBookRepository) EnforceStorageCap(ctx context.Context, path string, capMB int) (bool, error) {
	storage := &Storage{db: r.db}
	return storage.EnforceStorageCap(path, capMB)
}

// ResetSyncState clears the sync_state table so the next Sync treats the whole
// library as changed and re-reads every book. The users table is untouched.
func (r *sqliteBookRepository) ResetSyncState(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, "DELETE FROM sync_state"); err != nil {
		return fmt.Errorf("failed to reset sync state: %w", err)
	}
	return nil
}

// PurgeIndex empties the derived index tables in a single transaction. Deleting
// from books first lets ON DELETE CASCADE clear the link and format rows; the
// remaining metadata and search tables are then cleared explicitly. The users
// table is deliberately never touched, so accounts survive a purge.
func (r *sqliteBookRepository) PurgeIndex(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Order matters: books first so foreign-key cascades remove the link and
	// format rows, then the metadata and FTS tables that don't cascade.
	stmts := []string{
		"DELETE FROM books",
		"DELETE FROM authors",
		"DELETE FROM tags",
		"DELETE FROM series",
		"DELETE FROM books_search",
		"DELETE FROM sync_state",
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("failed to purge index (%q): %w", stmt, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit index purge: %w", err)
	}
	return nil
}

// Vacuum reclaims disk space left behind by large deletions. VACUUM cannot run
// inside a transaction, so it executes directly against the connection.
func (r *sqliteBookRepository) Vacuum(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, "VACUUM"); err != nil {
		return fmt.Errorf("failed to vacuum database: %w", err)
	}
	return nil
}
