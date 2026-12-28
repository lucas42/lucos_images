package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

// loganne sends events about images. With no endpoint set, uploads send nothing.
type loganne struct {
	endpoint, origin string
}

var loganneClient = &http.Client{
	Timeout: 5 * time.Second,
	// Following a redirect could turn the POST into a GET, which would look like success.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (l loganne) send(eventType, humanReadable, level, sha string) error {
	body, err := json.Marshal(map[string]string{
		"source":        "lucos_images",
		"type":          eventType,
		"humanReadable": humanReadable,
		"level":         level,
		"imageUrl":      imageURL(l.origin, sha),
	})
	if err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodPost, l.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", os.Getenv("SYSTEM"))
	response, err := loganneClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return fmt.Errorf("Loganne returned status %d", response.StatusCode)
	}
	return nil
}

// imageAdded sends the event in the background, so that Loganne can't slow down or fail an upload.
func (l loganne) imageAdded(sha, system string) {
	if l.endpoint == "" {
		return
	}
	go func() {
		if err := l.send("imageAdded", "Image added by "+system, "detail", sha); err != nil {
			log.Printf("could not send imageAdded to Loganne: %v", err)
		}
	}()
}
