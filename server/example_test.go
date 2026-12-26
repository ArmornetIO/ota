package server_test

import (
	"context"
	stded "crypto/ed25519"
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/ArmornetIO/ota/server"
	"github.com/ArmornetIO/ota/server/source/httpindex"
	"github.com/ArmornetIO/ota/verify/ed25519"
)

// The same key the machines pin, so the server refuses a bad offer at intake
// instead of serving it and leaving every machine to refuse it.
var publisherKey stded.PublicKey

// An update server that follows a release index and rolls each new stable
// release out to every machine.
func ExampleNew() {
	verifier, err := ed25519.New(publisherKey)
	if err != nil {
		log.Fatal(err)
	}

	updates, err := server.New(server.Options{
		Store:          server.NewMemStore(),
		Blobs:          server.FSBlobStore{Dir: "/var/lib/ota/blobs"},
		Source:         &httpindex.Source{URL: "https://releases.example.com/index.json"},
		Verifier:       verifier,
		FollowChannels: []string{"stable"},
		Authorize:      bearer(os.Getenv("OTA_TOKEN")),
	})
	if err != nil {
		log.Fatal(err)
	}

	// Pull what is published now. Call Ingest again whenever a release lands.
	if _, err := updates.Ingest(context.Background()); err != nil {
		log.Fatal(err)
	}

	srv := &http.Server{
		Addr:    ":8080",
		Handler: updates.Handler(),
		// No ReadTimeout or WriteTimeout: a download is one long stream.
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}

// bearer admits a request carrying the fleet's shared token. It names no
// client, so each machine's id comes from its request.
func bearer(token string) func(*http.Request) (string, error) {
	want := []byte("Bearer " + token)
	return func(r *http.Request) (string, error) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			return "", errors.New("unauthorized")
		}
		return "", nil
	}
}
