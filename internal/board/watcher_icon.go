package board

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// FEN-445: a watcher's icon is drawn by the owner agent when it proposes
// the watcher, as a small SVG in the desktop's icon style: a monochrome
// line icon on a 24 grid, strokes only, in currentColor so it follows the
// theme. Whatever the agent sends is parsed and rebuilt from an allow-list
// of shapes and geometry attributes; the stroke style (width, caps, joins)
// is always ours, so every drawn icon matches the hand-made ones. Anything
// else (scripts, links, styles, text, fills, gradients, images) is refused,
// and the desktop then shows its neutral default glyph.

// WatcherIconMax is the most bytes an icon may have, as sent or stored.
const WatcherIconMax = 4096

// watcherIconShapes is how many shapes an icon may have.
const watcherIconShapes = 24

// WatcherIconStroke is the stroke width on the 24 grid. FEN-445: Grok
// Bot's Routines row draws a 16 px icon (its cursor-icons-16 font) whose
// lines are 1.23 px thick (the clock's ring: outer radius 7.63, inner
// 6.40 px); 1.23 × 24/16 = 1.85. 2.25 (1.5 px) read too heavy beside the
// row's text.
const WatcherIconStroke = "1.85"

// The shapes an icon may use, and each one's geometry attributes.
var watcherIconAttrs = map[string][]string{
	"path":     {"d"},
	"circle":   {"cx", "cy", "r"},
	"ellipse":  {"cx", "cy", "rx", "ry"},
	"rect":     {"x", "y", "width", "height", "rx", "ry"},
	"line":     {"x1", "y1", "x2", "y2"},
	"polyline": {"points"},
	"polygon":  {"points"},
}

// Attributes that may appear but are dropped: the stroke style is ours.
var watcherIconStyle = map[string]bool{
	"xmlns": true, "viewBox": true, "width": true, "height": true, "version": true,
	"fill": true, "stroke": true, "stroke-width": true, "stroke-linecap": true, "stroke-linejoin": true,
}

// SanitizeWatcherIcon checks an icon the agent drew and returns it rebuilt
// in the canonical form, or why it can't be used. An empty icon is fine
// (the default glyph shows).
func SanitizeWatcherIcon(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	shapes, err := lineIconShapes(raw)
	if err != nil {
		return "", err
	}
	return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="` +
		WatcherIconStroke + `" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`, nil
}

// lineIconShapes checks a line icon on the 24 grid and returns its shapes
// rebuilt from the allow-list, without the stroke style (the caller adds
// its own). Watcher icons and project glyphs (FEN-474) share it.
func lineIconShapes(raw string) (string, error) {
	if len(raw) > WatcherIconMax {
		return "", fmt.Errorf("icon is %d bytes; keep it under %d", len(raw), WatcherIconMax)
	}
	dec := xml.NewDecoder(strings.NewReader(raw))
	dec.Strict = true
	var shapes []string
	depth, root := 0, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("icon is not valid SVG: %v", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			if depth == 0 {
				if name != "svg" || root {
					return "", errors.New("icon must be one <svg> element")
				}
				root = true
				if err := checkIconRoot(t.Attr); err != nil {
					return "", err
				}
			} else if name == "g" {
				// Groups are flattened; they may carry only the stroke style.
				for _, a := range t.Attr {
					if err := checkIconStyle(a); err != nil {
						return "", err
					}
				}
			} else {
				shape, err := iconShape(name, t.Attr)
				if err != nil {
					return "", err
				}
				if shapes = append(shapes, shape); len(shapes) > watcherIconShapes {
					return "", fmt.Errorf("icon has more than %d shapes; keep it simple", watcherIconShapes)
				}
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if strings.TrimSpace(string(t)) != "" {
				return "", errors.New("icon may not contain text")
			}
		case xml.Comment, xml.ProcInst:
			// Dropped.
		case xml.Directive:
			return "", errors.New("icon may not contain a DOCTYPE or entities")
		}
	}
	if !root || len(shapes) == 0 {
		return "", errors.New("icon has no shapes")
	}
	return strings.Join(shapes, ""), nil
}

