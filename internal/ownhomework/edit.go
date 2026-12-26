package ownhomework

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png" // pictures teachers upload
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/image/draw"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// MaxPicture is the largest picture a teacher uploads: the apps make a
// photo smaller first (and the server's proxy takes 1 MB).
const MaxPicture = 900 << 10

const (
	maxPictureSide  = 4000 // pixels, before it is made smaller
	keptPictureSide = 1400
)

// FigureEdit keeps a figure, with its words.
type FigureEdit struct {
	Key string `json:"key"`
	Alt string `json:"alt"`
}

// Fields are what a teacher changes of a question: only what is sent.
type Fields struct {
	Type        *string            `json:"type"`
	Passage     *string            `json:"passage"`
	Stem        *string            `json:"stem"`
	Choices     *map[string]string `json:"choices"`
	Correct     *string            `json:"correct"`
	Accepted    *[]string          `json:"accepted"`
	Explanation *string            `json:"explanation"`
	Difficulty  *string            `json:"difficulty"`
	LeftOut     *bool              `json:"left_out"`
	ListOrder   *string            `json:"list_order"` // any | ordered | named
	Figures     *[]FigureEdit      `json:"figures"`
}

// Changed is a question after a change, and its set.
type Changed struct {
	Question    Question                      `json:"question"`
	Images      map[string]practice.ImageLink `json:"images"`
	Set         Set                           `json:"set"`
	MarkedAgain int                           `json:"marked_again"`
}

func (s *Service) changed(ctx context.Context, teacher int32, set string, x own, again int) (Changed, error) {
	view, err := s.Set(ctx, teacher, set)
	return Changed{Question: s.view(x), Images: s.images(x), Set: view, MarkedAgain: again}, err
}

// ChangeQuestion saves what a teacher changed of a question. It is checked
// by that, unless it still can't be given.
func (s *Service) ChangeQuestion(ctx context.Context, teacher int32, set, id string, in Fields) (Changed, error) {
	var out own
	again := 0
	err := s.edit(ctx, teacher, set, id, func(_ *ownhomeworkdb.Queries, x *own) (bool, error) {
		content, err := in.apply(x)
		if err != nil {
			return false, err
		}
		if content {
			x.settle(s.now())
		}
		return content, nil
	}, &out, &again)
	if err != nil {
		return Changed{}, err
	}
	return s.changed(ctx, teacher, set, out, again)
}

// settle marks a question the teacher wrote or changed as checked, or, when
// it can't be given yet, as one to look at.
func (x *own) settle(now time.Time) {
	if x.complete() {
		x.CheckedAt = stamp(now)
		return
	}
	x.CheckedAt = pgtype.Timestamptz{}
	if !slices.Contains(x.Flags, flagNoAnswer) && len(x.Flags) == 0 {
		x.Flags = []string{flagNoAnswer}
	}
}

// apply lays the change over x and says whether its content changed.
func (in Fields) apply(x *own) (bool, error) {
	content := false
	if in.Figures != nil {
		content = true
		var keep []examtests.Figure
		for _, f := range *in.Figures {
			i := slices.IndexFunc(x.figures, func(g examtests.Figure) bool { return g.Key == f.Key && f.Key != "" })
			if i < 0 {
				return false, &InputError{"A picture isn't one of the question's."}
			}
			g := x.figures[i]
			g.Alt = clip(strings.TrimSpace(f.Alt), 500)
			keep = append(keep, g)
		}
		// Texts sent with it still name the pictures by key: read them
		// against all of the figures, then drop those left out.
		dropped := slices.DeleteFunc(slices.Clone(x.figures), func(g examtests.Figure) bool {
			return slices.ContainsFunc(keep, func(k examtests.Figure) bool { return k.Name == g.Name })
		})
		if err := in.texts(x, &content); err != nil {
			return false, err
		}
		for _, g := range dropped {
			x.dropFigure(g.Name)
		}
		x.figures = keep
	} else if err := in.texts(x, &content); err != nil {
		return false, err
	}
	if in.LeftOut != nil {
		x.LeftOut = *in.LeftOut
	}
	if !content {
		return false, nil
	}
	return true, x.check()
}

