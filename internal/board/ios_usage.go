package board

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

const IOSUsagePath = "/v1/client_usage/ios"

func (s Store) registerIOSUsageRoutes(mux *http.ServeMux, reply func(http.ResponseWriter, any, error)) {
	if s.Role != "cloud" {
		return
	}
	marker := filepath.Join(s.root(), "client-usage", "ios")
	mux.HandleFunc("GET "+IOSUsagePath, func(w http.ResponseWriter, _ *http.Request) {
		_, err := os.Stat(marker)
		used := err == nil
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		reply(w, map[string]bool{"used": used}, err)
	})
	mux.HandleFunc("POST "+IOSUsagePath, func(w http.ResponseWriter, _ *http.Request) {
		_, err := os.Stat(marker)
		if errors.Is(err, os.ErrNotExist) {
			err = writeFile(marker, []byte("true"))
		}
		reply(w, map[string]bool{"used": true}, err)
	})
}
