package practice

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"strconv"
	"strings"

	"github.com/nazacd/makonbook-api/internal/platform/render"
)

// Some of the bank's figures are SVG (a few imported tests drew them that
// way). A device gets only PNG, JPEG, GIF or WebP, and an SVG can carry
// scripts, so publishing draws each one as a PNG in the renderer, inside an
// <img>, where it runs nothing and loads nothing.

// svgDefault is the size of an SVG that doesn't give one.
var svgDefault = [2]float64{640, 480}

// svgPage draws the figure at the size it is given, on white.
const svgPage = `<!doctype html><html><head><meta charset="utf-8"><style>
html,body{margin:0;background:#fff}img{display:block}
</style></head><body><script>
async function drawSVG(d) {
  const img = new Image(d.width, d.height);
  img.src = "data:image/svg+xml;base64," + d.svg;
  await img.decode();
  document.body.appendChild(img);
  return {width: d.width, height: d.height};
}
</script></body></html>`

// isSVG reports whether data looks like an SVG document.
func isSVG(data []byte) bool {
	head := data[:min(len(data), 4096)]
	return bytes.Contains(bytes.ToLower(head), []byte("<svg"))
}

// svgSize is the size, in CSS pixels, an SVG draws at: its width and height,
// else its viewBox, else svgDefault; scaled down to fit the renderer.
func svgSize(data []byte) (int, int, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			return 0, 0, errors.New("SVG figure: no <svg> element")
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "svg" {
			continue
		}
		var w, h float64
		var box []float64
		for _, a := range el.Attr {
			switch a.Name.Local {
			case "width":
				w = cssPixels(a.Value)
			case "height":
				h = cssPixels(a.Value)
			case "viewBox":
				for _, f := range strings.FieldsFunc(a.Value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
					if v, err := strconv.ParseFloat(f, 64); err == nil {
						box = append(box, v)
					}
				}
			}
		}
		if len(box) == 4 && box[2] > 0 && box[3] > 0 {
			switch {
			case w == 0 && h == 0:
				w, h = box[2], box[3]
			case w == 0:
				w = h * box[2] / box[3]
			case h == 0:
				h = w * box[3] / box[2]
			}
		}
		if w == 0 || h == 0 {
			w, h = svgDefault[0], svgDefault[1]
		}
		if f := min(1, render.Width/w, render.MaxHeight/h); f < 1 {
			w, h = w*f, h*f
		}
		return max(1, int(math.Round(w))), max(1, int(math.Round(h))), nil
	}
}

// cssPixels reads a length in px (or unitless); 0 for anything else.
func cssPixels(s string) float64 {
	s = strings.TrimSuffix(strings.TrimSpace(s), "px")
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// svgToPNG draws an SVG figure as a PNG in the renderer, at twice its size.
func (s *Service) svgToPNG(ctx context.Context, data []byte) ([]byte, error) {
	if s.pictures == nil {
		return nil, fmt.Errorf("SVG figure: %w", ErrPicturesOff)
	}
	w, h, err := svgSize(data)
	if err != nil {
		return nil, err
	}
	shot, err := s.pictures.Picture(ctx, svgPage, "drawSVG", map[string]any{
		"svg": base64.StdEncoding.EncodeToString(data), "width": w, "height": h,
	})
	if err != nil {
		return nil, fmt.Errorf("SVG figure: %w", err)
	}
	// The picture is the page's full width: keep the figure's part.
	img, err := png.Decode(bytes.NewReader(shot))
	if err != nil {
		return nil, fmt.Errorf("SVG figure: the renderer's picture: %w", err)
	}
	b := img.Bounds()
	scale := float64(b.Dx()) / render.Width
	crop := image.Rect(0, 0, int(math.Round(float64(w)*scale)), int(math.Round(float64(h)*scale))).Add(b.Min).Intersect(b)
	out := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	draw.Draw(out, out.Bounds(), img, crop.Min, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
