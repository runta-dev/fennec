package board

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

var responseCompressors = sync.Pool{New: func() any {
	writer, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return writer
}}

func acceptsGzip(header http.Header) bool {
	for _, value := range header.Values("Accept-Encoding") {
		for _, coding := range strings.Split(value, ",") {
			parts := strings.Split(coding, ";")
			if !strings.EqualFold(strings.TrimSpace(parts[0]), "gzip") {
				continue
			}
			quality := 1.0
			for _, parameter := range parts[1:] {
				key, value, ok := strings.Cut(strings.TrimSpace(parameter), "=")
				if ok && strings.EqualFold(key, "q") {
					parsed, err := strconv.ParseFloat(value, 64)
					if err != nil || !(parsed > 0 && parsed <= 1) {
						return false
					}
					quality = parsed
				}
			}
			return quality > 0
		}
	}
	return false
}

type compressedResponse struct {
	http.ResponseWriter
	writer *gzip.Writer
	wrote  bool
}

func (response *compressedResponse) WriteHeader(status int) {
	if response.wrote {
		return
	}
	response.wrote = true
	response.ResponseWriter.WriteHeader(status)
}

func (response *compressedResponse) Write(data []byte) (int, error) {
	if !response.wrote {
		if len(data) >= 1024 && response.Header().Get("Content-Type") == "application/json" && response.Header().Get("Content-Encoding") == "" {
			response.Header().Set("Content-Encoding", "gzip")
			response.Header().Del("Content-Length")
			response.writer = responseCompressors.Get().(*gzip.Writer)
			response.writer.Reset(response.ResponseWriter)
		}
		response.WriteHeader(http.StatusOK)
	}
	if response.writer != nil {
		return response.writer.Write(data)
	}
	return response.ResponseWriter.Write(data)
}

func (response *compressedResponse) close() {
	if response.writer != nil {
		response.writer.Close()
		response.writer.Reset(io.Discard)
		responseCompressors.Put(response.writer)
	}
}
