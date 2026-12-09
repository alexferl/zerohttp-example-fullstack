// Package store provides the data store for the example.
//
// DataStore is the interface the API handlers depend on. NewMemory returns an
// in-process implementation used by tests and by `go run` without MongoDB;
// NewMongo returns a MongoDB-backed implementation used when FULLSTACK_MONGO_URL is set.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	// ErrNotFound is returned when a requested record does not exist.
	ErrNotFound = errors.New("store: not found")

	// ErrConflict is returned when a record violates a uniqueness constraint.
	ErrConflict = errors.New("store: already exists")
)

// User is a registered user.
type User struct {
	ID           string
	Email        string
	Name         string
	PasswordHash string
	CreatedAt    time.Time
}

// Note is a note owned by a single user.
type Note struct {
	ID        string
	UserID    string
	Title     string
	Content   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// DataStore is the persistence the API needs. Implementations must scope note
// operations to the owning user and report ErrNotFound for notes owned by
// someone else, so note IDs cannot be probed across accounts.
type DataStore interface {
	// Ping reports whether the underlying store is reachable. It is used by
	// the readiness probe.
	Ping(ctx context.Context) error

	CreateUser(ctx context.Context, u User) (User, error)
	UserByID(ctx context.Context, id string) (User, error)
	UserByEmail(ctx context.Context, email string) (User, error)

	ListNotes(ctx context.Context, userID, query string, limit int) ([]Note, error)
	CreateNote(ctx context.Context, userID, title, content string) (Note, error)
	NoteByID(ctx context.Context, userID, id string) (Note, error)
	UpdateNote(ctx context.Context, userID, id string, title, content *string) (Note, error)
	DeleteNote(ctx context.Context, userID, id string) error
}

// Memory is an in-memory DataStore.
type Memory struct {
	mu           sync.RWMutex
	users        map[string]User   // by ID
	usersByEmail map[string]string // email -> ID
	notes        map[string]Note   // by ID

	now func() time.Time
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{
		users:        make(map[string]User),
		usersByEmail: make(map[string]string),
		notes:        make(map[string]Note),
		now:          time.Now,
	}
}

// Ping always succeeds: an in-memory store is reachable for the life of the
// process.
func (s *Memory) Ping(context.Context) error { return nil }

// CreateUser adds a user. The email is matched case-insensitively and must be
// unique. An ID is generated when none is provided.
func (s *Memory) CreateUser(_ context.Context, u User) (User, error) {
	email := normalizeEmail(u.Email)
	if email == "" {
		return User{}, errors.New("store: email is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.usersByEmail[email]; exists {
		return User{}, ErrConflict
	}

	if u.ID == "" {
		u.ID = newID("usr")
	}
	u.Email = email
	if u.CreatedAt.IsZero() {
		u.CreatedAt = s.now().UTC()
	}

	s.users[u.ID] = u
	s.usersByEmail[email] = u.ID

	return u, nil
}

// UserByID returns the user with the given ID.
func (s *Memory) UserByID(_ context.Context, id string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	u, ok := s.users[id]
	if !ok {
		return User{}, ErrNotFound
	}
	return u, nil
}

// UserByEmail returns the user with the given email, matched case-insensitively.
func (s *Memory) UserByEmail(_ context.Context, email string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	id, ok := s.usersByEmail[normalizeEmail(email)]
	if !ok {
		return User{}, ErrNotFound
	}
	return s.users[id], nil
}

// ListNotes returns the user's notes, newest first. When query is non-empty,
// only notes whose title or content contains it (case-insensitively) are
// returned. A limit of zero or less means no limit.
func (s *Memory) ListNotes(_ context.Context, userID, query string, limit int) ([]Note, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	query = strings.ToLower(strings.TrimSpace(query))

	notes := make([]Note, 0, len(s.notes))
	for _, n := range s.notes {
		if n.UserID != userID {
			continue
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(n.Title), query) &&
			!strings.Contains(strings.ToLower(n.Content), query) {
			continue
		}
		notes = append(notes, n)
	}

	sort.Slice(notes, func(i, j int) bool {
		return notes[i].UpdatedAt.After(notes[j].UpdatedAt)
	})

	if limit > 0 && len(notes) > limit {
		notes = notes[:limit]
	}
	return notes, nil
}

// CreateNote adds a note owned by userID.
func (s *Memory) CreateNote(_ context.Context, userID, title, content string) (Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	n := Note{
		ID:        newID("note"),
		UserID:    userID,
		Title:     title,
		Content:   content,
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.notes[n.ID] = n
	return n, nil
}

// NoteByID returns the note with the given ID if it belongs to userID.
func (s *Memory) NoteByID(_ context.Context, userID, id string) (Note, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	n, ok := s.notes[id]
	if !ok || n.UserID != userID {
		return Note{}, ErrNotFound
	}
	return n, nil
}

// UpdateNote applies the non-nil fields to the note. It returns ErrNotFound
// when the note does not exist or belongs to another user.
func (s *Memory) UpdateNote(_ context.Context, userID, id string, title, content *string) (Note, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	n, ok := s.notes[id]
	if !ok || n.UserID != userID {
		return Note{}, ErrNotFound
	}
	if title != nil {
		n.Title = *title
	}
	if content != nil {
		n.Content = *content
	}
	n.UpdatedAt = s.now().UTC()
	s.notes[id] = n
	return n, nil
}

// DeleteNote removes the note. It returns ErrNotFound when the note does not
// exist or belongs to another user.
func (s *Memory) DeleteNote(_ context.Context, userID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	n, ok := s.notes[id]
	if !ok || n.UserID != userID {
		return ErrNotFound
	}
	delete(s.notes, id)
	return nil
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func newID(prefix string) string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic("store: crypto/rand unavailable: " + err.Error())
	}
	return prefix + "_" + hex.EncodeToString(b)
}
