package examtests

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

// svgElements are the elements a figure may have; anything else is dropped
// with what it holds (scripts, foreign objects, styles, links, images).
var svgElements = map[string]bool{
	"svg": true, "g": true, "path": true, "line": true, "polyline": true, "polygon": true, "rect": true, "circle": true,
	"ellipse": true, "text": true, "tspan": true, "defs": true, "marker": true, "title": true, "desc": true, "use": true,
	"clipPath": true, "linearGradient": true, "radialGradient": true, "stop": true, "pattern": true, "symbol": true, "mask": true,
}

const (
	maxSVGBytes    = 2 << 20
	maxSVGElements = 20000
)

// SanitizeSVG keeps only drawing: allowed elements, no event handlers, no
// links or url() outside the drawing itself, no comments or doctype. Figures
// Claude redraws and examiners upload go through it before anyone draws them.
func SanitizeSVG(in []byte) ([]byte, error) {
	if len(in) > maxSVGBytes {
		return nil, errors.New("svg: too large")
	}
	dec := xml.NewDecoder(bytes.NewReader(in))
	dec.Strict = true
	var out bytes.Buffer
	skip, depth, elements := 0, 0, 0
	root := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if skip > 0 {
				skip++
				continue
			}
			name := t.Name.Local
			if depth == 1 && name != "svg" {
				return nil, errors.New("svg: not an svg")
			}
			if !svgElements[name] {
				skip = 1
				continue
			}
			elements++
			if elements > maxSVGElements {
				return nil, errors.New("svg: too many elements")
			}
			out.WriteString("<" + name)
			if depth == 1 {
				root = true
				out.WriteString(` xmlns="http://www.w3.org/2000/svg"`)
			}
			for _, a := range t.Attr {
				k, v, ok := svgAttr(a)
				if !ok {
					continue
				}
				out.WriteString(" " + k + `="`)
				_ = xml.EscapeText(&out, []byte(v))
				out.WriteString(`"`)
			}
			out.WriteString(">")
		case xml.EndElement:
			depth--
			if skip > 0 {
				skip--
				continue
			}
			out.WriteString("</" + t.Name.Local + ">")
		case xml.CharData:
			if skip == 0 && depth > 0 {
				_ = xml.EscapeText(&out, t)
			}
		}
	}
	if !root {
		return nil, errors.New("svg: empty")
	}
	return out.Bytes(), nil
}

// svgAttr says whether an attribute stays, and how it is written.
func svgAttr(a xml.Attr) (string, string, bool) {
	k, v := a.Name.Local, a.Value
	switch {
	case a.Name.Space == "xmlns" || k == "xmlns":
		return "", "", false
	case a.Name.Space != "" && !strings.HasSuffix(a.Name.Space, "xlink") && a.Name.Space != "xml":
		return "", "", false
	case strings.HasPrefix(strings.ToLower(k), "on"):
		return "", "", false
	case k == "href":
		if !strings.HasPrefix(v, "#") {
			return "", "", false
		}
		return "href", v, true
	case a.Name.Space == "xml":
		return "", "", false
	}
	low := strings.ToLower(v)
	if strings.Contains(low, "javascript:") || strings.Contains(low, "@import") || strings.Contains(low, "expression(") {
		return "", "", false
	}
	for rest := low; ; {
		i := strings.Index(rest, "url(")
		if i < 0 {
			break
		}
		inner := strings.TrimLeft(rest[i+4:], ` '"`)
		if !strings.HasPrefix(inner, "#") {
			return "", "", false
		}
		rest = rest[i+4:]
	}
	return k, v, true
}
