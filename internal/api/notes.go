package api

import (
	"errors"
	"net/http"

	zh "github.com/alexferl/zerohttp"
	"github.com/alexferl/zerohttp/openapi"

	"github.com/alexferl/zerohttp-example-fullstack/internal/store"
)

// NotesHandler serves the note endpoints. Every route requires authentication,
// and a user can only see and change their own notes.
type NotesHandler struct {
	Store store.DataStore
}

// List returns the authenticated user's notes.
func (h *NotesHandler) List(w http.ResponseWriter, r *http.Request, req *ListNotesRequest) (*ListNotesResponse, error) {
	userID, err := requireUser(r)
	if err != nil {
		return nil, err
	}

	limit := 0
	if req.Limit != nil {
		limit = *req.Limit
	}
	notes, err := h.Store.ListNotes(r.Context(), userID, req.Query, limit)
	if err != nil {
		return nil, err
	}

	out := make([]Note, len(notes))
	for i, n := range notes {
		out[i] = toNote(n)
	}
	return &ListNotesResponse{Notes: out}, nil
}

// Get returns a single note.
func (h *NotesHandler) Get(w http.ResponseWriter, r *http.Request, req *NotePathRequest) (*DataResponse[Note], error) {
	userID, err := requireUser(r)
	if err != nil {
		return nil, err
	}

	n, err := h.Store.NoteByID(r.Context(), userID, req.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, noteNotFound()
		}
		return nil, err
	}
	return &DataResponse[Note]{Data: toNote(n)}, nil
}

// Create adds a note for the authenticated user.
func (h *NotesHandler) Create(w http.ResponseWriter, r *http.Request, req *CreateNoteRequest) (*DataResponse[Note], error) {
	userID, err := requireUser(r)
	if err != nil {
		return nil, err
	}

	n, err := h.Store.CreateNote(r.Context(), userID, req.Title, req.Content)
	if err != nil {
		return nil, err
	}
	return &DataResponse[Note]{Data: toNote(n)}, nil
}

// Update changes the provided fields of a note.
func (h *NotesHandler) Update(w http.ResponseWriter, r *http.Request, req *UpdateNoteRequest) (*DataResponse[Note], error) {
	userID, err := requireUser(r)
	if err != nil {
		return nil, err
	}

	if req.Title == nil && req.Content == nil {
		return nil, zh.NewProblemDetail(http.StatusBadRequest, "Provide at least one of title or content.")
	}

	n, err := h.Store.UpdateNote(r.Context(), userID, req.ID, req.Title, req.Content)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, noteNotFound()
		}
		return nil, err
	}
	return &DataResponse[Note]{Data: toNote(n)}, nil
}

// Delete removes a note.
func (h *NotesHandler) Delete(w http.ResponseWriter, r *http.Request, req *NotePathRequest) (*openapi.NoContent, error) {
	userID, err := requireUser(r)
	if err != nil {
		return nil, err
	}

	if err := h.Store.DeleteNote(r.Context(), userID, req.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, noteNotFound()
		}
		return nil, err
	}
	return &openapi.NoContent{}, nil
}

// RegisterRoutes registers the note endpoints on api, a group that carries the
// JWT middleware.
func (h *NotesHandler) RegisterRoutes(api zh.Router) {
	api.GET("/api/notes", openapi.Handler[ListNotesRequest, ListNotesResponse](
		openapi.Endpoint{
			OperationID: "listNotes",
			Summary:     "List notes",
			Tags:        []string{"notes"},
		},
		h.List,
	))

	api.POST("/api/notes", openapi.Handler[CreateNoteRequest, DataResponse[Note]](
		openapi.Endpoint{
			OperationID: "createNote",
			Summary:     "Create a note",
			Tags:        []string{"notes"},
			Status:      http.StatusCreated,
		},
		h.Create,
	))

	api.GET("/api/notes/{id}", openapi.Handler[NotePathRequest, DataResponse[Note]](
		openapi.Endpoint{
			OperationID: "getNote",
			Summary:     "Get a note",
			Tags:        []string{"notes"},
		},
		h.Get,
	))

	api.PATCH("/api/notes/{id}", openapi.Handler[UpdateNoteRequest, DataResponse[Note]](
		openapi.Endpoint{
			OperationID: "updateNote",
			Summary:     "Update a note",
			Tags:        []string{"notes"},
		},
		h.Update,
	))

	api.DELETE("/api/notes/{id}", openapi.Handler[NotePathRequest, openapi.NoContent](
		openapi.Endpoint{
			OperationID: "deleteNote",
			Summary:     "Delete a note",
			Tags:        []string{"notes"},
		},
		h.Delete,
	))
}

func toNote(n store.Note) Note {
	return Note{
		ID:        n.ID,
		Title:     n.Title,
		Content:   n.Content,
		CreatedAt: n.CreatedAt,
		UpdatedAt: n.UpdatedAt,
	}
}

// requireUser returns the authenticated user's ID or a 401 problem detail.
// The JWT middleware already rejects unauthenticated requests, so this guards
// against a route being registered outside the authenticated group.
func requireUser(r *http.Request) (string, error) {
	userID := userIDFromRequest(r)
	if userID == "" {
		return "", zh.NewProblemDetail(http.StatusUnauthorized, "Authentication required.")
	}
	return userID, nil
}

// noteNotFound returns the same response for a missing note and a note owned
// by another user, so note IDs cannot be probed across accounts.
func noteNotFound() error {
	return zh.NewProblemDetail(http.StatusNotFound, "Note not found.")
}
