package board

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const imageConvertTimeout = 15 * time.Second

func isHEIFImage(data []byte) bool {
	if len(data) < 16 || string(data[4:8]) != "ftyp" {
		return false
	}
	end := int(binary.BigEndian.Uint32(data[:4]))
	if end < 16 || end > len(data) {
		return false
	}
	for offset := 8; offset+4 <= end; offset += 4 {
		if offset == 12 {
			continue
		}
		switch string(data[offset : offset+4]) {
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
			return true
		}
	}
	return false
}

// ConvertImageToPNG converts an image file that Go's standard decoders do not
// handle (such as HEIC/HEIF) to PNG bytes using whichever local converter is
// installed.
func ConvertImageToPNG(path string, data []byte) ([]byte, error) {
	src := path
	if src == "" {
		tmp, err := os.CreateTemp("", "fennec-board-img-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		if _, err := tmp.Write(data); err != nil {
			tmp.Close()
			return nil, err
		}
		if err := tmp.Close(); err != nil {
			return nil, err
		}
		src = tmp.Name()
	}

	tmpDir, err := os.MkdirTemp("", "fennec-board-conv-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	dst := filepath.Join(tmpDir, "out.png")

	type converter struct {
		bin  string
		args func() []string
	}
	converters := []converter{
		{bin: "heif-convert", args: func() []string { return []string{src, dst} }},
		{bin: "heif-dec", args: func() []string { return []string{src, dst} }},
		{bin: "sips", args: func() []string { return []string{"-s", "format", "png", src, "--out", dst} }},
		{bin: "magick", args: func() []string { return []string{src, dst} }},
		{bin: "convert", args: func() []string { return []string{src, dst} }},
		{bin: "ffmpeg", args: func() []string { return []string{"-y", "-loglevel", "error", "-i", src, "-frames:v", "1", dst} }},
	}

	var lastErr error
	for _, c := range converters {
		bin, err := exec.LookPath(c.bin)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), imageConvertTimeout)
		cmd := exec.CommandContext(ctx, bin, c.args()...)
		out, runErr := cmd.CombinedOutput()
		cancel()
		if runErr == nil {
			if pngData, readErr := os.ReadFile(dst); readErr == nil && len(pngData) > 0 {
				return pngData, nil
			}
		} else {
			lastErr = fmt.Errorf("%s: %v (%s)", c.bin, runErr, strings.TrimSpace(string(out)))
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("no image converter available")
}
