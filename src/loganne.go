package main

import (
	"os"

	loganne "github.com/lucas42/lucos_loganne_goclient"
)

// notifier sends events about images.
type notifier struct {
	client *loganne.Client
	origin string
}

func notifierFromEnv() (notifier, error) {
	client, err := loganne.NewFromEnv()
	return notifier{client, os.Getenv("APP_ORIGIN")}, err
}

// send waits for Loganne to accept the event.
func (n notifier) send(eventType, humanReadable string, level loganne.Level, sha string) error {
	return n.client.Send(loganne.Event{
		Type:          eventType,
		HumanReadable: humanReadable,
		Level:         level,
		Extra:         map[string]any{"imageUrl": imageURL(n.origin, sha)},
	})
}

// imageAdded sends the event in the background, so that Loganne can't slow down or fail an upload.
func (n notifier) imageAdded(sha, system string) {
	// The library logs any failure.
	go n.send("imageAdded", "Image added by "+system, loganne.Detail, sha)
}
