// Command dmg-layout writes a deterministic macOS .DS_Store for the Fennec DMG
// volume so Finder opens the disk image at a fixed window size with positioned
// Fennec.app and Applications icons and a HiDPI background image.
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"unicode/utf16"
)

func main() {
	outPath := flag.String("out", "", "Output .DS_Store path")
	volName := flag.String("volname", "Fennec", "DMG volume name")
	bgPath := flag.String("bg", ".background/background.tiff", "Background image path relative to volume root")
	winWidth := flag.Int("width", 560, "Finder window width in points")
	winHeight := flag.Int("height", 340, "Finder window height in points (includes title bar)")
	winX := flag.Int("win-x", 200, "Finder window left x in points")
	winY := flag.Int("win-y", 120, "Finder window bottom y in points")
	iconSize := flag.Float64("icon-size", 104, "Icon size in points")
	textSize := flag.Float64("text-size", 13, "Label text size in points")
	appX := flag.Int("app-x", 160, "Fennec.app icon center x in points")
	appY := flag.Int("app-y", 136, "Fennec.app icon center y in points")
	appsX := flag.Int("apps-x", 400, "Applications symlink icon center x in points")
	appsY := flag.Int("apps-y", 136, "Applications symlink icon center y in points")
	flag.Parse()

	if *outPath == "" {
		fmt.Fprintln(os.Stderr, "usage: dmg-layout -out <path/.DS_Store> [options]")
		os.Exit(2)
	}

	cfg := layoutConfig{
		VolumeName: *volName,
		Background: *bgPath,
		WinX:       *winX,
		WinY:       *winY,
		WinWidth:   *winWidth,
		WinHeight:  *winHeight,
		IconSize:   *iconSize,
		TextSize:   *textSize,
		AppX:       *appX,
		AppY:       *appY,
		AppsX:      *appsX,
		AppsY:      *appsY,
	}

	data, err := buildDSStore(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outPath, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Ensure 0644 even when caller has a restrictive umask (e.g. umask 077).
	if err := os.Chmod(*outPath, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type layoutConfig struct {
	VolumeName string
	Background string
	WinX       int
	WinY       int
	WinWidth   int
	WinHeight  int
	IconSize   float64
	TextSize   float64
	AppX       int
	AppY       int
	AppsX      int
	AppsY      int
}

type dsRecord struct {
	Name     string
	Type     [4]byte
	DataType [4]byte
	Data     []byte
}

func buildDSStore(cfg layoutConfig) ([]byte, error) {
	bwspPlist, err := encodeBinaryPlist(map[string]any{
		"ContainerShowSidebar": false,
		"ShowPathbar":          false,
		"ShowSidebar":          false,
		"ShowStatusBar":        false,
		"ShowTabView":          false,
		"ShowToolbar":          false,
		"WindowBounds":         fmt.Sprintf("{{%d, %d}, {%d, %d}}", cfg.WinX, cfg.WinY, cfg.WinWidth, cfg.WinHeight),
	})
	if err != nil {
		return nil, fmt.Errorf("encode bwsp plist: %w", err)
	}

	icvpDict := map[string]any{
		"arrangeBy":            "none",
		"backgroundColorBlue":  float64(0xF7) / 255.0,
		"backgroundColorGreen": float64(0xF6) / 255.0,
		"backgroundColorRed":   float64(0xF6) / 255.0,
		"backgroundType":       int64(0),
		"gridOffsetX":          0.0,
		"gridOffsetY":          0.0,
		"gridSpacing":          100.0,
		"iconSize":             cfg.IconSize,
		"labelOnBottom":        true,
		"showIconPreview":      true,
		"showItemInfo":         false,
		"textSize":             cfg.TextSize,
		"viewOptionsVersion":   int64(1),
	}
	if cfg.Background != "" {
		alias, err := encodeAliasV2(cfg.VolumeName, cfg.Background)
		if err != nil {
			return nil, fmt.Errorf("encode background alias: %w", err)
		}
		icvpDict["backgroundType"] = int64(2)
		icvpDict["backgroundImageAlias"] = alias
	}
	icvpPlist, err := encodeBinaryPlist(icvpDict)
	if err != nil {
		return nil, fmt.Errorf("encode icvp plist: %w", err)
	}

	var fwi0 [16]byte
	binary.BigEndian.PutUint16(fwi0[0:2], uint16(cfg.WinY))
	binary.BigEndian.PutUint16(fwi0[2:4], uint16(cfg.WinX))
	binary.BigEndian.PutUint16(fwi0[4:6], uint16(cfg.WinY+cfg.WinHeight))
	binary.BigEndian.PutUint16(fwi0[6:8], uint16(cfg.WinX+cfg.WinWidth))
	copy(fwi0[8:12], "icnv")

	var vsrn [4]byte
	binary.BigEndian.PutUint32(vsrn[:], 1)

	records := []dsRecord{
		{Name: ".", Type: [4]byte{'b', 'w', 's', 'p'}, DataType: [4]byte{'b', 'l', 'o', 'b'}, Data: bwspPlist},
		{Name: ".", Type: [4]byte{'f', 'w', 'i', '0'}, DataType: [4]byte{'b', 'l', 'o', 'b'}, Data: fwi0[:]},
		{Name: ".", Type: [4]byte{'i', 'c', 'v', 'p'}, DataType: [4]byte{'b', 'l', 'o', 'b'}, Data: icvpPlist},
		{Name: ".", Type: [4]byte{'v', 'S', 'r', 'n'}, DataType: [4]byte{'l', 'o', 'n', 'g'}, Data: vsrn[:]},
		{Name: ".", Type: [4]byte{'v', 's', 't', 'l'}, DataType: [4]byte{'t', 'y', 'p', 'e'}, Data: []byte("icnv")},
		{Name: "Applications", Type: [4]byte{'I', 'l', 'o', 'c'}, DataType: [4]byte{'b', 'l', 'o', 'b'}, Data: encodeIloc(cfg.AppsX, cfg.AppsY)},
		{Name: "Fennec.app", Type: [4]byte{'I', 'l', 'o', 'c'}, DataType: [4]byte{'b', 'l', 'o', 'b'}, Data: encodeIloc(cfg.AppX, cfg.AppY)},
	}

	sort.Slice(records, func(i, j int) bool {
		a := strings.ToLower(records[i].Name)
		b := strings.ToLower(records[j].Name)
		if a != b {
			return a < b
		}
		return bytes.Compare(records[i].Type[:], records[j].Type[:]) < 0
	})

	var leaf bytes.Buffer
	binary.Write(&leaf, binary.BigEndian, uint32(0)) // next (0 = leaf)
	binary.Write(&leaf, binary.BigEndian, uint32(len(records)))
	for _, r := range records {
		u16 := utf16.Encode([]rune(r.Name))
		binary.Write(&leaf, binary.BigEndian, uint32(len(u16)))
		for _, c := range u16 {
			binary.Write(&leaf, binary.BigEndian, c)
		}
		leaf.Write(r.Type[:])
		leaf.Write(r.DataType[:])
		if string(r.DataType[:]) == "blob" {
			binary.Write(&leaf, binary.BigEndian, uint32(len(r.Data)))
		}
		leaf.Write(r.Data)
	}
	if leaf.Len() > 4096 {
		return nil, fmt.Errorf("B-tree leaf node overflow (%d > 4096 bytes)", leaf.Len())
	}

	// Buddy allocator layout (all Bud1 offsets are relative to byte 4 of the file):
	//   0x0000..0x0020 (32 B):   Bud1 header
	//   0x0020..0x0040 (32 B):   Block 1 = DSDB superblock (log2=5)
	//   0x0040..0x1000:          Free buddy blocks (sizes 64..2048)
	//   0x1000..0x1800 (2048 B): Block 0 = Root allocator block (log2=11)
	//   0x1800..0x2000 (2048 B): Free buddy block (size 2048)
	//   0x2000..0x3000 (4096 B): Block 2 = B-tree leaf node (log2=12)
	const (
		rootOffset = 0x1000
		rootSize   = 0x0800
		dsdbOffset = 0x0020
		leafOffset = 0x2000
		fileSize   = 0x3004
	)

	buf := make([]byte, fileSize)
	// File alignment + Bud1 header (bytes 0..35)
	binary.BigEndian.PutUint32(buf[0:4], 1)
	copy(buf[4:8], "Bud1")
	binary.BigEndian.PutUint32(buf[8:12], rootOffset)
	binary.BigEndian.PutUint32(buf[12:16], rootSize)
	binary.BigEndian.PutUint32(buf[16:20], rootOffset)

	// Block 1: DSDB superblock at file offset 4 + dsdbOffset
	dsdb := buf[4+dsdbOffset:]
	binary.BigEndian.PutUint32(dsdb[0:4], 2) // root B-tree node block ID
	binary.BigEndian.PutUint32(dsdb[4:8], 0) // tree height (0 = leaf only)
	binary.BigEndian.PutUint32(dsdb[8:12], uint32(len(records)))
	binary.BigEndian.PutUint32(dsdb[12:16], 1)    // node count
	binary.BigEndian.PutUint32(dsdb[16:20], 4096) // page size

	// Block 0: Root allocator block at file offset 4 + rootOffset
	var root bytes.Buffer
	binary.Write(&root, binary.BigEndian, uint32(3)) // block count
	binary.Write(&root, binary.BigEndian, uint32(0)) // unknown
	offsets := make([]uint32, 256)
	offsets[0] = rootOffset | 11
	offsets[1] = dsdbOffset | 5
	offsets[2] = leafOffset | 12
	for _, off := range offsets {
		binary.Write(&root, binary.BigEndian, off)
	}
	// TOC: 1 entry ("DSDB" -> block 1)
	binary.Write(&root, binary.BigEndian, uint32(1))
	root.WriteByte(4)
	root.WriteString("DSDB")
	binary.Write(&root, binary.BigEndian, uint32(1))
	// Free lists for sizes 2^0 .. 2^31
	freeLists := map[int][]uint32{
		6:  {0x0040},
		7:  {0x0080},
		8:  {0x0100},
		9:  {0x0200},
		10: {0x0400},
		11: {0x0800, 0x1800},
	}
	for k := 0; k < 32; k++ {
		fl := freeLists[k]
		binary.Write(&root, binary.BigEndian, uint32(len(fl)))
		for _, addr := range fl {
			binary.Write(&root, binary.BigEndian, addr)
		}
	}
	copy(buf[4+rootOffset:], root.Bytes())

	// Block 2: B-tree leaf node at file offset 4 + leafOffset
	copy(buf[4+leafOffset:], leaf.Bytes())

	return buf, nil
}

func encodeIloc(x, y int) []byte {
	var b [16]byte
	binary.BigEndian.PutUint32(b[0:4], uint32(x))
	binary.BigEndian.PutUint32(b[4:8], uint32(y))
	binary.BigEndian.PutUint32(b[8:12], 0xFFFFFFFF)
	binary.BigEndian.PutUint32(b[12:16], 0xFFFF0000)
	return b[:]
}

// encodeAliasV2 creates a macOS Alias v2 record pointing to relPath on volName.
func encodeAliasV2(volName, relPath string) ([]byte, error) {
	relPath = strings.TrimPrefix(relPath, "/")
	parts := strings.Split(relPath, "/")
	if len(parts) < 2 {
		return nil, fmt.Errorf("background path must include parent directory, got %q", relPath)
	}
	targetName := parts[len(parts)-1]
	parentName := parts[len(parts)-2]
	if len(volName) > 27 {
		return nil, fmt.Errorf("volume name too long (%d > 27): %q", len(volName), volName)
	}
	if len(targetName) > 63 {
		return nil, fmt.Errorf("target name too long (%d > 63): %q", len(targetName), targetName)
	}

	var extras bytes.Buffer
	writeTag := func(tag uint16, payload []byte) {
		binary.Write(&extras, binary.BigEndian, tag)
		binary.Write(&extras, binary.BigEndian, uint16(len(payload)))
		extras.Write(payload)
		if len(payload)%2 != 0 {
			extras.WriteByte(0)
		}
	}
	encodeUTF16 := func(s string) []byte {
		u := utf16.Encode([]rune(s))
		var b bytes.Buffer
		binary.Write(&b, binary.BigEndian, uint16(len(u)))
		for _, c := range u {
			binary.Write(&b, binary.BigEndian, c)
		}
		return b.Bytes()
	}

	carbonPath := volName + ":" + strings.Join(parts, ":")
	posixPath := "/" + relPath
	volMount := "/Volumes/" + volName

	writeTag(0, []byte(parentName))
	writeTag(2, []byte(carbonPath))
	writeTag(14, encodeUTF16(targetName))
	writeTag(15, encodeUTF16(volName))
	writeTag(18, []byte(posixPath))
	writeTag(19, []byte(volMount))
	// End marker (0xFFFF, length 0)
	binary.Write(&extras, binary.BigEndian, uint16(0xFFFF))
	binary.Write(&extras, binary.BigEndian, uint16(0))

	const headerSize = 150
	totalSize := headerSize + extras.Len()
	if totalSize > math.MaxUint16 {
		return nil, fmt.Errorf("alias record too large: %d", totalSize)
	}

	hdr := make([]byte, headerSize)
	binary.BigEndian.PutUint16(hdr[4:6], uint16(totalSize))
	binary.BigEndian.PutUint16(hdr[6:8], 2)  // version 2
	binary.BigEndian.PutUint16(hdr[8:10], 0) // file alias
	hdr[10] = byte(len(volName))
	copy(hdr[11:38], volName)
	copy(hdr[42:44], "H+")
	binary.BigEndian.PutUint16(hdr[44:46], 5) // ejectable / disk image
	hdr[50] = byte(len(targetName))
	copy(hdr[51:114], targetName)
	binary.BigEndian.PutUint16(hdr[130:132], 0xFFFF) // nlvlFrom = -1
	binary.BigEndian.PutUint16(hdr[132:134], 0xFFFF) // nlvlTo = -1
	binary.BigEndian.PutUint32(hdr[134:138], 0x00000D02)

	return append(hdr, extras.Bytes()...), nil
}

// encodeBinaryPlist encodes a map[string]any (supporting bool, int64, float64,
// string, []byte, and nested map[string]any) into Apple's bplist00 format.
func encodeBinaryPlist(root map[string]any) ([]byte, error) {
	type object struct {
		raw []byte
	}
	var objs []object
	var add func(v any) (int, error)
	add = func(v any) (int, error) {
		switch x := v.(type) {
		case bool:
			idx := len(objs)
			if x {
				objs = append(objs, object{raw: []byte{0x09}})
			} else {
				objs = append(objs, object{raw: []byte{0x08}})
			}
			return idx, nil
		case int64:
			idx := len(objs)
			objs = append(objs, object{raw: encodeBplistInt(x)})
			return idx, nil
		case float64:
			idx := len(objs)
			var b [9]byte
			b[0] = 0x23
			binary.BigEndian.PutUint64(b[1:], math.Float64bits(x))
			objs = append(objs, object{raw: b[:]})
			return idx, nil
		case string:
			idx := len(objs)
			var b bytes.Buffer
			writeBplistLength(&b, 0x50, len(x))
			b.WriteString(x)
			objs = append(objs, object{raw: b.Bytes()})
			return idx, nil
		case []byte:
			idx := len(objs)
			var b bytes.Buffer
			writeBplistLength(&b, 0x40, len(x))
			b.Write(x)
			objs = append(objs, object{raw: b.Bytes()})
			return idx, nil
		case map[string]any:
			idx := len(objs)
			objs = append(objs, object{}) // reserve slot
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			keyRefs := make([]int, len(keys))
			valRefs := make([]int, len(keys))
			for i, k := range keys {
				kr, err := add(k)
				if err != nil {
					return 0, err
				}
				vr, err := add(x[k])
				if err != nil {
					return 0, err
				}
				keyRefs[i] = kr
				valRefs[i] = vr
			}
			var b bytes.Buffer
			writeBplistLength(&b, 0xD0, len(keys))
			// Ref size is 1 byte (we have far fewer than 256 objects).
			for _, r := range keyRefs {
				b.WriteByte(byte(r))
			}
			for _, r := range valRefs {
				b.WriteByte(byte(r))
			}
			objs[idx] = object{raw: b.Bytes()}
			return idx, nil
		default:
			return 0, fmt.Errorf("unsupported bplist type %T", v)
		}
	}

	if _, err := add(root); err != nil {
		return nil, err
	}
	if len(objs) >= 256 {
		return nil, fmt.Errorf("bplist object count %d exceeds 1-byte ref limit", len(objs))
	}

	var out bytes.Buffer
	out.WriteString("bplist00")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = out.Len()
		out.Write(o.raw)
	}
	offsetTableOffset := out.Len()
	offsetSize := 1
	if offsetTableOffset >= 1<<16 {
		offsetSize = 4
	} else if offsetTableOffset >= 1<<8 {
		offsetSize = 2
	}
	for _, off := range offsets {
		switch offsetSize {
		case 1:
			out.WriteByte(byte(off))
		case 2:
			binary.Write(&out, binary.BigEndian, uint16(off))
		case 4:
			binary.Write(&out, binary.BigEndian, uint32(off))
		}
	}
	// 32-byte trailer
	out.Write(make([]byte, 6))
	out.WriteByte(byte(offsetSize))
	out.WriteByte(1) // objectRefSize
	binary.Write(&out, binary.BigEndian, uint64(len(objs)))
	binary.Write(&out, binary.BigEndian, uint64(0)) // topObject
	binary.Write(&out, binary.BigEndian, uint64(offsetTableOffset))
	return out.Bytes(), nil
}

func encodeBplistInt(v int64) []byte {
	if v >= 0 && v <= 0xFF {
		return []byte{0x10, byte(v)}
	}
	if v >= 0 && v <= 0xFFFF {
		var b [3]byte
		b[0] = 0x11
		binary.BigEndian.PutUint16(b[1:], uint16(v))
		return b[:]
	}
	if v >= 0 && v <= 0xFFFFFFFF {
		var b [5]byte
		b[0] = 0x12
		binary.BigEndian.PutUint32(b[1:], uint32(v))
		return b[:]
	}
	var b [9]byte
	b[0] = 0x13
	binary.BigEndian.PutUint64(b[1:], uint64(v))
	return b[:]
}

func writeBplistLength(b *bytes.Buffer, marker byte, n int) {
	if n < 15 {
		b.WriteByte(marker | byte(n))
		return
	}
	b.WriteByte(marker | 0x0F)
	b.Write(encodeBplistInt(int64(n)))
}
