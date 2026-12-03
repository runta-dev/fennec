package render

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"sort"
	"strconv"
	"strings"

	"fennec/internal/wrapped"
)

// maxNamedSeries is how many named models a time chart stacks; the rest
// (and any model whose peak period is small) fold into one grey Other.
const maxNamedSeries = 6

// minNamedMax is the peak period percent a model must reach to stay named.
const minNamedMax = 10

const (
	chartW     = 888.0
	chartH     = 820.0
	chartLeft  = 16.0
	chartRight = 872.0
	barTop     = 28.0
	barBottom  = 720.0
	axisY      = 756.0
	missY      = 784.0
)

// colorsByRank maps each model to a palette color by overall rank.
// Others and Auto stay grey. The same rank list yields the same colors
// on every card.
func colorsByRank(ids []string) map[string]string {
	out := map[string]string{}
	i := 0
	for _, id := range ids {
		if id == "" || id == "others" || id == "default" || id == "auto" {
			continue
		}
		if _, ok := out[id]; ok {
			continue
		}
		if i >= len(modelColors) {
			continue
		}
		out[id] = modelColors[i]
		i++
	}
	out["others"] = "#c9c9c9"
	out["default"] = "#8a8a8a"
	out["auto"] = "#8a8a8a"
	return out
}

func colorOf(model string, colors map[string]string) string {
	if c, ok := colors[model]; ok {
		return c
	}
	if model == "others" {
		return "#c9c9c9"
	}
	return "#8a8a8a"
}

