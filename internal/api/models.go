// Package api contains the HTTP handlers for the example.
package api

import (
	"time"
)

// RegisterRequest is the body of POST /api/auth/register.
type RegisterRequest struct {
	Name     string `json:"name" validate:"required,min=2,max=50"`
	Email    string `json:"email" validate:"required,email"`
	Password string `json:"password" validate:"required,min=8,max=128"`
}

// LoginRequest is the body of POST /api/auth/login.
type LoginRequest struct {
	Email    string `json:"email" validate:"required,email"`
	Password string `json:"password" validate:"required"`
}

// User is the public representation of a user. It never includes the password
// hash.
type User struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"createdAt"`
}

// Note is a note owned by the authenticated user.
type Note struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// ListNotesRequest is the request for GET /api/notes. Limit is a pointer so an
// absent parameter (nil, default limit) is distinct from an explicit zero,
// which fails validation.
type ListNotesRequest struct {
	Query string `query:"q"`
	Limit *int   `query:"limit" validate:"min=1,max=100"`
}

// ListNotesResponse is the body of GET /api/notes.
type ListNotesResponse struct {
	Notes []Note `json:"notes"`
}

// CreateNoteRequest is the body of POST /api/notes.
type CreateNoteRequest struct {
	Title   string `json:"title" validate:"required,min=1,max=120"`
	Content string `json:"content" validate:"max=10000"`
}

// NotePathRequest is the request for routes addressing a single note.
type NotePathRequest struct {
	ID string `path:"id" validate:"required"`
}

// UpdateNoteRequest is the body of PATCH /api/notes/{id}. Fields are pointers
// so an omitted field is left unchanged while an explicit empty string clears
// it. At least one field must be present, enforced by the handler.
type UpdateNoteRequest struct {
	ID      string  `path:"id" validate:"required"`
	Title   *string `json:"title" validate:"omitempty,min=1,max=120"`
	Content *string `json:"content" validate:"omitempty,max=10000"`
}

// DataResponse is a generic JSON envelope for simple payloads.
type DataResponse[T any] struct {
	Data T `json:"data"`
}

// CSRFTokenResponse is the body of GET /api/csrf.
type CSRFTokenResponse struct {
	Token string `json:"token"`
}
