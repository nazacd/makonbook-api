// Command typesetter makes and reads PDFs for the examiners' test library
// (spec 40.5): it turns LaTeX into PDF, counts a PDF's pages, draws pages as
// pictures, cuts a range of pages out and draws SVG figures. It runs in its
// own container (deploy/typesetter/Dockerfile: TeX Live, poppler, qpdf,
// librsvg) on a network that reaches nothing: what it is sent comes from
// Claude or an examiner, so it is given nothing worth taking, and TeX runs
// with no shell and reads nothing outside its own folder.
//
//	POST /compile           {"main": "booklet.tex", "files": {"name": <base64>}} → application/pdf
//	                        (422 {"error", "log"} when TeX stops)
//	POST /info              a PDF → {"pages": n}
//	POST /pages?pages=3,4&dpi=150   a PDF → {"images": {"3": <base64 PNG>, …}}
//	POST /extract?first=3&last=9    a PDF → the PDF of those pages
//	POST /svg?width=800     an SVG → a PNG
//	GET  /healthz
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxBody    = 64 << 20 // a scanned test can be large
	maxPages   = 8        // pictures per /pages request
	maxDPI     = 300
	texTimeout = 150 * time.Second
	toolTime   = 60 * time.Second
)

// fileName is a file a compile may carry: no folders, no hidden files.
var fileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,60}\.(tex|pdf|png|jpg|jpeg|svg)$`)

// rerun is what pdflatex says when another run would settle references.
var rerun = regexp.MustCompile(`Rerun to get|Label\(s\) may have changed|Rerun LaTeX|undefined references`)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8090"
	}
	s := &server{slots: make(chan struct{}, 2), log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })
	mux.HandleFunc("POST /compile", s.compile)
	mux.HandleFunc("POST /info", s.info)
	mux.HandleFunc("POST /pages", s.pages)
	mux.HandleFunc("POST /extract", s.extract)
	mux.HandleFunc("POST /svg", s.svg)

	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		resp, err := http.Get("http://127.0.0.1" + addr + "/healthz") //nolint:noctx,gosec // a one-shot probe of this server
		if err != nil {
			os.Exit(1)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}

	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 2 * time.Minute,
		WriteTimeout: 4 * time.Minute}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	log.Info("typesetter listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("typesetter", "err", err)
		os.Exit(1)
	}
}

type server struct {
	slots chan struct{} // two jobs at a time
	log   *slog.Logger
}

// slot waits for a free slot; the returned func frees it.
func (s *server) slot(ctx context.Context) (func(), error) {
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// workdir is a fresh folder for one job; the func removes it.
func workdir() (string, func(), error) {
	dir, err := os.MkdirTemp("", "job-")
	if err != nil {
		return "", nil, err
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// run runs a tool in dir with the safe TeX settings; it returns what the tool printed.
func run(ctx context.Context, dir string, timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // the tools are named in this file, the files checked
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir, "TEXMFVAR=" + filepath.Join(dir, ".texmf-var"),
		"openin_any=p", "openout_any=p", "shell_escape=f", "LANG=C.UTF-8",
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return out.Bytes(), fmt.Errorf("%s took too long", name)
	}
	return out.Bytes(), err
}

func (s *server) fail(w http.ResponseWriter, code int, msg, log string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "log": log})
}

func (s *server) body(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || len(b) == 0 {
		s.fail(w, http.StatusBadRequest, "no body, or too large", "")
		return nil, false
	}
	return b, true
}

// compile writes the files, draws each SVG as a PDF beside it (fig.svg →
// fig.pdf) and runs pdflatex until the references settle (three runs at most).
func (s *server) compile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Main  string            `json:"main"`
		Files map[string][]byte `json:"files"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil {
		s.fail(w, http.StatusBadRequest, "not a compile request", "")
		return
	}
	if !fileName.MatchString(in.Main) || !strings.HasSuffix(in.Main, ".tex") || in.Files[in.Main] == nil {
		s.fail(w, http.StatusBadRequest, "main must be one of the files, a .tex", "")
		return
	}
	for name := range in.Files {
		if !fileName.MatchString(name) {
			s.fail(w, http.StatusBadRequest, "not a file name we take: "+name, "")
			return
		}
	}
	free, err := s.slot(r.Context())
	if err != nil {
		return
	}
	defer free()
	dir, clean, err := workdir()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "no room to work", "")
		return
	}
	defer clean()
	for name, data := range in.Files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			s.fail(w, http.StatusInternalServerError, "no room to work", "")
			return
		}
	}
	for name := range in.Files {
		base, ok := strings.CutSuffix(name, ".svg")
		if !ok {
			continue
		}
		if out, err := run(r.Context(), dir, toolTime, "rsvg-convert", "-f", "pdf", "-o", base+".pdf", name); err != nil {
			s.fail(w, http.StatusUnprocessableEntity, "the figure "+name+" couldn't be drawn", tail(out, 2000))
			return
		}
	}
	start := time.Now()
	var log []byte
	for i := 0; i < 3; i++ {
		out, err := run(r.Context(), dir, texTimeout, "pdflatex", "-interaction=nonstopmode", "-halt-on-error",
			"-no-shell-escape", "-file-line-error", in.Main)
		if err != nil {
			s.fail(w, http.StatusUnprocessableEntity, "TeX stopped", tail(out, 6000))
			return
		}
		log = out
		if !rerun.Match(out) {
			break
		}
	}
	pdf, err := os.ReadFile(filepath.Join(dir, strings.TrimSuffix(in.Main, ".tex")+".pdf")) //nolint:gosec // a checked name in the job's folder
	if err != nil {
		s.fail(w, http.StatusUnprocessableEntity, "TeX made no PDF", tail(log, 6000))
		return
	}
	s.log.Info("compiled", "main", in.Main, "bytes", len(pdf), "ms", time.Since(start).Milliseconds())
	w.Header().Set("Content-Type", "application/pdf")
	_, _ = w.Write(pdf)
}

