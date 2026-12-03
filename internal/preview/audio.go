package preview

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jfreymuth/oggvorbis"
)

var audioCacheMu sync.Mutex

func AudioPlaybackPath(path, cacheRoot string) (string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".ogg" && ext != ".oga" {
		return path, nil
	}
	audioCacheMu.Lock()
	defer audioCacheMu.Unlock()
	source, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer source.Close()
	digest := sha256.New()
	count, err := io.Copy(digest, io.LimitReader(source, MaxBytes+1))
	if err != nil {
		return "", err
	}
	if count > MaxBytes {
		return "", ErrTooLarge
	}
	root := filepath.Join(cacheRoot, ".audio")
	destination := filepath.Join(root, hex.EncodeToString(digest.Sum(nil))+".wav")
	if info, err := os.Stat(destination); err == nil && info.Mode().IsRegular() && info.Size() > 44 {
		now := time.Now()
		_ = os.Chtimes(destination, now, now)
		return destination, nil
	}
	if _, err = source.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	reader, err := oggvorbis.NewReader(source)
	if err != nil {
		return "", err
	}
	channels, rate := reader.Channels(), reader.SampleRate()
	if channels < 1 || channels > 8 || rate < 8000 || rate > 192000 {
		return "", ErrInvalid
	}
	if reader.Length() > MaxBytes/int64(channels*2) {
		return "", ErrTooLarge
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(root, ".decode-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err = file.Write(make([]byte, 44)); err != nil {
		return "", err
	}
	samples := make([]float32, 4096*channels)
	pcm := make([]byte, len(samples)*2)
	var size uint32
	for {
		read, readErr := reader.Read(samples)
		if uint64(size)+uint64(read)*2 > MaxBytes {
			return "", ErrTooLarge
		}
		for index, sample := range samples[:read] {
			sample = max(-1, min(1, sample))
			binary.LittleEndian.PutUint16(pcm[index*2:], uint16(int16(sample*32767)))
		}
		if _, err = file.Write(pcm[:read*2]); err != nil {
			return "", err
		}
		size += uint32(read * 2)
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", readErr
		}
		if read == 0 {
			return "", io.ErrNoProgress
		}
	}
	header := make([]byte, 44)
	copy(header, "RIFF")
	binary.LittleEndian.PutUint32(header[4:], size+36)
	copy(header[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(header[16:], 16)
	binary.LittleEndian.PutUint16(header[20:], 1)
	binary.LittleEndian.PutUint16(header[22:], uint16(channels))
	binary.LittleEndian.PutUint32(header[24:], uint32(rate))
	binary.LittleEndian.PutUint32(header[28:], uint32(rate*channels*2))
	binary.LittleEndian.PutUint16(header[32:], uint16(channels*2))
	binary.LittleEndian.PutUint16(header[34:], 16)
	copy(header[36:], "data")
	binary.LittleEndian.PutUint32(header[40:], size)
	if _, err = file.WriteAt(header, 0); err != nil {
		return "", err
	}
	if err = file.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(file.Name(), destination); err != nil {
		return "", err
	}
	pruneAttachments(root, destination, 128<<20)
	return destination, nil
}
