package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestBuildDSStoreStructure(t *testing.T) {
	cfg := layoutConfig{
		VolumeName: "Fennec",
		Background: ".background/background.tiff",
		WinX:       200,
		WinY:       120,
		WinWidth:   560,
		WinHeight:  340,
		IconSize:   104,
		TextSize:   13,
		AppX:       160,
		AppY:       136,
		AppsX:      400,
		AppsY:      136,
	}

	data, err := buildDSStore(cfg)
	if err != nil {
		t.Fatalf("buildDSStore failed: %v", err)
	}
	if len(data) != 0x3004 {
		t.Fatalf("unexpected .DS_Store size: got %d, want %d", len(data), 0x3004)
	}
	if binary.BigEndian.Uint32(data[0:4]) != 1 || string(data[4:8]) != "Bud1" {
		t.Fatalf("invalid Bud1 header: %x", data[:8])
	}

	// Verify DSDB superblock at file offset 0x0024.
	dsdb := data[0x0024 : 0x0024+20]
	if got := binary.BigEndian.Uint32(dsdb[0:4]); got != 2 {
		t.Fatalf("unexpected DSDB root node block ID: %d", got)
	}
	if got := binary.BigEndian.Uint32(dsdb[8:12]); got != 7 {
		t.Fatalf("unexpected DSDB record count: got %d, want 7", got)
	}

	// Verify B-tree leaf node contains expected records and payloads.
	leaf := data[0x2004:]
	if got := binary.BigEndian.Uint32(leaf[0:4]); got != 0 {
		t.Fatalf("unexpected leaf next pointer: %d", got)
	}
	if got := binary.BigEndian.Uint32(leaf[4:8]); got != 7 {
		t.Fatalf("unexpected leaf record count: %d", got)
	}

	if !bytes.Contains(leaf, []byte("bplist00")) {
		t.Fatalf("leaf node missing bplist00 payload")
	}
	if !bytes.Contains(leaf, []byte("/.background/background.tiff")) {
		t.Fatalf("leaf node missing background POSIX path in alias record")
	}
	if !bytes.Contains(leaf, []byte("{{200, 120}, {560, 340}}")) {
		t.Fatalf("leaf node missing expected WindowBounds string")
	}
	if !bytes.Contains(leaf, encodeIloc(160, 136)) {
		t.Fatalf("leaf node missing Fennec.app Iloc coordinates")
	}
	if !bytes.Contains(leaf, encodeIloc(400, 136)) {
		t.Fatalf("leaf node missing Applications Iloc coordinates")
	}
}

func TestBuildDSStoreDeterministic(t *testing.T) {
	cfg := layoutConfig{
		VolumeName: "Fennec",
		Background: ".background/background.tiff",
		WinX:       200,
		WinY:       120,
		WinWidth:   560,
		WinHeight:  340,
		IconSize:   104,
		TextSize:   13,
		AppX:       160,
		AppY:       136,
		AppsX:      400,
		AppsY:      136,
	}

	a, err := buildDSStore(cfg)
	if err != nil {
		t.Fatalf("first buildDSStore failed: %v", err)
	}
	b, err := buildDSStore(cfg)
	if err != nil {
		t.Fatalf("second buildDSStore failed: %v", err)
	}
	if !bytes.Equal(a, b) {
		t.Fatalf("buildDSStore output is not deterministic")
	}
}

func TestEncodeAliasV2Validation(t *testing.T) {
	if _, err := encodeAliasV2("Fennec", "background.tiff"); err == nil {
		t.Fatalf("expected error when background path has no parent directory")
	}
	alias, err := encodeAliasV2("Fennec", ".background/background.tiff")
	if err != nil {
		t.Fatalf("encodeAliasV2 failed: %v", err)
	}
	if got := int(binary.BigEndian.Uint16(alias[4:6])); got != len(alias) {
		t.Fatalf("alias header recordSize=%d does not match len=%d", got, len(alias))
	}
	if got := binary.BigEndian.Uint16(alias[6:8]); got != 2 {
		t.Fatalf("alias version=%d, want 2", got)
	}
}