// withPDF writes the posted PDF into a fresh folder as in.pdf and calls fn.
func (s *server) withPDF(w http.ResponseWriter, r *http.Request, fn func(dir string)) {
	body, ok := s.body(w, r)
	if !ok {
		return
	}
	if !bytes.HasPrefix(body, []byte("%PDF-")) {
		s.fail(w, http.StatusBadRequest, "not a PDF", "")
		return
	}
	free, err := s.slot(r.Context())
	if err != nil {
		return
	}
	defer free()
	dir, clean, err := workdir()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "no room to work", "")
		return
	}
	defer clean()
	if err := os.WriteFile(filepath.Join(dir, "in.pdf"), body, 0o600); err != nil {
		s.fail(w, http.StatusInternalServerError, "no room to work", "")
		return
	}
	fn(dir)
}

var pagesLine = regexp.MustCompile(`(?m)^Pages:\s+(\d+)`)

func pageCount(ctx context.Context, dir string) (int, []byte, error) {
	out, err := run(ctx, dir, toolTime, "pdfinfo", "in.pdf")
	if err != nil {
		return 0, out, err
	}
	m := pagesLine.FindSubmatch(out)
	if m == nil {
		return 0, out, errors.New("no page count")
	}
	n, _ := strconv.Atoi(string(m[1]))
	return n, out, nil
}

func (s *server) info(w http.ResponseWriter, r *http.Request) {
	s.withPDF(w, r, func(dir string) {
		n, out, err := pageCount(r.Context(), dir)
		if err != nil {
			s.fail(w, http.StatusUnprocessableEntity, "the PDF couldn't be read", tail(out, 2000))
			return
		}
		writeJSON(w, map[string]int{"pages": n})
	})
}

