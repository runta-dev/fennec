package main

import (
	"fmt"
	"image"
	"sort"
)

func distance(first, second []byte) int {
	maximum := 0
	for channel := 0; channel < 3; channel++ {
		delta := int(first[channel]) - int(second[channel])
		if delta < 0 {
			delta = -delta
		}
		if delta > maximum {
			maximum = delta
		}
	}
	return maximum
}

func differenceMask(first, second *image.RGBA) ([]int, error) {
	if first.Rect != second.Rect {
		return nil, fmt.Errorf("template dimensions differ")
	}
	var mask []int
	columns, rows := map[int]bool{}, map[int]bool{}
	for offset := 0; offset < len(first.Pix); offset += 4 {
		if distance(first.Pix[offset:], second.Pix[offset:]) > 60 {
			mask = append(mask, offset)
			columns[(offset/4)%first.Rect.Dx()] = true
			rows[(offset/4)/first.Rect.Dx()] = true
		}
	}
	if len(mask) < 30 || len(columns) < 6 || len(rows) < 8 {
		return nil, fmt.Errorf("insufficient distinct glyph pixels: %d pixels, %d columns, %d rows", len(mask), len(columns), len(rows))
	}
	return mask, nil
}

func matches(frame, target *image.RGBA, mask []int) bool {
	if frame.Rect.Dx() != target.Rect.Dx() || frame.Rect.Dy() < target.Rect.Dy() || len(mask) == 0 {
		return false
	}
	for row := 0; row <= frame.Rect.Dy()-target.Rect.Dy(); row++ {
		missed := 0
		for _, offset := range mask {
			if distance(frame.Pix[row*frame.Stride+offset:], target.Pix[offset:]) > 24 {
				missed++
				if missed*100 > len(mask) {
					break
				}
			}
		}
		if missed*100 <= len(mask) {
			return true
		}
	}
	return false
}

func outlinedGlyphMask(target *image.RGBA) ([]int, error) {
	selected := map[int]bool{}
	columns, rows := map[int]bool{}, map[int]bool{}
	for row := 1; row < target.Rect.Dy()-1; row++ {
		for column := 1; column < target.Rect.Dx()-1; column++ {
			offset := row*target.Stride + column*4
			if target.Pix[offset] > 100 || target.Pix[offset+1] > 100 || target.Pix[offset+2] > 100 {
				continue
			}
			columns[column], rows[row] = true, true
			for vertical := -1; vertical <= 1; vertical++ {
				for horizontal := -1; horizontal <= 1; horizontal++ {
					selected[offset+vertical*target.Stride+horizontal*4] = true
				}
			}
		}
	}
	if len(columns) < 30 || len(rows) < 8 {
		return nil, fmt.Errorf("verified message has insufficient glyph pixels")
	}
	mask := make([]int, 0, len(selected))
	for offset := range selected {
		mask = append(mask, offset)
	}
	sort.Ints(mask)
	return mask, nil
}
