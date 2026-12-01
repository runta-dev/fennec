package board

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"strings"
)

// FEN-474: a project icon is a thin line glyph on a pale tint of one colour
// (the user picked direction B of the FEN-474 sheet). The agent draws only
// the glyph, on the same 24 grid and with the same allow-list as watcher
// icons; Fennec owns everything else: the stroke, the glyph's size and
// place in the circle, and the colours, from a fixed palette, in a light
// and a dark version. So every project's icon matches the others however
// well the agent draws.

// ProjectIconStroke is the glyph's stroke on the 24 grid. The glyph spans
// the central 128 of the icon's 256 px, so in the sidebar's 36 px circle a
// line is 1.6 × 18/24 = 1.2 px, about the stem of the row's 14 px name.
const ProjectIconStroke = "1.6"

// projectIconColors is the palette: per colour, the light icon's tint and
// line, then the dark icon's. OKLCH, one hue each: tints L 0.94 C 0.035
// (dark L 0.30 C 0.045), lines L 0.52 C 0.13 (dark L 0.84 C 0.09); gray has
// no chroma.
var projectIconColors = map[string][4]string{
	"red":    {"#ffe3df", "#a74541", "#422522", "#ffb4ad"},
	"orange": {"#ffe6d6", "#a05000", "#3f2717", "#f9bb92"},
	"amber":  {"#f8e9d2", "#8f5e00", "#3a2b11", "#eac586"},
	"green":  {"#d8f3e3", "#007f4e", "#173526", "#96ddb6"},
	"teal":   {"#d1f3f2", "#007e80", "#0a3535", "#7fdddd"},
	"blue":   {"#d7efff", "#0070ab", "#173142", "#94d3ff"},
	"indigo": {"#e3eaff", "#5061b3", "#262c45", "#b6c8ff"},
	"violet": {"#f0e6ff", "#7b52a4", "#332840", "#d8bcfa"},
	"pink":   {"#ffe2ee", "#9e4573", "#3f2431", "#f8b3d3"},
	"gray":   {"#ebebeb", "#696969", "#2e2e2e", "#cacaca"},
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

// ProjectIconSVGs builds the light and dark icons (256×256, full-bleed
// square; every client crops it to a circle) around a glyph the agent drew.
func ProjectIconSVGs(glyph, color string) (light, dark string, err error) {
	colors, ok := projectIconColors[strings.ToLower(strings.TrimSpace(color))]
	if !ok {
		return "", "", fmt.Errorf("unknown icon colour %q; use one of %s", color, strings.Join(ProjectIconColorNames, ", "))
	}
	shapes, err := lineIconShapes(strings.TrimSpace(glyph))
	if err != nil {
		return "", "", err
	}
	icon := func(tint, line string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256"><rect width="256" height="256" fill="` + tint +
			`"/><g transform="translate(64 64) scale(5.333333 5.333333)" fill="none" stroke="` + line + `" stroke-width="` + ProjectIconStroke +
			`" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</g></svg>`
	}
	return icon(colors[0], colors[1]), icon(colors[2], colors[3]), nil
}

// IconFromFile renders an agent's glyph file in the given palette colour to
// the light and dark icon data URLs.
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
	if dark, err = RenderIcon([]byte(darkSVG)); err != nil {
		return "", "", err
	}
	return light, dark, nil
}
