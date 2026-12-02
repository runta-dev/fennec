package board

import (
	"encoding/xml"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"strconv"
	"strings"
)

// FEN-598: a project icon is a bold, rounded white silhouette on a vibrant
// solid circle (the user picked scheme A of the FEN-598 design sheet). The
// agent draws only the foreground glyph on a 24×24 grid using fill="currentColor"
// (white) and optional fill="background" / stroke="background" cutouts; Fennec
// owns the 10-colour high-contrast palette, placement (62.5% of the circle,
// 160 of 256 px), and rendering. One icon works cleanly on both dark (#0e0e0e)
// and light (#f2f2f5) sidebars.

// ProjectIconCutoutStroke is the default stroke width on the 24 grid when a
// glyph includes a stroked detail (such as a terminal prompt or pencil collar).
const ProjectIconCutoutStroke = "2.2"

// projectIconColors is the 10-colour high-contrast solid palette (FEN-598
// scheme A). Each colour stands clearly apart from both the dark (#0e0e0e)
// and light (#f2f2f5) sidebars and contrasts cleanly with pure white glyphs.
var projectIconColors = map[string]string{
	"red":    "#ef4444",
	"orange": "#f97316",
	"amber":  "#df9400",
	"green":  "#16a34a",
	"teal":   "#0d9488",
	"blue":   "#2563eb",
	"indigo": "#4f46e5",
	"violet": "#7c3aed",
	"pink":   "#ec4899",
	"gray":   "#526071",
}

// ProjectIconColorNames lists the palette in the order the prompt gives it.
var ProjectIconColorNames = []string{"red", "orange", "amber", "green", "teal", "blue", "indigo", "violet", "pink", "gray"}

// DefaultIconColor is the colour a project's icon gets when the agent names
// none: one of the palette's hues (not gray), fixed by the project's id.
func DefaultIconColor(project string) string {
	h := fnv.New32a()
	h.Write([]byte(project))
	return ProjectIconColorNames[h.Sum32()%uint32(len(ProjectIconColorNames)-1)]
}

