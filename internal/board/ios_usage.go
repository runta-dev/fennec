package board

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

const IOSUsagePath = "/v1/client_usage/ios"

func (s Store) iosUsagePath() string {
	return filepath.Join(s.root(), "client-usage", "ios")
}

func (s Store) recordIOSUsage() error {
	marker := s.iosUsagePath()
	_, err := os.Stat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return writeFile(marker, []byte("true"))
	}
	return err
}

func (s Store) registerIOSUsageRoutes(mux *http.ServeMux, reply func(http.ResponseWriter, any, error)) {
	if s.Role != "cloud" {
		return
	}
	mux.HandleFunc("GET "+IOSUsagePath, func(w http.ResponseWriter, _ *http.Request) {
		_, err := os.Stat(s.iosUsagePath())
		used := err == nil
		if errors.Is(err, os.ErrNotExist) {
			err = nil
			used = len(s.pushDevices()) > 0
		}
		reply(w, map[string]bool{"used": used}, err)
	})
	mux.HandleFunc("POST "+IOSUsagePath, func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]bool{"used": true}, s.recordIOSUsage())
	})
}
