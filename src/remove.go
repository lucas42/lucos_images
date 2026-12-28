package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
)

var imageID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// remove deletes an image's rows, then its files, so that the worst a failure can leave is an unused file.
// Removing an image which isn't there is not an error.
func (s store) remove(sha string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, table := range []string{"provenance", "image"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE sha256 = ?", sha); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, path := range []string{s.originalPath(sha), s.webPath(sha)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// deleteImage is the --delete command. It sends the event even if the image has already gone,
// so that running it again recovers from Loganne being unreachable.
func deleteImage(args []string, open func() (store, error), events loganne) error {
	if len(args) != 1 || !imageID.MatchString(args[0]) {
		return errors.New("usage: --delete <sha256>, with 64 lowercase hexadecimal characters")
	}
	if events.endpoint == "" {
		return errors.New("LOGANNE_ENDPOINT isn't set, so nothing has been removed")
	}
	images, err := open()
	if err != nil {
		return err
	}
	if err := images.remove(args[0]); err != nil {
		return fmt.Errorf("could not remove the image, so run this again: %w", err)
	}
	if err := events.send("imageDeleted", "Image removed", "routine", args[0]); err != nil {
		return fmt.Errorf("the image is removed, but Loganne wasn't told, so run this again: %w", err)
	}
	return nil
}
