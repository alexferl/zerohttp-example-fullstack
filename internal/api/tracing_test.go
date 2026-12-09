package api_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/alexferl/zerohttp/trace"
	"github.com/alexferl/zerohttp/zhtest"

	"github.com/alexferl/zerohttp-example-fullstack/internal/api"
)

// spanRecorder records the names of the spans it starts.
type spanRecorder struct {
	mu    sync.Mutex
	spans []string
}

func (r *spanRecorder) Start(ctx context.Context, name string, opts ...trace.SpanOption) (context.Context, trace.Span) {
	r.mu.Lock()
	r.spans = append(r.spans, name)
	r.mu.Unlock()
	return trace.NewNoopTracer().Start(ctx, name)
}

func (r *spanRecorder) names() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.spans...)
}

func TestServerInstallsTracingFromOptions(t *testing.T) {
	rec := &spanRecorder{}
	handler := newServerWithOptions(t, testConfig(), api.Options{Tracer: rec})

	w := zhtest.Serve(handler, zhtest.NewRequest(http.MethodGet, "/api/csrf").Build())
	zhtest.AssertWith(t, w).Status(http.StatusOK)

	names := rec.names()
	zhtest.AssertEqual(t, 1, len(names))
	zhtest.AssertEqual(t, "GET /api/csrf", names[0])
}