func (s *server) pages(w http.ResponseWriter, r *http.Request) {
	var list []int
	for _, p := range strings.Split(r.URL.Query().Get("pages"), ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 1 {
			s.fail(w, http.StatusBadRequest, "pages: a list of page numbers", "")
			return
		}
		list = append(list, n)
	}
	if len(list) == 0 || len(list) > maxPages {
		s.fail(w, http.StatusBadRequest, fmt.Sprintf("pages: 1 to %d at a time", maxPages), "")
		return
	}
	dpi, err := strconv.Atoi(r.URL.Query().Get("dpi"))
	if err != nil || dpi < 36 || dpi > maxDPI {
		s.fail(w, http.StatusBadRequest, "dpi: 36 to 300", "")
		return
	}
	s.withPDF(w, r, func(dir string) {
		out := map[string][]byte{}
		for _, p := range list {
			n := strconv.Itoa(p)
			log, err := run(r.Context(), dir, toolTime, "pdftoppm", "-png", "-r", strconv.Itoa(dpi), "-f", n, "-l", n,
				"-singlefile", "in.pdf", "page-"+n)
			if err != nil {
				s.fail(w, http.StatusUnprocessableEntity, "page "+n+" couldn't be drawn", tail(log, 2000))
				return
			}
			img, err := os.ReadFile(filepath.Join(dir, "page-"+n+".png")) //nolint:gosec // n is a page number
			if err != nil {
				s.fail(w, http.StatusUnprocessableEntity, "page "+n+" isn't in the PDF", "")
				return
			}
			out[n] = img
		}
		writeJSON(w, map[string]any{"images": out})
	})
}

func (s *server) extract(w http.ResponseWriter, r *http.Request) {
	first, err1 := strconv.Atoi(r.URL.Query().Get("first"))
	last, err2 := strconv.Atoi(r.URL.Query().Get("last"))
	if err1 != nil || err2 != nil || first < 1 || last < first {
		s.fail(w, http.StatusBadRequest, "first and last: a range of pages", "")
		return
	}
	s.withPDF(w, r, func(dir string) {
		n, out, err := pageCount(r.Context(), dir)
		if err != nil {
			s.fail(w, http.StatusUnprocessableEntity, "the PDF couldn't be read", tail(out, 2000))
			return
		}
		if last > n {
			s.fail(w, http.StatusBadRequest, fmt.Sprintf("the PDF has %d pages", n), "")
			return
		}
		log, err := run(r.Context(), dir, toolTime, "qpdf", "--empty", "--pages", "in.pdf",
			fmt.Sprintf("%d-%d", first, last), "--", "out.pdf")
		// qpdf exits 3 for warnings it recovered from; the file is still made.
		if _, statErr := os.Stat(filepath.Join(dir, "out.pdf")); err != nil && statErr != nil {
			s.fail(w, http.StatusUnprocessableEntity, "the pages couldn't be cut out", tail(log, 2000))
			return
		}
		pdf, err := os.ReadFile(filepath.Join(dir, "out.pdf")) //nolint:gosec // the job's own folder
		if err != nil {
			s.fail(w, http.StatusInternalServerError, "no output", "")
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(pdf)
	})
}

func (s *server) svg(w http.ResponseWriter, r *http.Request) {
	width, err := strconv.Atoi(r.URL.Query().Get("width"))
	if err != nil || width < 16 || width > 4000 {
		s.fail(w, http.StatusBadRequest, "width: 16 to 4000", "")
		return
	}
	body, ok := s.body(w, r)
	if !ok {
		return
	}
	free, err := s.slot(r.Context())
	if err != nil {
		return
	}
	defer free()
	dir, clean, err := workdir()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "no room to work", "")
		return
	}
	defer clean()
	if err := os.WriteFile(filepath.Join(dir, "in.svg"), body, 0o600); err != nil {
		s.fail(w, http.StatusInternalServerError, "no room to work", "")
		return
	}
	log, err := run(r.Context(), dir, toolTime, "rsvg-convert", "-w", strconv.Itoa(width), "-b", "white", "-f", "png",
		"-o", "out.png", "in.svg")
	if err != nil {
		s.fail(w, http.StatusUnprocessableEntity, "the SVG couldn't be drawn", tail(log, 2000))
		return
	}
	png, err := os.ReadFile(filepath.Join(dir, "out.png")) //nolint:gosec // the job's own folder
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "no output", "")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(png)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// tail is the end of a tool's output, where TeX says what stopped it.
func tail(b []byte, n int) string {
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(bytes.ToValidUTF8(b, []byte("?")))
}