func (in Fields) texts(x *own, content *bool) error {
	set := func(from *string, to *string) {
		if from != nil {
			*to, *content = x.kept(strings.TrimSpace(*from)), true
		}
	}
	if in.Type != nil && *in.Type != x.Type {
		*content = true
		switch *in.Type {
		case "mcq":
			x.Type, x.Accepted = "mcq", nil
			if x.choices == nil {
				x.choices = map[string]string{}
			}
		case "grid_in":
			x.Type, x.Correct, x.choices, x.Accepted = "grid_in", pgtype.Text{}, nil, []string{}
		default:
			return &InputError{"The type is mcq or grid_in."}
		}
	}
	if in.Passage != nil {
		var p string
		set(in.Passage, &p)
		x.Passage = text(p)
	}
	set(in.Stem, &x.Stem)
	set(in.Explanation, &x.Explanation)
	if in.Choices != nil && x.Type == "mcq" {
		*content = true
		x.choices = map[string]string{}
		for l, c := range *in.Choices {
			x.choices[l] = x.kept(strings.TrimSpace(c))
		}
	}
	if in.Correct != nil && x.Type == "mcq" {
		*content = true
		x.Correct = text(strings.ToUpper(strings.TrimSpace(*in.Correct)))
	}
	if in.Accepted != nil && x.Type == "grid_in" {
		*content = true
		x.Accepted = []string{}
		for _, a := range *in.Accepted {
			if a = strings.TrimSpace(a); a != "" && !slices.Contains(x.Accepted, a) {
				x.Accepted = append(x.Accepted, a)
			}
		}
	}
	if in.ListOrder != nil {
		if !slices.Contains([]string{orderAny, orderGiven, orderNamed}, *in.ListOrder) {
			return &InputError{"list_order is any, ordered or named."}
		}
		*content = true
		x.ListOrder, x.ListOrderSet, x.orderNow = text(*in.ListOrder), true, true
	}
	if in.Difficulty != nil {
		*content = true
		x.Difficulty = text(*in.Difficulty)
	}
	return nil
}

func (x *own) dropFigure(name string) {
	ref := func(t string) string {
		return strings.TrimSpace(figureRef.ReplaceAllStringFunc(t, func(m string) string {
			if figureRef.FindStringSubmatch(m)[2] == name {
				return ""
			}
			return m
		}))
	}
	x.Stem, x.Explanation = ref(x.Stem), ref(x.Explanation)
	x.Passage = text(ref(x.Passage.String))
	for l, c := range x.choices {
		x.choices[l] = ref(c)
	}
}

// check says what is wrong with a question as a teacher wrote it. An answer
// may be missing still.
func (x own) check() error {
	keys := map[string]bool{}
	for _, f := range x.figures {
		if f.Key != "" {
			keys[f.Key] = true
		}
	}
	field := func(name, t string, limit int) error {
		if len(t) > limit {
			return &InputError{fmt.Sprintf("%s is too long.", name)}
		}
		if msg := practice.CheckText(x.shown(t), keys); msg != "" {
			return &InputError{fmt.Sprintf("%s: %s", name, msg)}
		}
		return nil
	}
	if strings.TrimSpace(x.Stem) == "" {
		return &InputError{"Write the question."}
	}
	for _, f := range []struct {
		name, text string
	}{{"The question", x.Stem}, {"The text above it", x.Passage.String}, {"The explanation", x.Explanation}} {
		if err := field(f.name, f.text, maxTextBytes); err != nil {
			return err
		}
	}
	if x.Difficulty.Valid && !slices.Contains([]string{"easy", "medium", "hard"}, x.Difficulty.String) {
		return &InputError{"The difficulty is easy, medium or hard."}
	}
	if x.Type == "mcq" {
		for l, c := range x.choices {
			if !slices.Contains(letters, l) || strings.TrimSpace(c) == "" {
				return &InputError{"The choices are A to D, none of them empty."}
			}
			if err := field("Choice "+l, c, maxChoice); err != nil {
				return err
			}
		}
		if len(x.choices) < 2 {
			return &InputError{"A question with choices has at least two."}
		}
		for i := range len(x.choices) {
			if x.choices[letters[i]] == "" {
				return &InputError{"Fill the choices from A on, with none left out between."}
			}
		}
		if x.Correct.Valid && x.choices[x.Correct.String] == "" {
			return &InputError{"The answer is one of the choices."}
		}
		return nil
	}
	if len(x.Accepted) > maxAccepted {
		return &InputError{fmt.Sprintf("At most %d accepted answers.", maxAccepted)}
	}
	for _, a := range x.Accepted {
		if len([]rune(a)) > maxTyped {
			return &InputError{fmt.Sprintf("An answer is at most %d characters.", maxTyped)}
		}
	}
	return nil
}

