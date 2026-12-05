package events

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
)

// MemoryStore keeps keys in memory, for a member alone and for tests.
type MemoryStore struct {
	mu   sync.Mutex
	keys map[Key]time.Time
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{keys: map[Key]time.Time{}} }

func (s *MemoryStore) Seen(_ context.Context, k Key) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.keys[k]
	return ok, nil
}

func (s *MemoryStore) Keep(_ context.Context, k Key, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys[k] = at
	return nil
}

func (s *MemoryStore) Forget(_ context.Context, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, at := range s.keys {
		if at.Before(before) {
			delete(s.keys, k)
		}
	}
	return nil
}

// Dialect is the placeholder style of a SQL database.
type Dialect int

const (
	// Postgres numbers its placeholders: $1, $2.
	Postgres Dialect = iota
	// SQLite marks them with ?.
	SQLite
)

// SQLStore keeps keys in a table of the member's own database, beside the
// rest of its state. A key's time is kept in Unix seconds, so every
// database compares it the same way.
type SQLStore struct {
	db      *sql.DB
	table   string
	dialect Dialect
}

var tableName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// NewSQLStore makes the table when it is missing. The table is
// "events_seen" unless the member names another.
func NewSQLStore(ctx context.Context, db *sql.DB, dialect Dialect, table string) (*SQLStore, error) {
	if table == "" {
		table = "events_seen"
	}
	if !tableName.MatchString(table) {
		return nil, errors.New("events: a table name is lower-case letters, digits, and underscores")
	}
	s := &SQLStore{db: db, table: table, dialect: dialect}
	ddl := fmt.Sprintf(`create table if not exists %s (
		source text not null,
		id text not null,
		kept_at bigint not null,
		primary key (source, id))`, table)
	if _, err := db.ExecContext(ctx, ddl); err != nil {
		return nil, fmt.Errorf("events: make %s: %w", table, err)
	}
	return s, nil
}

func (s *SQLStore) q(query string) string {
	if s.dialect == SQLite {
		return query
	}
	out := make([]byte, 0, len(query)+8)
	n := 0
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			n++
			out = fmt.Appendf(out, "$%d", n)
			continue
		}
		out = append(out, query[i])
	}
	return string(out)
}

func (s *SQLStore) Seen(ctx context.Context, k Key) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, s.q("select 1 from "+s.table+" where source = ? and id = ?"), k.Source, k.ID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *SQLStore) Keep(ctx context.Context, k Key, at time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q("insert into "+s.table+" (source, id, kept_at) values (?, ?, ?) on conflict (source, id) do nothing"), k.Source, k.ID, at.Unix())
	return err
}

func (s *SQLStore) Forget(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, s.q("delete from "+s.table+" where kept_at < ?"), before.Unix())
	return err
}
