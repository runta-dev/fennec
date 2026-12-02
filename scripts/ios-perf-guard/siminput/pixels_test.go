package main

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestGlyphMaskRejectsCaretAndStaleFrame(t *testing.T) {
	blank, caret, glyph := image.NewRGBA(image.Rect(0, 0, 30, 30)), image.NewRGBA(image.Rect(0, 0, 30, 30)), image.NewRGBA(image.Rect(0, 0, 30, 30))
	for row := 2; row < 24; row++ {
		caret.Set(15, row, color.White)
		for column := 3; column < 12; column++ {
			glyph.Set(column, row, color.White)
		}
	}
	if _, err := differenceMask(blank, caret); err == nil {
		t.Fatal("caret alone accepted as a glyph")
	}
	mask, err := differenceMask(blank, glyph)
	if err != nil {
		t.Fatal(err)
	}
	if matches(blank, glyph, mask) || matches(caret, glyph, mask) {
		t.Fatal("stale/caret-only frame accepted")
	}
	if !matches(glyph, glyph, mask) {
		t.Fatal("rendered glyph rejected")
	}
	if matches(glyph, glyph, nil) {
		t.Fatal("empty mask accepted")
	}
	shifted := image.NewRGBA(image.Rect(0, 0, 30, 50))
	for row := 0; row < 30; row++ {
		copy(shifted.Pix[(row+12)*shifted.Stride:], glyph.Pix[row*glyph.Stride:(row+1)*glyph.Stride])
	}
	if !matches(shifted, glyph, mask) {
		t.Fatal("moving new message glyph rejected")
	}
	if matches(image.NewRGBA(shifted.Rect), glyph, mask) {
		t.Fatal("empty message strip accepted")
	}
}

func TestOutlinedGlyphRejectsDifferentMessage(t *testing.T) {
	first := image.NewRGBA(image.Rect(0, 0, 180, 32))
	draw.Draw(first, first.Rect, &image.Uniform{color.White}, image.Point{}, draw.Src)
	for letter := 0; letter < 6; letter++ {
		for row := 6; row < 25; row++ {
			for column := 0; column < 12; column++ {
				first.Set(8+letter*25+column, row, color.Black)
			}
		}
	}
	mask, err := outlinedGlyphMask(first)
	if err != nil {
		t.Fatal(err)
	}
	other := image.NewRGBA(first.Rect)
	copy(other.Pix, first.Pix)
	draw.Draw(other, image.Rect(8+5*25, 6, 8+5*25+12, 25), &image.Uniform{color.White}, image.Point{}, draw.Src)
	if matches(other, first, mask) {
		t.Fatal("different final character matched")
	}
	if !matches(first, first, mask) {
		t.Fatal("verified message rejected")
	}
}