// AddQuestion puts a new question after a number (0: first; none or past the
// end: last).
func (s *Service) AddQuestion(ctx context.Context, teacher int32, set string, after *int, in Fields) (Changed, error) {
	var out own
	err := s.change(ctx, teacher, set, func(q *ownhomeworkdb.Queries, r ownhomeworkdb.HomeworkSet) error {
		if r.State != dbRead {
			return notRead(r)
		}
		x := own{HomeworkSetQuestion: ownhomeworkdb.HomeworkSetQuestion{Type: "grid_in", Accepted: []string{}}}
		if in.Type != nil && *in.Type == "mcq" {
			x.Type, x.Accepted, x.choices = "mcq", nil, map[string]string{}
		}
		in.Figures, in.LeftOut = nil, nil
		if _, err := in.apply(&x); err != nil {
			return err
		}
		if err := x.check(); err != nil {
			return err
		}
		last, err := q.LastNumber(ctx, r.ID)
		if err != nil {
			return err
		}
		if last >= maxQuestions+30 {
			return &InputError{fmt.Sprintf("A set has at most %d questions.", maxQuestions)}
		}
		at := last
		if after != nil && *after >= 0 && *after < int(last) {
			at = int32(*after)                                                                                               //nolint:gosec // small
			if err := q.ShiftQuestions(ctx, ownhomeworkdb.ShiftQuestionsParams{SetID: r.ID, After: int16(at)}); err != nil { //nolint:gosec // small
				return err
			}
		}
		x.settle(s.now())
		p := ownhomeworkdb.InsertQuestionParams{SetID: r.ID, Number: int16(at + 1), Module: 1, Type: x.Type, Passage: x.Passage, Stem: x.Stem, //nolint:gosec // small
			Figures: []byte("[]"), Correct: x.Correct, Accepted: x.Accepted, Explanation: x.Explanation, Difficulty: x.Difficulty, Flags: x.Flags,
			CheckedAt: x.CheckedAt, EditedAt: stamp(s.now()), ListOrder: x.ListOrder, ListOrderSet: x.ListOrderSet}
		if p.Flags == nil {
			p.Flags = []string{}
		}
		if x.Type == "mcq" {
			p.Choices = mustJSON(x.choices)
		}
		row, err := q.InsertQuestion(ctx, p)
		if err != nil {
			return err
		}
		out = read(row)
		return q.TouchSet(ctx, r.ID)
	})
	if err != nil {
		return Changed{}, err
	}
	return s.changed(ctx, teacher, set, out, 0)
}

// Pictures ----------------------------------------------------------------------------------

// PutFigure puts a teacher's picture in place of the figure with key, or
// (key "") a new one at the end of the question's text.
func (s *Service) PutFigure(ctx context.Context, teacher int32, set, id, key string, body []byte) (Changed, error) {
	if len(body) == 0 || len(body) > MaxPicture {
		return Changed{}, &InputError{fmt.Sprintf("The picture is up to %d KB: make it smaller first.", MaxPicture>>10)}
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || (kind != "png" && kind != "jpeg") {
		return Changed{}, &InputError{"The picture is a PNG or a JPEG."}
	}
	if cfg.Width > maxPictureSide || cfg.Height > maxPictureSide {
		return Changed{}, &InputError{fmt.Sprintf("The picture is at most %d pixels wide and high.", maxPictureSide)}
	}
	img, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return Changed{}, &InputError{"This picture can't be opened."}
	}
	return s.setFigure(ctx, teacher, set, id, key, img)
}

