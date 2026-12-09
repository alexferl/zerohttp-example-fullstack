package store

import (
	"context"
	"errors"
	"testing"
)

func newUser(t *testing.T, s DataStore, email string) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), User{Name: "Test", Email: email})
	if err != nil {
		t.Fatalf("CreateUser(%q): %v", email, err)
	}
	return u
}

func TestCreateUserRejectsDuplicateEmailCaseInsensitively(t *testing.T) {
	s := NewMemory()
	newUser(t, s, "Demo@Example.com")

	_, err := s.CreateUser(context.Background(), User{Name: "Other", Email: "demo@example.COM"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}

func TestUserByEmailIsCaseInsensitive(t *testing.T) {
	s := NewMemory()
	created := newUser(t, s, "Demo@Example.com")

	got, err := s.UserByEmail(context.Background(), "DEMO@example.com")
	if err != nil {
		t.Fatalf("UserByEmail: %v", err)
	}
	if got.ID != created.ID {
		t.Fatalf("got user %q, want %q", got.ID, created.ID)
	}
}

func TestNotesAreScopedToOwner(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	alice := newUser(t, s, "alice@example.com")
	bob := newUser(t, s, "bob@example.com")

	note, err := s.CreateNote(ctx, alice.ID, "Alice's note", "")
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}

	if _, err := s.NoteByID(ctx, bob.ID, note.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob read alice's note: err = %v", err)
	}
	if _, err := s.UpdateNote(ctx, bob.ID, note.ID, new("hijacked"), nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob updated alice's note: err = %v", err)
	}
	if err := s.DeleteNote(ctx, bob.ID, note.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob deleted alice's note: err = %v", err)
	}

	notes, err := s.ListNotes(ctx, alice.ID, "", 0)
	if err != nil {
		t.Fatalf("ListNotes: %v", err)
	}
	if len(notes) != 1 {
		t.Fatal("alice's note disappeared after bob's failed operations")
	}
}

func TestListNotesSearchAndLimit(t *testing.T) {
	ctx := context.Background()
	s := NewMemory()
	u := newUser(t, s, "alice@example.com")

	mustCreateNote(t, s, u.ID, "Groceries", "milk and eggs")
	mustCreateNote(t, s, u.ID, "Ideas", "grocery list app")
	mustCreateNote(t, s, u.ID, "Unrelated", "nothing to see")

	count := func(query string, limit int) int {
		t.Helper()
		notes, err := s.ListNotes(ctx, u.ID, query, limit)
		if err != nil {
			t.Fatalf("ListNotes(%q, %d): %v", query, limit, err)
		}
		return len(notes)
	}

	if got := count("", 0); got != 3 {
		t.Fatalf("expected 3 notes, got %d", got)
	}
	// "grocer" is a substring of "Groceries", so both notes match.
	if got := count("grocer", 0); got != 2 {
		t.Fatalf("expected 2 matches for 'grocer', got %d", got)
	}
	if got := count("grocer", 1); got != 1 {
		t.Fatalf("expected limit of 1, got %d", got)
	}
	if got := count("nothing", 0); got != 1 {
		t.Fatalf("expected 1 match for 'nothing', got %d", got)
	}
}

func mustCreateNote(t *testing.T, s DataStore, userID, title, content string) Note {
	t.Helper()
	n, err := s.CreateNote(context.Background(), userID, title, content)
	if err != nil {
		t.Fatalf("CreateNote(%q): %v", title, err)
	}
	return n
}
