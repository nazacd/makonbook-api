package foundation

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The large lesson changes' review has its own guard (the course_reviews
// right), apart from the delays' (the courses right).
func TestAdminRouteGuards(t *testing.T) {
	refuse := func(right string) func(http.HandlerFunc) http.HandlerFunc {
		return func(http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Guard", right)
				w.WriteHeader(http.StatusForbidden)
			}
		}
	}
	mux := http.NewServeMux()
	NewHandler(NewService(nil), nil, nil).RegisterAdmin(mux, refuse("courses"), refuse("course_reviews"))
	for path, want := range map[string]string{
		"GET /v1/admin/courses":                   "courses",
		"GET /v1/admin/courses/groups":            "courses",
		"GET /v1/admin/courses/groups/7":          "courses",
		"GET /v1/admin/courses/reviews":           "course_reviews",
		"POST /v1/admin/courses/reviews/9/review": "course_reviews",
		"POST /v1/admin/courses/reviews/9/undo":   "course_reviews",
	} {
		method, url, _ := strings.Cut(path, " ")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		if w.Code != http.StatusForbidden || w.Header().Get("X-Guard") != want {
			t.Errorf("%s: %d, guard %q, want %q", path, w.Code, w.Header().Get("X-Guard"), want)
		}
	}
}