func checkIconRoot(attrs []xml.Attr) error {
	for _, a := range attrs {
		if a.Name.Space == "" && a.Name.Local == "viewBox" {
			if strings.Join(strings.Fields(strings.ReplaceAll(a.Value, ",", " ")), " ") != "0 0 24 24" {
				return fmt.Errorf("icon must be drawn on a 24 grid (viewBox=\"0 0 24 24\"), not %q", a.Value)
			}
			continue
		}
		if a.Name.Space == "xmlns" {
			continue
		}
		if err := checkIconStyle(a); err != nil {
			return err
		}
	}
	return nil
}

// checkIconStyle accepts a presentation attribute that agrees with the
// house style (it is dropped and ours applied); a fill or a colour is
// refused.
func checkIconStyle(a xml.Attr) error {
	name := a.Name.Local
	if a.Name.Space != "" && a.Name.Space != "http://www.w3.org/2000/svg" {
		return fmt.Errorf("icon may not use attribute %s:%s", a.Name.Space, name)
	}
	if !watcherIconStyle[name] {
		return fmt.Errorf("icon may not use attribute %q", name)
	}
	v := strings.TrimSpace(strings.ToLower(a.Value))
	switch name {
	case "fill":
		if v != "none" {
			return errors.New("icon must be line only: fill=\"none\", no filled shapes")
		}
	case "stroke":
		if v != "currentcolor" {
			return errors.New("icon strokes must be currentColor (no colours), so it works in dark and light")
		}
	}
	return nil
}

func iconShape(name string, attrs []xml.Attr) (string, error) {
	allowed, ok := watcherIconAttrs[name]
	if !ok {
		return "", fmt.Errorf("icon may not use <%s>; use path, circle, ellipse, rect, line, polyline or polygon", name)
	}
	vals := map[string]string{}
	for _, a := range attrs {
		geometry := false
		for _, g := range allowed {
			geometry = geometry || a.Name.Local == g
		}
		if !geometry || a.Name.Space != "" {
			if err := checkIconStyle(a); err != nil {
				return "", err
			}
			continue
		}
		v := strings.TrimSpace(a.Value)
		if err := checkIconValue(a.Name.Local, v); err != nil {
			return "", err
		}
		vals[a.Name.Local] = v
	}
	// A rect with only one corner radius has it on both axes; say so, for
	// renderers that would otherwise draw square corners (FEN-474).
	if name == "rect" {
		if vals["rx"] != "" && vals["ry"] == "" {
			vals["ry"] = vals["rx"]
		} else if vals["ry"] != "" && vals["rx"] == "" {
			vals["rx"] = vals["ry"]
		}
	}
	var b strings.Builder
	b.WriteString("<" + name)
	for _, g := range allowed {
		if v, ok := vals[g]; ok {
			b.WriteString(" " + g + `="` + v + `"`)
		}
	}
	b.WriteString("/>")
	if name == "path" && vals["d"] == "" {
		return "", errors.New("icon path has no d")
	}
	return b.String(), nil
}

// checkIconValue allows numbers only (and path commands in d), so nothing
// can smuggle a reference or markup into the rebuilt icon.
func checkIconValue(name, v string) error {
	ok := func(r rune) bool {
		return r >= '0' && r <= '9' || strings.ContainsRune(" .,-+eE\n\t", r)
	}
	if name == "d" {
		path := ok
		ok = func(r rune) bool { return path(r) || strings.ContainsRune("MmLlHhVvCcSsQqTtAaZz", r) }
	}
	for _, r := range v {
		if !ok(r) {
			return fmt.Errorf("icon %s has %q; numbers only", name, r)
		}
	}
	if name != "d" && name != "points" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("icon %s=%q is not a number", name, v)
		}
		if f < -24 || f > 48 {
			return fmt.Errorf("icon %s=%q is off the 24 grid", name, v)
		}
	}
	return nil
}