// columnsSVG draws one stacked column per period. Height is that period's
// mix (100%). Segments in a column are stacked by that period's usage,
// largest at the bottom. The period's top model is full color, with its
// name and percent inside the segment; other segments are tints and show
// only a percent. Missing periods are a muted empty column. Period labels
// sit under the columns.
func columnsSVG(periods []wrapped.ModelPeriod, rank []string) template.HTML {
	if len(periods) == 0 {
		return ""
	}
	models, values, ok := flowSeries(periods, rank)
	if !ok {
		return ""
	}
	colors := colorsByRank(append(append([]string{}, rank...), models...))
	n := len(periods)
	span := chartRight - chartLeft
	slot := span / float64(n)
	barW := math.Min(168, slot*0.72)
	if barW < 28 {
		barW = 28
	}
	xs := make([]float64, n) // left edge of each bar
	for i := 0; i < n; i++ {
		xs[i] = chartLeft + slot*float64(i) + (slot-barW)/2
	}
	plotH := barBottom - barTop

	var b strings.Builder
	b.WriteString(`<svg class="cols" viewBox="0 0 888 820" width="888" height="820" role="img" aria-label="Models over time">`)
	b.WriteString(`<desc>Each column is a period, stacked by that period's mix, largest at the bottom. The top model is in full color; the rest are tints. A muted empty column is not in local history.</desc>`)

	for i, p := range periods {
		cx := xs[i] + barW/2
		if p.Missing {
			fmt.Fprintf(&b, `<rect class="gap" x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="16" fill="#efefef"><title>%s</title></rect>`,
				xs[i], barTop, barW, plotH, html.EscapeString(wrapped.NotInLocalHistory))
			fmt.Fprintf(&b, `<text class="ax" x="%.1f" y="%.1f" text-anchor="middle" fill="#a3a3a3" font-size="24" font-weight="400" font-style="italic">%s</text>`,
				cx, axisY, html.EscapeString(p.Label))
			if slot >= 130 {
				fmt.Fprintf(&b, `<text class="ax miss" x="%.1f" y="%.1f" text-anchor="middle" fill="#a3a3a3" font-size="16" font-style="italic">%s</text>`,
					cx, missY, html.EscapeString(wrapped.NotInLocalHistory))
			}
			continue
		}

		type colSeg struct {
			id    string
			share float64
		}
		var segs []colSeg
		for k, id := range models {
			if values[k][i] > 0 {
				segs = append(segs, colSeg{id, values[k][i]})
			}
		}
		sort.Slice(segs, func(a, b int) bool {
			if segs[a].share != segs[b].share {
				return segs[a].share > segs[b].share
			}
			return segs[a].id < segs[b].id
		})
		clip := fmt.Sprintf("c%d", i)
		fmt.Fprintf(&b, `<clipPath id="%s"><rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="16"/></clipPath>`,
			clip, xs[i], barTop, barW, plotH)
		fmt.Fprintf(&b, `<g class="col" clip-path="url(#%s)">`, clip)
		y := barBottom
		for _, s := range segs {
			h := s.share * plotH
			color := colorOf(s.id, colors)
			if p.Model != "" && s.id != p.Model {
				color = lighten(color, 0.5)
			}
			y -= h
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`,
				xs[i], y, barW, h, color)
			fill := "#fff"
			if s.id == "others" {
				fill = "#4a4a4a"
			}
			if p.Model != "" && s.id == p.Model {
				writeTopSeg(&b, cx, y, h, barW, s.id, s.share, fill)
			} else if lab, ok := pctLabel(s.share, h, barW); ok {
				fmt.Fprintf(&b, `<text class="seg" x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="middle" fill="%s" font-size="22" font-weight="600">%s</text>`,
					cx, y+h/2, fill, lab)
			}
		}
		b.WriteString(`</g>`)

		fmt.Fprintf(&b, `<text class="ax" x="%.1f" y="%.1f" text-anchor="middle" fill="#3a3a3a" font-size="24" font-weight="500">%s</text>`,
			cx, axisY, html.EscapeString(p.Label))
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

// lighten mixes hex toward white by frac (0–1). The top model of a period
// stays at full color; the other segments use this tint of the same color.
func lighten(hex string, frac float64) string {
	if len(hex) != 7 || hex[0] != '#' {
		return hex
	}
	var r, g, b int
	if _, err := fmt.Sscanf(hex, "#%02x%02x%02x", &r, &g, &b); err != nil {
		return hex
	}
	mix := func(c int) int {
		return int(float64(c)*(1-frac) + 255*frac + 0.5)
	}
	return fmt.Sprintf("#%02x%02x%02x", mix(r), mix(g), mix(b))
}

// splitTwoLines splits a multi-word model name into two balanced lines so
// longer names fit cleanly inside narrow bars without truncation.
func splitTwoLines(s string) (string, string, bool) {
	fields := strings.Fields(s)
	if len(fields) < 2 {
		return "", "", false
	}
	bestI := 1
	bestMax := len(s) + 1
	bestDiff := len(s) + 1
	for i := 1; i < len(fields); i++ {
		l := strings.Join(fields[:i], " ")
		r := strings.Join(fields[i:], " ")
		m := max(len(l), len(r))
		d := len(l) - len(r)
		if d < 0 {
			d = -d
		}
		if m < bestMax || (m == bestMax && d < bestDiff) {
			bestI, bestMax, bestDiff = i, m, d
		}
	}
	return strings.Join(fields[:bestI], " "), strings.Join(fields[bestI:], " "), true
}

// writeTopSeg puts the period's top model name inside its deep-color segment,
// strictly preferring:
//  1. full display name (single line, 2-line wrap, or "Name · pct%"),
//  2. deterministic abbreviation (vendor dropped, e.g. "Fable 5.2", "Neon 4"),
//  3. percent only when even the abbreviation cannot fit.
func writeTopSeg(b *strings.Builder, cx, y, h, w float64, model string, share float64, fill string) {
	name := wrapped.ModelLabel(model)
	if model == "others" {
		name = "Other"
	}
	pct := pctText(share * 100)
	inner := w - 16
	cy := y + h/2

	tryLabel := func(label string, singleMin, wrapMax, wrapMin, oneMin, pctMin float64) bool {
		const gap = 10.0
		if nameFont := fitFont(label, inner, 22, singleMin); nameFont > 0 {
			if pctFont := fitFont(pct, inner, 22, pctMin); pctFont > 0 && h >= nameFont+gap+pctFont+16 {
				fmt.Fprintf(b, `<text class="seg name" x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="middle" fill="%s" font-size="%.0f" font-weight="600">%s</text>`,
					cx, cy-(gap+pctFont)/2, fill, nameFont, html.EscapeString(label))
				fmt.Fprintf(b, `<text class="seg pct" x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="middle" fill="%s" font-size="%.0f" font-weight="600">%s</text>`,
					cx, cy+(nameFont+gap)/2, fill, pctFont, html.EscapeString(pct))
				return true
			}
		}
		if l1, l2, ok := splitTwoLines(label); ok {
			longest := l1
			if len(l2) > len(longest) {
				longest = l2
			}
			const lineGap = 4.0
			if nameFont := fitFont(longest, inner, wrapMax, wrapMin); nameFont > 0 {
				if pctFont := fitFont(pct, inner, 20, pctMin); pctFont > 0 {
					totalH := 2*nameFont + lineGap + gap + pctFont
					if h >= totalH+16 {
						topY := cy - totalH/2
						y1 := topY + nameFont/2
						y2 := topY + nameFont + lineGap + nameFont/2
						yp := topY + 2*nameFont + lineGap + gap + pctFont/2
						fmt.Fprintf(b, `<text class="seg name" x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="middle" fill="%s" font-size="%.0f" font-weight="600">%s</text>`,
							cx, y1, fill, nameFont, html.EscapeString(l1))
						fmt.Fprintf(b, `<text class="seg name" x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="middle" fill="%s" font-size="%.0f" font-weight="600">%s</text>`,
							cx, y2, fill, nameFont, html.EscapeString(l2))
						fmt.Fprintf(b, `<text class="seg pct" x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="middle" fill="%s" font-size="%.0f" font-weight="600">%s</text>`,
							cx, yp, fill, pctFont, html.EscapeString(pct))
						return true
					}
				}
			}
		}
		one := label + " · " + pct
		if oneFont := fitFont(one, inner, 20, oneMin); oneFont > 0 && h >= oneFont+12 {
			fmt.Fprintf(b, `<text class="seg" x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="middle" fill="%s" font-size="%.0f" font-weight="600">%s</text>`,
				cx, cy, fill, oneFont, html.EscapeString(one))
			return true
		}
		return false
	}

	if tryLabel(name, 14, 20, 13, 13, 13) {
		return
	}
	if model != "others" {
		if abbr := wrapped.ShortModelLabel(model); abbr != "" && abbr != name {
			if tryLabel(abbr, 12, 18, 12, 12, 12) {
				return
			}
		}
	}
	if lab, font, ok := pctLabelSized(share, h, w); ok {
		fmt.Fprintf(b, `<text class="seg" x="%.1f" y="%.1f" text-anchor="middle" dominant-baseline="middle" fill="%s" font-size="%.0f" font-weight="600">%s</text>`,
			cx, cy, fill, font, lab)
	}
}

func pctLabelSized(share, height, width float64) (label string, font float64, ok bool) {
	if height < 40 || width < 44 {
		return "", 0, false
	}
	pct := pctText(share * 100)
	if f := fitFont(pct, width-16, 22, 14); f > 0 {
		return html.EscapeString(pct), f, true
	}
	return "", 0, false
}

func pctLabel(share, height, width float64) (label string, ok bool) {
	if height < 40 || width < 44 {
		return "", false
	}
	pct := pctText(share * 100)
	if textFits(pct, width-16, 22) {
		return html.EscapeString(pct), true
	}
	return "", false
}

func fitFont(s string, width, want, min float64) float64 {
	for f := want; f >= min; f-- {
		if textFits(s, width, f) {
			return f
		}
	}
	return 0
}

// topSegKind is "two", "one", or "pct": how the top model fits in a segment.
func topSegKind(model string, share, height, width float64) string {
	var b strings.Builder
	writeTopSeg(&b, 0, 0, height, width, model, share, "#fff")
	s := b.String()
	switch {
	case strings.Contains(s, `class="seg name"`):
		return "two"
	case strings.Contains(s, " · "):
		return "one"
	case s != "":
		return "pct"
	default:
		return ""
	}
}

// textFits is a conservative width check for 600-weight labels, so a
// name is skipped rather than clipped at the column edge.
func textFits(s string, width, font float64) bool {
	return float64(len(s))*font*0.52+4 <= width
}

func pctText(p float64) string {
	p = math.Round(p*10) / 10
	if p == float64(int(p)) {
		return strconv.Itoa(int(p)) + "%"
	}
	return strconv.FormatFloat(p, 'f', 1, 64) + "%"
}

func flowSeries(periods []wrapped.ModelPeriod, ranks ...[]string) (models []string, values [][]float64, ok bool) {
	type scored struct {
		id    string
		total float64
		max   float64
	}
	var list []scored
	idx := map[string]int{}
	add := func(id string, v float64) {
		if v <= 0 || id == "" {
			return
		}
		if i, seen := idx[id]; seen {
			list[i].total += v
			if v > list[i].max {
				list[i].max = v
			}
			return
		}
		idx[id] = len(list)
		list = append(list, scored{id, v, v})
	}
	periodTops := map[string]bool{}
	for _, p := range periods {
		if p.Missing {
			continue
		}
		if p.Model != "" && p.Model != "others" {
			periodTops[p.Model] = true
		}
		var total float64
		for _, sh := range p.Parts {
			if sh.Percent > 0 {
				total += sh.Percent
			}
		}
		if total == 0 && p.Model != "" {
			add(p.Model, 100)
			continue
		}
		for _, sh := range p.Parts {
			id := sh.Model
			if id == "" {
				id = sh.Label
			}
			if total > 0 {
				add(id, sh.Percent/total*100)
			}
		}
	}
	if len(list) == 0 {
		return nil, nil, false
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].total != list[j].total {
			return list[i].total > list[j].total
		}
		return list[i].id < list[j].id
	})
	var named, rest []scored
	var rank []string
	if len(ranks) > 0 {
		rank = append(rank, ranks[0]...)
	}
	for _, score := range list {
		rank = append(rank, score.id)
	}
	colors := colorsByRank(rank)
	for _, s := range list {
		if colors[s.id] == "" || s.id == "others" || (s.max < minNamedMax && !periodTops[s.id]) {
			rest = append(rest, s)
			continue
		}
		named = append(named, s)
	}
	if len(named) == 0 && len(rest) > 0 {
		// Keep the largest model named so a column is never only Other.
		sort.Slice(rest, func(i, j int) bool {
			if rest[i].total != rest[j].total {
				return rest[i].total > rest[j].total
			}
			return rest[i].id < rest[j].id
		})
		if rest[0].id != "others" && colors[rest[0].id] != "" {
			named = append(named, rest[0])
			rest = rest[1:]
		}
	}
	if len(named) > maxNamedSeries {
		// Never fold any period's top model into Other; keep all period tops
		// named and fill remaining slots up to maxNamedSeries by total share.
		var kept, extra []scored
		for _, s := range named {
			if periodTops[s.id] {
				kept = append(kept, s)
			} else {
				extra = append(extra, s)
			}
		}
		if room := maxNamedSeries - len(kept); room > 0 {
			if room > len(extra) {
				room = len(extra)
			}
			kept = append(kept, extra[:room]...)
			rest = append(extra[room:], rest...)
		} else {
			rest = append(extra, rest...)
		}
		sort.Slice(kept, func(i, j int) bool {
			if kept[i].total != kept[j].total {
				return kept[i].total > kept[j].total
			}
			return kept[i].id < kept[j].id
		})
		named = kept
	}
	keep := map[string]bool{}
	for _, s := range named {
		models = append(models, s.id)
		keep[s.id] = true
	}
	if len(rest) > 0 {
		models = append(models, "others")
	}
	values = make([][]float64, len(models))
	for k := range values {
		values[k] = make([]float64, len(periods))
	}
	modIdx := map[string]int{}
	for k, id := range models {
		modIdx[id] = k
	}
	any := false
	for i, p := range periods {
		if p.Missing {
			continue
		}
		raw := map[string]float64{}
		var total float64
		for _, sh := range p.Parts {
			if sh.Percent <= 0 {
				continue
			}
			id := sh.Model
			if id == "" {
				id = sh.Label
			}
			if !keep[id] {
				id = "others"
			}
			raw[id] += sh.Percent
			total += sh.Percent
		}
		if total == 0 && p.Model != "" {
			id := p.Model
			if !keep[id] {
				id = "others"
			}
			raw[id] = 100
			total = 100
		}
		if total == 0 {
			continue
		}
		any = true
		for id, v := range raw {
			values[modIdx[id]][i] = v / total
		}
	}
	return models, values, any
}

// columnLegend is named models that never appear as a period's top, so
// the top-name row does not already identify them. Other is omitted.
func columnLegend(periods []wrapped.ModelPeriod, rank []string) []modelSeg {
	models, _, ok := flowSeries(periods, rank)
	if !ok {
		return nil
	}
	colors := colorsByRank(append(append([]string{}, rank...), models...))
	var out []modelSeg
	for _, m := range models {
		label := wrapped.ModelLabel(m)
		if m == "others" {
			label = "Other"
		}
		out = append(out, modelSeg{Label: label, Color: colorOf(m, colors)})
	}
	return out
}

func visibleModelShares(shares []wrapped.ModelShare, colors map[string]string) []wrapped.ModelShare {
	var out []wrapped.ModelShare
	var rest float64
	for _, share := range shares {
		if share.Percent <= 0 {
			continue
		}
		if share.Model == "others" || colors[share.Model] == "" || math.Round(share.Percent*10) == 0 {
			rest += share.Percent
			continue
		}
		out = append(out, share)
	}
	if rest = math.Round(rest*10) / 10; rest > 0 {
		out = append(out, wrapped.ModelShare{Model: "others", Label: "Others", Percent: rest})
	}
	return out
}
