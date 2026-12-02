package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"fennec/internal/formvault"
)

func protectedFile(path string) []byte {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		log.Fatal("protected configuration file unavailable")
	}
	value, err := os.ReadFile(path)
	if err != nil {
		log.Fatal("protected configuration file unavailable")
	}
	return value
}

func main() {
	directory := flag.String("data", "", "Persistent encrypted grant directory")
	keyFile := flag.String("key-file", "", "Protected server-only encryption key file (64 hex characters)")
	tokenFile := flag.String("ingestion-token-file", "", "Protected write-only ingestion token file")
	listen := flag.String("listen", "127.0.0.1:7843", "HTTPS listen address")
	certificate := flag.String("tls-cert", "", "TLS certificate file")
	privateKey := flag.String("tls-key", "", "TLS private key file")
	publicKey := flag.Bool("public-key", false, "Print the device sealing public key and exit")
	flag.Parse()
	if !*publicKey && (*directory == "" || *certificate == "" || *privateKey == "") {
		log.Fatal("data directory and TLS certificate configuration required")
	}
	encoded := protectedFile(*keyFile)
	key, err := hex.DecodeString(strings.TrimSpace(string(encoded)))
	clear(encoded)
	if err != nil {
		log.Fatal("invalid encryption key configuration")
	}
	if *publicKey {
		public, err := formvault.PublicKey(key)
		clear(key)
		if err != nil {
			log.Fatal("invalid encryption key configuration")
		}
		fmt.Println(public)
		return
	}
	vault, err := formvault.Open(*directory, key)
	clear(key)
	if err != nil {
		log.Fatal("encrypted grant storage unavailable")
	}
	defer vault.Close()
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			if err := vault.PurgeExpired(context.Background()); err != nil {
				log.Print("expired grant cleanup unavailable")
			}
		}
	}()
	token := protectedFile(*tokenFile)
	if len(strings.TrimSpace(string(token))) < 32 {
		log.Fatal("invalid ingestion token configuration")
	}
	handler := vault.Handler(strings.TrimSpace(string(token)))
	clear(token)
	server := &http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	if err := server.ListenAndServeTLS(*certificate, *privateKey); err != nil && err != http.ErrServerClosed {
		log.Fatal("secure operation service stopped")
	}
}