// ProjectIconSVGs builds the icon SVG (256×256, full-bleed square; every client
// crops it to a 50% circle) around a solid rounded glyph the agent drew.
// FEN-598 scheme A uses one vibrant high-contrast icon for both light and dark
// appearances, so dark is returned empty.
func ProjectIconSVGs(glyph, color string) (light, dark string, err error) {
	bg, ok := projectIconColors[strings.ToLower(strings.TrimSpace(color))]
	if !ok {
		return "", "", fmt.Errorf("unknown icon colour %q; use one of %s", color, strings.Join(ProjectIconColorNames, ", "))
	}
	shapes, err := solidIconShapes(strings.TrimSpace(glyph), bg)
	if err != nil {
		return "", "", err
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256"><rect width="256" height="256" fill="` + bg +
		`"/><g transform="translate(48 48) scale(6.666667 6.666667)" fill="#ffffff">` + shapes + `</g></svg>`
	return svg, "", nil
}

// IconFromFile renders an agent's glyph file in the given palette colour to
// the PNG data URL (dark is empty in FEN-598 scheme A since one vibrant icon
// serves both appearances).
func IconFromFile(path, color string) (light, dark string, err error) {
	if !strings.EqualFold(strings.TrimSpace(path[max(0, len(path)-4):]), ".svg") {
		return "", "", errors.New("the icon must be an .svg file")
	}
	if RenderIcon == nil {
		return "", "", errors.New("this build of Fennec can't render icons")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer file.Close()
	glyph, err := io.ReadAll(io.LimitReader(file, WatcherIconMax+1))
	if err != nil {
		return "", "", err
	}
	lightSVG, darkSVG, err := ProjectIconSVGs(string(glyph), color)
	if err != nil {
		return "", "", err
	}
	if light, err = RenderIcon([]byte(lightSVG)); err != nil {
		return "", "", err
	}
	if darkSVG != "" {
		if dark, err = RenderIcon([]byte(darkSVG)); err != nil {
			return "", "", err
		}
	}
	return light, dark, nil
}

var solidIconStyleAttrs = map[string]bool{
	"xmlns": true, "viewBox": true, "width": true, "height": true, "version": true,
	"fill": true, "fill-rule": true, "stroke": true, "stroke-width": true,
	"stroke-linecap": true, "stroke-linejoin": true,
}

// solidIconShapes checks a solid rounded glyph on the 24 grid and returns its
// shapes rebuilt from the allow-list, mapping "currentColor" to #ffffff and
// "background" to bg so cutouts render cleanly in every SVG engine.
func solidIconShapes(raw, bg string) (string, error) {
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
				if err := checkSolidRoot(t.Attr); err != nil {
					return "", err
				}
			} else if name == "g" {
				for _, a := range t.Attr {
					if _, err := parseSolidStyleAttr(a, bg); err != nil {
						return "", err
					}
				}
			} else {
				shape, err := solidShape(name, t.Attr, bg)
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

func checkSolidRoot(attrs []xml.Attr) error {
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
		if _, err := parseSolidStyleAttr(a, "#000000"); err != nil {
			return err
		}
	}
	return nil
}

func parseSolidStyleAttr(a xml.Attr, bg string) (string, error) {
	name := a.Name.Local
	if a.Name.Space != "" && a.Name.Space != "http://www.w3.org/2000/svg" {
		return "", fmt.Errorf("icon may not use attribute %s:%s", a.Name.Space, name)
	}
	if !solidIconStyleAttrs[name] {
		return "", fmt.Errorf("icon may not use attribute %q", name)
	}
	v := strings.TrimSpace(strings.ToLower(a.Value))
	switch name {
	case "fill":
		switch v {
		case "currentcolor":
			return "#ffffff", nil
		case "background":
			return bg, nil
		case "none":
			return "none", nil
		default:
			return "", errors.New(`icon fill must be "currentColor", "background", or "none" (no custom colours)`)
		}
	case "stroke":
		switch v {
		case "currentcolor":
			return "#ffffff", nil
		case "background":
			return bg, nil
		case "none":
			return "none", nil
		default:
			return "", errors.New(`icon stroke must be "currentColor", "background", or "none" (no custom colours)`)
		}
	case "stroke-width":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0.5 || f > 6 {
			return "", fmt.Errorf("icon stroke-width=%q must be a number between 0.5 and 6", a.Value)
		}
		return strconv.FormatFloat(f, 'f', -1, 64), nil
	case "fill-rule":
		if v != "evenodd" && v != "nonzero" {
			return "", fmt.Errorf("icon fill-rule=%q must be evenodd or nonzero", a.Value)
		}
		return v, nil
	}
	return "", nil
}

func solidShape(name string, attrs []xml.Attr, bg string) (string, error) {
	allowed, ok := watcherIconAttrs[name]
	if !ok {
		return "", fmt.Errorf("icon may not use <%s>; use path, circle, ellipse, rect, line, polyline or polygon", name)
	}
	vals := map[string]string{}
	var fill, stroke, strokeWidth, fillRule string
	for _, a := range attrs {
		geometry := false
		for _, g := range allowed {
			geometry = geometry || a.Name.Local == g
		}
		if !geometry || a.Name.Space != "" {
			parsed, err := parseSolidStyleAttr(a, bg)
			if err != nil {
				return "", err
			}
			switch a.Name.Local {
			case "fill":
				fill = parsed
			case "stroke":
				stroke = parsed
			case "stroke-width":
				strokeWidth = parsed
			case "fill-rule":
				fillRule = parsed
			}
			continue
		}
		v := strings.TrimSpace(a.Value)
		if err := checkIconValue(a.Name.Local, v); err != nil {
			return "", err
		}
		vals[a.Name.Local] = v
	}
	if name == "rect" {
		if vals["rx"] != "" && vals["ry"] == "" {
			vals["ry"] = vals["rx"]
		} else if vals["ry"] != "" && vals["rx"] == "" {
			vals["rx"] = vals["ry"]
		}
	}
	if name == "path" && vals["d"] == "" {
		return "", errors.New("icon path has no d")
	}
	// A bare <line> without an explicit stroke defaults to a white rounded stroke.
	if name == "line" && stroke == "" {
		stroke = "#ffffff"
	}
	if fill == "none" && (stroke == "" || stroke == "none") {
		return "", errors.New("icon shape has fill=\"none\" and no stroke")
	}
	var b strings.Builder
	b.WriteString("<" + name)
	for _, g := range allowed {
		if v, ok := vals[g]; ok {
			b.WriteString(" " + g + `="` + v + `"`)
		}
	}
	if fill != "" {
		b.WriteString(` fill="` + fill + `"`)
	}
	if fillRule != "" {
		b.WriteString(` fill-rule="` + fillRule + `"`)
	}
	if stroke != "" && stroke != "none" {
		if strokeWidth == "" {
			strokeWidth = ProjectIconCutoutStroke
		}
		b.WriteString(` stroke="` + stroke + `" stroke-width="` + strokeWidth + `" stroke-linecap="round" stroke-linejoin="round"`)
	}
	b.WriteString("/>")
	return b.String(), nil
}
