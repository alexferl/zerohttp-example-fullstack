package api_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/alexferl/zerohttp/zhtest"

	"github.com/alexferl/zerohttp-example-fullstack/internal/api"
	"github.com/alexferl/zerohttp-example-fullstack/internal/store"
)

var errStoreDown = errors.New("store unavailable")

// failingStore wraps a working store and can fail reads on demand, simulating
// a database outage.
type failingStore struct {
	store.DataStore

	mu   sync.Mutex
	fail bool
}

func (s *failingStore) setFailing(fail bool) {
	s.mu.Lock()
	s.fail = fail
	s.mu.Unlock()
}

func (s *failingStore) failing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fail
}

func (s *failingStore) UserByEmail(ctx context.Context, email string) (store.User, error) {
	if s.failing() {
		return store.User{}, errStoreDown
	}
	return s.DataStore.UserByEmail(ctx, email)
}

func (s *failingStore) UserByID(ctx context.Context, id string) (store.User, error) {
	if s.failing() {
		return store.User{}, errStoreDown
	}
	return s.DataStore.UserByID(ctx, id)
}

func (s *failingStore) NoteByID(ctx context.Context, userID, id string) (store.Note, error) {
	if s.failing() {
		return store.Note{}, errStoreDown
	}
	return s.DataStore.NoteByID(ctx, userID, id)
}

// TestStoreFailuresReturnServerErrors verifies that a backend outage is not
// misreported as a missing note or an invalid credential. Only ErrNotFound may
// produce a 4xx; anything else must surface as a 500.
func TestStoreFailuresReturnServerErrors(t *testing.T) {
	data := &failingStore{DataStore: store.NewMemory()}
	handler := newServerWithOptions(t, testConfig(), api.Options{DataStore: data})
	c := newClientWithHandler(t, handler)
	c.bootstrapCSRF()
	c.login("demo@example.com", "password123")

	access, ok := c.accessCookie()
	if !ok {
		t.Fatal("login did not set the access cookie")
	}

	data.setFailing(true)
	bearer := map[string]string{"Authorization": "Bearer " + access.Value}

	w := c.do(http.MethodGet, "/api/me", nil, bearer)
	zhtest.AssertWith(t, w).Status(http.StatusInternalServerError)

	w = c.do(http.MethodGet, "/api/notes/does-not-exist", nil, bearer)
	zhtest.AssertWith(t, w).Status(http.StatusInternalServerError)

	w = c.do(http.MethodPost, "/api/auth/login",
		map[string]string{"email": "demo@example.com", "password": "password123"},
		map[string]string{csrfHeader: c.csrf})
	zhtest.AssertWith(t, w).Status(http.StatusInternalServerError)
}
