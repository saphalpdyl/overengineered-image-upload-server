// Package events holds the NATS JetStream names shared by publishers and
// consumers.
package events

import (
	"context"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

const (
	// StreamName is the JetStream stream holding all image events.
	StreamName = "IMAGES"
	// SubjectImageCreated carries an eventsv1.ImageCreated protobuf.
	SubjectImageCreated = "images.created"
)

// EnsureStream creates or updates the stream. Safe to call from every
// service on startup.
func EnsureStream(ctx context.Context, js jetstream.JetStream) error {
	_, err := js.CreateOrUpdateStream(ctx, jetstream.StreamConfig{
		Name:       StreamName,
		Subjects:   []string{"images.>"},
		Storage:    jetstream.FileStorage,
		MaxAge:     7 * 24 * time.Hour,
		Duplicates: 2 * time.Minute, // window for Nats-Msg-Id de-duplication
	})
	return err
}