// Crop is a part of a page: fractions of its width and height.
type Crop struct {
	Key  *string `json:"key"`
	Page int     `json:"page"`
	X0   float64 `json:"x0"`
	Y0   float64 `json:"y0"`
	X1   float64 `json:"x1"`
	Y1   float64 `json:"y1"`
}

// CropFigure cuts a picture out of the PDF's page, for a figure that was cut
// wrong or missed.
func (s *Service) CropFigure(ctx context.Context, teacher int32, set, id string, in Crop) (Changed, error) {
	r, err := s.row(ctx, s.q(), teacher, set)
	if err != nil {
		return Changed{}, err
	}
	if in.X0 < 0 || in.Y0 < 0 || in.X1 > 1 || in.Y1 > 1 || in.X1-in.X0 < 0.02 || in.Y1-in.Y0 < 0.01 {
		return Changed{}, &InputError{"Choose a part of the page: x0, y0, x1 and y1 from 0 to 1."}
	}
	page := pageKey(r, in.Page)
	if page == "" || s.store == nil {
		return Changed{}, ErrNotFound
	}
	obj, err := s.store.GetUpTo(ctx, page, 8<<20)
	if err != nil {
		return Changed{}, err
	}
	img, _, err := image.Decode(bytes.NewReader(obj.Body))
	if err != nil {
		return Changed{}, err
	}
	b := img.Bounds()
	w, h := float64(b.Dx()), float64(b.Dy())
	cut := image.NewRGBA(image.Rect(0, 0, max(1, int((in.X1-in.X0)*w)), max(1, int((in.Y1-in.Y0)*h))))
	draw.Draw(cut, cut.Bounds(), img, image.Pt(b.Min.X+int(in.X0*w), b.Min.Y+int(in.Y0*h)), draw.Src)
	key := ""
	if in.Key != nil {
		key = *in.Key
	}
	return s.setFigure(ctx, teacher, set, id, key, cut)
}

func (s *Service) setFigure(ctx context.Context, teacher int32, set, id, key string, img image.Image) (Changed, error) {
	if s.store == nil {
		return Changed{}, ErrNotFound
	}
	body, w, h := smaller(img)
	var out own
	again := 0
	put := ""
	err := s.edit(ctx, teacher, set, id, func(_ *ownhomeworkdb.Queries, x *own) (bool, error) {
		i := slices.IndexFunc(x.figures, func(f examtests.Figure) bool { return key != "" && f.Key == key })
		switch {
		case key != "" && i < 0:
			return false, ErrNotFound
		case key == "":
			// A figure that couldn't be cut out has its place in the text.
			if i = slices.IndexFunc(x.figures, func(f examtests.Figure) bool { return f.Key == "" }); i >= 0 {
				break
			}
			if len(x.figures) >= maxFigures {
				return false, &InputError{fmt.Sprintf("A question has at most %d pictures.", maxFigures)}
			}
			name := fmt.Sprintf("pic%d", s.now().UnixMilli())
			x.figures = append(x.figures, examtests.Figure{Name: name, Alt: "Picture"})
			x.Stem += "\n\n![Picture](fig:" + name + ")"
			i = len(x.figures) - 1
		}
		put = fileKey(x.SetID, sizedName(fmt.Sprintf("fig/%s-%d.jpg", uuidText(x.ID), s.now().UnixMilli()), w, h))
		if err := s.store.Put(ctx, put, body, "image/jpeg"); err != nil {
			return false, err
		}
		x.figures[i].Key, x.figures[i].Kind = put, "jpg"
		x.settle(s.now())
		return true, nil
	}, &out, &again)
	if err != nil {
		if put != "" && !errors.Is(err, pgx.ErrTxCommitRollback) {
			_ = s.store.Delete(context.WithoutCancel(ctx), put)
		}
		return Changed{}, err
	}
	return s.changed(ctx, teacher, set, out, again)
}

// smaller is a picture as a JPEG a phone loads quickly, on white.
func smaller(img image.Image) (body []byte, w, h int) {
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	if m := max(w, h); m > keptPictureSide {
		w, h = max(1, w*keptPictureSide/m), max(1, h*keptPictureSide/m)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Bounds(), img, b, draw.Over, nil)
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85})
	return buf.Bytes(), w, h
}
