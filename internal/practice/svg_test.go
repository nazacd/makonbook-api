package practice

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/render"
)

func TestSVGSize(t *testing.T) {
	for svg, want := range map[string][2]int{
		`<svg xmlns="http://www.w3.org/2000/svg" width="435.1969" height="211.29843" viewBox="0 0 435.1969 211.29843"/>`: {435, 211},
		`<?xml version="1.0"?><!-- a figure --><svg width="200px" height="100px"></svg>`:                                 {200, 100},
		`<svg viewBox="0 0 300 150"/>`:             {300, 150},
		`<svg width="600" viewBox="0,0,300,150"/>`: {600, 300},
		`<svg width="100%" height="100%"/>`:        {640, 480},
		`<svg width="2560" height="400"/>`:         {1280, 200},
		`<svg viewBox="0 0 100 7200"/>`:            {50, 3600},
	} {
		w, h, err := svgSize([]byte(svg))
		if err != nil || w != want[0] || h != want[1] {
			t.Errorf("%s: %d×%d %v, want %v", svg, w, h, err, want)
		}
	}
	if _, _, err := svgSize([]byte("<html></html>")); err == nil {
		t.Error("no <svg> passed")
	}
	if !isSVG([]byte("<?xml version='1.0'?>\n<SVG>")) || isSVG([]byte("\x89PNG")) {
		t.Error("isSVG")
	}
}

// fakeRenderer draws a page-wide grey picture, as tall as asked, at render.Scale.
type fakeRenderer struct{ data map[string]any }

func (f *fakeRenderer) Picture(_ context.Context, html, fn string, data any) ([]byte, error) {
	if !strings.Contains(html, "function "+fn+"(") {
		return nil, errors.New("no such function")
	}
	f.data = data.(map[string]any)
	h := f.data["height"].(int) * render.Scale
	var buf bytes.Buffer
	err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, render.Width*render.Scale, h)))
	return buf.Bytes(), err
}

func TestSVGToPNG(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="435.2" height="211.3"><script>alert(1)</script></svg>`)
	if _, err := (&Service{}).svgToPNG(t.Context(), svg); !errors.Is(err, ErrPicturesOff) {
		t.Errorf("without a renderer: %v", err)
	}
	r := &fakeRenderer{}
	out, err := (&Service{pictures: r}).svgToPNG(t.Context(), svg)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := base64.StdEncoding.DecodeString(r.data["svg"].(string)); !bytes.Equal(got, svg) {
		t.Error("the page didn't get the SVG")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "png" || cfg.Width != 870 || cfg.Height != 422 {
		t.Errorf("%s %d×%d %v, want a png 870×422", format, cfg.Width, cfg.Height, err)
	}
}
