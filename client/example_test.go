package client_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/ArmornetIO/ota/client"
	"github.com/ArmornetIO/ota/health"
	"github.com/ArmornetIO/ota/verify/ed25519"
)

// Both are stamped into the binary at build time with -ldflags -X. Pinning the
// publisher's key here means a compromised update server can withhold a
// release but never forge one.
var (
	version      = "dev"
	publisherKey = ""
)

// A program that keeps itself up to date.
func Example() {
	ctx := context.Background()

	updater, err := newUpdater()
	if err != nil {
		log.Fatal(err)
	}

	// First thing, before any real work: finish a swap a power cut
	// interrupted, roll back a version that kept crashing, or start the health
	// gate for a version on its first run.
	if _, err := updater.Boot(ctx); err != nil {
		log.Fatal(err)
	}

	// When an update applies, this process becomes the new version and Watch
	// never returns. The new version's Boot decides whether it stays.
	go updater.Watch(ctx, time.Hour, nil)

	// serve()
}

func newUpdater() (*client.Client, error) {
	key, err := base64.StdEncoding.DecodeString(publisherKey)
	if err != nil {
		return nil, fmt.Errorf("publisher key: %w", err)
	}
	verifier, err := ed25519.New(key)
	if err != nil {
		return nil, err
	}
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}

	return client.New(
		client.WithProgram("myapp"),
		client.WithVersion(version),
		client.WithClientID(host),
		client.WithTransport(&client.HTTPTransport{BaseURL: "https://updates.example.com"}),
		client.WithVerifier(verifier),
		client.WithHealth(health.ProbeURL("http://127.0.0.1:8080/healthz")),
	)
}
