package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

// mongoTestStore opens a store against MONGO_URL, or skips when it is unset.
// Each test runs in its own database name so parallel runs do not collide.
func mongoTestStore(t *testing.T) *Mongo {
	t.Helper()

	uri := os.Getenv("MONGO_URL")
	if uri == "" {
		t.Skip("MONGO_URL is not set")
	}

	ctx := context.Background()
	db := fmt.Sprintf("zerohttp-example-fullstack-test-%d", time.Now().UnixNano())
	s, err := NewMongo(ctx, uri, db)
	if err != nil {
		t.Fatalf("NewMongo: %v", err)
	}
	t.Cleanup(func() {
		if err := s.client.Database(db).Drop(context.Background()); err != nil {
			t.Logf("drop test database: %v", err)
		}
		_ = s.Close(context.Background())
	})
	return s
}

func TestMongoCreateUserRejectsDuplicateEmailCaseInsensitively(t *testing.T) {
	s := mongoTestStore(t)
	newUser(t, s, "Demo@Example.com")

	_, err := s.CreateUser(context.Background(), User{Name: "Other", Email: "demo@example.COM"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
}

func TestMongoUserByEmailIsCaseInsensitive(t *testing.T) {
	s := mongoTestStore(t)
	created := newUser(t, s, "Demo@Example.com")

	got, err := s.UserByEmail(context.Background(), "DEMO@example.com")
	if err != nil {
		t.Fatalf("UserByEmail: %v", err)
	}
	if got.ID != created.ID {
		t.Fatalf("got user %q, want %q", got.ID, created.ID)
	}
}

func TestMongoNotesAreScopedToOwner(t *testing.T) {
	ctx := context.Background()
	s := mongoTestStore(t)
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

func TestMongoListNotesSearchAndLimit(t *testing.T) {
	ctx := context.Background()
	s := mongoTestStore(t)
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

func TestMongoUpdateNoteAppliesOnlyProvidedFields(t *testing.T) {
	ctx := context.Background()
	s := mongoTestStore(t)
	u := newUser(t, s, "alice@example.com")

	note := mustCreateNote(t, s, u.ID, "Title", "Content")

	updated, err := s.UpdateNote(ctx, u.ID, note.ID, new("New title"), nil)
	if err != nil {
		t.Fatalf("UpdateNote: %v", err)
	}
	if updated.Title != "New title" || updated.Content != "Content" {
		t.Fatalf("UpdateNote = %q/%q, want %q/%q", updated.Title, updated.Content, "New title", "Content")
	}
}
